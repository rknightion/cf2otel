package loadbalancers_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/collectors/loadbalancers"
	"github.com/rknightion/cf2otel/internal/config"
	"github.com/rknightion/cf2otel/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	lognoop "go.opentelemetry.io/otel/log/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestMain(m *testing.M) {
	// Real loopback fixtures retain caller deadlines, using explicit process pacing.
	if err := cfapi.ConfigureProcessRateLimit(config.RateLimitConfig{RequestsPerSecond: 10000, Burst: 1}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// Literal names keep the base witness compilable with only an inert domain seam.
func setup(t *testing.T, h http.HandlerFunc, interval time.Duration, cap int) (collector.SnapshotCollector, telemetry.Emitter, *sdkmetric.ManualReader) {
	t.Helper()
	return setupAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zones" {
			respond(w, []any{})
			return
		}
		h(w, r)
	}, interval, cap)
}

func setupAPI(t *testing.T, h http.HandlerFunc, interval time.Duration, cap int) (collector.SnapshotCollector, telemetry.Emitter, *sdkmetric.ManualReader) {
	t.Helper()
	return setupAPIWith(t, h, interval, cap, nil)
}
func setupAPIWith(t *testing.T, h http.HandlerFunc, interval time.Duration, cap int, mutate func(*config.Config)) (collector.SnapshotCollector, telemetry.Emitter, *sdkmetric.ManualReader) {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	cfg := config.Default()
	cfg.Cloudflare.AccountID = "opaque-account"
	cfg.Cloudflare.APIBase = s.URL
	cfg.Collectors["loadbalancers.health"] = config.CollectorConfig{Enabled: true, Interval: interval}
	cfg.Platform.MaxMetricSeriesPerWindow = cap
	if mutate != nil {
		mutate(&cfg)
	}
	r := collector.NewRegistry()
	loadbalancers.Register(collector.Deps{Config: &cfg, API: cfapi.New(cfg.Cloudflare), Registry: r})
	if len(r.Entries()) != 1 {
		t.Fatalf("enabled health must register one snapshot collector; got %d", len(r.Entries()))
	}
	c, ok := r.Entries()[0].Collector.(collector.SnapshotCollector)
	if !ok {
		t.Fatal("health must be a snapshot collector")
	}
	reader := sdkmetric.NewManualReader()
	p := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	e := telemetry.NewEmitter(p.Meter("fixture"), lognoop.NewLoggerProvider().Logger("fixture"), tracenoop.NewTracerProvider().Tracer("fixture"))
	return c, e, reader
}
func respond(w http.ResponseWriter, result any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
}
func row(id, name string) map[string]string { return map[string]string{"id": id, "name": name} }
func run(c collector.SnapshotCollector, e telemetry.Emitter) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return c.Collect(ctx, e)
}
func points(t *testing.T, r *sdkmetric.ManualReader) map[string]float64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != "cloudflare.loadbalancers.pool.health" || m.Unit != "1" {
				t.Fatalf("unexpected signal/unit %s %s", m.Name, m.Unit)
			}
			g, ok := m.Data.(metricdata.Gauge[float64])
			if !ok {
				t.Fatal("not a gauge")
			}
			for _, p := range g.DataPoints {
				if p.Attributes.Len() != 1 {
					t.Fatal("ID/address/RTT or unexpected attributes")
				}
				name, ok := p.Attributes.Value(attribute.Key("cloudflare.loadbalancers.pool.name"))
				if !ok {
					t.Fatal("missing pool name")
				}
				out[name.AsString()] = p.Value
			}
		}
	}
	return out
}
func TestRegisteredHealthDirectFlags(t *testing.T) {
	c, e, r := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "" {
			t.Error("only documented query-free GET paths allowed")
		}
		if strings.HasSuffix(r.URL.Path, "/pools") {
			respond(w, []any{row("opaque-a", "alpha"), row("opaque-b", "beta"), row("opaque-c", "gamma")})
			return
		}
		switch r.URL.Path {
		case "/accounts/opaque-account/load_balancers/pools/opaque-a/health":
			respond(w, map[string]any{"pop_health": map[string]any{"healthy": true, "origins": []any{map[string]any{"ip": map[string]any{"rtt": "uninterpreted", "healthy": false}}}}})
		case "/accounts/opaque-account/load_balancers/pools/opaque-b/health":
			respond(w, map[string]any{"pop_health": map[string]any{"healthy": false}})
		case "/accounts/opaque-account/load_balancers/pools/opaque-c/health":
			respond(w, map[string]any{"pop_health": map[string]any{"healthy": nil}})
		default:
			t.Error("unexpected path")
			http.Error(w, "fixture failure", 400)
		}
	}, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	got := points(t, r)
	if len(got) != 2 || got["alpha"] != 1 || got["beta"] != 0 {
		t.Fatalf("direct true/false flags with unknown omitted: %v", got)
	}
}

