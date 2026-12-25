package telemetry

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/rknightion/cf2otel/internal/semconv"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type failingMetricExporter struct {
	sdkmetric.Exporter
	err error
}

type failingLogExporter struct {
	sdklog.Exporter
	err error
}

func (f failingLogExporter) Export(context.Context, []sdklog.Record) error { return f.err }

func TestExporterErrorOmitsResponseBody(t *testing.T) {
	hook := &exportObserver{}
	start := hook.snapshot()
	input := errors.New("failed to send to https://example.com/v1/logs: 400 Bad Request (body: secret-prompt-sentinel)")
	exporter := observedLogExporter{Exporter: failingLogExporter{err: input}, hook: hook}
	err := exporter.Export(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "400 Bad Request") {
		t.Fatalf("missing safe status: %v", err)
	}
	if strings.Contains(err.Error(), "secret-prompt-sentinel") || strings.Contains(hook.failedSince(start).Error(), "secret-prompt-sentinel") {
		t.Fatal("exporter response leaked into diagnostics")
	}
}

func (f failingMetricExporter) Export(context.Context, *metricdata.ResourceMetrics) error {
	return f.err
}

func TestExportObserverReceivesActualResult(t *testing.T) {
	hook := &exportObserver{}
	var gotSignal string
	var gotErr error
	hook.Set(func(_ context.Context, signal string, err error) { gotSignal, gotErr = signal, err })
	want := errors.New("secret backend detail")
	exporter := observedMetricExporter{Exporter: failingMetricExporter{err: want}, hook: hook}
	if err := exporter.Export(context.Background(), &metricdata.ResourceMetrics{}); err == nil || strings.Contains(err.Error(), want.Error()) {
		t.Fatalf("export result: %v", err)
	}
	if gotSignal != "metrics" || gotErr == nil || strings.Contains(gotErr.Error(), want.Error()) {
		t.Fatalf("observer signal=%q error=%v", gotSignal, gotErr)
	}
}

func TestFailureSignalsTracksAllBackgroundErrors(t *testing.T) {
	hook := &exportObserver{}
	start := hook.snapshot()
	hook.record(context.Background(), "logs", errors.New("400 Bad Request"))
	hook.record(context.Background(), "traces", errors.New("401 Unauthorized"))
	if got := FailureSignals(hook.failedSince(start)); got != "logs,traces" {
		t.Fatalf("failed signals = %q, want logs,traces", got)
	}
}

func TestCredentialEndpointRequiresHTTPS(t *testing.T) {
	_, err := NewProviders(context.Background(), ProviderOptions{Endpoint: "http://example.com/otlp", Protocol: "http", InstanceID: "test", Token: "secret"})
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("expected HTTPS error, got %v", err)
	}
}

// exportOneLog sends a single log record through NewProviders against a fake
// OTLP server and returns the headers and body of the request it received.
func exportOneLog(t *testing.T) (http.Header, []byte) {
	t.Helper()
	type req struct {
		h http.Header
		b []byte
	}
	got := make(chan req, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/v1/logs" {
			got <- req{r.Header.Clone(), b}
		}
	}))
	defer server.Close()
	p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: server.URL, Protocol: "http", Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	seq := p.BeginCommit()
	if err := p.Emitter.LogEvent(ctx, "fixture.log", "body", time.Now(), otellog.SeverityInfo); err != nil {
		t.Fatal(err)
	}
	if err := p.FlushCommit(ctx, seq); err != nil {
		t.Fatal(err)
	}
	_ = p.Shutdown(ctx)
	select {
	case r := <-got:
		return r.h, r.b
	default:
		t.Fatal("fake server received no log request")
		return nil, nil
	}
}

func TestPlainEndpointSendsNoAuthorizationHeader(t *testing.T) {
	h, _ := exportOneLog(t)
	if v := h.Get("Authorization"); v != "" {
		t.Fatalf("unexpected Authorization header %q", v)
	}
}

func TestResourceAttributesFromEnvironment(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "host.name=camden-fixture,service.name=hijack")
	_, body := exportOneLog(t)
	if !bytes.Contains(body, []byte("camden-fixture")) {
		t.Fatal("host.name from OTEL_RESOURCE_ATTRIBUTES missing from exported resource")
	}
	if bytes.Contains(body, []byte("hijack")) {
		t.Fatal("environment overrode service.name")
	}
}

