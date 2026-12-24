package identity

import (
	"bytes"
	"fmt"
	"sort"
	"testing"
	"time"
)

func TestJoinWindowAndCounters(t *testing.T) {
	idx, err := New(10*time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	idx.Observe(Login{ClientIP: "192.0.2.1", Host: "Example.com", UserEmail: "a@example.com", RayID: "ray-a", At: at})
	for _, tc := range []struct {
		name, ip, host string
		at             time.Time
		want           Match
	}{
		{"before", "192.0.2.1", "example.com", at.Add(-time.Second), Match{}},
		{"wrong host", "192.0.2.1", "other.example.com", at.Add(time.Minute), Match{}},
		{"wrong ip", "192.0.2.2", "example.com", at.Add(time.Minute), Match{}},
		{"match", "192.0.2.1", "example.com", at.Add(10 * time.Minute), Match{UserEmail: "a@example.com", LoginRayID: "ray-a", Inferred: true}},
		{"outside", "192.0.2.1", "example.com", at.Add(10*time.Minute + time.Second), Match{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := idx.Lookup(tc.ip, tc.host, tc.at); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := idx.Stats(); got != (Stats{Matched: 1, Unmatched: 4}) {
		t.Fatalf("stats: %+v", got)
	}
}

func TestAmbiguityAndRepeatUser(t *testing.T) {
	idx, _ := New(time.Hour, 10)
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, login := range []Login{
		{ClientIP: "192.0.2.1", Host: "example.com", UserEmail: "a@example.com", RayID: "old", At: at},
		{ClientIP: "192.0.2.1", Host: "example.com", UserEmail: "A@example.com", RayID: "new", At: at.Add(time.Minute)},
	} {
		idx.Observe(login)
	}
	if got := idx.Lookup("192.0.2.1", "example.com", at.Add(2*time.Minute)); got != (Match{UserEmail: "A@example.com", LoginRayID: "new", Inferred: true}) {
		t.Fatalf("repeat user: %+v", got)
	}
	idx.Observe(Login{ClientIP: "192.0.2.1", Host: "example.com", UserEmail: "b@example.com", RayID: "other", At: at.Add(3 * time.Minute)})
	if got := idx.Lookup("192.0.2.1", "example.com", at.Add(4*time.Minute)); got != (Match{Ambiguous: true}) {
		t.Fatalf("ambiguity: %+v", got)
	}
	if got := idx.Stats(); got != (Stats{Matched: 1, Ambiguous: 1}) {
		t.Fatalf("stats: %+v", got)
	}
}

func TestEvictionAndCandidateCap(t *testing.T) {
	idx, _ := New(10*time.Minute, 2)
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		idx.Observe(Login{ClientIP: ip, Host: "example.com", UserEmail: "a@example.com", At: at.Add(time.Duration(i) * time.Minute)})
	}
	if got := idx.Len(); got != 2 {
		t.Fatalf("cap retained %d", got)
	}
	if got := idx.Lookup("192.0.2.1", "example.com", at.Add(3*time.Minute)); got != (Match{}) {
		t.Fatalf("oldest survived cap: %+v", got)
	}
	idx.Lookup("192.0.2.3", "example.com", at.Add(20*time.Minute))
	if got := idx.Len(); got != 0 {
		t.Fatalf("expired retained %d", got)
	}
}

func TestRejectInvalidConfig(t *testing.T) {
	if _, err := New(0, 10); err == nil {
		t.Fatal("zero window accepted")
	}
	if _, err := New(time.Minute, 0); err == nil {
		t.Fatal("zero capacity accepted")
	}
}

func TestPruneExpiresQuietIndex(t *testing.T) {
	idx, err := NewWithRetention(10*time.Minute, time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	idx.Observe(Login{ClientIP: "192.0.2.1", Host: "example.com", UserEmail: "user@example.com", At: at})
	idx.Prune(at.Add(time.Hour + time.Second))
	if idx.Len() != 0 {
		t.Fatal("quiet index retained expired identity")
	}
}

func TestObserveDeduplicatesCompleteRowIdentity(t *testing.T) {
	at := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		mutate func(*Login)
	}{
		{"different IP", func(login *Login) { login.ClientIP = "192.0.2.2" }},
		{"different host", func(login *Login) { login.Host = "other.example.com" }},
		{"different email", func(login *Login) { login.UserEmail = "b@example.com" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx, err := New(10*time.Minute, 10)
			if err != nil {
				t.Fatal(err)
			}
			first := Login{ClientIP: "192.0.2.1", Host: "example.com", UserEmail: "a@example.com", RayID: "same-ray", At: at}
			distinct := first
			tc.mutate(&distinct)
			idx.Observe(first)
			idx.Observe(first)
			idx.Observe(distinct)
			if got := idx.Len(); got != 2 {
				t.Fatalf("candidate count = %d, want duplicate collapsed and distinct row retained", got)
			}
			firstMatch := idx.Lookup(first.ClientIP, first.Host, at)
			distinctMatch := idx.Lookup(distinct.ClientIP, distinct.Host, at)
			if tc.name == "different email" {
				if firstMatch != (Match{Ambiguous: true}) || distinctMatch != (Match{Ambiguous: true}) {
					t.Fatalf("same-key distinct identities: first=%+v distinct=%+v, want both ambiguous", firstMatch, distinctMatch)
				}
				return
			}
			want := Match{UserEmail: "a@example.com", LoginRayID: "same-ray", Inferred: true}
			if firstMatch != want || distinctMatch != want {
				t.Fatalf("first=%+v distinct=%+v, want independently matchable rows %+v", firstMatch, distinctMatch, want)
			}
		})
	}
}

func TestCapacityEvictionBoundsReplayMetadata(t *testing.T) {
	idx, err := NewWithRetention(10*time.Minute, time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	evicted := Login{ClientIP: "192.0.2.1", Host: "example.com", UserEmail: "a@example.com", RayID: "ray-a", At: at}
	retained := Login{ClientIP: "192.0.2.2", Host: "example.com", UserEmail: "b@example.com", RayID: "ray-b", At: at.Add(time.Minute)}
	idx.Observe(evicted)
	idx.Observe(retained)
	if idx.Len() != 1 {
		t.Fatalf("candidate count after cap = %d, want 1", idx.Len())
	}
	idx.Observe(evicted)
	if idx.Len() != 1 {
		t.Fatalf("replaying an evicted row changed candidate count to %d, want 1", idx.Len())
	}
	if got := idx.Lookup(evicted.ClientIP, evicted.Host, retained.At); got != (Match{}) {
		t.Fatalf("capacity-evicted row was reinserted: %+v", got)
	}
	if got := idx.Lookup(retained.ClientIP, retained.Host, retained.At); got != (Match{UserEmail: retained.UserEmail, LoginRayID: retained.RayID, Inferred: true}) {
		t.Fatalf("retained row lookup = %+v", got)
	}
	for i := 0; i < 10; i++ {
		newer := retained
		newer.At = at.Add(time.Duration(i+2) * time.Minute)
		idx.Observe(newer)
	}
	if len(idx.seenRows) > idx.maxSeen || idx.seenOldest.Len() > idx.maxSeen {
		t.Fatalf("replay metadata grew beyond cap %d: map=%d heap=%d", idx.maxSeen, len(idx.seenRows), idx.seenOldest.Len())
	}
	if idx.Len() != 1 {
		t.Fatalf("candidate count after repeated capacity eviction = %d, want 1", idx.Len())
	}
	idx.Prune(at.Add(72 * time.Minute))
	if len(idx.seenRows) != 0 || idx.seenOldest.Len() != 0 {
		t.Fatalf("expired replay metadata retained %d row keys and %d expiry entries", len(idx.seenRows), idx.seenOldest.Len())
	}
}

func TestSameTimestampOverflowReplayKeepsDeterministicCandidates(t *testing.T) {
	idx, err := NewWithRetention(10*time.Minute, time.Hour, 2)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	rows := make([]Login, idx.maxSeen+1)
	for i := range rows {
		rows[i] = Login{
			ClientIP: fmt.Sprintf("192.0.2.%d", i+1),
			Host:     "example.com", UserEmail: "user@example.com",
			RayID: fmt.Sprintf("ray-%d", i), At: at,
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		left, right := idx.fingerprint(rows[i]), idx.fingerprint(rows[j])
		return bytes.Compare(left[:], right[:]) < 0
	})
	for _, row := range rows {
		idx.Observe(row)
	}
	want := rows[len(rows)-idx.maxCandidates:]
	for _, row := range want {
		if got := idx.Lookup(row.ClientIP, row.Host, at); got != (Match{UserEmail: row.UserEmail, LoginRayID: row.RayID, Inferred: true}) {
			t.Fatalf("retained distinct row %s: got %+v", row.RayID, got)
		}
	}
	idx.Observe(rows[0]) // The first fingerprint has fallen outside the bounded seen set.
	if got := idx.Lookup(rows[0].ClientIP, rows[0].Host, at); got != (Match{}) {
		t.Fatalf("overflow replay inserted an out-ranked row: %+v", got)
	}
	for _, row := range want {
		if got := idx.Lookup(row.ClientIP, row.Host, at); got.LoginRayID != row.RayID {
			t.Fatalf("overflow replay displaced %s: %+v", row.RayID, got)
		}
	}
	if idx.Len() != idx.maxCandidates || len(idx.seenRows) > idx.maxSeen || idx.seenOldest.Len() > idx.maxSeen {
		t.Fatalf("bounds: candidates=%d, fingerprints=%d, expiry entries=%d", idx.Len(), len(idx.seenRows), idx.seenOldest.Len())
	}
}

func TestLookupScansOnlyMatchWindowBuckets(t *testing.T) {
	const (
		window    = 10 * time.Minute
		retention = 23 * time.Hour
	)
	base := time.Date(2026, 9, 23, 0, 0, 0, 0, time.UTC)
	lookupAt := base.Add(retention)

	populate23h := func(t *testing.T) *MemoryIndex {
		t.Helper()
		idx, err := NewWithRetention(window, retention, 5000)
		if err != nil {
			t.Fatal(err)
		}
		// Fill 23h of minute buckets outside the [22:50, 23:00] match window.
		for m := 0; m < 1370; m++ {
			ts := base.Add(time.Duration(m) * time.Minute)
			idx.Observe(Login{
				ClientIP:  "192.0.2.10",
				Host:      "app.internal",
				UserEmail: "historical-user",
				RayID:     fmt.Sprintf("ray-old-%d", m),
				At:        ts,
			})
		}
		// Observe a future-bucket candidate as well to exercise upper-bucket bounds.
		idx.Observe(Login{
			ClientIP:  "192.0.2.10",
			Host:      "app.internal",
			UserEmail: "future-bucket-user",
			RayID:     "ray-next-bucket",
			At:        lookupAt.Add(time.Minute),
		})
		return idx
	}

	t.Run("matching parity and 23h expiry", func(t *testing.T) {
		idx := populate23h(t)

		// Out-of-window same-key candidates just outside both ends must not match or cause ambiguity.
		idx.Observe(Login{ClientIP: "192.0.2.10", Host: "app.internal", UserEmail: "just-before", RayID: "ray-just-before", At: lookupAt.Add(-window - time.Second)})
		idx.Observe(Login{ClientIP: "192.0.2.10", Host: "app.internal", UserEmail: "just-after", RayID: "ray-just-after", At: lookupAt.Add(time.Second)})

		// In-window candidates across multiple buckets for the same user pick the latest rank.
		idx.Observe(Login{ClientIP: "192.0.2.10", Host: "app.internal", UserEmail: "user-a", RayID: "ray-lower", At: lookupAt.Add(-window)})
		idx.Observe(Login{ClientIP: "192.0.2.10", Host: "app.internal", UserEmail: "user-a", RayID: "ray-mid", At: lookupAt.Add(-5 * time.Minute)})
		idx.Observe(Login{ClientIP: "192.0.2.10", Host: "app.internal", UserEmail: "USER-A", RayID: "ray-upper", At: lookupAt})

		// Exact lower-boundary hit and 1s miss on dedicated keys.
		idx.Observe(Login{ClientIP: "192.0.2.11", Host: "app.internal", UserEmail: "user-b", RayID: "ray-b", At: lookupAt.Add(-window)})
		idx.Observe(Login{ClientIP: "192.0.2.12", Host: "app.internal", UserEmail: "user-c", RayID: "ray-c", At: lookupAt.Add(-window - time.Second)})

		// Mid-minute boundary check (bucket-aligned vs sub-minute offset).
		midAt := lookupAt.Add(30 * time.Second)
		idx.Observe(Login{ClientIP: "192.0.2.14", Host: "app.internal", UserEmail: "user-mid", RayID: "ray-mid-hit", At: midAt.Add(-window)})
		idx.Observe(Login{ClientIP: "192.0.2.15", Host: "app.internal", UserEmail: "user-mid-miss", RayID: "ray-mid-miss", At: midAt.Add(-window - time.Second)})

		// Ambiguity within window.
		idx.Observe(Login{ClientIP: "192.0.2.13", Host: "app.internal", UserEmail: "user-d1", RayID: "ray-d1", At: lookupAt.Add(-window)})
		idx.Observe(Login{ClientIP: "192.0.2.13", Host: "app.internal", UserEmail: "user-d2", RayID: "ray-d2", At: lookupAt})

		if got := idx.Lookup("192.0.2.10", "app.internal", lookupAt); got != (Match{UserEmail: "USER-A", LoginRayID: "ray-upper", Inferred: true}) {
			t.Fatalf("in-window match = %+v, want ray-upper", got)
		}
		if got := idx.Lookup("192.0.2.11", "app.internal", lookupAt); got != (Match{UserEmail: "user-b", LoginRayID: "ray-b", Inferred: true}) {
			t.Fatalf("lower-boundary hit = %+v, want ray-b", got)
		}
		if got := idx.Lookup("192.0.2.12", "app.internal", lookupAt); got != (Match{}) {
			t.Fatalf("lower-boundary miss = %+v, want empty", got)
		}
		if got := idx.Lookup("192.0.2.13", "app.internal", lookupAt); got != (Match{Ambiguous: true}) {
			t.Fatalf("ambiguity = %+v, want ambiguous", got)
		}
		if got := idx.Lookup("192.0.2.99", "app.internal", lookupAt); got != (Match{}) {
			t.Fatalf("unknown key = %+v, want empty", got)
		}
		if got := idx.Lookup("192.0.2.14", "app.internal", midAt); got != (Match{UserEmail: "user-mid", LoginRayID: "ray-mid-hit", Inferred: true}) {
			t.Fatalf("mid-minute boundary hit = %+v, want ray-mid-hit", got)
		}
		if got := idx.Lookup("192.0.2.15", "app.internal", midAt); got != (Match{}) {
			t.Fatalf("mid-minute boundary miss = %+v, want empty", got)
		}
		if got := idx.Stats(); got != (Stats{Matched: 3, Unmatched: 3, Ambiguous: 1}) {
			t.Fatalf("stats = %+v, want {Matched:3 Unmatched:3 Ambiguous:1}", got)
		}

		// Advancing past retention via Lookup must still expire all retained buckets.
		idx.Lookup("192.0.2.10", "app.internal", lookupAt.Add(retention+2*time.Minute))
		if idx.Len() != 0 || len(idx.byMinute) != 0 || len(idx.seenRows) != 0 || idx.seenOldest.Len() != 0 {
			t.Fatalf("retention expiry leaked state: len=%d buckets=%d seen=%d seenHeap=%d", idx.Len(), len(idx.byMinute), len(idx.seenRows), idx.seenOldest.Len())
		}
	})

	t.Run("out-of-window buckets are not visited", func(t *testing.T) {
		idx := populate23h(t)
		decoyKey := normalizedKey("192.0.2.50", "decoy.internal")
		idx.Observe(Login{ClientIP: "192.0.2.50", Host: "decoy.internal", UserEmail: "real-user", RayID: "ray-real", At: lookupAt})

		// Plant decoy candidates in retained buckets outside [lookupAt-window, lookupAt].
		// A full-map scan visits them and observes ambiguity; bounded lookup never reads those buckets.
		outOfWindowBuckets := []int64{
			base.Unix() / 60,                    // 23h earlier
			lookupAt.Add(-window).Unix()/60 - 1, // 1 minute before match window
			lookupAt.Unix()/60 + 1,              // 1 minute after lookupAt
		}
		idx.mu.Lock()
		for i, bucket := range outOfWindowBuckets {
			if idx.byMinute[bucket] == nil {
				idx.byMinute[bucket] = make(map[key]map[*candidate]struct{})
			}
			if idx.byMinute[bucket][decoyKey] == nil {
				idx.byMinute[bucket][decoyKey] = make(map[*candidate]struct{})
			}
			idx.byMinute[bucket][decoyKey][&candidate{
				login: Login{
					ClientIP:  "192.0.2.50",
					Host:      "decoy.internal",
					UserEmail: fmt.Sprintf("decoy-user-%d", i),
					RayID:     fmt.Sprintf("ray-decoy-%d", i),
					At:        lookupAt,
				},
				key:    decoyKey,
				bucket: bucket,
			}] = struct{}{}
		}
		idx.mu.Unlock()

		want := Match{UserEmail: "real-user", LoginRayID: "ray-real", Inferred: true}
		if got := idx.Lookup("192.0.2.50", "decoy.internal", lookupAt); got != want {
			t.Fatalf("Lookup visited out-of-window bucket(s): got %+v, want %+v", got, want)
		}
	})
}
