package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/config"
)

func TestBinaryHelp(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "cf2otel.exe")
	buildCtx, cancelBuild := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancelBuild()
	if out, err := exec.CommandContext(buildCtx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build cf2otel: %v\n%s", err, out)
	}

	const usage = "Usage of cf2otel:"
	const unknown = "flag provided but not defined: -unknown-option"
	for _, tt := range []struct {
		name     string
		args     []string
		wantExit int
		wantText string
	}{
		{"short", []string{"-h"}, 0, usage},
		{"long", []string{"--help"}, 0, usage},
		{"missing_config", []string{"--config", "missing.yaml", "--help"}, 0, usage},
		{"unknown_flag", []string{"--unknown-option"}, 1, unknown},
		{"unknown_flag_after_help", []string{"--help", "--unknown-option"}, 1, unknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, tt.args...)
			cmd.Dir = dir
			cmd.Env = []string{"HOME=" + dir}
			out, err := cmd.CombinedOutput()
			exit := 0
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("run cf2otel: %v\n%s", err, out)
				}
				exit = exitErr.ExitCode()
			}
			if exit != tt.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", exit, tt.wantExit, out)
			}
			if !strings.Contains(string(out), tt.wantText) {
				t.Errorf("output missing %q:\n%s", tt.wantText, out)
			}
		})
	}
}

func TestDryRunKeepsCheckpointBytesAndDoesNotExport(t *testing.T) {
	started := time.Now().UTC().Truncate(time.Second)
	rowTime := started.Add(-2 * time.Minute)
	var cloudflareRequests atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloudflareRequests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/accounts/test-account/access/logs/access_requests" {
			t.Errorf("unexpected Cloudflare request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"success":true,"result":[{"user_email":"%s","user_id":"test-user","ip_address":"%s","country":"GB","app_uid":"test-app","app_name":"Test App","app_domain":"https://app.example.com/","app_type":"self_hosted","action":"login","connection":"warp","allowed":true,"ray_id":"test-ray-id","created_at":%q}],"result_info":{"per_page":1000}}`, "sample"+"@"+"example.com", fmt.Sprintf("%d.%d.%d.%d", 192, 0, 2, 10), rowTime.Format(time.RFC3339Nano))
	}))
	defer apiServer.Close()

	var otlpRequests atomic.Int32
	otlpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otlpRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer otlpServer.Close()

	stateDir := t.TempDir()
	configPath := writeRunConfig(t, stateDir, apiServer.URL, otlpServer.URL)
	checkpointPath := filepath.Join(stateDir, "checkpoints.json")
	seed, err := json.Marshal(map[string]time.Time{"access.logins": started.Add(-5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkpointPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "test-token")
	t.Setenv("CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN", "test-token")
	output, err := captureStdout(t, func() error {
		return run([]string{"-config", configPath, "-dry-run", "-once", "-datasets", "access.logins"})
	})
	if err != nil {
		t.Fatalf("run dry-run: %v", err)
	}
	got, err := os.ReadFile(checkpointPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, seed) {
		t.Fatalf("dry-run changed checkpoint bytes\n before: %s\n after:  %s", seed, got)
	}
	if cloudflareRequests.Load() == 0 {
		t.Fatal("dry-run did not execute the seeded collector window")
	}
	if got := otlpRequests.Load(); got != 0 {
		t.Fatalf("dry-run sent %d OTLP requests, want none", got)
	}
	line := output
	var records, metrics int
	if _, err := fmt.Sscanf(line, "dry-run access.logins: records=%d metrics=%d", &records, &metrics); err != nil {
		t.Fatalf("dry-run summary missing per-collector record and metric counts: %q", line)
	}
	// One collector metric plus request, duration, and limiter-wait metrics.
	if records != 2 || metrics != 4 {
		t.Fatalf("dry-run access.logins summary should count only collector emissions: %q", line)
	}
}

func TestUnknownDatasetListsValidNames(t *testing.T) {
	stateDir := t.TempDir()
	configPath := writeRunConfig(t, stateDir, "http://localhost:1", "http://localhost:1")
	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "test-token")
	t.Setenv("CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN", "test-token")
	err := run([]string{"-config", configPath, "-dry-run", "-once", "-datasets", "unknown.collector"})
	if err == nil {
		t.Fatal("accepted unknown dataset")
	}
	if !strings.Contains(err.Error(), "unknown.collector") || !strings.Contains(err.Error(), "access.logins") {
		t.Fatalf("unknown dataset error does not list valid names: %v", err)
	}
}

