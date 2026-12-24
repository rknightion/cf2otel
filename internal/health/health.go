package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rknightion/cf2otel/internal/config"
)

// StalePeriods is the number of registered polling intervals after which a
// collector without a fresh success is considered stale.
const StalePeriods = 3

// StaleThreshold returns the staleness threshold for a collector with the
// given registered polling interval.
func StaleThreshold(interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	return StalePeriods * interval
}

// StatusReport is the bounded, loopback-only JSON snapshot served by /statusz.
type StatusReport struct {
	Status    string               `json:"status"`
	Reasons   []string             `json:"reasons"`
	StartedAt string               `json:"started_at,omitempty"`
	Polls     PollStatusReport     `json:"polls"`
	Delivery  DeliveryStatusReport `json:"delivery"`
}

// Healthy reports whether the pipeline is ready and healthy.
func (r StatusReport) Healthy() bool { return r.Status == "ok" }

// PollStatusReport summarises registered collector polling freshness.
type PollStatusReport struct {
	Status             string                     `json:"status"`
	StartingCollectors []string                   `json:"starting_collectors"`
	StaleCollectors    []string                   `json:"stale_collectors"`
	Collectors         map[string]CollectorStatus `json:"collectors"`
}

// CollectorStatus reports bounded freshness state for one registered collector.
type CollectorStatus struct {
	Status              string  `json:"status"`
	IntervalSeconds     float64 `json:"interval_seconds"`
	StaleAfterSeconds   float64 `json:"stale_after_seconds"`
	LastSuccessAt       string  `json:"last_success_at,omitempty"`
	LastFailureAt       string  `json:"last_failure_at,omitempty"`
	AgeSeconds          float64 `json:"age_seconds"`
	ConsecutiveFailures int     `json:"consecutive_failures"`
}

// DeliveryStatusReport summarises OTLP export health independently per signal.
type DeliveryStatusReport struct {
	Status         string                  `json:"status"`
	FailingSignals []string                `json:"failing_signals"`
	Signals        map[string]SignalStatus `json:"signals"`
}

