package collector

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	otellog "go.opentelemetry.io/otel/log"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/semconv"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

type recordingEmitter struct {
	logs, metrics, gapCount, catchupCount int
	gapValue                              float64
	failureAttrs                          [][]telemetry.Attr
}

func (*recordingEmitter) Gauge(context.Context, string, float64, ...telemetry.Attr) error { return nil }
func (r *recordingEmitter) Counter(_ context.Context, name string, value float64, attrs ...telemetry.Attr) error {
	r.metrics++
	if name == semconv.MetricWindowGap {
		r.gapCount++
		r.gapValue += value
	}
	if name == semconv.MetricWindowCatchupWindows {
		r.catchupCount += int(value)
	}
	if name == semconv.MetricWindowCommitFailures {
		r.failureAttrs = append(r.failureAttrs, append([]telemetry.Attr(nil), attrs...))
	}
	return nil
}
func (*recordingEmitter) Histogram(context.Context, string, float64, ...telemetry.Attr) error {
	return nil
}
func (r *recordingEmitter) LogEvent(context.Context, string, string, time.Time, otellog.Severity, ...telemetry.Attr) error {
	r.logs++
	return nil
}
func (*recordingEmitter) Span(context.Context, telemetry.SpanSpec) error { return nil }

type partialWindow struct{}

func (*partialWindow) Name() string                   { return "test.partial" }
func (*partialWindow) DefaultInterval() time.Duration { return time.Minute }
func (*partialWindow) Lag() time.Duration             { return 0 }
func (*partialWindow) CollectWindow(ctx context.Context, from, to time.Time, e telemetry.Emitter) (time.Time, error) {
	_ = e.LogEvent(ctx, "test.event", "body", from, otellog.SeverityInfo)
	_ = e.Counter(ctx, "test.count", 1)
	return from, errors.New("second fetch failed")
}
func TestPartialWindowDoesNotEmit(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "checkpoints.json"))
	if err != nil {
		t.Fatal(err)
	}
	real := &recordingEmitter{}
	s := NewScheduler(nil, real, store)
	s.Now = func() time.Time { return time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC) }
	entry := Entry{Collector: &partialWindow{}, Interval: time.Minute, InitialLookback: time.Minute}
	if err := s.RunOnce(context.Background(), entry); err == nil {
		t.Fatal("expected fetch failure")
	}
	if real.logs != 0 || real.metrics != 0 {
		t.Fatalf("emitted before complete: logs=%d metrics=%d", real.logs, real.metrics)
	}
}
func TestExplicitRangeDiscardsPartialFetch(t *testing.T) {
	emitter := &recordingEmitter{}
	s := NewScheduler(nil, emitter, nil)
	from := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	if err := s.CollectRange(context.Background(), &partialWindow{}, from, from.Add(time.Minute)); err == nil {
		t.Fatal("expected fetch failure")
	}
	if emitter.logs != 0 || emitter.metrics != 0 {
		t.Fatalf("explicit range leaked logs=%d metrics=%d", emitter.logs, emitter.metrics)
	}
}

type emitWindow struct {
	name string
	n    int
	gap  time.Time
}

func (w *emitWindow) Name() string                 { return w.name }
func (*emitWindow) DefaultInterval() time.Duration { return time.Minute }
func (*emitWindow) Lag() time.Duration             { return 0 }
func (w *emitWindow) CollectWindow(ctx context.Context, from, to time.Time, e telemetry.Emitter) (time.Time, error) {
	if !w.gap.IsZero() && from.Before(w.gap) {
		return from, &cfapi.RetentionGapError{Dataset: "fixture", Floor: w.gap}
	}
	for i := 0; i < w.n; i++ {
		if err := e.LogEvent(ctx, "test.event", "x", from, otellog.SeverityInfo); err != nil {
			return from, err
		}
	}
	if err := e.Counter(ctx, "test.count", 1); err != nil {
		return from, err
	}
	return to, nil
}

type stubFlusher struct {
	mu      sync.Mutex
	err     error
	calls   int
	started chan struct{}
	release chan struct{}
}