// A commit must send both independent signals without waiting for either
// acknowledgement, but must not finish until both acknowledgements arrive.
func TestFlushCommitOverlapsSignalsAndWaitsForBoth(t *testing.T) {
	for _, failed := range []string{"", "logs", "traces", "cancel"} {
		t.Run("failure="+failed, func(t *testing.T) {
			arrived := make(chan string, 2)
			releases := map[string]chan struct{}{"logs": make(chan struct{}), "traces": make(chan struct{})}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				signal := strings.TrimPrefix(r.URL.Path, "/v1/")
				release, ok := releases[signal]
				if !ok {
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				arrived <- signal
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				if signal == failed {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			defer server.Close()
			p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: server.URL, Protocol: "http", Interval: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = p.Shutdown(ctx)
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			seq := p.BeginCommit()
			at := time.Now()
			if err := p.Emitter.LogEvent(ctx, "fixture.log", "payload", at, otellog.SeverityInfo); err != nil {
				t.Fatal(err)
			}
			if err := p.Emitter.Span(ctx, SpanSpec{Name: "fixture.span", Start: at, End: at.Add(time.Millisecond), Kind: trace.SpanKindInternal}); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- p.FlushCommit(ctx, seq) }()
			seen := map[string]bool{}
			timer := time.NewTimer(time.Second)
			defer timer.Stop()
			for len(seen) < 2 {
				select {
				case signal := <-arrived:
					seen[signal] = true
				case <-timer.C:
					close(releases["logs"])
					close(releases["traces"])
					<-done
					t.Fatalf("both signals must reach receiver before either is acknowledged; got %v", seen)
				}
			}
			if failed == "cancel" {
				cancel()
				select {
				case err := <-done:
					close(releases["logs"])
					close(releases["traces"])
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("missing cancellation: %v", err)
					}
				case <-time.After(time.Second):
					close(releases["logs"])
					close(releases["traces"])
					t.Fatal("flush did not join cancelled signal operations")
				}
				return
			}
			first := "logs"
			if failed != "" {
				first = failed
			}
			second := "traces"
			if first == "traces" {
				second = "logs"
			}
			close(releases[first])
			select {
			case err := <-done:
				close(releases[second])
				t.Fatalf("commit returned before both acknowledgements: %v", err)
			case <-time.After(25 * time.Millisecond):
			}
			close(releases[second])
			err = <-done
			if failed == "" && err != nil {
				t.Fatal(err)
			}
			if failed != "" && (err == nil || !strings.Contains(FailureSignals(err), failed)) {
				t.Fatalf("missing %s failure: %v", failed, err)
			}
		})
	}
}

func BenchmarkFlushCommitSignals(b *testing.B) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/v1/logs" || r.URL.Path == "/v1/traces" {
			time.Sleep(25 * time.Millisecond)
		}
	}))
	defer server.Close()
	p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: server.URL, Protocol: "http", Interval: time.Hour})
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = p.Shutdown(ctx)
	}()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		seq := p.BeginCommit()
		at := time.Now()
		if err := p.Emitter.LogEvent(ctx, "fixture.log", strings.Repeat("x", 16384), at, otellog.SeverityInfo); err != nil {
			b.Fatal(err)
		}
		if err := p.Emitter.Span(ctx, SpanSpec{Name: "fixture.span", Start: at, End: at.Add(time.Millisecond), Kind: trace.SpanKindInternal}); err != nil {
			b.Fatal(err)
		}
		if err := p.FlushCommit(ctx, seq); err != nil {
			b.Fatal(err)
		}
		cancel()
	}
	b.StopTimer()
}

