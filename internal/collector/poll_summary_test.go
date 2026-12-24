package collector

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/telemetry"
)

func TestRunOnceReportsCanceledPoll(t *testing.T) {
	s := NewScheduler(NewRegistry(), nil, nil)
	var got telemetry.PollSummary
	calls := 0
	s.OnRun = func(ctx context.Context, _ string) (context.Context, func(telemetry.PollSummary)) {
		return ctx, func(v telemetry.PollSummary) { got = v; calls++ }
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := s.RunOnce(ctx, Entry{Collector: &summaryWindow{}})
	if err == nil || calls != 1 || got.Outcome != "canceled" || got.CommittedWindows != 0 {
		t.Fatalf("err=%v calls=%d summary=%+v", err, calls, got)
	}
}

type summaryWindow struct{}

func (*summaryWindow) Name() string                   { return "fixture" }
func (*summaryWindow) DefaultInterval() time.Duration { return time.Minute }
func (*summaryWindow) Lag() time.Duration             { return 0 }
func (*summaryWindow) CollectWindow(context.Context, time.Time, time.Time, telemetry.Emitter) (time.Time, error) {
	panic("canceled poll collected")
}

func TestPollSummaryCountsOnlyCheckpointedDelivery(t *testing.T) {
	for _, fail := range []bool{false, true} {
		store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		s := NewScheduler(nil, &recordingEmitter{}, store)
		var summary telemetry.PollSummary
		s.OnRun = func(ctx context.Context, _ string) (context.Context, func(telemetry.PollSummary)) {
			return ctx, func(v telemetry.PollSummary) { summary = v }
		}
		if fail {
			s.Flusher = &stubFlusher{err: errors.New("fixture export error")}
		}
		err = s.RunOnce(context.Background(), Entry{Collector: &emitWindow{name: "fixture", n: 2}, InitialLookback: time.Minute})
		if fail {
			if err == nil || summary.CommittedLogs != 0 || summary.CommittedWindows != 0 || summary.Outcome != "error" {
				t.Fatalf("failed delivery counted: %+v err=%v", summary, err)
			}
		} else {
			if err != nil || summary.CommittedLogs != 2 || summary.CommittedWindows != 1 || summary.Outcome != "success" {
				t.Fatalf("delivered counts: %+v err=%v", summary, err)
			}
		}
	}
}

func TestPollPhasesIncludeCommitLockWaitAndPanic(t *testing.T) {
	// Issue #534 separated pre-fetch runtime state from commitMu, so a
	// collector panicking during collection does not wait on commitMu, while a
	// collector entering delivery records its commit-lock wait even if commit
	// panics.
	t.Run("collect_panic_skips_commit_lock", func(t *testing.T) {
		store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Set("fixture", time.Now().Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		s := NewScheduler(nil, &recordingEmitter{}, store)
		var summary telemetry.PollSummary
		s.OnRun = func(ctx context.Context, _ string) (context.Context, func(telemetry.PollSummary)) {
			return ctx, func(v telemetry.PollSummary) { summary = v }
		}
		commitMu.Lock()
		defer commitMu.Unlock()
		err = s.RunOnce(context.Background(), Entry{Collector: &panicSummaryWindow{}})
		if err == nil || summary.Outcome != "error" || summary.CollectSeconds < 0.01 || summary.CommitLockSeconds != 0 {
			t.Fatalf("collect panic phases: %+v err=%v", summary, err)
		}
	})

	t.Run("commit_lock_wait_preserved_across_panic", func(t *testing.T) {
		store, err := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Set("fixture", time.Now().Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		collected := make(chan struct{})
		s := NewScheduler(nil, &recordingEmitter{}, store)
		s.Flusher = &panicFlusher{}
		var summary telemetry.PollSummary
		s.OnRun = func(ctx context.Context, _ string) (context.Context, func(telemetry.PollSummary)) {
			return ctx, func(v telemetry.PollSummary) { summary = v }
		}
		// Hold commitMu for 30ms from the end of collection, the last step
		// before acquiring commitMu for delivery.
		commitMu.Lock()
		released := make(chan struct{})
		go func() { <-collected; time.Sleep(30 * time.Millisecond); commitMu.Unlock(); close(released) }()
		err = s.RunOnce(context.Background(), Entry{Collector: &signalingSummaryWindow{collected: collected}})
		<-released
		if err == nil || summary.Outcome != "error" || summary.CollectSeconds < 0.01 || summary.CommitLockSeconds < 0.02 {
			t.Fatalf("commit panic phases lost: %+v err=%v", summary, err)
		}
	})
}

type panicSummaryWindow struct{ summaryWindow }

func (*panicSummaryWindow) CollectWindow(context.Context, time.Time, time.Time, telemetry.Emitter) (time.Time, error) {
	time.Sleep(10 * time.Millisecond)
	panic("fixture")
}

type signalingSummaryWindow struct {
	summaryWindow
	once      sync.Once
	collected chan struct{}
}

func (w *signalingSummaryWindow) CollectWindow(ctx context.Context, from, to time.Time, e telemetry.Emitter) (time.Time, error) {
	time.Sleep(10 * time.Millisecond)
	if err := e.LogEvent(ctx, "test.event", "x", from, 0); err != nil {
		return from, err
	}
	w.once.Do(func() { close(w.collected) })
	return to, nil
}

type panicFlusher struct{}

func (*panicFlusher) BeginCommit() uint64 { return 0 }
func (*panicFlusher) FlushCommit(context.Context, uint64) error {
	panic("fixture commit panic")
}