func (*stubFlusher) BeginCommit() uint64 { return 0 }
func (f *stubFlusher) FlushCommit(_ context.Context, _ uint64) error {
	f.mu.Lock()
	f.calls++
	started := f.started
	release := f.release
	err := f.err
	f.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if release != nil {
		<-release
	}
	return err
}
func TestCommitFailureAndPayloadDrop(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		drop    bool
	}{
		{"401", errors.New("401 Unauthorized"), false},
		{"400", errors.New("failed to send logs to http://127.0.0.1/v1/logs: 400 Bad Request (body: empty)"), true},
		{"mixed_400_503", errors.Join(errors.New("failed to send logs to http://127.0.0.1/v1/logs: 400 Bad Request (body: empty)"), errors.New("traces export: processor export timeout: retry-able request failure: body: (empty)")), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			e := &recordingEmitter{}
			f := &stubFlusher{err: tc.failure}
			s := NewScheduler(nil, e, store)
			s.Flusher = f
			now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
			s.Now = func() time.Time { return now }
			w := &emitWindow{name: "test." + tc.name, n: 1}
			entry := Entry{Collector: w, Interval: time.Minute, InitialLookback: time.Minute}
			for i := 0; i < 3; i++ {
				now = now.Add(time.Minute)
				runErr := s.RunOnce(context.Background(), entry)
				if i < 2 || !tc.drop {
					if runErr == nil {
						t.Fatal("expected stalled checkpoint")
					}
				} else if runErr != nil {
					t.Fatal(runErr)
				}
			}
			mark, present := store.Get(w.Name())
			want := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
			if tc.drop {
				want = want.Add(time.Minute)
			}
			if !present || !mark.Equal(want) {
				t.Fatalf("checkpoint=%s present=%v, want %s", mark, present, want)
			}
			if e.metrics != 3 {
				t.Fatalf("applied payload metric or missing failure metric: %d", e.metrics)
			}
			for _, attrs := range e.failureAttrs {
				values := map[string]string{}
				for _, attr := range attrs {
					values[attr.Key] = attr.Value
				}
				if values[semconv.AttrCollector] != w.Name() || values[semconv.AttrExportSignal] != "unknown" || values[semconv.AttrWindowOutcome] == "" {
					t.Fatalf("commit failure dimensions: %v", values)
				}
			}
		})
	}
}
func TestConcurrentCommitIsolation(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	e := &recordingEmitter{}
	f := &stubFlusher{err: errors.New("503 Service Unavailable"), started: make(chan struct{}, 1), release: make(chan struct{})}
	s := NewScheduler(nil, e, store)
	s.Flusher = f
	s.Now = func() time.Time { return time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC) }
	a := Entry{Collector: &emitWindow{name: "a", n: 1}, Interval: time.Minute, InitialLookback: time.Minute}
	b := Entry{Collector: &emitWindow{name: "b", n: 1}, Interval: time.Minute, InitialLookback: time.Minute}
	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() { first <- s.RunOnce(context.Background(), a) }()
	<-f.started
	go func() { second <- s.RunOnce(context.Background(), b) }()
	select {
	case <-second:
		t.Fatal("second commit escaped first flush")
	case <-time.After(20 * time.Millisecond):
	}
	close(f.release)
	if err := <-first; err == nil {
		t.Fatal("first flush unexpectedly succeeded")
	}
	if err := <-second; err == nil {
		t.Fatal("second flush unexpectedly succeeded")
	}
	if mark, ok := store.Get("b"); !ok || !mark.Equal(time.Date(2026, 9, 23, 11, 59, 0, 0, time.UTC)) {
		t.Fatalf("second checkpoint=%s, want initial lower cursor", mark)
	}
}

type barrierFlusher struct {
	mu       sync.Mutex
	inFlight int
	overlap  bool
	blocked  bool
	first    chan struct{}
	release  chan struct{}
}

func (*barrierFlusher) BeginCommit() uint64 { return 0 }
func (f *barrierFlusher) FlushCommit(_ context.Context, _ uint64) error {
	f.mu.Lock()
	f.inFlight++
	if f.inFlight > 1 {
		f.overlap = true
	}
	shouldBlock := !f.blocked
	f.blocked = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	if shouldBlock {
		close(f.first)
		<-f.release
	}
	return nil
}