func TestHTTPProtobufMatchesHTTPProviders(t *testing.T) {
	type signalRequest struct {
		method      string
		contentType string
		bodyLen     int
	}
	for _, protocol := range []string{"http", "http/protobuf"} {
		t.Run("protocol="+protocol, func(t *testing.T) {
			var mu sync.Mutex
			received := map[string]signalRequest{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				received[r.URL.Path] = signalRequest{
					method:      r.Method,
					contentType: r.Header.Get("Content-Type"),
					bodyLen:     len(b),
				}
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			p, err := NewProviders(context.Background(), ProviderOptions{
				Endpoint: server.URL,
				Protocol: protocol,
				Interval: time.Hour,
			})
			if err != nil {
				t.Fatalf("NewProviders(%q): %v", protocol, err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			seq := p.BeginCommit()
			at := time.Now()
			if err := p.Emitter.Counter(ctx, "fixture.counter", 1); err != nil {
				t.Fatal(err)
			}
			if err := p.Emitter.LogEvent(ctx, "fixture.log", "body", at, otellog.SeverityInfo); err != nil {
				t.Fatal(err)
			}
			if err := p.Emitter.Span(ctx, SpanSpec{Name: "fixture.span", Start: at, End: at.Add(time.Millisecond), Kind: trace.SpanKindInternal}); err != nil {
				t.Fatal(err)
			}
			if err := p.FlushCommit(ctx, seq); err != nil {
				t.Fatalf("FlushCommit: %v", err)
			}
			if err := p.Shutdown(ctx); err != nil {
				t.Fatalf("Shutdown: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			for _, path := range []string{"/v1/metrics", "/v1/logs", "/v1/traces"} {
				req, ok := received[path]
				if !ok {
					t.Fatalf("protocol %q did not send %s request; got %v", protocol, path, received)
				}
				if req.method != http.MethodPost || req.contentType != "application/x-protobuf" || req.bodyLen == 0 {
					t.Fatalf("protocol %q %s = %+v", protocol, path, req)
				}
			}
		})
	}

	if _, err := NewProviders(context.Background(), ProviderOptions{
		Endpoint:   "http://collector.invalid:4318",
		Protocol:   "http/protobuf",
		InstanceID: "test",
		Token:      "secret",
	}); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http/protobuf with credentials over http should require https, got %v", err)
	}

	for _, invalid := range []string{"http/xml", "HTTP/PROTOBUF"} {
		if _, err := NewProviders(context.Background(), ProviderOptions{
			Endpoint: "http://collector.invalid:4318",
			Protocol: invalid,
		}); err == nil || !strings.Contains(err.Error(), "unsupported OTLP protocol") {
			t.Fatalf("NewProviders accepted invalid protocol %q: %v", invalid, err)
		}
	}
}

type otlpGRPCReceiver struct {
	colmetricpb.UnimplementedMetricsServiceServer
	collogpb.UnimplementedLogsServiceServer
	coltracepb.UnimplementedTraceServiceServer

	mu         sync.Mutex
	metrics    []*colmetricpb.ExportMetricsServiceRequest
	logs       []*collogpb.ExportLogsServiceRequest
	traces     []*coltracepb.ExportTraceServiceRequest
	authHeader []string
	metricsErr error
	logsErr    error
	tracesErr  error
	logCalls   int
	traceCalls int
}

func (r *otlpGRPCReceiver) recordAuth(ctx context.Context) {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		r.authHeader = append(r.authHeader, md.Get("authorization")...)
	}
}

func (r *otlpGRPCReceiver) Export(ctx context.Context, req *colmetricpb.ExportMetricsServiceRequest) (*colmetricpb.ExportMetricsServiceResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recordAuth(ctx)
	if r.metricsErr != nil {
		return nil, r.metricsErr
	}
	r.metrics = append(r.metrics, req)
	return &colmetricpb.ExportMetricsServiceResponse{}, nil
}

type otlpGRPCLogsService struct {
	collogpb.UnimplementedLogsServiceServer
	r *otlpGRPCReceiver
}

func (s otlpGRPCLogsService) Export(ctx context.Context, req *collogpb.ExportLogsServiceRequest) (*collogpb.ExportLogsServiceResponse, error) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	s.r.logCalls++
	s.r.recordAuth(ctx)
	if s.r.logsErr != nil {
		return nil, s.r.logsErr
	}
	s.r.logs = append(s.r.logs, req)
	return &collogpb.ExportLogsServiceResponse{}, nil
}

type otlpGRPCTraceService struct {
	coltracepb.UnimplementedTraceServiceServer
	r *otlpGRPCReceiver
}

func (s otlpGRPCTraceService) Export(ctx context.Context, req *coltracepb.ExportTraceServiceRequest) (*coltracepb.ExportTraceServiceResponse, error) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	s.r.traceCalls++
	s.r.recordAuth(ctx)
	if s.r.tracesErr != nil {
		return nil, s.r.tracesErr
	}
	s.r.traces = append(s.r.traces, req)
	return &coltracepb.ExportTraceServiceResponse{}, nil
}

func startOTLPGRPCServer(t *testing.T, opts ...grpc.ServerOption) (string, *otlpGRPCReceiver) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	receiver := &otlpGRPCReceiver{}
	srv := grpc.NewServer(opts...)
	colmetricpb.RegisterMetricsServiceServer(srv, receiver)
	collogpb.RegisterLogsServiceServer(srv, otlpGRPCLogsService{r: receiver})
	coltracepb.RegisterTraceServiceServer(srv, otlpGRPCTraceService{r: receiver})
	go func() {
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		srv.Stop()
		_ = ln.Close()
	})
	return ln.Addr().String(), receiver
}

