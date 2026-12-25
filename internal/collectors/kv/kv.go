package kv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/config"
	"github.com/rknightion/cf2otel/internal/platformnames"
	"github.com/rknightion/cf2otel/internal/semconv"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

const (
	kvQueryLimit         = 10000
	kvBucketDuration     = collector.FiveMinuteBucket
	kvMinimumQueryWindow = collector.FiveMinuteBucket
)

type metricKind uint8

const (
	counterMetric metricKind = iota
	gaugeMetric
)

type metricSpec struct {
	name  string
	field string
	kind  metricKind
}

type datasetSpec struct {
	collector string
	dataset   string
	metrics   []metricSpec
}

var datasets = []datasetSpec{
	{
		collector: "kv.operations",
		dataset:   "kvOperationsAdaptiveGroups",
		metrics:   []metricSpec{{name: semconv.MetricKVRequests, field: "sum.requests", kind: counterMetric}},
	},
	{
		collector: "kv.storage",
		dataset:   "kvStorageAdaptiveGroups",
		metrics: []metricSpec{
			{name: semconv.MetricKVStorageBytes, field: "max.byteCount", kind: gaugeMetric},
			{name: semconv.MetricKVStorageKeys, field: "max.keyCount", kind: gaugeMetric},
		},
	},
}

type groupsCollector struct {
	cfg       *config.Config
	api       cfapi.Client
	spec      datasetSpec
	names     *platformnames.Cache
	admission platformnames.Admission
}

type metricValue struct {
	name  string
	value float64
	kind  metricKind
	attrs []telemetry.Attr
}

func newGroupsCollector(cfg *config.Config, api cfapi.Client, spec datasetSpec) *groupsCollector {
	return &groupsCollector{cfg: cfg, api: api, spec: spec, names: newNameCache()}
}

func (c *groupsCollector) Name() string                 { return c.spec.collector }
func (*groupsCollector) DefaultInterval() time.Duration { return 5 * time.Minute }
func (*groupsCollector) Lag() time.Duration             { return 10 * time.Minute }

// LagAt exposes only complete UTC five-minute buckets to the scheduler.
func (c *groupsCollector) LagAt(now time.Time) time.Duration {
	return collector.FiveMinuteLagAt(now, c.Lag())
}

func (c *groupsCollector) CollectWindow(ctx context.Context, from, to time.Time, out telemetry.Emitter) (time.Time, error) {
	if !from.Before(to) {
		return from, errors.New("invalid KV Groups window")
	}
	if c.cfg == nil || c.api == nil || c.cfg.Cloudflare.AccountID == "" {
		return from, errors.New("KV Groups collector requires a configured Cloudflare account and API")
	}
	settings, err := cfapi.ReadAccountDatasetSettings(ctx, c.api, c.cfg.Cloudflare.AccountID, c.spec.dataset, false)
	if err != nil {
		return from, err
	}
	wanted, err := cfapi.SelectDatasetFields(c.spec.dataset, settings, c.requiredFields(), "dimensions."+resourceDimension)
	if err != nil {
		return from, err
	}
	completeFrom, completeTo, err := collector.CompleteFiveMinuteWindow(from, to)
	if err != nil {
		return from, err
	}
	limit := min(kvQueryLimit, settings.MaxPageSize)
	request := cfapi.GraphQLRequest{
		Scope:        cfapi.AccountScope,
		ScopeID:      c.cfg.Cloudflare.AccountID,
		Dataset:      c.spec.dataset,
		WantedFields: wanted,
		From:         completeFrom,
		To:           completeTo,
		Limit:        limit,
	}
	rows, err := c.queryRows(ctx, request)
	if err != nil {
		return from, fmt.Errorf("query KV Groups dataset %s: %w", c.spec.dataset, err)
	}
	values, err := c.aggregateNamed(ctx, rows, completeFrom, completeTo, wanted)
	if err != nil {
		return from, err
	}
	values, err = c.applySeriesCap(ctx, values)
	if err != nil {
		return from, err
	}
	for _, metric := range values {
		var err error
		if metric.kind == gaugeMetric {
			err = out.Gauge(ctx, metric.name, metric.value, metric.attrs...)
		} else {
			err = out.Counter(ctx, metric.name, metric.value, metric.attrs...)
		}
		if err != nil {
			return from, err
		}
	}
	return completeTo, nil
}

func (c *groupsCollector) requiredFields() []string {
	fields := make([]string, 0, len(c.spec.metrics)+1)
	for _, metric := range c.spec.metrics {
		fields = append(fields, metric.field)
	}
	fields = append(fields, "dimensions.datetimeFiveMinutes")
	return fields
}