// SignalStatus reports bounded export health for one OTLP signal pipeline.
type SignalStatus struct {
	Status              string `json:"status"`
	LastSuccessAt       string `json:"last_success_at,omitempty"`
	LastFailureAt       string `json:"last_failure_at,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
}

type collectorState struct {
	interval            time.Duration
	lastSuccess         time.Time
	lastFailure         time.Time
	consecutiveFailures int
}

type signalState struct {
	attempted           bool
	failing             bool
	lastAttempt         time.Time
	lastSuccess         time.Time
	lastFailure         time.Time
	consecutiveFailures int
}

// Status tracks bounded collector poll freshness and per-signal OTLP delivery
// outcomes for the loopback /statusz endpoint without storing error text or
// source identifiers.
type Status struct {
	mu         sync.RWMutex
	startedAt  time.Time
	now        func() time.Time
	collectors map[string]*collectorState
	signals    map[string]*signalState
}

// NewStatus creates a pipeline status tracker using the system clock.
func NewStatus() *Status {
	return NewStatusWithClock(time.Now)
}

// NewStatusWithClock creates a pipeline status tracker using the supplied clock.
func NewStatusWithClock(now func() time.Time) *Status {
	if now == nil {
		now = time.Now
	}
	return &Status{
		startedAt:  now(),
		now:        now,
		collectors: make(map[string]*collectorState),
		signals: map[string]*signalState{
			"logs":    {},
			"metrics": {},
			"traces":  {},
		},
	}
}

// RegisterCollector registers an enabled collector and its actual scheduled
// interval so staleness follows the runtime interval rather than defaults.
func (s *Status) RegisterCollector(name string, interval time.Duration) {
	if s == nil || name == "" || interval <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.collectors[name]; ok {
		existing.interval = interval
		return
	}
	s.collectors[name] = &collectorState{interval: interval}
}

// RecordPoll records one completed poll attempt for a registered collector.
func (s *Status) RecordPoll(name string, err error, at time.Time) {
	if s == nil {
		return
	}
	if at.IsZero() {
		at = s.now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.collectors[name]
	if !ok {
		return
	}
	if err == nil {
		if at.After(c.lastSuccess) {
			c.lastSuccess = at
		}
		c.consecutiveFailures = 0
		return
	}
	c.consecutiveFailures++
	if at.After(c.lastFailure) {
		c.lastFailure = at
	}
}

func normalizeSignal(signal string) string {
	switch signal {
	case "logs", "metrics", "traces", "operational_traces":
		return signal
	default:
		return "unknown"
	}
}

// RecordExport records one OTLP export outcome independently for its signal.
func (s *Status) RecordExport(signal string, err error, at time.Time) {
	if s == nil {
		return
	}
	if at.IsZero() {
		at = s.now()
	}
	key := normalizeSignal(signal)
	s.mu.Lock()
	defer s.mu.Unlock()
	sig, ok := s.signals[key]
	if !ok {
		sig = &signalState{}
		s.signals[key] = sig
	}
	if sig.attempted && at.Before(sig.lastAttempt) {
		return
	}
	sig.attempted = true
	sig.lastAttempt = at
	if err == nil {
		sig.failing = false
		sig.consecutiveFailures = 0
		if at.After(sig.lastSuccess) {
			sig.lastSuccess = at
		}
		return
	}
	sig.failing = true
	sig.consecutiveFailures++
	if at.After(sig.lastFailure) {
		sig.lastFailure = at
	}
}

// Snapshot evaluates the current pipeline status at now (or the tracker clock
// when now is zero).
func (s *Status) Snapshot(now time.Time) StatusReport {
	if now.IsZero() {
		now = s.now()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	report := StatusReport{
		StartedAt: s.startedAt.UTC().Format(time.RFC3339),
		Reasons:   []string{},
		Polls: PollStatusReport{
			StartingCollectors: []string{},
			StaleCollectors:    []string{},
			Collectors:         make(map[string]CollectorStatus, len(s.collectors)),
		},
		Delivery: DeliveryStatusReport{
			FailingSignals: []string{},
			Signals:        make(map[string]SignalStatus, len(s.signals)),
		},
	}

	collectorNames := make([]string, 0, len(s.collectors))
	for name := range s.collectors {
		collectorNames = append(collectorNames, name)
	}
	sort.Strings(collectorNames)

	for _, name := range collectorNames {
		c := s.collectors[name]
		staleAfter := StaleThreshold(c.interval)
		ref := c.lastSuccess
		if ref.IsZero() {
			ref = s.startedAt
		}
		age := now.Sub(ref)
		if age < 0 {
			age = 0
		}
		state := "ok"
		if age > staleAfter {
			state = "stale"
			report.Polls.StaleCollectors = append(report.Polls.StaleCollectors, name)
		} else if c.lastSuccess.IsZero() {
			state = "starting"
			report.Polls.StartingCollectors = append(report.Polls.StartingCollectors, name)
		}
		cs := CollectorStatus{
			Status:              state,
			IntervalSeconds:     c.interval.Seconds(),
			StaleAfterSeconds:   staleAfter.Seconds(),
			AgeSeconds:          age.Seconds(),
			ConsecutiveFailures: c.consecutiveFailures,
		}
		if !c.lastSuccess.IsZero() {
			cs.LastSuccessAt = c.lastSuccess.UTC().Format(time.RFC3339)
		}
		if !c.lastFailure.IsZero() {
			cs.LastFailureAt = c.lastFailure.UTC().Format(time.RFC3339)
		}
		report.Polls.Collectors[name] = cs
	}

	switch {
	case len(report.Polls.StaleCollectors) > 0:
		report.Polls.Status = "stale"
	case len(s.collectors) == 0 || len(report.Polls.StartingCollectors) > 0:
		report.Polls.Status = "starting"
	default:
		report.Polls.Status = "ok"
	}

	signalNames := make([]string, 0, len(s.signals))
	for name := range s.signals {
		signalNames = append(signalNames, name)
	}
	sort.Strings(signalNames)

	anySuccess := false
	for _, name := range signalNames {
		sig := s.signals[name]
		state := "idle"
		if sig.attempted {
			if sig.failing {
				state = "failing"
				report.Delivery.FailingSignals = append(report.Delivery.FailingSignals, name)
			} else {
				state = "ok"
			}
		}
		if !sig.lastSuccess.IsZero() {
			anySuccess = true
		}
		ss := SignalStatus{
			Status:              state,
			ConsecutiveFailures: sig.consecutiveFailures,
		}
		if !sig.lastSuccess.IsZero() {
			ss.LastSuccessAt = sig.lastSuccess.UTC().Format(time.RFC3339)
		}
		if !sig.lastFailure.IsZero() {
			ss.LastFailureAt = sig.lastFailure.UTC().Format(time.RFC3339)
		}
		report.Delivery.Signals[name] = ss
	}

	switch {
	case len(report.Delivery.FailingSignals) > 0:
		report.Delivery.Status = "failing"
	case !anySuccess:
		report.Delivery.Status = "starting"
	default:
		report.Delivery.Status = "ok"
	}

	if report.Delivery.Status == "failing" {
		report.Reasons = append(report.Reasons, "delivery_failure")
	}
	if report.Polls.Status == "stale" {
		report.Reasons = append(report.Reasons, "stale_polls")
	}
	if len(report.Polls.StartingCollectors) > 0 || len(s.collectors) == 0 || report.Delivery.Status == "starting" {
		report.Reasons = append(report.Reasons, "starting")
	}

	switch {
	case report.Delivery.Status == "failing" || report.Polls.Status == "stale":
		report.Status = "unhealthy"
	case len(report.Reasons) > 0:
		report.Status = "starting"
	default:
		report.Status = "ok"
	}

	return report
}

// Handler serves loopback liveness (/healthz) and pipeline status (/statusz)
// endpoints without exposing configuration or sensitive error detail.
func Handler(c *config.Config, status ...*Status) http.Handler {
	var tracker *Status
	if len(status) > 0 {
		tracker = status[0]
	}
	if tracker == nil {
		tracker = NewStatus()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if c == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unavailable"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(struct {
			Status string `json:"status"`
		}{"ok"})
	})
	mux.HandleFunc("GET /statusz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if c == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unavailable"}`))
			return
		}
		report := tracker.Snapshot(time.Time{})
		if !report.Healthy() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(report)
	})
	return mux
}

// Listen rejects non-loopback addresses even if the caller skipped config validation.
func Listen(c *config.Config) (net.Listener, error) {
	if c == nil {
		return nil, fmt.Errorf("nil health config")
	}
	host, _, err := net.SplitHostPort(c.Health.Listen)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("health listener must bind loopback")
	}
	return net.Listen("tcp", c.Health.Listen)
}

// Serve runs until ctx is cancelled; the caller owns its goroutine.
func Serve(ctx context.Context, c *config.Config, status ...*Status) error {
	l, err := Listen(c)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: Handler(c, status...), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	err = srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Probe accepts a base URL and checks the actual /healthz status.
func Probe(ctx context.Context, baseURL string) error {
	if strings.TrimRight(baseURL, "/") != baseURL || strings.Contains(baseURL, "/healthz") || !strings.HasPrefix(baseURL, "http://") {
		return fmt.Errorf("health probe requires an http base URL")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	r, err := client.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("health probe returned %s", r.Status)
	}
	return nil
}

func ProbeListen(ctx context.Context, listen string) error { return Probe(ctx, "http://"+listen) }