func writeLoopbackTLSCert(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return cert, caPath
}

func exportAllGRPCSignals(t *testing.T, opts ProviderOptions) {
	t.Helper()
	p, err := NewProviders(context.Background(), opts)
	if err != nil {
		t.Fatalf("NewProviders: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	seq := p.BeginCommit()
	at := time.Now()
	if err := p.Emitter.Counter(ctx, "fixture.counter", 1); err != nil {
		t.Fatal(err)
	}
	if err := p.Emitter.LogEvent(ctx, "fixture.log", "body", at, otellog.SeverityInfo); err != nil {
		t.Fatal(err)
	}
	if err := p.Emitter.Span(ctx, SpanSpec{Name: "fixture.span", Start: at, End: at.Add(time.Millisecond), Kind: trace.SpanKindInternal}); err != nil {
		t.Fatal(err)
	}
	opCtx, endPoll := p.ObservePoll(ctx, "fixture.collector")
	slog.New(p.ProcessLogHandler(slog.NewTextHandler(io.Discard, nil))).InfoContext(opCtx, "process fixture")
	endPoll(PollSummary{Collector: "fixture.collector", Outcome: "ok"})

	if err := p.FlushCommit(ctx, seq); err != nil {
		t.Fatalf("FlushCommit: %v", err)
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func assertAllGRPCSignalsReceived(t *testing.T, receiver *otlpGRPCReceiver) {
	t.Helper()
	receiver.mu.Lock()
	defer receiver.mu.Unlock()

	var foundMetric bool
	for _, req := range receiver.metrics {
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if m.Name == "fixture.counter" {
						foundMetric = true
					}
				}
			}
		}
	}
	if !foundMetric {
		t.Fatalf("gRPC server missing fixture.counter metric; got %d requests", len(receiver.metrics))
	}

	var foundSourceLog, foundProcessLog bool
	for _, req := range receiver.logs {
		for _, rl := range req.ResourceLogs {
			for _, sl := range rl.ScopeLogs {
				for _, lr := range sl.LogRecords {
					if lr.Body.GetStringValue() == "body" {
						foundSourceLog = true
					}
					if strings.Contains(lr.Body.GetStringValue(), "process fixture") {
						foundProcessLog = true
					}
				}
			}
		}
	}
	if !foundSourceLog || !foundProcessLog {
		t.Fatalf("gRPC server logs source=%v process=%v, want both true", foundSourceLog, foundProcessLog)
	}

	var foundSourceSpan, foundOpSpan bool
	for _, req := range receiver.traces {
		for _, rs := range req.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				for _, sp := range ss.Spans {
					if sp.Name == "fixture.span" {
						foundSourceSpan = true
					}
					if sp.Name == semconv.SpanPoll {
						foundOpSpan = true
					}
				}
			}
		}
	}
	if !foundSourceSpan || !foundOpSpan {
		t.Fatalf("gRPC server traces source=%v operational=%v, want both true", foundSourceSpan, foundOpSpan)
	}
}

func TestPlaintextGRPCExportsAllSignals(t *testing.T) {
	addr, receiver := startOTLPGRPCServer(t)
	exportAllGRPCSignals(t, ProviderOptions{
		Endpoint: "http://" + addr,
		Protocol: "grpc",
		Interval: time.Hour,
	})
	assertAllGRPCSignalsReceived(t, receiver)

	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if len(receiver.authHeader) != 0 {
		t.Fatalf("unexpected authorization metadata %v", receiver.authHeader)
	}
}

