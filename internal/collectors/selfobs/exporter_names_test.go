package selfobs_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/collectors/selfobs"
	"github.com/rknightion/cf2otel/internal/config"
	"github.com/rknightion/cf2otel/internal/promexport"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

type namesSnapshot struct {
	name string
	err  error
}

func (s namesSnapshot) Name() string                                     { return s.name }
func (namesSnapshot) DefaultInterval() time.Duration                     { return time.Hour }
func (s namesSnapshot) Collect(context.Context, telemetry.Emitter) error { return s.err }

// The names one exporter shares with the others, read from a real /metrics page
// after real scheduler attempts over state written by an earlier release.
func TestSharedExporterNamesOnMetricsPage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer upstream.Close()
	pull, err := promexport.New()
	if err != nil {
		t.Fatal(err)
	}
	providers, err := telemetry.NewProviders(ctx, telemetry.ProviderOptions{Endpoint: upstream.URL, Protocol: "http", Interval: time.Hour, PrometheusReader: pull.Reader})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := providers.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	server, err := pull.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serving, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- server.Run(serving) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	// A checkpoint file in the format earlier releases wrote.
	state := filepath.Join(t.TempDir(), "checkpoints.json")
	if err := os.WriteFile(state, []byte(`{"access":"2026-01-02T03:04:05Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := collector.NewFileStore(state)
	if err != nil {
		t.Fatal(err)
	}
	stats := selfobs.New(providers.Emitter, "fixture", "fixture")
	registry := collector.NewRegistry()
	cfg := &config.Config{Collectors: map[string]config.CollectorConfig{"selfobs": {Enabled: false}}}
	selfobs.Register(collector.Deps{Config: cfg, Registry: registry, SelfObs: selfobs.NewCollector(stats)})
	registry.RegisterSnapshot(namesSnapshot{name: "working"}, time.Hour)
	registry.RegisterSnapshot(namesSnapshot{name: "failing", err: context.DeadlineExceeded}, time.Hour)
	if at, ok := store.Get("access"); !ok {
		t.Fatal("checkpoint from an earlier release did not load")
	} else {
		stats.Checkpoint("access", at)
	}
	scheduler := collector.NewScheduler(registry, providers.Emitter, store)
	for _, entry := range registry.Entries() {
		err := scheduler.RunOnce(ctx, entry)
		if e := stats.Poll(ctx, entry.Collector.Name(), time.Second, err, time.Now()); e != nil {
			t.Fatal(e)
		}
	}
	if err := stats.Collect(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+server.Addr().String()+"/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	page := string(body)

	// series returns the sample lines of one metric for one collector.
	series := func(metric, name string) []string {
		var out []string
		for _, line := range strings.Split(page, "\n") {
			if strings.HasPrefix(line, metric+"{") && strings.Contains(line, `io_m7kni_exporter_collector_name="`+name+`"`) {
				out = append(out, line)
			}
		}
		return out
	}
	const (
		lastSuccess = "io_m7kni_exporter_collector_last_success_timestamp_seconds"
		duration    = "io_m7kni_exporter_collector_duration_seconds_count"
		failures    = "io_m7kni_exporter_collector_errors_total"
	)
	for _, kind := range []string{
		"# TYPE " + lastSuccess + " gauge",
		"# TYPE io_m7kni_exporter_collector_duration_seconds histogram",
		"# TYPE " + failures + " counter",
	} {
		if !strings.Contains(page, kind) {
			t.Errorf("/metrics lacks %q", kind)
		}
	}
	if got := series(lastSuccess, "working"); len(got) != 1 {
		t.Errorf("last success of the working collector = %q, want one series", got)
	}
	if got := series(lastSuccess, "failing"); len(got) != 0 {
		t.Errorf("a collector that never succeeded has a last success: %q", got)
	}
	if got := series(duration, "working"); len(got) != 1 || strings.Contains(got[0], "error_type=") {
		t.Errorf("duration of the working collector = %q, want one series without error_type", got)
	}
	if got := series(duration, "failing"); len(got) != 1 || !strings.Contains(got[0], `error_type="timeout"`) {
		t.Errorf("duration of the failing collector = %q, want one series with error_type", got)
	}
	if got := series(failures, "failing"); len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), `error_type="timeout"`) {
		t.Errorf("errors of the failing collector = %q, want error_type timeout", got)
	}
	if got := series("cf2otel_checkpoint_age_seconds", "access"); len(got) != 1 {
		t.Errorf("checkpoint age restored from earlier state = %q, want one series", got)
	}
	for _, old := range []string{"cf2otel_scrape_last_success_timestamp", "cf2otel_scrape_duration", "cf2otel_scrape_errors", "cf2otel_collector="} {
		if strings.Contains(page, old) {
			t.Errorf("/metrics still carries the old name %s", old)
		}
	}
}
