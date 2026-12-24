package loadbalancers_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/config"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const (
	regionHealthMetric = "cloudflare.loadbalancers.pool.region.health"
	rttMetric          = "cloudflare.loadbalancers.pool.rtt"
)

var allLBFields = []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedPoolHealthy", "dimensions_selectedPoolHealthChecksEnabled", "dimensions_selectedPoolAvgRttMs", "dimensions_selectedOriginName"}

// series returns one metric's gauge points keyed "pool|region|origin" (empty parts when absent).
func series(t *testing.T, r *sdkmetric.ManualReader, name string) map[string]float64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name != name {
				continue
			}
			g, ok := m.Data.(metricdata.Gauge[float64])
			if !ok {
				t.Fatalf("%s must be a snapshot gauge", name)
			}
			for _, p := range g.DataPoints {
				key := ""
				for _, a := range []string{"cloudflare.loadbalancers.pool.name", "cloudflare.loadbalancers.region", "cloudflare.loadbalancers.origin.name"} {
					v, _ := p.Attributes.Value(attribute.Key(a))
					key += v.AsString() + "|"
				}
				got[strings.TrimRight(key, "|")] = p.Value
			}
		}
	}
	return got
}

func lbRow(count float64, dims map[string]any) map[string]any {
	return map[string]any{"count": count, "dimensions": dims}
}

func regionalFixture(t *testing.T) *trafficFixture {
	f := newTrafficFixture(t)
	f.fields = allLBFields
	f.settings = map[string]any{"maxNumberOfFields": 7}
	f.data = []any{
		lbRow(10, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 1, "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": 40}),
		lbRow(30, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 1, "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": 80}),
		lbRow(5, map[string]any{"selectedPoolName": "alpha", "region": "ENAM", "selectedPoolHealthy": 0, "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": 120}),
		// Health checks disabled: healthy=0 must read as unknown, not unhealthy, and the
		// monitor-measured RTT is 0 because nothing was measured: it must not count either.
		lbRow(7, map[string]any{"selectedPoolName": "beta", "region": "WEU", "selectedPoolHealthy": 0, "selectedPoolHealthChecksEnabled": 0, "selectedPoolAvgRttMs": 0}),
		lbRow(100, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 0, "selectedPoolHealthChecksEnabled": 0, "selectedPoolAvgRttMs": 0}),
	}
	return f
}

func TestRegionHealthAndRTTFromGroups(t *testing.T) {
	f := regionalFixture(t)
	c, e, r := setupAPI(t, f.serve, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"region", "selectedPoolHealthy", "selectedPoolHealthChecksEnabled", "selectedPoolAvgRttMs"} {
		if !strings.Contains(f.dataQueries[0], field) {
			t.Errorf("advertised field %s not selected: %s", field, f.dataQueries[0])
		}
	}
	if strings.Contains(f.dataQueries[0], "selectedOriginName") {
		t.Error("origin name selected without opt-in")
	}
	health := series(t, r, regionHealthMetric)
	if len(health) != 2 || health["alpha|WEU"] != 1 || health["alpha|ENAM"] != 0 {
		t.Fatalf("region health wrong (disabled checks must be omitted): %v", health)
	}
	rtt := series(t, r, rttMetric)
	// Request-weighted mean: (10*40+30*80)/40 = 70. beta has no RTT: omitted.
	if len(rtt) != 2 || rtt["alpha|WEU"] != 70 || rtt["alpha|ENAM"] != 120 {
		t.Fatalf("rtt wrong: %v", rtt)
	}
	// Requests stay one series per pool, summed across the extra dimensions.
	if got := requestPoints(t, r); got["alpha"] != 145 || got["beta"] != 7 || len(got) != 2 {
		t.Fatalf("requests must stay per pool: %v", got)
	}
}

func TestRegionHealthMinimumAcrossRows(t *testing.T) {
	f := regionalFixture(t)
	f.data = []any{
		lbRow(10, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 1, "selectedPoolHealthChecksEnabled": 1}),
		lbRow(1, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 0, "selectedPoolHealthChecksEnabled": 1}),
	}
	c, e, r := setupAPI(t, f.serve, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	if h := series(t, r, regionHealthMetric); len(h) != 1 || h["alpha|WEU"] != 0 {
		t.Fatalf("any unhealthy row in the window must win: %v", h)
	}
	if len(series(t, r, rttMetric)) != 0 {
		t.Fatal("missing RTT fabricated")
	}
}