func TestUnknownExploreTargetListsValidNames(t *testing.T) {
	stateDir := t.TempDir()
	configPath := writeRunConfig(t, stateDir, "http://localhost:1", "https://localhost:1")
	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "test-token")
	t.Setenv("CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN", "test-token")
	err := run([]string{"-config", configPath, "-explore", "invalid-target"})
	if err == nil {
		t.Fatal("accepted unknown explore target")
	}
	for _, want := range []string{"invalid-target", "access", "ai_gateway", "http"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("unknown explore target error missing %q: %v", want, err)
		}
	}
}

func TestPrintEffectiveConfigAllowsInvalidRuntimeConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("log:\n  level: invalid-level\nstate:\n  dir: "+fmt.Sprintf("%q", t.TempDir())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "")
	t.Setenv("CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN", "secret-otel-token")
	t.Setenv("CF2OTEL_OTLP__HEADERS__X_CUSTOM", "secret-header")

	output, err := captureStdout(t, func() error {
		return run([]string{"-config", path, "-print-effective-config"})
	})
	if err != nil {
		t.Fatalf("print-effective-config failed on invalid runtime config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("print-effective-config output is not valid JSON: %v\n%s", err, output)
	}
	if strings.Contains(output, "secret-otel-token") || strings.Contains(output, "secret-header") || !strings.Contains(output, "[REDACTED]") {
		t.Fatalf("print-effective-config leaked secret or omitted redaction:\n%s", output)
	}
}

func TestDryRunAllowsMissingOTLPEndpoint(t *testing.T) {
	started := time.Now().UTC().Truncate(time.Second)
	var cloudflareRequests atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloudflareRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":[],"result_info":{"per_page":1000}}`))
	}))
	defer apiServer.Close()

	stateDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("cloudflare:\n  account_id: test-account\n  api_base: %q\nstate:\n  dir: %q\nidentity:\n  enabled: false\n", apiServer.URL, stateDir)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	checkpointPath := filepath.Join(stateDir, "checkpoints.json")
	seed, err := json.Marshal(map[string]time.Time{"access.logins": started.Add(-5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkpointPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "test-token")
	output, err := captureStdout(t, func() error {
		return run([]string{"-config", path, "-dry-run", "-once", "-datasets", "access.logins"})
	})
	if err != nil {
		t.Fatalf("dry-run without otlp.endpoint failed: %v", err)
	}
	got, err := os.ReadFile(checkpointPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, seed) {
		t.Fatalf("dry-run changed checkpoint bytes\n before: %s\n after:  %s", seed, got)
	}
	if cloudflareRequests.Load() == 0 {
		t.Fatal("dry-run did not execute the seeded collector window")
	}
	if !strings.Contains(output, "dry-run access.logins: records=") {
		t.Fatalf("dry-run summary missing collector line: %q", output)
	}

	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "")
	if err := run([]string{"-config", path, "-dry-run", "-once", "-datasets", "access.logins"}); err == nil || !strings.Contains(err.Error(), "cloudflare.api_token is required") {
		t.Fatalf("dry-run skipped Cloudflare credential validation: %v", err)
	}
}

