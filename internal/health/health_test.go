package health

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/config"
)

func TestHandlerRedactsAndProbes(t *testing.T) {
	c := config.Default()
	c.Cloudflare.APIToken = "cloudflare-test-secret"
	c.OTLP.GrafanaCloud.Token = "grafana-test-secret"
	c.OTLP.Headers["Authorization"] = "header-test-secret"
	s := httptest.NewServer(Handler(&c))
	defer s.Close()
	if err := Probe(context.Background(), s.URL); err != nil {
		t.Fatal(err)
	}
	r, err := http.Get(s.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"cloudflare-test-secret", "grafana-test-secret", "header-test-secret"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if strings.Contains(string(b), "config") {
		t.Fatal("health response exposed configuration")
	}
}

func TestProbeRejectsWrongPathAndFailure(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "bad", http.StatusServiceUnavailable) }))
	defer s.Close()
	if err := Probe(context.Background(), s.URL); err == nil {
		t.Fatal("expected failure")
	}
	if err := Probe(context.Background(), "https://example.com/other"); err == nil {
		t.Fatal("expected invalid target")
	}
}

func TestListenRejectsNonLoopback(t *testing.T) {
	c := config.Default()
	c.Health.Listen = "0.0.0.0:0"
	if _, err := Listen(&c); err == nil {
		t.Fatal("accepted non-loopback listener")
	}
}

func getStatusz(t *testing.T, baseURL string) (int, StatusReport, string) {
	t.Helper()
	resp, err := http.Get(baseURL + "/statusz")
	if err != nil {
		t.Fatalf("GET /statusz: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /statusz body: %v", err)
	}
	var report StatusReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("decode /statusz JSON (%q): %v", string(raw), err)
	}
	return resp.StatusCode, report, string(raw)
}

func TestStatuszStartingAndHealthyTransitions(t *testing.T) {
	c := config.Default()
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	status := NewStatusWithClock(clock)
	srv := httptest.NewServer(Handler(&c, status))
	defer srv.Close()

	// Unregistered startup: /healthz stays 200 while /statusz reports starting (503).
	if err := Probe(context.Background(), srv.URL); err != nil {
		t.Fatalf("/healthz probe failed during starting state: %v", err)
	}
	code, report, _ := getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "starting" || !slices.Equal(report.Reasons, []string{"starting"}) {
		t.Fatalf("before registration: code=%d status=%q reasons=%v", code, report.Status, report.Reasons)
	}

	status.RegisterCollector("access.logins", time.Minute)
	status.RegisterCollector("access.seats", 10*time.Minute)

	advance(10 * time.Second)
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "starting" {
		t.Fatalf("awaiting first polls: code=%d status=%q", code, report.Status)
	}
	if !slices.Equal(report.Polls.StartingCollectors, []string{"access.logins", "access.seats"}) {
		t.Fatalf("starting_collectors = %v, want both collectors", report.Polls.StartingCollectors)
	}

	// Only one collector succeeds: still starting.
	status.RecordPoll("access.logins", nil, clock())
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "starting" || !slices.Equal(report.Polls.StartingCollectors, []string{"access.seats"}) {
		t.Fatalf("one collector remaining: code=%d status=%q starting=%v", code, report.Status, report.Polls.StartingCollectors)
	}

	// Both collectors succeed, but no OTLP export has succeeded yet: still starting.
	status.RecordPoll("access.seats", nil, clock())
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "starting" || report.Polls.Status != "ok" || report.Delivery.Status != "starting" {
		t.Fatalf("before first export: code=%d status=%q polls=%q delivery=%q", code, report.Status, report.Polls.Status, report.Delivery.Status)
	}

	// Metrics export succeeds while logs and traces remain idle: healthy (200).
	status.RecordExport("metrics", nil, clock())
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusOK || report.Status != "ok" || len(report.Reasons) != 0 {
		t.Fatalf("healthy state: code=%d status=%q reasons=%v", code, report.Status, report.Reasons)
	}
	if report.Delivery.Signals["logs"].Status != "idle" || report.Delivery.Signals["traces"].Status != "idle" || report.Delivery.Signals["metrics"].Status != "ok" {
		t.Fatalf("unexpected signal states: %+v", report.Delivery.Signals)
	}
}

