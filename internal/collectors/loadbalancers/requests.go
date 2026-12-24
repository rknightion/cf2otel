package loadbalancers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/semconv"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

const requestsDataset = "loadBalancingRequestsAdaptiveGroups"

var requestsFields = []string{"count", "dimensions.selectedPoolName"}

// Optional groups join the base selection only when every field of the group is
// advertised and maxNumberOfFields has room, in this priority order. Health needs
// both fields: without the checks-enabled flag a disabled pool cannot be told from
// an unhealthy one, so selectedPoolHealthy is never selected alone.
var (
	regionGroup = []string{"dimensions.region"}
	healthGroup = []string{"dimensions.selectedPoolHealthy", "dimensions.selectedPoolHealthChecksEnabled"}
	rttGroup    = []string{"dimensions.selectedPoolAvgRttMs"}
	originGroup = []string{"dimensions.selectedOriginName"}
)

const otherName = "other"

type settingsReader interface {
	DatasetSettings(context.Context, cfapi.Scope, string, string) (cfapi.DatasetSettings, error)
}

type reqKey struct{ pool, origin string }
type regionKey struct{ pool, region string }
type rttSum struct{ sum, weight float64 }

// regional accumulates Groups-derived health and RTT per pool and region.
type regional struct {
	health map[regionKey]float64
	rtt    map[regionKey]rttSum
}

func (g *regional) addHealth(k regionKey, v float64) {
	if old, ok := g.health[k]; !ok || v < old {
		g.health[k] = v
	}
}
func (g *regional) addRTT(k regionKey, rtt, weight float64) {
	s := g.rtt[k]
	s.sum += rtt * weight
	s.weight += weight
	g.rtt[k] = s
}

type requestResult struct {
	requests, health, rtt []telemetry.GaugePoint
}

type requestRow struct {
	Count      *float64 `json:"count"`
	Dimensions struct {
		PoolName *string  `json:"selectedPoolName"`
		Region   *string  `json:"region"`
		Healthy  *float64 `json:"selectedPoolHealthy"`
		Checks   *float64 `json:"selectedPoolHealthChecksEnabled"`
		RTT      *float64 `json:"selectedPoolAvgRttMs"`
		Origin   *string  `json:"selectedOriginName"`
	} `json:"dimensions"`
}

func advertised(s cfapi.DatasetSettings, wanted string) bool {
	for _, available := range s.AvailableFields {
		a := strings.TrimSpace(available)
		if strings.EqualFold(a, wanted) || strings.EqualFold(a, strings.ReplaceAll(wanted, ".", "_")) {
			return true
		}
	}
	return false
}

func contains(fields []string, want string) bool {
	for _, f := range fields {
		if f == want {
			return true
		}
	}
	return false
}

