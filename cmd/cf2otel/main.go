// Command cf2otel polls Cloudflare read APIs and exports OTLP signals.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	otellog "go.opentelemetry.io/otel/log"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/cli"
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/collectors/inventory"
	"github.com/rknightion/cf2otel/internal/collectors/selfobs"
	"github.com/rknightion/cf2otel/internal/config"
	"github.com/rknightion/cf2otel/internal/health"
	"github.com/rknightion/cf2otel/internal/identity"
	"github.com/rknightion/cf2otel/internal/promexport"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("cf2otel stopped", "error", err)
		os.Exit(1)
	}
}
func run(args []string) error {
	opts, err := cli.Parse(args)
	if err != nil {
		return err
	}
	if opts.Usage != "" {
		_, err := fmt.Print(opts.Usage)
		return err
	}
	if opts.Version {
		fmt.Printf("cf2otel %s (commit %s, built %s, %s)\n", version, commit, buildDate, runtime.Version())
		return nil
	}
	cfg, err := config.Load(opts.Config)
	if err != nil {
		return err
	}
	if opts.Healthcheck {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return health.ProbeListen(ctx, cfg.Health.Listen)
	}
	if opts.Config != "" {
		if advisory := cli.ConfigPermissionAdvisory(opts.Config); advisory != "" {
			slog.Warn(advisory)
		}
	}
	if opts.PrintEffectiveConfig {
		b, err := cfg.RedactedJSON()
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	if opts.DryRun {
		err = cfg.ValidateForDryRun()
	} else {
		err = cfg.Validate()
	}
	if err != nil {
		return err
	}
	logHandler, err := telemetry.NewLogHandler(os.Stderr, cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(logHandler))
	if err := validateDatasets(opts.Datasets); err != nil {
		return err
	}
	if err := validateExploreTarget(opts.Explore); err != nil {
		return err
	}
	if opts.Validate {
		fmt.Println("config valid")
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var providers *telemetry.Providers
	var emitter telemetry.Emitter
	var dryEmitter *dryRunEmitter
	var pull *promexport.Exporter
	scheduled := !opts.Once && opts.Since.IsZero() && opts.Before.IsZero() && opts.Explore == ""
	if cfg.Prometheus.Enabled && scheduled && !opts.DryRun {
		pull, err = promexport.New()
		if err != nil {
			return fmt.Errorf("prometheus exporter: %w", err)
		}
	}
	if opts.DryRun {
		dryEmitter = &dryRunEmitter{writer: os.Stdout, counts: make(map[string]dryRunCounts)}
		emitter = dryEmitter
	} else {
		cardinalityLimit := cfg.OTLP.MetricCardinalityLimit
		if cardinalityLimit == 0 {
			cardinalityLimit = -1 // Config zero means unlimited, unlike ProviderOptions zero.
		}
		providerOptions := telemetry.ProviderOptions{MetricDenylist: cfg.OTLP.MetricDenylist, AttributeDenylist: cfg.OTLP.AttributeDenylist, CardinalityLimit: cardinalityLimit, Endpoint: cfg.OTLP.Endpoint, Protocol: cfg.OTLP.Protocol, InstanceID: cfg.OTLP.GrafanaCloud.InstanceID, Token: cfg.OTLP.GrafanaCloud.Token.Value(), ServiceVersion: version, InstanceUUID: hostname(), Headers: cfg.OTLP.Headers}
		if pull != nil {
			providerOptions.PrometheusReader = pull.Reader
		}
		providers, err = telemetry.NewProviders(ctx, providerOptions)
		if err != nil {
			return err
		}
		emitter = providers.Emitter
		slog.SetDefault(slog.New(providers.ProcessLogHandler(logHandler)))
		defer func() {
			// Shutdown errors cannot ride the pipeline being shut down.
			slog.SetDefault(slog.New(logHandler))
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if e := providers.Shutdown(shutdown); e != nil {
				slog.Error("OTLP shutdown failed", "error", e)
			}
		}()
	}
	if dryEmitter != nil {
		emitter = telemetry.FilterEmitter(emitter, cfg.OTLP.MetricDenylist, cfg.OTLP.AttributeDenylist)
	}
	stats := selfobs.New(emitter, version, commit)
	status := health.NewStatus()
	if providers != nil {
		providers.SetExportObserver(func(ctx context.Context, signal string, exportErr error) {
			status.RecordExport(signal, exportErr, time.Now())
			if err := stats.Export(ctx, signal, exportErr); err != nil {
				slog.Error("self-observability export outcome emission failed")
			}
		})
	}
	if err := cfapi.ConfigureProcessRateLimit(cfg.Cloudflare.RateLimit); err != nil {
		return err
	}
	api := cfapi.NewRequestObserved(cfg.Cloudflare, telemetry.APIRequestObserver(emitter))
	if opts.Explore != "" {
		return explore(ctx, api, cfg, opts.Explore)
	}
	statePath := filepath.Join(cfg.State.Dir, "checkpoints.json")
	if opts.ResetState {
		if err := archiveCheckpoint(statePath); err != nil {
			return err
		}
	}
	store, err := collector.NewFileStore(statePath)
	if err != nil {
		return err
	}
	var checkpoints collector.CheckpointStore = store
	if dryEmitter != nil {
		checkpoints = &dryRunCheckpointStore{base: store, values: make(map[string]time.Time)}
	}
	catalog := inventory.NewCatalog()
	var idx identity.Index
	if cfg.Identity.Enabled {
		memoryIndex, err := identity.NewWithRetention(cfg.Identity.MatchWindow, 23*time.Hour, cfg.Identity.MaxCandidates)
		if err != nil {
			return err
		}
		idx = memoryIndex
		stats.SetIdentityStats(memoryIndex.Stats)
		go func(index *identity.MemoryIndex) {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-ticker.C:
					index.Prune(now)
				}
			}
		}(memoryIndex)
	}
	registry := collector.NewRegistry()
	deps := collector.Deps{Config: cfg, Emitter: emitter, API: api, Identity: idx, Apps: catalog, SelfObs: selfobs.NewCollector(stats), Checkpoints: checkpoints, Registry: registry}
	registerCollectors(deps)
	for _, entry := range registry.Entries() {
		if _, ok := entry.Collector.(collector.WindowCollector); ok {
			configured := cfg.Collector(entry.Collector.Name()).MaxWindow
			effective := collector.EffectiveCommitWindow(entry)
			if effective > 0 && configured > effective {
				slog.Info("collector commit window capped", "collector", entry.Collector.Name(), "configured_max_window", configured, "effective_commit_window", effective)
			}
		}
		if entry.Interval < cli.MinimumInterval {
			return fmt.Errorf("collector %s interval %s is below minimum %s", entry.Collector.Name(), entry.Interval, cli.MinimumInterval)
		}
		status.RegisterCollector(entry.Collector.Name(), entry.Interval)
	}
	scheduler := collector.NewScheduler(registry, emitter, checkpoints)
	if providers != nil {
		scheduler.Flusher = providers
		scheduler.OnRun = providers.ObservePoll
	}
	scheduler.OnPoll = func(ctx context.Context, name string, duration time.Duration, err error, at time.Time) {
		status.RecordPoll(name, err, at)
		if e := stats.Poll(ctx, name, duration, err, at); e != nil {
			slog.Error("self-observability emission failed", "error", e)
		}
	}
	scheduler.OnCheckpoint = stats.Checkpoint
	scheduler.OnStart = stats.StartPoll
	scheduler.OnWindowStart = stats.Checkpoint
	if opts.Once || !opts.Since.IsZero() || !opts.Before.IsZero() {
		return runOnce(ctx, scheduler, opts, dryEmitter)
	}
	var pullDone chan error
	if pull != nil {
		server, listenErr := pull.Listen(cfg.Prometheus.Listen)
		if listenErr != nil {
			return fmt.Errorf("prometheus listener: %w", listenErr)
		}
		defer func() { _ = server.Close() }()
		slog.Warn("Prometheus metrics endpoint is unauthenticated; signal attributes may be sensitive", "listen", cfg.Prometheus.Listen)
		pullDone = make(chan error, 1)
		go func() {
			serveErr := server.Run(ctx)
			pullDone <- serveErr
			if serveErr != nil {
				slog.Error("Prometheus server failed", "error", serveErr)
				stop()
			}
		}()
	}
	go func() {
		if e := health.Serve(ctx, cfg, status); e != nil {
			slog.Error("health server failed", "error", e)
			stop()
		}
	}()
	scheduler.Run(ctx)
	if pullDone != nil {
		if serveErr := <-pullDone; serveErr != nil {
			return fmt.Errorf("prometheus server: %w", serveErr)
		}
	}
	return nil
}
func hostname() string { h, _ := os.Hostname(); return h }