func TestStatuszStalePollsUseRegisteredInterval(t *testing.T) {
	c := config.Default()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	status := NewStatusWithClock(func() time.Time { return now })
	status.RegisterCollector("fast.collector", time.Minute)
	status.RegisterCollector("slow.collector", 10*time.Minute)

	srv := httptest.NewServer(Handler(&c, status))
	defer srv.Close()

	now = now.Add(10 * time.Second)
	status.RecordPoll("fast.collector", nil, now)
	status.RecordPoll("slow.collector", nil, now)
	status.RecordExport("metrics", nil, now)

	// Exact boundary (3 * 1m = 3m): still fresh.
	now = now.Add(3 * time.Minute)
	code, report, _ := getStatusz(t, srv.URL)
	if code != http.StatusOK || report.Status != "ok" {
		t.Fatalf("at exact stale boundary: code=%d status=%q", code, report.Status)
	}
	if report.Polls.Collectors["fast.collector"].StaleAfterSeconds != 180 || report.Polls.Collectors["slow.collector"].StaleAfterSeconds != 1800 {
		t.Fatalf("unexpected stale_after_seconds: fast=%v slow=%v", report.Polls.Collectors["fast.collector"].StaleAfterSeconds, report.Polls.Collectors["slow.collector"].StaleAfterSeconds)
	}

	// One second past fast.collector threshold: fast is stale, slow stays fresh, /healthz stays 200.
	now = now.Add(time.Second)
	status.RecordPoll("slow.collector", errors.New("transient upstream error"), now)
	if err := Probe(context.Background(), srv.URL); err != nil {
		t.Fatalf("/healthz probe failed while poll was stale: %v", err)
	}
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "unhealthy" || !slices.Equal(report.Reasons, []string{"stale_polls"}) {
		t.Fatalf("stale poll state: code=%d status=%q reasons=%v", code, report.Status, report.Reasons)
	}
	if !slices.Equal(report.Polls.StaleCollectors, []string{"fast.collector"}) {
		t.Fatalf("stale_collectors = %v, want [fast.collector]", report.Polls.StaleCollectors)
	}
	if report.Polls.Collectors["slow.collector"].Status != "ok" || report.Polls.Collectors["slow.collector"].ConsecutiveFailures != 1 {
		t.Fatalf("slow.collector should stay fresh with 1 consecutive failure: %+v", report.Polls.Collectors["slow.collector"])
	}

	// Fresh poll on fast.collector restores HTTP 200.
	status.RecordPoll("fast.collector", nil, now)
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusOK || report.Status != "ok" || len(report.Polls.StaleCollectors) != 0 {
		t.Fatalf("after recovery: code=%d status=%q stale=%v", code, report.Status, report.Polls.StaleCollectors)
	}

	// A collector that never succeeds transitions from starting to stale after 3 * interval.
	never := NewStatusWithClock(func() time.Time { return now })
	never.RegisterCollector("stuck.collector", time.Minute)
	never.RecordExport("metrics", nil, now)
	if got := never.Snapshot(now.Add(3 * time.Minute)); got.Status != "starting" {
		t.Fatalf("before threshold: status=%q want starting", got.Status)
	}
	got := never.Snapshot(now.Add(3*time.Minute + time.Second))
	if got.Status != "unhealthy" || !slices.Equal(got.Reasons, []string{"stale_polls"}) || !slices.Equal(got.Polls.StaleCollectors, []string{"stuck.collector"}) {
		t.Fatalf("past threshold without initial success: status=%q reasons=%v stale=%v", got.Status, got.Reasons, got.Polls.StaleCollectors)
	}
}

func TestStatuszPerSignalDeliveryFailuresDoNotMaskEachOther(t *testing.T) {
	c := config.Default()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	status := NewStatusWithClock(func() time.Time { return now })
	status.RegisterCollector("access.logins", time.Minute)

	srv := httptest.NewServer(Handler(&c, status))
	defer srv.Close()

	status.RecordPoll("access.logins", nil, now)
	status.RecordExport("metrics", nil, now)
	code, report, _ := getStatusz(t, srv.URL)
	if code != http.StatusOK || report.Status != "ok" {
		t.Fatalf("initial healthy: code=%d status=%q", code, report.Status)
	}

	// Logs fail while metrics keep succeeding: must return 503 naming logs.
	now = now.Add(5 * time.Second)
	status.RecordExport("logs", errors.New("logs export failed"), now)
	status.RecordExport("metrics", nil, now)
	if err := Probe(context.Background(), srv.URL); err != nil {
		t.Fatalf("/healthz probe failed during delivery failure: %v", err)
	}
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "unhealthy" || !slices.Equal(report.Reasons, []string{"delivery_failure"}) {
		t.Fatalf("logs failure: code=%d status=%q reasons=%v", code, report.Status, report.Reasons)
	}
	if !slices.Equal(report.Delivery.FailingSignals, []string{"logs"}) {
		t.Fatalf("failing_signals = %v, want [logs]", report.Delivery.FailingSignals)
	}
	if report.Delivery.Signals["metrics"].Status != "ok" || report.Delivery.Signals["logs"].Status != "failing" {
		t.Fatalf("unexpected signal statuses: %+v", report.Delivery.Signals)
	}

	// Traces also fail, then logs and operational_traces succeed: traces must stay failing.
	now = now.Add(5 * time.Second)
	status.RecordExport("traces", errors.New("traces export failed"), now)
	now = now.Add(time.Second)
	status.RecordExport("logs", nil, now)
	status.RecordExport("operational_traces", nil, now)
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || !slices.Equal(report.Delivery.FailingSignals, []string{"traces"}) {
		t.Fatalf("traces failure masked: code=%d failing=%v", code, report.Delivery.FailingSignals)
	}
	if report.Delivery.Signals["logs"].Status != "ok" || report.Delivery.Signals["operational_traces"].Status != "ok" || report.Delivery.Signals["traces"].Status != "failing" {
		t.Fatalf("unexpected signal statuses after partial recovery: %+v", report.Delivery.Signals)
	}

	// Traces recover: returns 200.
	now = now.Add(time.Second)
	status.RecordExport("traces", nil, now)
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusOK || report.Status != "ok" || len(report.Delivery.FailingSignals) != 0 {
		t.Fatalf("after traces recovery: code=%d status=%q failing=%v", code, report.Status, report.Delivery.FailingSignals)
	}

	// Operational traces fail independently without hiding source traces status.
	now = now.Add(time.Second)
	status.RecordExport("operational_traces", errors.New("op trace export failed"), now)
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable || !slices.Equal(report.Delivery.FailingSignals, []string{"operational_traces"}) {
		t.Fatalf("operational_traces failure: code=%d failing=%v", code, report.Delivery.FailingSignals)
	}
	now = now.Add(time.Second)
	status.RecordExport("operational_traces", nil, now)
	code, report, _ = getStatusz(t, srv.URL)
	if code != http.StatusOK || report.Status != "ok" {
		t.Fatalf("after operational_traces recovery: code=%d status=%q", code, report.Status)
	}
}