// requests returns a replaceable, trailing-window count, not a cumulative
// counter: snapshot polls may overlap and have no delivery checkpoint. Never
// infer request volume by counting raw Adaptive rows or multiplying sample rates.
// The same Groups rows carry optional region, pool health and pool RTT; those add
// grouping dimensions only, so per-pool request counts are still summed across rows.
func (c *healthCollector) requests(ctx context.Context, pools []pool, budget int) (requestResult, error) {
	var none requestResult
	if len(pools) == 0 {
		return none, nil
	}
	reader, ok := c.api.(settingsReader)
	if !ok {
		return none, fmt.Errorf("load balancer requests require dataset settings")
	}
	query, ok := c.api.(cfapi.GraphQLBatchQuerier)
	if !ok {
		return none, fmt.Errorf("load balancer requests require strict selection client")
	}
	zones, err := c.api.Zones(ctx)
	if err != nil {
		return none, fmt.Errorf("load balancer zone discovery failed")
	}
	if len(zones) > 1000 {
		return none, fmt.Errorf("load balancer zone discovery bound exhausted")
	}
	allowed := map[string]bool{}
	for _, id := range c.zones {
		allowed[id] = true
	}
	known := map[string]bool{}
	for _, p := range pools {
		known[p.Name] = true
	}
	sums := map[reqKey]float64{}
	reg := &regional{health: map[regionKey]float64{}, rtt: map[regionKey]rttSum{}}
	to := time.Now().UTC().Truncate(time.Second)
	from := to.Add(-c.interval).Truncate(time.Second)
	seen := map[string]bool{}
	for _, zone := range zones {
		if zone.Account.ID != c.account || len(allowed) > 0 && !allowed[zone.ID] {
			continue
		}
		if zone.ID == "" || seen[zone.ID] {
			return none, fmt.Errorf("load balancer zone discovery invalid identity")
		}
		seen[zone.ID] = true
		s, err := reader.DatasetSettings(ctx, cfapi.ZoneScope, zone.ID, requestsDataset)
		if denied(err) {
			continue
		}
		if err != nil {
			return none, fmt.Errorf("load balancer requests settings read failed")
		}
		if !s.Enabled {
			continue
		}
		fields := make([]string, 0, len(requestsFields)+5)
		for _, wanted := range requestsFields {
			if advertised(s, wanted) {
				fields = append(fields, wanted)
			}
		}
		// Partial grouping is not traffic attribution. Missing entitlement is a no-op.
		if len(fields) != len(requestsFields) {
			continue
		}
		if s.MaxNumberOfFields < len(fields) || s.MaxPageSize < 1 || s.MaxDuration < 1 || s.NotOlderThan < 1 {
			return none, fmt.Errorf("load balancer requests settings have unusable limits")
		}
		if to.Sub(from) > time.Duration(s.MaxDuration)*time.Second || time.Since(from) >= time.Duration(s.NotOlderThan)*time.Second {
			return none, fmt.Errorf("load balancer requests window exceeds duration or retention")
		}
		base := append([]string(nil), fields...)
		// Region is only a label for the regional value groups (health or RTT); it is
		// selected only when at least one of them also fits, else it splits rows for nothing.
		// Origin name labels only the request gauge and never justifies selecting region.
		type fieldGroup struct {
			fields        []string
			regionalValue bool
		}
		values := []fieldGroup{
			{fields: healthGroup, regionalValue: true},
			{fields: rttGroup, regionalValue: true},
		}
		if c.originNames {
			values = append(values, fieldGroup{fields: originGroup})
		}
		pick := func(withRegion bool) (picked []string, anyRegional bool) {
			picked = append([]string(nil), base...)
			groups := values
			if withRegion {
				groups = append([]fieldGroup{{fields: regionGroup}}, values...)
			}
			for _, group := range groups {
				all := true
				for _, f := range group.fields {
					all = all && advertised(s, f)
				}
				if all && len(picked)+len(group.fields) <= s.MaxNumberOfFields {
					picked = append(picked, group.fields...)
					anyRegional = anyRegional || group.regionalValue
				}
			}
			return picked, anyRegional
		}
		fields, anyRegional := pick(true)
		if !anyRegional {
			fields, _ = pick(false)
		}
		limit := min(s.MaxPageSize, 10000)
		fetch := func(selection []string) (rows []requestRow, skip, saturated bool, err error) {
			result, err := query.QueryBatch(ctx, []cfapi.GraphQLBatchSelection{{Alias: "pool_requests", Request: cfapi.GraphQLRequest{
				Scope: cfapi.ZoneScope, ScopeID: zone.ID, Dataset: requestsDataset, WantedFields: selection, From: from, To: to, Limit: limit,
			}}})
			if denied(err) {
				return nil, true, false, nil
			}
			if _, ok := cfapi.AsSaturation(err); ok {
				return nil, false, true, nil
			}
			if err != nil {
				return nil, false, false, fmt.Errorf("load balancer requests query failed")
			}
			if err := json.Unmarshal(result["pool_requests"], &rows); err != nil || rows == nil || len(rows) >= limit {
				return nil, false, false, fmt.Errorf("load balancer requests invalid or saturated row array")
			}
			return rows, false, false, nil
		}
		rows, skip, saturated, err := fetch(fields)
		if err != nil {
			return none, err
		}
		// Extra dimensions split rows. A saturated extended page is not complete, so
		// requests degrade to the base selection and this zone adds no regional signals.
		// A denied extended selection degrades the same way, so base counts never regress.
		if (saturated || skip) && len(fields) > len(base) {
			fields = base
			rows, skip, saturated, err = fetch(fields)
			if err != nil {
				return none, err
			}
		}
		if saturated {
			return none, fmt.Errorf("load balancer requests invalid or saturated row array")
		}
		if skip {
			continue
		}
		useRegion, useHealth := contains(fields, regionGroup[0]), contains(fields, healthGroup[0])
		useRTT, useOrigin := contains(fields, rttGroup[0]), contains(fields, originGroup[0])
		for _, row := range rows {
			if row.Count == nil || math.IsNaN(*row.Count) || math.IsInf(*row.Count, 0) || *row.Count < 0 || math.Trunc(*row.Count) != *row.Count || *row.Count > 1<<53 {
				return none, fmt.Errorf("load balancer requests invalid count")
			}
			d := row.Dimensions
			if d.PoolName == nil || !validName(*d.PoolName) {
				return none, fmt.Errorf("load balancer requests missing or invalid pool name")
			}
			name := *d.PoolName
			// Historical/unresolved names never become new public labels.
			if !known[name] {
				name = otherName
			}
			key := reqKey{pool: name}
			if c.originNames {
				// Rows without a usable origin name, and unresolved pools, are not attributed.
				key.origin = otherName
				if useOrigin && name != otherName && d.Origin != nil && validName(*d.Origin) && *d.Origin != otherName {
					key.origin = *d.Origin
				}
			}
			sums[key] += *row.Count
			if sums[key] > 1<<53 {
				return none, fmt.Errorf("load balancer requests count exceeds exact numeric range")
			}
			// Region is a required attribute of the regional signals: without a usable
			// region the row is unknown for them, never merged into another series.
			rk := regionKey{pool: name}
			if useRegion {
				if d.Region == nil || !validName(*d.Region) || *d.Region == otherName {
					continue
				}
				rk.region = *d.Region
			}
			// Unknown is omitted: disabled or missing checks, or a value outside 0/1.
			if useHealth && d.Checks != nil && *d.Checks == 1 && d.Healthy != nil && (*d.Healthy == 0 || *d.Healthy == 1) {
				reg.addHealth(rk, *d.Healthy)
			}
			// The monitors measure RTT, so a pool with checks disabled reports 0 for "not
			// measured". With the health pair selected, only checks-enabled rows count; without
			// it the flag is unavailable, so a 0 is treated as unknown rather than a latency.
			rttKnown := d.RTT != nil && !math.IsNaN(*d.RTT) && !math.IsInf(*d.RTT, 0) && *d.RTT >= 0 && *d.RTT <= 1<<53 && *row.Count > 0
			if useHealth {
				rttKnown = rttKnown && d.Checks != nil && *d.Checks == 1
			} else {
				rttKnown = rttKnown && *d.RTT > 0
			}
			if useRTT && rttKnown {
				reg.addRTT(rk, *d.RTT, *row.Count)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if budget < 1 {
		return none, nil
	}
	foldOrigins(sums, c.maxOrigins)
	requests, err := c.requestPoints(sums, budget)
	if err != nil {
		return none, err
	}
	res := requestResult{requests: requests}
	res.health, res.rtt = regionalPoints(reg, budget-len(res.requests))
	return res, nil
}

// foldOrigins keeps the origins with the most requests and moves the rest into
// other, so at most limit distinct origin names (other included) are exported.
func foldOrigins(sums map[reqKey]float64, limit int) {
	totals := map[string]float64{}
	for k, v := range sums {
		if k.origin != "" && k.origin != otherName {
			totals[k.origin] += v
		}
	}
	if len(totals) < limit {
		return
	}
	names := make([]string, 0, len(totals))
	for n := range totals {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if totals[names[i]] != totals[names[j]] {
			return totals[names[i]] > totals[names[j]]
		}
		return names[i] < names[j]
	})
	keep := map[string]bool{}
	for _, n := range names[:max(limit-1, 0)] {
		keep[n] = true
	}
	for k, v := range sums {
		if k.origin != "" && k.origin != otherName && !keep[k.origin] {
			delete(sums, k)
			sums[reqKey{pool: k.pool, origin: otherName}] += v
		}
	}
}

func (c *healthCollector) requestPoints(sums map[reqKey]float64, budget int) ([]telemetry.GaugePoint, error) {
	overflow := reqKey{pool: otherName}
	if c.originNames {
		overflow.origin = otherName
	}
	keys := make([]reqKey, 0, len(sums))
	for k := range sums {
		if k.pool != otherName {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].pool != keys[j].pool {
			return keys[i].pool < keys[j].pool
		}
		return keys[i].origin < keys[j].origin
	})
	var points []telemetry.GaugePoint
	other, hasOther := sums[overflow], false
	if _, ok := sums[overflow]; ok {
		hasOther = true
	}
	for _, k := range keys {
		if len(points) < budget-1 {
			attrs := []telemetry.Attr{{Key: semconv.AttrLBPoolName, Value: k.pool}}
			if c.originNames {
				attrs = append(attrs, telemetry.Attr{Key: semconv.AttrLBOriginName, Value: k.origin})
			}
			points = append(points, telemetry.GaugePoint{Value: sums[k], Attrs: attrs})
			continue
		}
		other += sums[k]
		hasOther = true
	}
	if other > 1<<53 {
		return nil, fmt.Errorf("load balancer requests remainder exceeds exact numeric range")
	}
	if hasOther {
		attrs := []telemetry.Attr{{Key: semconv.AttrLBPoolName, Value: overflow.pool}}
		if c.originNames {
			attrs = append(attrs, telemetry.Attr{Key: semconv.AttrLBOriginName, Value: overflow.origin})
		}
		points = append(points, telemetry.GaugePoint{Value: other, Attrs: attrs})
	}
	return points, nil
}

// regionalPoints splits the series budget between health and RTT and folds the
// overflow of each into pool=other, region=other: health keeps the minimum, RTT
// the request-weighted mean, so a fold never invents a value.
func regionalPoints(g *regional, budget int) (health, rtt []telemetry.GaugePoint) {
	if budget < 1 {
		return nil, nil
	}
	hb := budget / 2
	rb := budget - hb
	switch {
	case len(g.health) < hb:
		rb += hb - len(g.health)
		hb = len(g.health)
	case len(g.rtt) < rb:
		hb += rb - len(g.rtt)
		rb = len(g.rtt)
	}
	hk := sortedKeys(g.health)
	hv := make([]float64, len(hk))
	for i, k := range hk {
		hv[i] = g.health[k]
	}
	health = foldRegional(hk, hv, hb, func(a, b float64) float64 { return min(a, b) })
	rk := make([]regionKey, 0, len(g.rtt))
	for k := range g.rtt {
		rk = append(rk, k)
	}
	sortRegionKeys(rk)
	// RTT folds on (sum, weight) so the remainder is a true weighted mean.
	rtt = foldRTT(rk, g.rtt, rb)
	return health, rtt
}

func sortRegionKeys(keys []regionKey) {
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].pool != keys[j].pool {
			return keys[i].pool < keys[j].pool
		}
		return keys[i].region < keys[j].region
	})
}