func TestGRPCCredentialEndpointRequiresHTTPS(t *testing.T) {
	cases := []struct {
		name string
		opts ProviderOptions
	}{
		{
			name: "grafana_cloud_credentials",
			opts: ProviderOptions{
				Endpoint:   "http://collector.invalid:4317",
				Protocol:   "grpc",
				InstanceID: "test",
				Token:      "secret",
			},
		},
		{
			name: "custom_headers",
			opts: ProviderOptions{
				Endpoint: "http://collector.invalid:4317",
				Protocol: "grpc",
				Headers:  map[string]string{"x-api-key": "secret"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewProviders(context.Background(), tc.opts)
			if err == nil || !strings.Contains(err.Error(), "credential-bearing OTLP endpoint must use https") {
				t.Fatalf("expected credential-bearing https error, got %v", err)
			}
		})
	}
}

func TestGRPCRejectsInvalidEndpoints(t *testing.T) {
	for _, endpoint := range []string{
		"ftp://collector.invalid:4317",
		"http://",
		"https://",
		"http:///v1/traces",
		"collector.invalid:4317",
		"://bad",
	} {
		t.Run(endpoint, func(t *testing.T) {
			if _, err := NewProviders(context.Background(), ProviderOptions{
				Endpoint: endpoint,
				Protocol: "grpc",
			}); err == nil {
				t.Fatalf("NewProviders accepted invalid gRPC endpoint %q", endpoint)
			}
		})
	}
}

func TestHTTPSGRPCExportsAndIgnoresInsecureEnv(t *testing.T) {
	cert, caPath := writeLoopbackTLSCert(t)
	t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", caPath)
	t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_INSECURE", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_INSECURE", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_INSECURE", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")

	for _, tc := range []struct {
		name       string
		instanceID string
		token      string
		wantAuth   string
	}{
		{name: "without_credentials"},
		{
			name:       "with_credentials",
			instanceID: "test-inst",
			token:      "test-token",
			wantAuth:   "Basic " + base64.StdEncoding.EncodeToString([]byte("test-inst:test-token")),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr, receiver := startOTLPGRPCServer(t, grpc.Creds(credentials.NewTLS(&tls.Config{
				Certificates: []tls.Certificate{cert},
			})))
			exportAllGRPCSignals(t, ProviderOptions{
				Endpoint:   "https://" + addr,
				Protocol:   "grpc",
				InstanceID: tc.instanceID,
				Token:      tc.token,
				Interval:   time.Hour,
			})
			assertAllGRPCSignalsReceived(t, receiver)

			receiver.mu.Lock()
			defer receiver.mu.Unlock()
			if tc.wantAuth == "" {
				if len(receiver.authHeader) != 0 {
					t.Fatalf("unexpected authorization metadata %v", receiver.authHeader)
				}
				return
			}
			if len(receiver.authHeader) == 0 {
				t.Fatal("missing authorization metadata on credential-bearing gRPC export")
			}
			for _, got := range receiver.authHeader {
				if got != tc.wantAuth {
					t.Fatalf("authorization metadata = %q, want %q", got, tc.wantAuth)
				}
			}
		})
	}

	t.Run("no_cert_env_still_handshakes_tls", func(t *testing.T) {
		t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", "")
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()

		firstByte := make(chan byte, 1)
		go func() {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			var b [1]byte
			if _, readErr := io.ReadFull(conn, b[:]); readErr == nil {
				firstByte <- b[0]
			}
		}()

		p, err := NewProviders(context.Background(), ProviderOptions{
			Endpoint:   "https://" + ln.Addr().String(),
			Protocol:   "grpc",
			InstanceID: "test-inst",
			Token:      "test-token",
			Interval:   time.Hour,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = p.Shutdown(ctx)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		seq := p.BeginCommit()
		_ = p.Emitter.LogEvent(ctx, "fixture.log", "body", time.Now(), otellog.SeverityInfo)
		_ = p.FlushCommit(ctx, seq)

		select {
		case got := <-firstByte:
			if got != 0x16 {
				t.Fatalf("expected TLS ClientHello record (0x16), got first byte 0x%02x", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for TLS ClientHello on credential-bearing gRPC connection")
		}
	})
}

func TestGRPCCommitPathRetriesDisabled(t *testing.T) {
	addr, receiver := startOTLPGRPCServer(t)
	receiver.mu.Lock()
	receiver.logsErr = grpcstatus.Error(grpccodes.Unavailable, "unavailable")
	receiver.tracesErr = grpcstatus.Error(grpccodes.Unavailable, "unavailable")
	receiver.mu.Unlock()

	p, err := NewProviders(context.Background(), ProviderOptions{
		Endpoint: "http://" + addr,
		Protocol: "grpc",
		Interval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = p.Shutdown(ctx)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	seq := p.BeginCommit()
	at := time.Now()
	if err := p.Emitter.LogEvent(ctx, "fixture.log", "body", at, otellog.SeverityInfo); err != nil {
		t.Fatal(err)
	}
	if err := p.Emitter.Span(ctx, SpanSpec{Name: "fixture.span", Start: at, End: at.Add(time.Millisecond), Kind: trace.SpanKindInternal}); err != nil {
		t.Fatal(err)
	}
	if err := p.FlushCommit(ctx, seq); err == nil {
		t.Fatal("expected FlushCommit failure on Unavailable gRPC server")
	}

	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.logCalls != 1 || receiver.traceCalls != 1 {
		t.Fatalf("commit-path gRPC calls = (logs:%d, traces:%d), want (1, 1) with retries disabled", receiver.logCalls, receiver.traceCalls)
	}
}