func TestPartialFieldSetDegrades(t *testing.T) {
	cases := []struct {
		name       string
		fields     []string
		maxFields  int
		wantQuery  []string
		denyQuery  []string
		wantHealth bool
		wantRTT    bool
	}{
		{"no-health-checks-field", []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedPoolHealthy", "dimensions_selectedPoolAvgRttMs"}, 7, []string{"region", "selectedPoolAvgRttMs"}, []string{"selectedPoolHealthy", "selectedPoolHealthChecksEnabled"}, false, true},
		{"no-rtt", []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedPoolHealthy", "dimensions_selectedPoolHealthChecksEnabled"}, 7, []string{"region", "selectedPoolHealthy", "selectedPoolHealthChecksEnabled"}, []string{"selectedPoolAvgRttMs"}, true, false},
		// Region alone adds nothing: it is skipped, and the RTT group takes the slot.
		{"field-budget", allLBFields, 3, []string{"selectedPoolAvgRttMs"}, []string{"region", "selectedPoolHealthy"}, false, true},
		{"region-alone", []string{"count", "dimensions_selectedPoolName", "dimensions_region"}, 7, nil, []string{"region"}, false, false},
		{"base-only", []string{"count", "dimensions_selectedPoolName"}, 2, nil, []string{"region", "selectedPoolHealthy", "selectedPoolAvgRttMs"}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := regionalFixture(t)
			f.fields = tc.fields
			f.settings = map[string]any{"maxNumberOfFields": tc.maxFields}
			c, e, r := setupAPI(t, f.serve, time.Minute, 500)
			if err := run(c, e); err != nil {
				t.Fatal(err)
			}
			q := f.dataQueries[0]
			for _, w := range tc.wantQuery {
				if !strings.Contains(q, w) {
					t.Errorf("%s missing from %s", w, q)
				}
			}
			for _, d := range tc.denyQuery {
				if strings.Contains(q, d) {
					t.Errorf("unadvertised or over-budget %s selected: %s", d, q)
				}
			}
			if got := len(series(t, r, regionHealthMetric)) > 0; got != tc.wantHealth {
				t.Errorf("health present=%v want %v", got, tc.wantHealth)
			}
			if got := len(series(t, r, rttMetric)) > 0; got != tc.wantRTT {
				t.Errorf("rtt present=%v want %v", got, tc.wantRTT)
			}
			if got := requestPoints(t, r); got["alpha"] != 145 || got["beta"] != 7 {
				t.Errorf("requests broken by partial field set: %v", got)
			}
		})
	}
}

func TestRegionalFallsBackWhenExtendedQuerySaturates(t *testing.T) {
	f := regionalFixture(t)
	f.dataFn = func(q string) []any {
		if strings.Contains(q, "region") {
			var rows []any
			for i := 0; i < 100; i++ {
				rows = append(rows, lbRow(1, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 1, "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": i}))
			}
			return rows
		}
		return []any{lbRow(4, map[string]any{"selectedPoolName": "alpha"})}
	}
	c, e, r := setupAPI(t, f.serve, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatalf("requests must keep working: %v", err)
	}
	if f.queries != 2 {
		t.Fatalf("expected extended then base query, got %d", f.queries)
	}
	if got := requestPoints(t, r); len(got) != 1 || got["alpha"] != 4 {
		t.Fatalf("base fallback requests wrong: %v", got)
	}
	if len(series(t, r, regionHealthMetric))+len(series(t, r, rttMetric)) != 0 {
		t.Fatal("saturated extended rows exported partial regional values")
	}
}

func TestRegionalSeriesShareCapWithOtherBucket(t *testing.T) {
	f := regionalFixture(t)
	f.data = nil
	for i := 0; i < 6; i++ {
		f.data = append(f.data, lbRow(1, map[string]any{"selectedPoolName": "alpha", "region": fmt.Sprintf("R%d", i), "selectedPoolHealthy": i % 2, "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": 10 * (i + 1)}))
	}
	// Two pool-health slots are used (alpha, beta flags); 4 left for requests (1) and regional.
	c, e, r := setupAPI(t, f.serve, time.Minute, 7)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	health, rtt := series(t, r, regionHealthMetric), series(t, r, rttMetric)
	if len(health) > 3 || len(rtt) > 3 || len(health) == 0 || len(rtt) == 0 {
		t.Fatalf("regional series ignored the shared cap: health=%v rtt=%v", health, rtt)
	}
	if h, ok := health["other|other"]; !ok || h != 0 {
		t.Fatalf("overflow health must be the minimum in other: %v", health)
	}
	if _, ok := rtt["other|other"]; !ok {
		t.Fatalf("overflow rtt missing other: %v", rtt)
	}
}