func sortedKeys(m map[regionKey]float64) []regionKey {
	keys := make([]regionKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortRegionKeys(keys)
	return keys
}

func regionalPoint(k regionKey, v float64) telemetry.GaugePoint {
	attrs := []telemetry.Attr{{Key: semconv.AttrLBPoolName, Value: k.pool}}
	if k.region != "" {
		attrs = append(attrs, telemetry.Attr{Key: semconv.AttrLBRegion, Value: k.region})
	}
	return telemetry.GaugePoint{Value: v, Attrs: attrs}
}

// foldRegional keeps up to budget-1 named series and folds the rest, together with
// any series already keyed as the overflow bucket (an unresolved pool), into one other.
func foldRegional(keys []regionKey, vals []float64, budget int, join func(a, b float64) float64) []telemetry.GaugePoint {
	if budget < 1 {
		return nil
	}
	overflow := otherKey(keys)
	named := 0
	for _, k := range keys {
		if k != overflow {
			named++
		}
	}
	hasBucket := named < len(keys)
	var points []telemetry.GaugePoint
	var other float64
	hasOther := false
	add := func(v float64) {
		if hasOther {
			other = join(other, v)
		} else {
			other, hasOther = v, true
		}
	}
	for i, k := range keys {
		if k == overflow {
			add(vals[i])
			continue
		}
		room := budget
		if hasBucket || named > budget {
			room = budget - 1
		}
		if len(points) < room {
			points = append(points, regionalPoint(k, vals[i]))
			continue
		}
		add(vals[i])
	}
	if hasOther {
		points = append(points, regionalPoint(overflow, other))
	}
	return points
}

// otherKey carries a region attribute only when the series do.
func otherKey(keys []regionKey) regionKey {
	k := regionKey{pool: otherName}
	for _, x := range keys {
		if x.region != "" {
			k.region = otherName
		}
	}
	return k
}

func foldRTT(keys []regionKey, sums map[regionKey]rttSum, budget int) []telemetry.GaugePoint {
	if budget < 1 {
		return nil
	}
	overflow := otherKey(keys)
	named := 0
	for _, k := range keys {
		if k != overflow {
			named++
		}
	}
	hasBucket := named < len(keys)
	var points []telemetry.GaugePoint
	var rest rttSum
	hasOther := false
	for _, k := range keys {
		s := sums[k]
		if k == overflow {
			rest.sum += s.sum
			rest.weight += s.weight
			hasOther = true
			continue
		}
		room := budget
		if hasBucket || named > budget {
			room = budget - 1
		}
		if len(points) < room {
			points = append(points, regionalPoint(k, s.sum/s.weight))
			continue
		}
		rest.sum += s.sum
		rest.weight += s.weight
		hasOther = true
	}
	if hasOther {
		points = append(points, regionalPoint(overflow, rest.sum/rest.weight))
	}
	return points
}

func denied(err error) bool {
	var denial *cfapi.UnentitledError
	return errors.As(err, &denial)
}