func (f *barrierFlusher) overlapped() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.overlap
}

type fetchSignalWindow struct {
	name    string
	entered chan struct{}
	done    chan struct{}
}

func (w *fetchSignalWindow) Name() string                 { return w.name }
func (*fetchSignalWindow) DefaultInterval() time.Duration { return time.Minute }
func (*fetchSignalWindow) Lag() time.Duration             { return 0 }
func (w *fetchSignalWindow) CollectWindow(ctx context.Context, from, to time.Time, e telemetry.Emitter) (time.Time, error) {
	close(w.entered)
	defer close(w.done)
	if err := e.LogEvent(ctx, "test.event", "x", from, otellog.SeverityInfo); err != nil {
		return from, err
	}
	return to, nil
}

type adaptiveFetchSignalWindow struct{ fetchSignalWindow }

func (*adaptiveFetchSignalWindow) AdaptiveCommitWindow() bool { return true }

type budgetedFetchSignalWindow struct{ adaptiveFetchSignalWindow }

func (w *budgetedFetchSignalWindow) CollectWindowBudget(ctx context.Context, from, to time.Time, _ int, e telemetry.Emitter) (time.Time, error) {
	return w.CollectWindow(ctx, from, to, e)
}

func TestConcurrentPollFetchesWhileCommitBlocked(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	from := now.Add(-time.Minute)
	cases := []struct {
		name  string
		build func(entered, done chan struct{}) WindowCollector
	}{
		{
			name: "plain",
			build: func(entered, done chan struct{}) WindowCollector {
				return &fetchSignalWindow{name: "concurrent.plain", entered: entered, done: done}
			},
		},
		{
			name: "adaptive",
			build: func(entered, done chan struct{}) WindowCollector {
				return &adaptiveFetchSignalWindow{fetchSignalWindow{name: "concurrent.adaptive", entered: entered, done: done}}
			},
		},
		{
			name: "budgeted",
			build: func(entered, done chan struct{}) WindowCollector {
				return &budgetedFetchSignalWindow{adaptiveFetchSignalWindow{fetchSignalWindow{name: "concurrent.budgeted", entered: entered, done: done}}}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			entered := make(chan struct{})
			done := make(chan struct{})
			collectorB := tc.build(entered, done)
			if err := store.Set("blocker", from); err != nil {
				t.Fatal(err)
			}
			if err := store.Set(collectorB.Name(), from); err != nil {
				t.Fatal(err)
			}
			flusher := &barrierFlusher{first: make(chan struct{}), release: make(chan struct{})}
			s := NewScheduler(nil, &recordingEmitter{}, store)
			s.Flusher = flusher
			s.Now = func() time.Time { return now }

			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(flusher.release) }) }

			entryA := Entry{Collector: &emitWindow{name: "blocker", n: 1}, Interval: time.Minute, MaxWindow: 5 * time.Minute}
			entryB := Entry{Collector: collectorB, Interval: time.Minute, MaxWindow: 5 * time.Minute}

			aDone := make(chan error, 1)
			go func() { aDone <- s.RunOnce(context.Background(), entryA) }()
			aWaited := false
			defer func() {
				release()
				if !aWaited {
					<-aDone
				}
			}()

			select {
			case <-flusher.first:
			case <-time.After(5 * time.Second):
				t.Fatal("blocker collector did not enter delivery")
			}

			bDone := make(chan error, 1)
			go func() { bDone <- s.RunOnce(context.Background(), entryB) }()
			bWaited := false
			defer func() {
				release()
				if !bWaited {
					<-bDone
				}
			}()

			select {
			case <-entered:
			case <-time.After(250 * time.Millisecond):
				t.Fatalf("collector %s stalled before fetch while another collector held commit lock", tc.name)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("collector %s did not finish fetch", tc.name)
			}

			// Commit serialization must still hold while collector A is in delivery.
			select {
			case err := <-bDone:
				bWaited = true
				t.Fatalf("collector %s committed while blocker held commit lock: err=%v", tc.name, err)
			case <-time.After(20 * time.Millisecond):
			}
			if flusher.overlapped() {
				t.Fatal("concurrent FlushCommit overlap detected")
			}

			release()
			errA := <-aDone
			aWaited = true
			if errA != nil {
				t.Fatalf("blocker run failed: %v", errA)
			}
			errB := <-bDone
			bWaited = true
			if errB != nil {
				t.Fatalf("concurrent run failed: %v", errB)
			}
			if flusher.overlapped() {
				t.Fatal("concurrent FlushCommit overlap detected after release")
			}
			if mark, ok := store.Get("blocker"); !ok || !mark.Equal(now) {
				t.Fatalf("blocker checkpoint=%s ok=%v, want %s", mark, ok, now)
			}
			if mark, ok := store.Get(collectorB.Name()); !ok || !mark.Equal(now) {
				t.Fatalf("concurrent checkpoint=%s ok=%v, want %s", mark, ok, now)
			}
		})
	}
}