func TestRegisteredHealthEmptyUnknownFailureAndExpiry(t *testing.T) {
	phase := "known"
	var detailCalls atomic.Int32
	c, e, r := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			if phase == "empty" {
				respond(w, []any{})
				return
			}
			if phase == "catalog-fail" {
				http.Error(w, "fixture failure", 400)
				return
			}
			if phase == "incomplete" {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{row("opaque-a", "alpha")}, "result_info": map[string]any{"total_count": 2}})
				return
			}
			respond(w, []any{row("opaque-a", "alpha"), row("opaque-b", "beta")})
			return
		}
		detailCalls.Add(1)
		if phase == "failed" || (phase == "subset" && strings.Contains(r.URL.Path, "opaque-b")) {
			http.Error(w, "fixture failure", 400)
			return
		}
		flag := any(true)
		if phase == "unknown" {
			flag = nil
		}
		respond(w, map[string]any{"pop_health": map[string]any{"healthy": flag}})
	}, 30*time.Millisecond, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	if len(points(t, r)) != 2 {
		t.Fatal("missing known snapshot")
	}
	phase = "subset"
	if err := run(c, e); err == nil {
		t.Fatal("subset failure must be reported")
	}
	if got := points(t, r); len(got) != 1 || got["alpha"] != 1 {
		t.Fatal("valid subset must replace failed pool", got)
	}
	phase = "failed"
	if err := run(c, e); err == nil {
		t.Fatal("all failed must report error")
	}
	if len(points(t, r)) != 1 {
		t.Fatal("all failed must retain prior unexpired snapshot")
	}
	time.Sleep(110 * time.Millisecond)
	if len(points(t, r)) != 0 {
		t.Fatal("failed poll refreshed expiry")
	}
	phase = "known"
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	phase = "unknown"
	if err := run(c, e); err == nil {
		t.Fatal("all unknown must not count as successful healthy classification")
	}
	if len(points(t, r)) != 0 {
		t.Fatal("all unknown must clear old known flags, not fabricate zero")
	}
	phase = "known"
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	phase = "catalog-fail"
	if err := run(c, e); err == nil {
		t.Fatal("failed catalog must report error")
	}
	if len(points(t, r)) != 2 {
		t.Fatal("failed catalog cleared prior snapshot")
	}
	phase = "incomplete"
	before := detailCalls.Load()
	if err := run(c, e); err == nil {
		t.Fatal("disclosed partial catalog must fail, not silently truncate")
	}
	if detailCalls.Load() != before || len(points(t, r)) != 2 {
		t.Fatal("incomplete catalog touched details or replaced snapshot")
	}
	phase = "empty"
	before = detailCalls.Load()
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	if detailCalls.Load() != before || len(points(t, r)) != 0 {
		t.Fatal("genuine empty catalog must clear with no health read")
	}
}

func TestRegisteredHealthCatalogValidationAndStickyRemainder(t *testing.T) {
	rows := []any{row("opaque-a", "alpha"), row("opaque-b", "beta"), row("opaque-c", "gamma"), row("opaque-d", "delta")}
	flags := map[string]any{"opaque-a": true, "opaque-b": true, "opaque-c": false, "opaque-d": nil}
	c, e, r := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			respond(w, rows)
			return
		}
		parts := strings.Split(r.URL.Path, "/")
		respond(w, map[string]any{"pop_health": map[string]any{"healthy": flags[parts[len(parts)-2]]}})
	}, time.Minute, 2)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	got := points(t, r)
	if len(got) != 2 || got["alpha"] != 1 || got["other"] != 0 {
		t.Fatal("cap must reserve one other slot; minimum excludes unknown flags", got)
	}
	rows = []any{row("opaque-b", "beta")}
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	got = points(t, r)
	if len(got) != 1 || got["other"] != 1 {
		t.Fatal("named admission must remain sticky across polls", got)
	}
	for _, invalid := range [][]any{
		{row("opaque-a", "duplicate"), row("opaque-b", "duplicate")},
		{row("opaque-a", "alpha"), row("opaque-a", "beta")},
		{row("opaque-a", "")},
		{row("opaque-a", strings.Repeat("x", 129))},
		{row("opaque-a", "bad\nname")},
	} {
		rows = invalid
		if err := run(c, e); err == nil {
			t.Fatal("invalid or ambiguous catalog accepted")
		}
		if len(points(t, r)) != 1 {
			t.Fatal("invalid catalog replaced valid snapshot")
		}
	}
	rows = nil
	for i := range 1000 {
		rows = append(rows, row(fmt.Sprintf("opaque-%d", i), fmt.Sprintf("pool-%d", i)))
	}
	if err := run(c, e); err == nil {
		t.Fatal("catalog bound exhaustion must fail, never truncate")
	}
}

