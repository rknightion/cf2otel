package queues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/config"
	"github.com/rknightion/cf2otel/internal/platformnames"
	"github.com/rknightion/cf2otel/internal/semconv"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

const (
	queueQueryLimit         = 10000
	queueBucketDuration     = collector.FiveMinuteBucket
	queueMinimumQueryWindow = collector.FiveMinuteBucket
	queueDefaultSeriesLimit = 500
	queueTimestampField     = "dimensions.datetimeFiveMinutes"
	queueIDField            = "dimensions.queueId"
)

const resourceDimension = "queueId"

type resourceRow struct {
	ID   string `json:"queue_id"`
	Name string `json:"queue_name"`
}

func (r resourceRow) Resource() (string, string) { return r.ID, r.Name }

// One cache is shared by the collectors registered in this domain.
func newNameCache() *platformnames.Cache {
	return platformnames.NewCache[resourceRow]("/queues")
}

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
	collector  string
	dataset    string
	metrics    []metricSpec
	queueIDMax bool
}

var datasets = []datasetSpec{
	{
		collector: "queues.backlog",
		dataset:   "queueBacklogAdaptiveGroups",
		metrics: []metricSpec{
			{name: semconv.MetricQueuesBacklogMessages, field: "avg.messages", kind: gaugeMetric},
			{name: semconv.MetricQueuesBacklogBytes, field: "avg.bytes", kind: gaugeMetric},
		},
		queueIDMax: true,
	},
	{
		collector:  "queues.consumer",
		dataset:    "queueConsumerMetricsAdaptiveGroups",
		metrics:    []metricSpec{{name: semconv.MetricQueuesConsumerConcurrency, field: "avg.concurrency", kind: gaugeMetric}},
		queueIDMax: true,
	},
	{
		collector:  "queues.delayed_backlog",
		dataset:    "queueDelayedBacklogAdaptiveGroups",
		metrics:    []metricSpec{{name: semconv.MetricQueuesDelayedBacklogMessages, field: "avg.messages", kind: gaugeMetric}},
		queueIDMax: true,
	},
	{
		collector: "queues.message_operations",
		dataset:   "queueMessageOperationsAdaptiveGroups",
		metrics: []metricSpec{
			{name: semconv.MetricQueuesMessageOperations, field: "count", kind: counterMetric},
			{name: semconv.MetricQueuesBillableOperations, field: "sum.billableOperations", kind: counterMetric},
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

type queryPlan struct {
	fields []string
	limit  int
}

type metricValue struct {
	name  string
	value float64
	kind  metricKind
	attrs []telemetry.Attr
}

// Register installs each enabled account-level Queue Groups window collector.
func Register(deps collector.Deps) {
	if deps.Config == nil || deps.Registry == nil {
		return
	}
	names := newNameCache()
	for _, spec := range datasets {
		cfg := deps.Config.Collector(spec.collector)
		if cfg.Enabled {
			c := newGroupsCollector(deps.Config, deps.API, spec)
			c.names = names
			deps.Registry.RegisterWindow(c, cfg.Interval, cfg.InitialLookback, cfg.MaxWindow)
		}
	}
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
		return from, errors.New("invalid Queue Groups window")
	}
	if c.cfg == nil || c.api == nil || c.cfg.Cloudflare.AccountID == "" {
		return from, errors.New("queue Groups collector requires a configured Cloudflare account and API")
	}
	if out == nil {
		return from, errors.New("queue Groups collector requires a telemetry emitter")
	}
	settings, err := cfapi.ReadAccountDatasetSettings(ctx, c.api, c.cfg.Cloudflare.AccountID, c.spec.dataset, true)
	if err != nil {
		return from, err
	}
	plan, err := buildQueryPlan(c.spec, settings)
	if err != nil {
		return from, err
	}

	completeFrom, completeTo, err := collector.CompleteFiveMinuteWindow(from, to)
	if err != nil {
		return from, err
	}
	request := cfapi.GraphQLRequest{
		Scope:        cfapi.AccountScope,
		ScopeID:      c.cfg.Cloudflare.AccountID,
		Dataset:      c.spec.dataset,
		WantedFields: append([]string(nil), plan.fields...),
		From:         completeFrom,
		To:           completeTo,
		Limit:        plan.limit,
	}
	rows, err := c.queryRows(ctx, request)
	if err != nil {
		return from, fmt.Errorf("query Queue Groups dataset %s: %w", c.spec.dataset, err)
	}
	values, err := c.aggregateNamed(ctx, rows, completeFrom, completeTo, plan.fields)
	if err != nil {
		return from, err
	}
	depth, err := c.collectDepth(ctx, request, settings)
	if err != nil {
		return from, err
	}
	if err := ctx.Err(); err != nil {
		return from, err
	}
	// Preserve the legacy cap selection before admitting optional depth series.
	limit := c.cfg.Platform.MaxMetricSeriesPerWindow
	if limit <= 0 {
		limit = queueDefaultSeriesLimit
	}
	points := capSeries(c.Name(), values, limit)
	remaining := limit - len(points)
	sort.Slice(depth, func(i, j int) bool { return metricValueKey(depth[i]) < metricValueKey(depth[j]) })
	if len(depth) > remaining {
		slog.Warn("platform metric series dropped", "collector", c.Name(), "dropped", len(depth)-remaining)
		depth = depth[:remaining]
	}
	points = append(points, depth...)
	for _, point := range points {
		var emitErr error
		if point.kind == gaugeMetric {
			emitErr = out.Gauge(ctx, point.name, point.value, point.attrs...)
		} else {
			emitErr = out.Counter(ctx, point.name, point.value, point.attrs...)
		}
		if emitErr != nil {
			return from, emitErr
		}
	}
	return completeTo, nil
}

func buildQueryPlan(spec datasetSpec, settings cfapi.DatasetSettings) (queryPlan, error) {
	required := make([]string, 0, len(spec.metrics)+2)
	for _, metric := range spec.metrics {
		required = append(required, metric.field)
	}
	required = append(required, queueTimestampField)
	optional := queueIDField
	if spec.queueIDMax {
		required = append(required, queueIDField)
		optional = ""
	}
	fields, err := cfapi.SelectDatasetFields(spec.dataset, settings, required, optional)
	if err != nil {
		return queryPlan{}, err
	}
	return queryPlan{fields: fields, limit: min(queueQueryLimit, settings.MaxPageSize)}, nil
}

func (c *groupsCollector) queryRows(ctx context.Context, request cfapi.GraphQLRequest) ([]map[string]any, error) {
	return c.queryRowsMode(ctx, request, false)
}

func (c *groupsCollector) queryRowsMode(ctx context.Context, request cfapi.GraphQLRequest, strict bool) ([]map[string]any, error) {
	rows, err := collector.Bisect(request.From, request.To, queueBucketDuration, queueMinimumQueryWindow, func(from, to time.Time) ([]map[string]any, bool, error) {
		leaf := request
		leaf.From, leaf.To = from, to
		var rows []map[string]any
		var err error
		if strict {
			rows, err = cfapi.QueryDepthLeaf(ctx, c.api, leaf)
		} else {
			err = c.api.Query(ctx, leaf, &rows)
		}
		saturated := isSaturationError(err, leaf.Dataset)
		if err == nil && len(rows) >= leaf.Limit {
			saturated = true
		}
		if saturated || err != nil {
			return nil, saturated, err
		}
		for _, row := range rows {
			bucket, parseErr := rowBucket(row)
			if parseErr != nil {
				return nil, false, parseErr
			}
			if !collector.InFiveMinuteWindow(bucket, leaf.From, leaf.To) {
				return nil, false, fmt.Errorf("queue Groups dataset %s returned a bucket outside its half-open query window", c.spec.dataset)
			}
		}
		return rows, false, nil
	})
	if window, ok := errors.AsType[*collector.SaturatedWindowError](err); ok {
		if errors.Is(window.Reason, collector.ErrWindowIrreducible) {
			return nil, fmt.Errorf("queue Groups dataset %s remains saturated at the irreducible five-minute bucket", c.spec.dataset)
		}
		return nil, fmt.Errorf("queue Groups dataset %s cannot bisect a saturated interval on five-minute boundaries", c.spec.dataset)
	}
	return rows, err
}

func isSaturationError(err error, dataset string) bool {
	sat, ok := cfapi.AsSaturation(err)
	return ok && strings.EqualFold(sat.Dataset, dataset)
}

func (c *groupsCollector) aggregate(rows []map[string]any, from, to time.Time) ([]metricValue, error) {
	counters := make(map[string]float64, len(c.spec.metrics))
	counterSeen := make(map[string]bool, len(c.spec.metrics))
	perQueue := map[string]map[string]float64{}
	var latestBucket time.Time

	for _, row := range rows {
		bucket, err := rowBucket(row)
		if err != nil {
			return nil, fmt.Errorf("queue Groups dataset %s returned an invalid five-minute bucket", c.spec.dataset)
		}
		if !collector.InFiveMinuteWindow(bucket, from, to) {
			return nil, fmt.Errorf("queue Groups dataset %s returned an incomplete or out-of-window bucket", c.spec.dataset)
		}
		values := make(map[string]float64, len(c.spec.metrics))
		for _, metric := range c.spec.metrics {
			raw, ok := fieldValue(row, metric.field)
			if !ok {
				return nil, fmt.Errorf("queue Groups dataset %s row is missing selected value field %s", c.spec.dataset, metric.field)
			}
			value, ok := cfapi.PlatformNumber(raw)
			if !ok {
				return nil, fmt.Errorf("queue Groups dataset %s row has an invalid value for %s", c.spec.dataset, metric.field)
			}
			values[metric.name] = value
		}

		if c.spec.queueIDMax {
			raw, ok := fieldValue(row, queueIDField)
			queue, valid := queueIdentifier(raw)
			if !ok || !valid {
				return nil, fmt.Errorf("queue Groups dataset %s row is missing a valid internal queue grouping value", c.spec.dataset)
			}
			if bucket.After(latestBucket) {
				latestBucket = bucket
				clear(perQueue)
			}
			if bucket.Equal(latestBucket) {
				queueValues := perQueue[queue]
				if queueValues == nil {
					queueValues = make(map[string]float64, len(values))
					perQueue[queue] = queueValues
				}
				for name, value := range values {
					if old, exists := queueValues[name]; !exists || value > old {
						queueValues[name] = value
					}
				}
			}
			continue
		}

		for _, metric := range c.spec.metrics {
			if metric.kind != counterMetric {
				continue
			}
			counters[metric.name] += values[metric.name]
			if math.IsNaN(counters[metric.name]) || math.IsInf(counters[metric.name], 0) {
				return nil, fmt.Errorf("queue Groups dataset %s counter overflow for %s", c.spec.dataset, metric.field)
			}
			counterSeen[metric.name] = true
		}
	}

	points := make([]metricValue, 0, len(c.spec.metrics))
	for _, metric := range c.spec.metrics {
		if metric.kind == counterMetric {
			if counterSeen[metric.name] {
				points = append(points, metricValue{name: metric.name, value: counters[metric.name], kind: counterMetric})
			}
			continue
		}
		var maximum float64
		seen := false
		for _, queueValues := range perQueue {
			if value, ok := queueValues[metric.name]; ok && (!seen || value > maximum) {
				maximum = value
				seen = true
			}
		}
		if seen {
			points = append(points, metricValue{name: metric.name, value: maximum, kind: gaugeMetric})
		}
	}
	return points, nil
}

func rowBucket(row map[string]any) (time.Time, error) {
	return collector.AlignedFiveMinuteRowBucket(row)
}

func fieldValue(row map[string]any, field string) (any, bool) {
	var value any = row
	for part := range strings.SplitSeq(field, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		value, ok = object[part]
		if !ok {
			return nil, false
		}
	}
	return value, true
}

func queueIdentifier(value any) (string, bool) {
	switch value := value.(type) {
	case string:
		trimmed := strings.TrimSpace(value)
		return trimmed, trimmed != ""
	case json.Number:
		return value.String(), true
	case int:
		return strconv.Itoa(value), true
	case int32:
		return strconv.FormatInt(int64(value), 10), true
	case int64:
		return strconv.FormatInt(value, 10), true
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) || math.Trunc(value) != value {
			return "", false
		}
		return strconv.FormatFloat(value, 'f', 0, 64), true
	default:
		return "", false
	}
}

func capSeries(collectorName string, values []metricValue, limit int) []metricValue {
	if limit <= 0 {
		limit = queueDefaultSeriesLimit
	}
	sort.Slice(values, func(i, j int) bool { return metricValueKey(values[i]) < metricValueKey(values[j]) })
	dropped := len(values) - limit
	if dropped > 0 {
		values = values[:limit]
		slog.Warn("platform metric series dropped", "collector", collectorName, "dropped", dropped)
	}
	return values
}

var _ collector.WindowCollector = (*groupsCollector)(nil)