func writeRunConfig(t *testing.T, stateDir, apiBase, otlpEndpoint string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("cloudflare:\n  account_id: test-account\n  api_base: %q\notlp:\n  endpoint: %q\n  grafana_cloud:\n    instance_id: test-instance\nstate:\n  dir: %q\nidentity:\n  enabled: false\n", apiBase, otlpEndpoint, stateDir)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func captureStdout(t *testing.T, call func() error) (string, error) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = writer
	// Drain concurrently: an effective config can exceed the pipe capacity,
	// particularly on Linux when many test processes share the pipe quota.
	var output bytes.Buffer
	readDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(&output, reader)
		readDone <- err
	}()
	callErr := call()
	_ = writer.Close()
	os.Stdout = previous
	readErr := <-readDone
	_ = reader.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return output.String(), callErr
}

func TestCaptureStdoutDrainsWhileCommandWrites(t *testing.T) {
	want := strings.Repeat("fixture output\n", 10000)
	got, err := captureStdout(t, func() error {
		_, err := io.WriteString(os.Stdout, want)
		return err
	})
	if err != nil || got != want {
		t.Fatalf("large command output was not captured completely: bytes=%d err=%v", len(got), err)
	}
}

func TestExploreKeepsAccountIDInOneSegment(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
	}))
	defer srv.Close()
	cfg := &config.Config{Cloudflare: config.CloudflareConfig{APIBase: srv.URL, APIToken: "test", Timeout: time.Second, MaxResponseBytes: 1024}}
	api := cfapi.New(cfg.Cloudflare)
	for _, id := range []string{"../other#", "one/two"} {
		cfg.Cloudflare.AccountID = id
		for _, kind := range []string{"access", "ai_gateway"} {
			if err := explore(context.Background(), api, cfg, kind); err == nil {
				t.Errorf("explore %s accepted account id %q", kind, id)
			}
		}
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("made %d requests", got)
	}
}

func TestOTLPProtocolHTTPProtobufCLI(t *testing.T) {
	started := time.Now().UTC().Truncate(time.Second)
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":[],"result_info":{"per_page":1000}}`))
	}))
	defer apiServer.Close()

	var otlpMetrics, otlpLogs, otlpTraces atomic.Int32
	otlpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch r.URL.Path {
		case "/v1/metrics":
			otlpMetrics.Add(1)
		case "/v1/logs":
			otlpLogs.Add(1)
		case "/v1/traces":
			otlpTraces.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer otlpServer.Close()

	stateDir := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("cloudflare:\n  account_id: test-account\n  api_base: %q\notlp:\n  endpoint: %q\n  protocol: http/protobuf\nstate:\n  dir: %q\nidentity:\n  enabled: false\n", apiServer.URL, otlpServer.URL, stateDir)
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	checkpointPath := filepath.Join(stateDir, "checkpoints.json")
	seed, err := json.Marshal(map[string]time.Time{"access.logins": started.Add(-5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkpointPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "test-token")

	out, err := captureStdout(t, func() error {
		return run([]string{"-config", configPath, "-validate"})
	})
	if err != nil || !strings.Contains(out, "config valid") {
		t.Fatalf("-validate failed for http/protobuf: err=%v out=%q", err, out)
	}

	dryOut, err := captureStdout(t, func() error {
		return run([]string{"-config", configPath, "-dry-run", "-once", "-datasets", "access.logins"})
	})
	if err != nil || !strings.Contains(dryOut, "dry-run access.logins:") {
		t.Fatalf("-dry-run failed for http/protobuf: err=%v out=%q", err, dryOut)
	}

	if err := run([]string{"-config", configPath, "-once", "-datasets", "access.logins"}); err != nil {
		t.Fatalf("-once export failed for http/protobuf: %v", err)
	}
	if otlpMetrics.Load() == 0 || otlpLogs.Load() == 0 || otlpTraces.Load() == 0 {
		t.Fatalf("expected OTLP HTTP exports for all signals, got metrics=%d logs=%d traces=%d", otlpMetrics.Load(), otlpLogs.Load(), otlpTraces.Load())
	}

	t.Setenv("CF2OTEL_OTLP__PROTOCOL", "http/xml")
	if err := run([]string{"-config", configPath, "-validate"}); err == nil || !strings.Contains(err.Error(), "otlp.protocol") {
		t.Fatalf("-validate accepted invalid protocol: %v", err)
	}
}