func validateDatasets(datasets []string) error {
	if len(datasets) == 0 {
		return nil
	}
	configured := config.Default().Collectors
	valid := make([]string, 0, len(configured))
	known := make(map[string]struct{}, len(configured))
	for name := range configured {
		valid = append(valid, name)
		known[name] = struct{}{}
	}
	sort.Strings(valid)
	var unknown []string
	for _, name := range datasets {
		if _, ok := known[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("unknown dataset(s) %s; valid names: %s", strings.Join(unknown, ", "), strings.Join(valid, ", "))
	}
	return nil
}

func selected(name string, names []string) bool {
	if len(names) == 0 {
		return true
	}
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}
func runOnce(ctx context.Context, s *collector.Scheduler, o cli.Options, accounting ...*dryRunEmitter) error {
	var errs []error
	dryEmitter, dryRun := s.Emitter.(*dryRunEmitter)
	if len(accounting) > 0 {
		dryEmitter = accounting[0]
		dryRun = dryEmitter != nil
	}
	for _, entry := range s.Registry.Entries() {
		if !selected(entry.Collector.Name(), o.Datasets) {
			continue
		}
		if dryRun {
			dryEmitter.beginCollector(entry.Collector.Name())
		}
		start := time.Now()
		var err error
		if c, ok := entry.Collector.(collector.WindowCollector); ok && (!o.Since.IsZero() || !o.Before.IsZero()) {
			if o.Since.IsZero() || o.Before.IsZero() {
				return errors.New("-since and -before must be supplied together")
			}
			err = s.CollectRange(ctx, c, o.Since, o.Before)
		} else {
			err = s.RunOnce(ctx, entry)
		}
		if dryRun {
			dryEmitter.finishCollector(entry.Collector.Name())
		}
		if s.OnPoll != nil {
			s.OnPoll(ctx, entry.Collector.Name(), time.Since(start), err, time.Now())
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", entry.Collector.Name(), err))
		}
	}
	return errors.Join(errs...)
}

type dryRunCounts struct {
	records int
	metrics int
}

// dryRunEmitter counts what collectors would have exported without creating OTLP providers.
type dryRunEmitter struct {
	mu      sync.Mutex
	writer  io.Writer
	current string
	counts  map[string]dryRunCounts
}

func (e *dryRunEmitter) beginCollector(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.current = name
	e.counts[name] = dryRunCounts{}
}

func (e *dryRunEmitter) finishCollector(name string) {
	e.mu.Lock()
	counts := e.counts[name]
	e.current = ""
	e.mu.Unlock()
	_, _ = fmt.Fprintf(e.writer, "dry-run %s: records=%d metrics=%d\n", name, counts.records, counts.metrics)
}

func (e *dryRunEmitter) countRecord() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current != "" {
		counts := e.counts[e.current]
		counts.records++
		e.counts[e.current] = counts
	}
}

