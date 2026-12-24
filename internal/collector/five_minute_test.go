package collector

import (
	"testing"
	"time"
)

func TestFiveMinuteLagAt(t *testing.T) {
	now := time.Date(2026, 9, 25, 12, 13, 45, 0, time.UTC)
	if got := FiveMinuteLagAt(now, 10*time.Minute); got != 13*time.Minute+45*time.Second {
		t.Fatalf("FiveMinuteLagAt = %s, want 13m45s", got)
	}
}

func TestCompleteFiveMinuteWindow(t *testing.T) {
	base := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	from, to, err := CompleteFiveMinuteWindow(base.Add(30*time.Second), base.Add(10*time.Minute+30*time.Second))
	if err != nil {
		t.Fatalf("CompleteFiveMinuteWindow error = %v", err)
	}
	if !from.Equal(base.Add(5*time.Minute)) || !to.Equal(base.Add(10*time.Minute)) {
		t.Fatalf("aligned window = [%s, %s), want [12:05, 12:10)", from, to)
	}

	// Already-aligned boundaries stay intact.
	from, to, err = CompleteFiveMinuteWindow(base, base.Add(5*time.Minute))
	if err != nil || !from.Equal(base) || !to.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("aligned exact window = [%s, %s), err=%v", from, to, err)
	}

	// No complete five-minute bucket inside [12:02, 12:09).
	if _, _, err := CompleteFiveMinuteWindow(base.Add(2*time.Minute), base.Add(9*time.Minute)); err == nil {
		t.Fatal("expected error when no complete bucket fits")
	}
}

func TestFiveMinuteRowBucketAndWindowCheck(t *testing.T) {
	base := time.Date(2026, 9, 25, 12, 5, 0, 0, time.UTC)
	alignedRow := map[string]any{"dimensions": map[string]any{"datetimeFiveMinutes": base.Format(time.RFC3339)}}
	unalignedRow := map[string]any{"dimensions": map[string]any{"datetimeFiveMinutes": base.Add(time.Minute)}}

	got, err := FiveMinuteRowBucket(alignedRow)
	if err != nil || !got.Equal(base) {
		t.Fatalf("FiveMinuteRowBucket(aligned) = %s, %v", got, err)
	}
	if got, err := AlignedFiveMinuteRowBucket(alignedRow); err != nil || !got.Equal(base) {
		t.Fatalf("AlignedFiveMinuteRowBucket(aligned) = %s, %v", got, err)
	}
	if _, err := FiveMinuteRowBucket(unalignedRow); err != nil {
		t.Fatalf("FiveMinuteRowBucket(unaligned) unexpected error = %v", err)
	}
	if _, err := AlignedFiveMinuteRowBucket(unalignedRow); err == nil {
		t.Fatal("AlignedFiveMinuteRowBucket accepted unaligned timestamp")
	}

	if !InFiveMinuteWindow(base, base, base.Add(5*time.Minute)) {
		t.Fatal("InFiveMinuteWindow rejected exact bucket")
	}
	if InFiveMinuteWindow(base.Add(2*time.Minute), base, base.Add(5*time.Minute)) {
		t.Fatal("InFiveMinuteWindow accepted bucket extending past end")
	}
	if InFiveMinuteWindow(base.Add(-5*time.Minute), base, base.Add(5*time.Minute)) {
		t.Fatal("InFiveMinuteWindow accepted bucket before window")
	}
}