type routedCommitEmitter struct {
	mu      sync.Mutex
	current string
}

func (*routedCommitEmitter) Gauge(context.Context, string, float64, ...telemetry.Attr) error {
	return nil
}
func (*routedCommitEmitter) Counter(context.Context, string, float64, ...telemetry.Attr) error {
	return nil
}
func (*routedCommitEmitter) Histogram(context.Context, string, float64, ...telemetry.Attr) error {
	return nil
}
func (e *routedCommitEmitter) LogEvent(_ context.Context, name, _ string, _ time.Time, _ otellog.Severity, _ ...telemetry.Attr) error {
	e.mu.Lock()
	e.current = name
	e.mu.Unlock()
	return nil
}
func (*routedCommitEmitter) Span(context.Context, telemetry.SpanSpec) error { return nil }

func (e *routedCommitEmitter) last() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.current
}

type routedFlusher struct {
	emitter *routedCommitEmitter
}

func (*routedFlusher) BeginCommit() uint64 { return 0 }
func (f *routedFlusher) FlushCommit(ctx context.Context, _ uint64) error {
	switch f.emitter.last() {
	case "event.rej":
		return errors.New("failed to send logs to http://127.0.0.1/v1/logs: 400 Bad Request (body: empty)")
	case "event.adapt", "event.budget":
		<-ctx.Done()
		return &telemetry.ExportFailure{Signal: "logs", Err: ctx.Err()}
	default:
		return nil
	}
}

type namedEventWindow struct {
	name      string
	eventName string
}

func (w *namedEventWindow) Name() string                 { return w.name }
func (*namedEventWindow) DefaultInterval() time.Duration { return time.Minute }
func (*namedEventWindow) Lag() time.Duration             { return 0 }
func (w *namedEventWindow) CollectWindow(ctx context.Context, from, to time.Time, e telemetry.Emitter) (time.Time, error) {
	if err := e.LogEvent(ctx, w.eventName, "x", from, otellog.SeverityInfo); err != nil {
		return from, err
	}
	return to, nil
}

type adaptiveNamedEventWindow struct{ namedEventWindow }

func (*adaptiveNamedEventWindow) AdaptiveCommitWindow() bool { return true }

type budgetedNamedEventWindow struct{ adaptiveNamedEventWindow }

func (w *budgetedNamedEventWindow) CollectWindowBudget(ctx context.Context, from, to time.Time, _ int, e telemetry.Emitter) (time.Time, error) {
	return w.CollectWindow(ctx, from, to, e)
}