func TestStatuszRedactsSecretsAndBoundsOutput(t *testing.T) {
	c := config.Default()
	c.Cloudflare.APIToken = "cloudflare-test-secret"
	c.OTLP.GrafanaCloud.Token = "grafana-test-secret"
	c.OTLP.Headers["Authorization"] = "header-test-secret"

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	status := NewStatusWithClock(func() time.Time { return now })
	status.RegisterCollector("access.logins", time.Minute)
	status.RecordPoll("access.logins", errors.New("raw-poll-secret-body"), now)
	status.RecordPoll("unregistered.collector", errors.New("ignored"), now)
	status.RecordExport("logs", errors.New("raw-export-secret-body"), now)
	status.RecordExport("unbounded-dynamic-signal-name", errors.New("raw-signal-secret"), now)

	srv := httptest.NewServer(Handler(&c, status))
	defer srv.Close()

	code, report, raw := getStatusz(t, srv.URL)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d, want 503", code)
	}
	for _, secret := range []string{
		"cloudflare-test-secret",
		"grafana-test-secret",
		"header-test-secret",
		"raw-poll-secret-body",
		"raw-export-secret-body",
		"raw-signal-secret",
		"unregistered.collector",
		"unbounded-dynamic-signal-name",
	} {
		if strings.Contains(raw, secret) {
			t.Fatalf("statusz leaked or failed to bound %q:\n%s", secret, raw)
		}
	}
	if _, ok := report.Delivery.Signals["unknown"]; !ok {
		t.Fatalf("expected unknown signal bucket, got %+v", report.Delivery.Signals)
	}

	nilSrv := httptest.NewServer(Handler(nil))
	defer nilSrv.Close()
	code, report, _ = getStatusz(t, nilSrv.URL)
	if code != http.StatusServiceUnavailable || report.Status != "unavailable" {
		t.Fatalf("nil config /statusz: code=%d status=%q", code, report.Status)
	}
}

func TestStatuszConcurrentRaceSafety(t *testing.T) {
	c := config.Default()
	status := NewStatus()
	status.RegisterCollector("access.logins", time.Minute)
	status.RegisterCollector("selfobs", time.Minute)

	srv := httptest.NewServer(Handler(&c, status))
	defer srv.Close()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			signals := []string{"logs", "metrics", "traces", "operational_traces"}
			collectors := []string{"access.logins", "selfobs"}
			for {
				select {
				case <-stop:
					return
				default:
					now := time.Now()
					var err error
					if id%2 == 0 {
						err = errors.New("synthetic failure")
					}
					status.RecordPoll(collectors[id%len(collectors)], err, now)
					status.RecordExport(signals[id%len(signals)], err, now)
				}
			}
		}(i)
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				if err := Probe(context.Background(), srv.URL); err != nil {
					t.Errorf("/healthz failed under concurrency: %v", err)
					return
				}
				resp, err := http.Get(srv.URL + "/statusz")
				if err != nil {
					t.Errorf("GET /statusz failed under concurrency: %v", err)
					return
				}
				var report StatusReport
				if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
					t.Errorf("decode /statusz under concurrency: %v", err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable {
					t.Errorf("unexpected status code %d", resp.StatusCode)
				}
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}