func TestHealthDisabledByDefault(t *testing.T) {
	cfg := config.Default()
	r := collector.NewRegistry()
	loadbalancers.Register(collector.Deps{Config: &cfg, Registry: r})
	if len(r.Entries()) != 0 {
		t.Fatal("default must not register or read pools")
	}
	if cfg.Collector("loadbalancers.health").Interval != 5*time.Minute {
		t.Fatal("default interval must be five minutes")
	}
}

func TestHealthConcurrentFetchBoundedOverlapAndDeterminism(t *testing.T) {
	catalogRows := []any{
		row("opaque-a", "alpha"),
		row("opaque-b", "beta"),
		row("opaque-c", "delta"),
		row("opaque-d", "epsilon"),
		row("opaque-e", "gamma"),
		row("opaque-f", "zeta"),
	}
	healthByID := map[string]bool{
		"opaque-a": true,
		"opaque-b": true,
		"opaque-c": true,
		"opaque-d": false,
		"opaque-e": true,
		"opaque-f": true,
	}

	var mu sync.Mutex
	includeEarlyPool := false
	var inFlight, maxInFlight, arrived atomic.Int32
	twoInFlight := make(chan struct{})
	secondDone := make(chan struct{})

	c, e, r := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			mu.Lock()
			rows := append([]any(nil), catalogRows...)
			if includeEarlyPool {
				rows = append(rows, row("opaque-0", "aaa"))
			}
			mu.Unlock()
			respond(w, rows)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/health") {
			http.Error(w, "unexpected path", 400)
			return
		}
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		switch arrived.Add(1) {
		case 1:
			select {
			case <-twoInFlight:
			case <-r.Context().Done():
				return
			}
			// Force the first request to finish after the second so completion order differs from pool order.
			select {
			case <-secondDone:
			case <-r.Context().Done():
				return
			}
		case 2:
			close(twoInFlight)
			defer close(secondDone)
		}

		parts := strings.Split(r.URL.Path, "/")
		id := parts[len(parts)-2]
		healthy := healthByID[id]
		if id == "opaque-0" {
			healthy = false
		}
		respond(w, map[string]any{"pop_health": map[string]any{"healthy": healthy}})
	}, time.Minute, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Collect(ctx, e); err != nil {
		t.Fatal(err)
	}
	if peak := maxInFlight.Load(); peak < 2 || peak > 4 {
		t.Fatalf("expected bounded concurrent overlap in [2, 4], got %d", peak)
	}

	baseline, be, br := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			respond(w, catalogRows)
			return
		}
		parts := strings.Split(r.URL.Path, "/")
		id := parts[len(parts)-2]
		respond(w, map[string]any{"pop_health": map[string]any{"healthy": healthByID[id]}})
	}, time.Minute, 4)
	if err := run(baseline, be); err != nil {
		t.Fatal(err)
	}

	got := points(t, r)
	want := points(t, br)
	if !maps.Equal(got, want) {
		t.Fatalf("concurrent snapshot mismatch: got %v want %v", got, want)
	}
	if len(got) != 4 || got["alpha"] != 1 || got["beta"] != 1 || got["delta"] != 1 || got["other"] != 0 {
		t.Fatalf("unexpected deterministic admission/remainder points: %v", got)
	}

	// Sticky admission must retain previously admitted pools even when a lexically-earlier pool appears.
	mu.Lock()
	includeEarlyPool = true
	mu.Unlock()
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	got = points(t, r)
	if len(got) != 4 || got["alpha"] != 1 || got["beta"] != 1 || got["delta"] != 1 || got["other"] != 0 {
		t.Fatalf("sticky admission changed across concurrent polls: %v", got)
	}
	if _, ok := got["aaa"]; ok {
		t.Fatalf("new lexical-first pool displaced sticky admission: %v", got)
	}
}