func TestConcurrentStateUpdatesAndPrefetchReads(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	from := now.Add(-4 * time.Minute)
	store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	rej := &namedEventWindow{name: "state.rej", eventName: "event.rej"}
	adapt := &adaptiveNamedEventWindow{namedEventWindow{name: "state.adapt", eventName: "event.adapt"}}
	budget := &budgetedNamedEventWindow{adaptiveNamedEventWindow{namedEventWindow{name: "state.budget", eventName: "event.budget"}}}
	for _, name := range []string{rej.Name(), adapt.Name(), budget.Name()} {
		if err := store.Set(name, from); err != nil {
			t.Fatal(err)
		}
	}
	emitter := &routedCommitEmitter{}
	s := NewScheduler(nil, emitter, store)
	s.Flusher = &routedFlusher{emitter: emitter}
	s.Now = func() time.Time { return now }
	s.CommitTimeout = 15 * time.Millisecond
	s.CommitBudgetBytes = 4 * commitChunkBytes

	rejEntry := Entry{Collector: rej, Interval: time.Minute, MaxWindow: 4 * time.Minute}
	adaptEntry := Entry{Collector: adapt, Interval: time.Minute, MaxWindow: 4 * time.Minute}
	budgetEntry := Entry{Collector: budget, Interval: time.Minute, MaxWindow: 4 * time.Minute}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for range 3 {
			_ = s.RunOnce(context.Background(), rejEntry)
		}
	}()
	go func() {
		defer wg.Done()
		for range 2 {
			_ = s.RunOnce(context.Background(), adaptEntry)
		}
	}()
	go func() {
		defer wg.Done()
		for range 2 {
			_ = s.RunOnce(context.Background(), budgetEntry)
		}
	}()
	wg.Wait()

	if mark, ok := store.Get(rej.Name()); !ok || !mark.Equal(now) {
		t.Fatalf("rejected collector checkpoint=%s ok=%v, want dropped window at %s", mark, ok, now)
	}
	if got := s.sourceWindowLimit(adapt, adaptEntry); got != time.Minute {
		t.Fatalf("adaptive window limit=%s, want 1m after two deadlines", got)
	}
	if got := s.sourceWindowLimit(budget, budgetEntry); got != budgetEntry.MaxWindow {
		t.Fatalf("budgeted source window limit=%s, want unchanged %s", got, budgetEntry.MaxWindow)
	}
	if got := s.commitBudget(budget); got != commitChunkBytes {
		t.Fatalf("commit budget=%d, want %d after two deadlines", got, commitChunkBytes)
	}
}

type cancelAwareFlusher struct{ started, release chan struct{} }

func (*cancelAwareFlusher) BeginCommit() uint64 { return 0 }
func (f *cancelAwareFlusher) FlushCommit(ctx context.Context, _ uint64) error {
	close(f.started)
	<-f.release
	return ctx.Err()
}
func TestCommitCompletesAfterPollCancellation(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := &cancelAwareFlusher{started: make(chan struct{}), release: make(chan struct{})}
	s := NewScheduler(nil, &recordingEmitter{}, store)
	s.Flusher = f
	s.Now = func() time.Time { return time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC) }
	entry := Entry{Collector: &emitWindow{name: "cancel", n: 1}, Interval: time.Minute, InitialLookback: time.Minute}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.RunOnce(ctx, entry) }()
	<-f.started
	cancel()
	select {
	case <-done:
		t.Fatal("commit returned before export finished")
	case <-time.After(20 * time.Millisecond):
	}
	close(f.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Get("cancel"); !ok {
		t.Fatal("checkpoint absent after completed commit")
	}
}
func TestRetentionGapSkipsPastMovingFloor(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	e := &recordingEmitter{}
	s := NewScheduler(nil, e, store)
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	w := &emitWindow{name: "gap", gap: now.Add(-5 * time.Minute), n: 1}
	entry := Entry{Collector: w, Interval: time.Minute, InitialLookback: 10 * time.Minute}
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	mark, ok := store.Get("gap")
	if !ok || !mark.After(w.gap) {
		t.Fatalf("gap mark=%s", mark)
	}
	w.gap = w.gap.Add(time.Minute)
	now = now.Add(time.Minute)
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	if e.logs != 2 {
		t.Fatalf("expected gap and next window logs, got %d", e.logs)
	}
	if e.gapCount != 1 || e.gapValue != mark.Sub(now.Add(-11*time.Minute)).Seconds() {
		t.Fatalf("gap metric count=%d seconds=%v, want one %v-second increment", e.gapCount, e.gapValue, mark.Sub(now.Add(-11*time.Minute)).Seconds())
	}
}

type joinedGapWindow struct{ earlier, later time.Time }