func (e *dryRunEmitter) countMetric() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current != "" {
		counts := e.counts[e.current]
		counts.metrics++
		e.counts[e.current] = counts
	}
}

func (e *dryRunEmitter) Gauge(context.Context, string, float64, ...telemetry.Attr) error {
	e.countMetric()
	return nil
}
func (e *dryRunEmitter) Counter(context.Context, string, float64, ...telemetry.Attr) error {
	e.countMetric()
	return nil
}
func (e *dryRunEmitter) Histogram(context.Context, string, float64, ...telemetry.Attr) error {
	e.countMetric()
	return nil
}
func (e *dryRunEmitter) LogEvent(context.Context, string, string, time.Time, otellog.Severity, ...telemetry.Attr) error {
	e.countRecord()
	return nil
}
func (e *dryRunEmitter) Span(context.Context, telemetry.SpanSpec) error {
	e.countRecord()
	return nil
}

// dryRunCheckpointStore lets a dry-run collector advance its in-memory cursor
// while preserving the checkpoint file that seeds its collection window.
type dryRunCheckpointStore struct {
	mu     sync.RWMutex
	base   collector.CheckpointStore
	values map[string]time.Time
}

func (s *dryRunCheckpointStore) Get(name string) (time.Time, bool) {
	s.mu.RLock()
	value, ok := s.values[name]
	s.mu.RUnlock()
	if ok {
		return value, true
	}
	return s.base.Get(name)
}

func (s *dryRunCheckpointStore) Set(name string, value time.Time) error {
	s.mu.Lock()
	s.values[name] = value
	s.mu.Unlock()
	return nil
}

func archiveCheckpoint(path string) error {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Rename(path, path+".bak-"+time.Now().UTC().Format("20060102T150405Z"))
}

var exploreTargets = []string{"access", "ai_gateway", "http"}

func unknownExploreError(kind string) error {
	return fmt.Errorf("unknown explore dataset %q; valid names: %s", kind, strings.Join(exploreTargets, ", "))
}

func validateExploreTarget(kind string) error {
	if kind == "" {
		return nil
	}
	target := strings.ToLower(kind)
	for _, valid := range exploreTargets {
		if target == valid {
			return nil
		}
	}
	return unknownExploreError(kind)
}

func explore(ctx context.Context, api cfapi.Client, cfg *config.Config, kind string) error {
	var path string
	if strings.Contains(cfg.Cloudflare.AccountID, "/") {
		return errors.New("cloudflare.account_id must not contain a slash")
	}
	account := url.PathEscape(cfg.Cloudflare.AccountID)
	switch strings.ToLower(kind) {
	case "access":
		path = "/accounts/" + account + "/access/apps"
	case "ai_gateway":
		path = "/accounts/" + account + "/ai-gateway/gateways"
	case "http":
		_, err := api.Zones(ctx)
		if err != nil {
			return err
		}
		fmt.Println("http: zone discovery succeeded")
		return nil
	default:
		return unknownExploreError(kind)
	}
	var rows []map[string]any
	if err := api.Get(ctx, path, nil, &rows); err != nil {
		if strings.Contains(err.Error(), "cloudflare HTTP 403") {
			return errors.New(cli.ExploreSummary(kind, 403, path))
		}
		return err
	}
	fmt.Printf("%s: %d records visible\n", kind, len(rows))
	return nil
}