func TestHealthConcurrentPartialFailure(t *testing.T) {
	var arrived atomic.Int32
	twoInFlight := make(chan struct{})
	var mu sync.Mutex
	requested := map[string]bool{}

	c, e, r := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			respond(w, []any{
				row("opaque-a", "alpha"),
				row("opaque-b", "beta"),
				row("opaque-c", "gamma"),
				row("opaque-d", "delta"),
			})
			return
		}
		parts := strings.Split(r.URL.Path, "/")
		id := parts[len(parts)-2]
		mu.Lock()
		requested[id] = true
		mu.Unlock()

		switch arrived.Add(1) {
		case 1:
			select {
			case <-twoInFlight:
			case <-r.Context().Done():
				return
			}
		case 2:
			close(twoInFlight)
		}

		if id == "opaque-c" {
			http.Error(w, "fixture failure", 400)
			return
		}
		respond(w, map[string]any{"pop_health": map[string]any{"healthy": true}})
	}, time.Minute, 500)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := c.Collect(ctx, e)
	if err == nil || !strings.Contains(err.Error(), "1 of 4 pool reads failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	mu.Lock()
	count := len(requested)
	mu.Unlock()
	if count != 4 {
		t.Fatalf("partial failure aborted remaining fetches: requested %d of 4", count)
	}
	got := points(t, r)
	if len(got) != 3 || got["alpha"] != 1 || got["beta"] != 1 || got["delta"] != 1 {
		t.Fatalf("valid subset not published: %v", got)
	}
}

func TestHealthConcurrentCancellationStopsNewRequests(t *testing.T) {
	rows := make([]any, 0, 12)
	for i := range 12 {
		rows = append(rows, row(fmt.Sprintf("opaque-%02d", i), fmt.Sprintf("pool-%02d", i)))
	}

	parentCtx, parentCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer parentCancel()
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	var inFlight atomic.Int32
	var mu sync.Mutex
	var requested []string

	c, e, r := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			respond(w, rows)
			return
		}
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()
		if inFlight.Add(1) == 2 {
			cancel()
		}
		<-r.Context().Done()
	}, time.Minute, 500)

	err := c.Collect(ctx, e)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	mu.Lock()
	issued := len(requested)
	mu.Unlock()
	if issued < 2 || issued > 4 || issued >= len(rows) {
		t.Fatalf("expected cancellation to stop new requests within worker bound ([2, 4], <12), issued %d", issued)
	}
	if got := points(t, r); len(got) != 0 {
		t.Fatalf("cancelled poll must not publish snapshot: %v", got)
	}
}

func TestHealthMutexNotHeldAcrossNetworkFetches(t *testing.T) {
	var catalogCall atomic.Int32
	slowInFetch := make(chan struct{})
	releaseSlow := make(chan struct{})

	c, e, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pools") {
			if catalogCall.Add(1) == 1 {
				respond(w, []any{row("opaque-slow", "alpha")})
				return
			}
			respond(w, []any{row("opaque-fast", "beta")})
			return
		}
		if strings.Contains(r.URL.Path, "opaque-slow") {
			close(slowInFetch)
			select {
			case <-releaseSlow:
			case <-r.Context().Done():
				return
			}
			respond(w, map[string]any{"pop_health": map[string]any{"healthy": true}})
			return
		}
		respond(w, map[string]any{"pop_health": map[string]any{"healthy": true}})
	}, time.Minute, 500)

	slowErrCh := make(chan error, 1)
	go func() {
		slowErrCh <- run(c, e)
	}()

	select {
	case <-slowInFetch:
	case <-time.After(2 * time.Second):
		t.Fatal("slow fetch did not start")
	}

	fastErrCh := make(chan error, 1)
	go func() {
		fastErrCh <- run(c, e)
	}()

	select {
	case err := <-fastErrCh:
		if err != nil {
			close(releaseSlow)
			<-slowErrCh
			t.Fatalf("concurrent Collect failed while slow fetch was in flight: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(releaseSlow)
		<-slowErrCh
		<-fastErrCh
		t.Fatal("concurrent Collect blocked while slow health fetch was in flight")
	}

	close(releaseSlow)
	if err := <-slowErrCh; err != nil {
		t.Fatalf("slow Collect failed: %v", err)
	}
}