func (*joinedGapWindow) Name() string                   { return "joined.gap" }
func (*joinedGapWindow) DefaultInterval() time.Duration { return time.Minute }
func (*joinedGapWindow) Lag() time.Duration             { return time.Minute }
func (w *joinedGapWindow) CollectWindow(context.Context, time.Time, time.Time, telemetry.Emitter) (time.Time, error) {
	return time.Time{}, errors.Join(&cfapi.RetentionGapError{Dataset: "first", Floor: w.earlier}, &cfapi.RetentionGapError{Dataset: "second", Floor: w.later})
}
func TestRetentionGapUsesLatestReportedFloor(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	w := &joinedGapWindow{earlier: now.Add(-6 * time.Minute), later: now.Add(-5 * time.Minute)}
	s := NewScheduler(nil, &recordingEmitter{}, store)
	s.Now = func() time.Time { return now }
	entry := Entry{Collector: w, Interval: time.Minute, InitialLookback: 10 * time.Minute}
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	mark, ok := store.Get(w.Name())
	want := w.later.Add(3 * time.Minute)
	if !ok || !mark.Equal(want) {
		t.Fatalf("checkpoint=%s, want latest floor plus margin %s", mark, want)
	}
}

type windowFake struct {
	calls [][2]time.Time
	fail  bool
}

func (*windowFake) Name() string                   { return "test.window" }
func (*windowFake) DefaultInterval() time.Duration { return time.Minute }
func (*windowFake) Lag() time.Duration             { return 0 }
func (w *windowFake) CollectWindow(_ context.Context, from, to time.Time, _ telemetry.Emitter) (time.Time, error) {
	w.calls = append(w.calls, [2]time.Time{from, to})
	if w.fail {
		return time.Time{}, errors.New("transient")
	}
	return to, nil
}
func TestWindowRestartBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoints.json")
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	entry := Entry{Collector: &windowFake{}, Interval: time.Minute, InitialLookback: 10 * time.Minute, MaxWindow: 5 * time.Minute}
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(nil, nil, store)
	s.Now = func() time.Time { return now }
	w := entry.Collector.(*windowFake)
	w.fail = true
	if err := s.RunOnce(context.Background(), entry); err == nil {
		t.Fatal("expected failure")
	}
	if mark, ok := store.Get(w.Name()); !ok || !mark.Equal(now.Add(-10*time.Minute)) {
		t.Fatalf("checkpoint=%s, want initial lower cursor", mark)
	}
	w.fail = false
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Checkpoints = reopened
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	if len(w.calls) != 3 {
		t.Fatalf("calls=%d", len(w.calls))
	}
	if !w.calls[1][1].Equal(w.calls[2][0]) {
		t.Fatalf("gap or overlap: first end=%v restart start=%v", w.calls[1][1], w.calls[2][0])
	}
}

func TestZeroLookbackStartsFromDurableNow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoints.json")
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	w := &windowFake{}
	entry := Entry{Collector: w, Interval: time.Minute, InitialLookback: 0, MaxWindow: time.Minute}
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(nil, nil, store)
	s.Now = func() time.Time { return now }
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	if len(w.calls) != 0 {
		t.Fatal("zero-lookback collector should not consume history")
	}
	reopened, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Checkpoints = reopened
	s.Now = func() time.Time { return now.Add(time.Minute) }
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	if len(w.calls) != 1 || !w.calls[0][0].Equal(now) || !w.calls[0][1].Equal(now.Add(time.Minute)) {
		t.Fatalf("restart window=%v", w.calls)
	}
}

func TestWindowCheckpointUsesGraphQLSecondPrecision(t *testing.T) {
	now := time.Date(2026, 9, 23, 12, 0, 0, 750000000, time.UTC)
	store, err := NewFileStore(filepath.Join(t.TempDir(), "checkpoints.json"))
	if err != nil {
		t.Fatal(err)
	}
	w := &windowFake{}
	s := NewScheduler(nil, nil, store)
	s.Now = func() time.Time { return now }
	entry := Entry{Collector: w, Interval: time.Minute, InitialLookback: time.Minute, MaxWindow: time.Minute}
	if err := s.RunOnce(context.Background(), entry); err != nil {
		t.Fatal(err)
	}
	if len(w.calls) != 1 || w.calls[0][0].Nanosecond() != 0 || w.calls[0][1].Nanosecond() != 0 {
		t.Fatalf("GraphQL cannot represent subsecond checkpoint: %v", w.calls)
	}
}