func (c *groupsCollector) queryRows(ctx context.Context, request cfapi.GraphQLRequest) ([]map[string]any, error) {
	rows, err := collector.Bisect(request.From, request.To, kvBucketDuration, kvMinimumQueryWindow, func(from, to time.Time) ([]map[string]any, bool, error) {
		leaf := request
		leaf.From, leaf.To = from, to
		var rows []map[string]any
		err := c.api.Query(ctx, leaf, &rows)
		saturated := isSaturationError(err, leaf.Dataset)
		if err == nil && len(rows) >= leaf.Limit {
			saturated = true
			err = fmt.Errorf("result reached requested limit %d", leaf.Limit)
		}
		return rows, saturated, err
	})
	if window, ok := errors.AsType[*collector.SaturatedWindowError](err); ok {
		if errors.Is(window.Reason, collector.ErrWindowIrreducible) {
			return nil, fmt.Errorf("KV Groups query still saturates an irreducible five-minute window: %w", window.Cause)
		}
		return nil, fmt.Errorf("cannot split saturated KV Groups window %s..%s: %w", window.From.Format(time.RFC3339), window.To.Format(time.RFC3339), window.Cause)
	}
	return rows, err
}

func isSaturationError(err error, dataset string) bool {
	sat, ok := cfapi.AsSaturation(err)
	return ok && sat.Dataset == dataset
}

func (c *groupsCollector) aggregate(rows []map[string]any, from, to time.Time) ([]metricValue, error) {
	counters := make(map[string]float64, len(c.spec.metrics))
	counterSeen := make(map[string]bool, len(c.spec.metrics))
	gauges := make(map[string]float64, len(c.spec.metrics))
	gaugeSeen := make(map[string]bool, len(c.spec.metrics))
	var latestBucket time.Time

	for _, row := range rows {
		bucket, err := rowBucket(row)
		if err != nil {
			return nil, fmt.Errorf("KV Groups dataset %s returned an invalid five-minute bucket", c.spec.dataset)
		}
		if !collector.InFiveMinuteWindow(bucket, from, to) {
			continue
		}
		rowValues := make(map[string]float64, len(c.spec.metrics))
		for _, metric := range c.spec.metrics {
			value, ok := cfapi.PlatformNumericField(row, metric.field)
			if !ok {
				return nil, fmt.Errorf("KV Groups dataset %s returned a row without valid %s", c.spec.dataset, metric.field)
			}
			rowValues[metric.name] = value
		}
		for _, metric := range c.spec.metrics {
			value := rowValues[metric.name]
			if metric.kind == counterMetric {
				counters[metric.name] += value
				counterSeen[metric.name] = true
				continue
			}
			if bucket.After(latestBucket) {
				latestBucket = bucket
				clear(gauges)
				clear(gaugeSeen)
			}
			if bucket.Equal(latestBucket) && (!gaugeSeen[metric.name] || value > gauges[metric.name]) {
				gauges[metric.name] = value
				gaugeSeen[metric.name] = true
			}
		}
	}

	values := make([]metricValue, 0, len(c.spec.metrics))
	for _, metric := range c.spec.metrics {
		if metric.kind == counterMetric && counterSeen[metric.name] {
			values = append(values, metricValue{name: metric.name, value: counters[metric.name], kind: counterMetric})
		}
		if metric.kind == gaugeMetric && gaugeSeen[metric.name] {
			values = append(values, metricValue{name: metric.name, value: gauges[metric.name], kind: gaugeMetric})
		}
	}
	return values, nil
}

func rowBucket(row map[string]any) (time.Time, error) {
	return collector.FiveMinuteRowBucket(row)
}

// Truncate deterministically by the complete emitted attribute set after
// applying the sticky per-metric resource admission and remainder.
func (c *groupsCollector) applySeriesCap(ctx context.Context, values []metricValue) ([]metricValue, error) {
	sort.Slice(values, func(i, j int) bool {
		left, _ := json.Marshal([]any{values[i].name, values[i].attrs})
		right, _ := json.Marshal([]any{values[j].name, values[j].attrs})
		return string(left) < string(right)
	})
	limit := c.cfg.Platform.MaxMetricSeriesPerWindow
	if limit <= 0 {
		return nil, errors.New("platform metric series cap must be positive")
	}
	if len(values) <= limit {
		return values, nil
	}
	slog.WarnContext(ctx, "platform metric series cap dropped account-level metrics", "collector", c.spec.collector, "dropped_series", len(values)-limit)
	return values[:limit], nil
}

var _ collector.WindowCollector = (*groupsCollector)(nil)