func originFixture(t *testing.T) *trafficFixture {
	f := regionalFixture(t)
	f.data = []any{
		lbRow(50, map[string]any{"selectedPoolName": "alpha", "selectedOriginName": "o-big"}),
		lbRow(20, map[string]any{"selectedPoolName": "alpha", "selectedOriginName": "o-mid"}),
		lbRow(3, map[string]any{"selectedPoolName": "alpha", "selectedOriginName": "o-small"}),
		lbRow(2, map[string]any{"selectedPoolName": "beta", "selectedOriginName": "o-tiny"}),
		lbRow(1, map[string]any{"selectedPoolName": "beta"}),
	}
	return f
}

func TestOriginNameIsOptInCappedWithOther(t *testing.T) {
	// Off by default: no selection, one attribute only.
	f := originFixture(t)
	c, e, r := setupAPI(t, f.serve, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.dataQueries[0], "selectedOriginName") {
		t.Fatal("origin name selected while the opt-in is off")
	}
	if got := series(t, r, requestMetric); len(got) != 2 || got["alpha"] != 73 || got["beta"] != 3 {
		t.Fatalf("default-off requests must stay per pool: %v", got)
	}
	// On with a cap of 3: two named origins plus other (small, tiny and the missing name).
	f = originFixture(t)
	c, e, r = setupAPIWith(t, f.serve, time.Minute, 500, func(cfg *config.Config) {
		cfg.LoadBalancers = config.LoadBalancersConfig{OriginNames: true, MaxOriginSeries: 3}
	})
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.dataQueries[0], "selectedOriginName") {
		t.Fatal("opt-in did not select the origin name")
	}
	got := series(t, r, requestMetric)
	want := map[string]float64{"alpha||o-big": 50, "alpha||o-mid": 20, "alpha||other": 3, "beta||other": 3}
	if len(got) != len(want) {
		t.Fatalf("origin series = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("origin series = %v, want %v", got, want)
		}
	}
	// Origin never labels the regional health or RTT gauges.
	for k := range series(t, r, rttMetric) {
		if strings.Count(k, "|") > 1 {
			t.Fatalf("origin leaked into rtt: %q", k)
		}
	}
}

func TestOriginOptInGatesRegionOnRegionalValueGroups(t *testing.T) {
	cases := []struct {
		name       string
		fields     []string
		maxFields  int
		wantQuery  []string
		denyQuery  []string
		wantHealth bool
		wantRTT    bool
	}{
		{
			name:      "origin-only-no-region",
			fields:    []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedOriginName"},
			maxFields: 4,
			wantQuery: []string{"selectedOriginName"},
			denyQuery: []string{"region"},
		},
		{
			name:       "budget-fits-health-without-region",
			fields:     []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedPoolHealthy", "dimensions_selectedPoolHealthChecksEnabled", "dimensions_selectedOriginName"},
			maxFields:  4,
			wantQuery:  []string{"selectedPoolHealthy", "selectedPoolHealthChecksEnabled"},
			denyQuery:  []string{"region", "selectedOriginName"},
			wantHealth: true,
		},
		{
			name:       "health-pair-and-origin-select-region",
			fields:     []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedPoolHealthy", "dimensions_selectedPoolHealthChecksEnabled", "dimensions_selectedOriginName"},
			maxFields:  6,
			wantQuery:  []string{"region", "selectedPoolHealthy", "selectedPoolHealthChecksEnabled", "selectedOriginName"},
			wantHealth: true,
		},
		{
			name:      "rtt-and-origin-budget-selects-region-and-rtt",
			fields:    allLBFields,
			maxFields: 4,
			wantQuery: []string{"region", "selectedPoolAvgRttMs"},
			denyQuery: []string{"selectedPoolHealthy", "selectedOriginName"},
			wantRTT:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := regionalFixture(t)
			f.fields = tc.fields
			f.settings = map[string]any{"maxNumberOfFields": tc.maxFields}
			f.data = []any{
				lbRow(10, map[string]any{"selectedPoolName": "alpha", "region": "WEU", "selectedPoolHealthy": 1, "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": 40, "selectedOriginName": "o-big"}),
			}
			c, e, r := setupAPIWith(t, f.serve, time.Minute, 500, func(cfg *config.Config) {
				cfg.LoadBalancers = config.LoadBalancersConfig{OriginNames: true, MaxOriginSeries: 10}
			})
			if err := run(c, e); err != nil {
				t.Fatal(err)
			}
			q := f.dataQueries[0]
			for _, w := range tc.wantQuery {
				if !strings.Contains(q, w) {
					t.Errorf("%s missing from %s", w, q)
				}
			}
			for _, d := range tc.denyQuery {
				if strings.Contains(q, d) {
					t.Errorf("unexpected %s selected: %s", d, q)
				}
			}
			if got := len(series(t, r, regionHealthMetric)) > 0; got != tc.wantHealth {
				t.Errorf("health present=%v want %v", got, tc.wantHealth)
			}
			if got := len(series(t, r, rttMetric)) > 0; got != tc.wantRTT {
				t.Errorf("rtt present=%v want %v", got, tc.wantRTT)
			}
			reqs := series(t, r, requestMetric)
			if len(reqs) != 1 {
				t.Errorf("unexpected request series count: %v", reqs)
			}
			total := 0.0
			for _, v := range reqs {
				total += v
			}
			if total != 10 {
				t.Errorf("request total=%v want 10", total)
			}
		})
	}
}

