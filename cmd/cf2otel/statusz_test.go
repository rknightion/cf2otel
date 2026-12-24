package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/config"
	"github.com/rknightion/cf2otel/internal/health"
	"github.com/rknightion/cf2otel/internal/telemetry"
	otellog "go.opentelemetry.io/otel/log"
)

type stubWindowCollector struct {
	name     string
	interval time.Duration
	emitSpan atomic.Bool
}

func (c *stubWindowCollector) Name() string                   { return c.name }
func (c *stubWindowCollector) DefaultInterval() time.Duration { return c.interval }
func (c *stubWindowCollector) Lag() time.Duration             { return 0 }
func (c *stubWindowCollector) CollectWindow(ctx context.Context, _, to time.Time, e telemetry.Emitter) (time.Time, error) {
	if err := e.LogEvent(ctx, "test.event", "synthetic-body", to, otellog.SeverityInfo); err != nil {
		return time.Time{}, err
	}
	if c.emitSpan.Load() {
		if err := e.Span(ctx, telemetry.SpanSpec{Name: "test.span", Start: to.Add(-time.Second), End: to}); err != nil {
			return time.Time{}, err
		}
	}
	return to, nil
}

func TestStatuszIntegrationWithRealProvidersAndScheduler(t *testing.T) {
	var logsStatus atomic.Int32
	var metricsStatus atomic.Int32
	var tracesStatus atomic.Int32
	logsStatus.Store(http.StatusInternalServerError)
	metricsStatus.Store(http.StatusOK)
	tracesStatus.Store(http.StatusOK)

	otlp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/logs":
			w.WriteHeader(int(logsStatus.Load()))
		case "/v1/metrics":
			w.WriteHeader(int(metricsStatus.Load()))
		case "/v1/traces":
			w.WriteHeader(int(tracesStatus.Load()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer otlp.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	providers, err := telemetry.NewProviders(ctx, telemetry.ProviderOptions{
		Endpoint:       otlp.URL,
		Protocol:       "http",
		Interval:       50 * time.Millisecond,
		ServiceVersion: "test",
		InstanceUUID:   "test-instance",
	})
	if err != nil {
		t.Fatalf("NewProviders: %v", err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = providers.Shutdown(shutdownCtx)
	}()

	status := health.NewStatus()
	providers.SetExportObserver(func(_ context.Context, signal string, exportErr error) {
		status.RecordExport(signal, exportErr, time.Now())
	})

	reg := collector.NewRegistry()
	stub := &stubWindowCollector{name: "fixture.window", interval: time.Minute}
	reg.RegisterWindow(stub, time.Minute, time.Minute, time.Hour)
	for _, entry := range reg.Entries() {
		status.RegisterCollector(entry.Collector.Name(), entry.Interval)
	}

	store, err := collector.NewFileStore(filepath.Join(t.TempDir(), "checkpoints.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(stub.name, time.Now().UTC().Add(-2*time.Minute).Truncate(time.Second)); err != nil {
		t.Fatal(err)
	}

	sched := collector.NewScheduler(reg, providers.Emitter, store)
	sched.Flusher = providers
	sched.OnPoll = func(_ context.Context, name string, _ time.Duration, pollErr error, at time.Time) {
		status.RecordPoll(name, pollErr, at)
	}

	cfg := config.Default()
	healthSrv := httptest.NewServer(health.Handler(&cfg, status))
	defer healthSrv.Close()

	fetchStatus := func() (int, health.StatusReport) {
		t.Helper()
		resp, err := http.Get(healthSrv.URL + "/statusz")
		if err != nil {
			t.Fatalf("GET /statusz: %v", err)
		}
		defer resp.Body.Close()
		var report health.StatusReport
		if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
			t.Fatalf("decode /statusz: %v", err)
		}
		return resp.StatusCode, report
	}

	// Initially starting: /healthz 200, /statusz 503 starting.
	if err := health.Probe(ctx, healthSrv.URL); err != nil {
		t.Fatalf("/healthz probe failed: %v", err)
	}
	code, report := fetchStatus()
	if code != http.StatusServiceUnavailable || report.Status != "starting" {
		t.Fatalf("initial /statusz = (%d, %q), want (503, starting)", code, report.Status)
	}

	// Emit a metric so the periodic reader exercises /v1/metrics -> 200.
	if err := providers.Emitter.Counter(ctx, "cf2otel.scrape.success", 1); err != nil {
		t.Fatalf("emit metric: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, r := fetchStatus()
		if r.Delivery.Signals["metrics"].Status == "ok" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Run one poll while /v1/logs returns 500: logs fail without being masked by healthy metrics.
	entry := reg.Entries()[0]
	pollErr := sched.RunOnce(ctx, entry)
	sched.OnPoll(ctx, entry.Collector.Name(), 0, pollErr, time.Now())
	if pollErr == nil {
		t.Fatal("expected poll commit failure when /v1/logs returns 500")
	}
	code, report = fetchStatus()
	if code != http.StatusServiceUnavailable || report.Status != "unhealthy" || !slices.Contains(report.Delivery.FailingSignals, "logs") {
		t.Fatalf("logs failing: code=%d status=%q failing=%v", code, report.Status, report.Delivery.FailingSignals)
	}
	if report.Delivery.Signals["metrics"].Status != "ok" {
		t.Fatalf("metrics signal should remain ok, got %+v", report.Delivery.Signals["metrics"])
	}
	if err := health.Probe(ctx, healthSrv.URL); err != nil {
		t.Fatalf("/healthz failed during logs delivery failure: %v", err)
	}

	// Restore /v1/logs to 200 and retry: /statusz becomes 200.
	logsStatus.Store(http.StatusOK)
	pollErr = sched.RunOnce(ctx, entry)
	sched.OnPoll(ctx, entry.Collector.Name(), 0, pollErr, time.Now())
	if pollErr != nil {
		t.Fatalf("poll failed after restoring /v1/logs: %v", pollErr)
	}
	code, report = fetchStatus()
	if code != http.StatusOK || report.Status != "ok" {
		t.Fatalf("healthy after logs recovery: code=%d status=%q reasons=%v", code, report.Status, report.Reasons)
	}

	// Fail /v1/traces while /v1/logs and /v1/metrics return 200: traces failure surfaces independently.
	tracesStatus.Store(http.StatusInternalServerError)
	stub.emitSpan.Store(true)
	if err := store.Set(stub.name, time.Now().UTC().Add(-2*time.Minute).Truncate(time.Second)); err != nil {
		t.Fatal(err)
	}
	pollErr = sched.RunOnce(ctx, entry)
	sched.OnPoll(ctx, entry.Collector.Name(), 0, pollErr, time.Now())
	if pollErr == nil {
		t.Fatal("expected poll commit failure when /v1/traces returns 500")
	}
	code, report = fetchStatus()
	if code != http.StatusServiceUnavailable || !slices.Contains(report.Delivery.FailingSignals, "traces") {
		t.Fatalf("traces failing: code=%d failing=%v signals=%+v", code, report.Delivery.FailingSignals, report.Delivery.Signals)
	}
	if report.Delivery.Signals["logs"].Status != "ok" || report.Delivery.Signals["metrics"].Status != "ok" {
		t.Fatalf("healthy signals should remain ok: %+v", report.Delivery.Signals)
	}

	// Restore /v1/traces to 200 and retry: recovers to 200.
	tracesStatus.Store(http.StatusOK)
	pollErr = sched.RunOnce(ctx, entry)
	sched.OnPoll(ctx, entry.Collector.Name(), 0, pollErr, time.Now())
	if pollErr != nil {
		t.Fatalf("poll failed after restoring /v1/traces: %v", pollErr)
	}
	code, report = fetchStatus()
	if code != http.StatusOK || report.Status != "ok" {
		t.Fatalf("healthy after traces recovery: code=%d status=%q reasons=%v", code, report.Status, report.Reasons)
	}
}

func TestBinaryStatuszAndHealthcheck(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "cf2otel")
	buildCtx, cancelBuild := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancelBuild()
	if out, err := exec.CommandContext(buildCtx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build cf2otel: %v\n%s", err, out)
	}

	// Reserve a loopback port and release it right before starting cf2otel.
	probeListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	healthListen := probeListener.Addr().String()
	_ = probeListener.Close()

	started := time.Now().UTC().Truncate(time.Second)
	rowTime := started.Add(-2 * time.Minute)
	cfAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"success":true,"result":[{"user_email":"synthetic-user","user_id":"test-user","ip_address":"%d.%d.%d.%d","country":"GB","app_uid":"test-app","app_name":"Test App","app_domain":"https://app.invalid/","app_type":"self_hosted","action":"login","connection":"warp","allowed":true,"ray_id":"test-ray-id","created_at":%q}],"result_info":{"per_page":1000}}`, 192, 0, 2, 10, rowTime.Format(time.RFC3339Nano))
	}))
	defer cfAPI.Close()

	var logsCode atomic.Int32
	logsCode.Store(http.StatusInternalServerError)
	otlp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/logs" {
			w.WriteHeader(int(logsCode.Load()))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer otlp.Close()

	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed, err := json.Marshal(map[string]time.Time{"access.logins": started.Add(-5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "checkpoints.json"), seed, 0o600); err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "cloudflare:\n  account_id: test-account\n  api_base: %q\n", cfAPI.URL)
	fmt.Fprintf(&b, "otlp:\n  endpoint: %q\n", otlp.URL)
	fmt.Fprintf(&b, "state:\n  dir: %q\n", stateDir)
	fmt.Fprintf(&b, "health:\n  listen: %q\n", healthListen)
	b.WriteString("identity:\n  enabled: false\n")
	b.WriteString("collectors:\n")
	for name := range config.Default().Collectors {
		if name == "access.logins" {
			b.WriteString("  access.logins:\n    enabled: true\n    interval: 10s\n")
		} else {
			fmt.Fprintf(&b, "  %s:\n    enabled: false\n", name)
		}
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	procCtx, cancelProc := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancelProc()
	cmd := exec.CommandContext(procCtx, binary, "-config", cfgPath)
	cmd.Env = append(os.Environ(), "CF2OTEL_CLOUDFLARE__API_TOKEN=test-token")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start cf2otel: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		_ = cmd.Wait()
	})

	baseURL := "http://" + healthListen
	waitForHealthz := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if err := health.Probe(procCtx, baseURL); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("/healthz did not become reachable")
	}
	waitForHealthz()

	// -healthcheck must still probe /healthz and exit 0 while /statusz is 503.
	hcOut, err := exec.CommandContext(procCtx, binary, "-config", cfgPath, "-healthcheck").CombinedOutput()
	if err != nil {
		t.Fatalf("-healthcheck failed while starting: %v\n%s", err, hcOut)
	}

	fetch := func() (int, health.StatusReport) {
		t.Helper()
		resp, err := http.Get(baseURL + "/statusz")
		if err != nil {
			t.Fatalf("GET /statusz: %v", err)
		}
		defer resp.Body.Close()
		var report health.StatusReport
		if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
			t.Fatalf("decode /statusz: %v", err)
		}
		return resp.StatusCode, report
	}

	// Wait for the first poll to fail /v1/logs and surface delivery_failure (503).
	deadline := time.Now().Add(20 * time.Second)
	sawLogsFailure := false
	for time.Now().Before(deadline) {
		code, report := fetch()
		if code == http.StatusServiceUnavailable && slices.Contains(report.Delivery.FailingSignals, "logs") {
			sawLogsFailure = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !sawLogsFailure {
		code, report := fetch()
		t.Fatalf("did not observe logs delivery failure on /statusz: last=(%d, %+v)", code, report)
	}

	// /healthz and -healthcheck remain 200/0 while /statusz reports delivery_failure.
	if err := health.Probe(procCtx, baseURL); err != nil {
		t.Fatalf("/healthz failed during logs failure: %v", err)
	}
	if hcOut, err := exec.CommandContext(procCtx, binary, "-config", cfgPath, "-healthcheck").CombinedOutput(); err != nil {
		t.Fatalf("-healthcheck failed during logs failure: %v\n%s", err, hcOut)
	}

	// Allow /v1/logs to succeed; next poll should transition /statusz to HTTP 200.
	logsCode.Store(http.StatusOK)
	deadline = time.Now().Add(25 * time.Second)
	sawHealthy := false
	for time.Now().Before(deadline) {
		code, report := fetch()
		if code == http.StatusOK && report.Status == "ok" {
			sawHealthy = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !sawHealthy {
		code, report := fetch()
		t.Fatalf("did not recover to healthy /statusz: last=(%d, %+v)", code, report)
	}
}