func TestRTTWithoutHealthPairTreatsZeroAsUnknown(t *testing.T) {
	f := regionalFixture(t)
	f.fields = []string{"count", "dimensions_selectedPoolName", "dimensions_region", "dimensions_selectedPoolAvgRttMs"}
	c, e, r := setupAPI(t, f.serve, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	rtt := series(t, r, rttMetric)
	if len(rtt) != 2 || rtt["alpha|WEU"] != 70 || rtt["alpha|ENAM"] != 120 {
		t.Fatalf("zero RTT without the health pair must be unknown: %v", rtt)
	}
}

func TestUnresolvedPoolAndOverflowShareOneOtherSeries(t *testing.T) {
	f := newTrafficFixture(t)
	f.poolNames = []string{"alpha", "beta", "pool1", "pool2"}
	f.fields = []string{"count", "dimensions_selectedPoolName", "dimensions_selectedPoolHealthy", "dimensions_selectedPoolHealthChecksEnabled", "dimensions_selectedPoolAvgRttMs"}
	f.settings = map[string]any{"maxNumberOfFields": 7}
	f.data = nil
	for name, v := range map[string][2]float64{"alpha": {1, 10}, "beta": {1, 10}, "pool1": {1, 10}, "pool2": {1, 10}, "ghost": {0, 100}} {
		f.data = append(f.data, lbRow(1, map[string]any{"selectedPoolName": name, "selectedPoolHealthy": v[0], "selectedPoolHealthChecksEnabled": 1, "selectedPoolAvgRttMs": v[1]}))
	}
	// 4 REST flags + 5 request series leave 8 slots: 4 each. The unresolved pool owns the
	// other slot, so pool2 overflows into it and pool1 stays named.
	c, e, r := setupAPI(t, f.serve, time.Minute, 17)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	health, rtt := series(t, r, regionHealthMetric), series(t, r, rttMetric)
	if len(health) != 4 || health["other"] != 0 {
		t.Fatalf("unresolved pool and overflow must merge, minimum wins: %v", health)
	}
	if len(rtt) != 4 || rtt["other"] != 55 {
		t.Fatalf("unresolved pool and overflow must merge as a weighted mean: %v", rtt)
	}
}

func TestExtendedQueryDeniedFallsBackToBase(t *testing.T) {
	f := regionalFixture(t)
	f.deniedExtended = true
	f.dataFn = func(q string) []any {
		return []any{lbRow(4, map[string]any{"selectedPoolName": "alpha"})}
	}
	c, e, r := setupAPI(t, f.serve, time.Minute, 500)
	if err := run(c, e); err != nil {
		t.Fatal(err)
	}
	if f.queries != 2 {
		t.Fatalf("expected extended then base query, got %d", f.queries)
	}
	if got := requestPoints(t, r); len(got) != 1 || got["alpha"] != 4 {
		t.Fatalf("base counts regressed when the extended selection was denied: %v", got)
	}
	if len(series(t, r, regionHealthMetric))+len(series(t, r, rttMetric)) != 0 {
		t.Fatal("regional values from a denied selection")
	}
}

func TestRequestRemainderBeyondExactRangeFails(t *testing.T) {
	f := newTrafficFixture(t)
	f.poolNames = []string{"alpha", "beta"}
	f.data = []any{
		lbRow(1<<53, map[string]any{"selectedPoolName": "beta"}),
		lbRow(1<<53, map[string]any{"selectedPoolName": "ghost"}),
	}
	// Two health slots leave two request slots: alpha absent, so beta and ghost share other.
	c, e, _ := setupAPI(t, f.serve, time.Minute, 3)
	if err := run(c, e); err == nil {
		t.Fatal("an inexact remainder must fail the poll")
	}
}
