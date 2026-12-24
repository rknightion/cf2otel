package durableobjects

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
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
	durableObjectsQueryLimit = 10000
	durableObjectsBucket     = collector.FiveMinuteBucket
	durableObjectsTimeField  = "dimensions.datetimeFiveMinutes"
)

type metricKind uint8

const (
	counterMetric metricKind = iota + 1
	gaugeMetric
)

type datasetSpec struct {
	name, dataset, valueField, metric string
	kind                              metricKind
	optionalNamespace                 bool
}

var durableObjectsDatasets = []datasetSpec{
	{
		name:       "durableobjects.invocations",
		dataset:    "durableObjectsInvocationsAdaptiveGroups",
		valueField: "sum.requests",
		metric:     semconv.MetricDurableObjectsRequests,
		kind:       counterMetric,
	},
	{
		name:       "durableobjects.periodic",
		dataset:    "durableObjectsPeriodicGroups",
		valueField: "sum.subrequests",
		metric:     semconv.MetricDurableObjectsSubrequests,
		kind:       counterMetric,
	},
	{
		name:              "durableobjects.sql_storage",
		dataset:           "durableObjectsSqlStorageGroups",
		valueField:        "max.storedBytes",
		metric:            semconv.MetricDurableObjectsSQLStorageBytes,
		kind:              gaugeMetric,
		optionalNamespace: true,
	},
	{
		name:       "durableobjects.subrequests",
		dataset:    "durableObjectsSubrequestsAdaptiveGroups",
		valueField: "sum.requestBodySizeUncached",
		metric:     semconv.MetricDurableObjectsRequestBodyBytes,
		kind:       counterMetric,
	},
}

type datasetCollector struct {
	cfg       *config.Config
	api       cfapi.Client
	spec      datasetSpec
	names     *platformnames.Cache
	admission platformnames.Admission
}

func newDatasetCollector(cfg *config.Config, api cfapi.Client, spec datasetSpec) *datasetCollector {
	return &datasetCollector{cfg: cfg, api: api, spec: spec, names: newNameCache()}
}

func (c *datasetCollector) Name() string                 { return c.spec.name }
func (*datasetCollector) DefaultInterval() time.Duration { return 5 * time.Minute }
func (*datasetCollector) Lag() time.Duration             { return 10 * time.Minute }

// LagAt exposes only complete UTC five-minute buckets to the scheduler.
func (c *datasetCollector) LagAt(now time.Time) time.Duration {
	return collector.FiveMinuteLagAt(now, c.Lag())
}

type metricPoint struct {
	name  string
	kind  metricKind
	value float64
	attrs []telemetry.Attr
}

func (c *datasetCollector) CollectWindow(ctx context.Context, from, to time.Time, out telemetry.Emitter) (time.Time, error) {
	if !from.Before(to) {
		return from, errors.New("invalid Durable Objects metrics window")
	}
	if c.cfg == nil || c.cfg.Cloudflare.AccountID == "" {
		return from, errors.New("durable objects metrics require a configured Cloudflare account")
	}
	if c.api == nil {
		return from, errors.New("durable objects metrics require a Cloudflare client")
	}
	if out == nil {
		return from, errors.New("durable objects metrics require an emitter")
	}
	seriesLimit := c.cfg.Platform.MaxMetricSeriesPerWindow
	if seriesLimit <= 0 {
		return from, errors.New("platform.max_metric_series_per_window must be positive")
	}
	settings, err := cfapi.ReadAccountDatasetSettings(ctx, c.api, c.cfg.Cloudflare.AccountID, c.spec.dataset, true)
	if err != nil {
		return from, err
	}
	fields, err := cfapi.SelectDatasetFields(c.spec.dataset, settings, []string{c.spec.valueField, durableObjectsTimeField}, "dimensions."+resourceDimension)
	if err != nil {
		return from, err
	}
	limit := settings.MaxPageSize
	if limit > durableObjectsQueryLimit {
		limit = durableObjectsQueryLimit
	}
	request := cfapi.GraphQLRequest{
		Scope:        cfapi.AccountScope,
		ScopeID:      c.cfg.Cloudflare.AccountID,
		Dataset:      c.spec.dataset,
		WantedFields: fields,
		From:         from,
		To:           to,
		Limit:        limit,
	}

	completeFrom, completeTo, err := collector.CompleteFiveMinuteWindow(from, to)
	if err != nil {
		return from, err
	}
	rows, err := c.queryRows(ctx, request, completeFrom, completeTo)
	if err != nil {
		return from, fmt.Errorf("query %s: %w", c.spec.dataset, err)
	}
	points, err := c.aggregateNamed(ctx, rows, completeFrom, completeTo, fields)
	if err != nil {
		return from, fmt.Errorf("aggregate %s: %w", c.spec.dataset, err)
	}
	depth, err := c.collectDepth(ctx, request, settings, completeFrom, completeTo)
	if err != nil {
		return from, err
	}

	// Preserve the legacy cap selection before admitting optional depth series.
	points = capMetricSeries(c.spec.name, points, seriesLimit, slog.Default())
	remaining := seriesLimit - len(points)
	sort.Slice(depth, func(i, j int) bool { return metricPointKey(depth[i]) < metricPointKey(depth[j]) })
	if len(depth) > remaining {
		slog.Warn("platform metric series dropped", "collector", c.spec.name, "dropped", len(depth)-remaining)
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

func (c *datasetCollector) queryRows(ctx context.Context, request cfapi.GraphQLRequest, from, to time.Time) ([]map[string]any, error) {
	return c.queryRowsMode(ctx, request, from, to, false)
}

func (c *datasetCollector) queryRowsMode(ctx context.Context, request cfapi.GraphQLRequest, from, to time.Time, strict bool) ([]map[string]any, error) {
	rows, err := collector.Bisect(from, to, durableObjectsBucket, durableObjectsBucket, func(from, to time.Time) ([]map[string]any, bool, error) {
		leaf := request
		leaf.From, leaf.To = from, to
		var rows []map[string]any
		var err error
		if strict {
			rows, err = cfapi.QueryDepthLeaf(ctx, c.api, leaf)
		} else {
			err = c.api.Query(ctx, leaf, &rows)
		}
		if err == nil && len(rows) < leaf.Limit {
			return rows, false, nil
		}
		if err == nil {
			err = saturatedError(leaf)
		}
		return nil, isSaturated(err, leaf.Dataset), err
	})
	var window *collector.SaturatedWindowError
	if errors.As(err, &window) {
		return nil, window.Cause
	}
	return rows, err
}

func saturatedError(request cfapi.GraphQLRequest) error {
	return &cfapi.SaturationError{Dataset: request.Dataset, From: request.From, To: request.To, Limit: request.Limit}
}

func isSaturated(err error, dataset string) bool {
	sat, ok := cfapi.AsSaturation(err)
	return ok && sat.Dataset == dataset
}

func (c *datasetCollector) aggregate(rows []map[string]any, from, to time.Time) (float64, bool, error) {
	var total, maximum float64
	var latest time.Time
	found := false
	for index, row := range rows {
		bucket, err := rowBucket(row)
		if err != nil {
			return 0, false, fmt.Errorf("row %d: %w", index, err)
		}
		if !collector.InFiveMinuteWindow(bucket, from, to) {
			continue
		}
		value, err := rowMetricValue(row, c.spec.valueField)
		if err != nil {
			return 0, false, fmt.Errorf("row %d field %s: %w", index, c.spec.valueField, err)
		}
		if c.spec.kind == counterMetric {
			total += value
			if math.IsInf(total, 0) || math.IsNaN(total) {
				return 0, false, errors.New("counter aggregation is not finite")
			}
			found = true
			continue
		}
		if !found || bucket.After(latest) {
			latest, maximum, found = bucket, value, true
		} else if bucket.Equal(latest) && value > maximum {
			maximum = value
		}
	}
	if c.spec.kind == counterMetric {
		return total, found, nil
	}
	return maximum, found, nil
}

func rowBucket(row map[string]any) (time.Time, error) {
	return collector.AlignedFiveMinuteRowBucket(row)
}

func rowMetricValue(row map[string]any, field string) (float64, error) {
	aggregation, sourceField, ok := strings.Cut(field, ".")
	if !ok {
		return 0, errors.New("invalid configured metric field")
	}
	values, ok := row[aggregation].(map[string]any)
	if !ok {
		return 0, fmt.Errorf("missing %s values", aggregation)
	}
	raw, ok := values[sourceField]
	if !ok {
		return 0, fmt.Errorf("missing %s.%s", aggregation, sourceField)
	}
	value, ok := cfapi.PlatformNumber(raw)
	if !ok {
		return 0, errors.New("metric value is not a finite nonnegative number")
	}
	return value, nil
}

func capMetricSeries(collectorName string, points []metricPoint, limit int, logger *slog.Logger) []metricPoint {
	sort.Slice(points, func(i, j int) bool { return metricPointKey(points[i]) < metricPointKey(points[j]) })
	if len(points) <= limit {
		return points
	}
	dropped := len(points) - limit
	logger.Warn("platform metric series dropped", "collector", collectorName, "dropped", dropped)
	return points[:limit]
}

var _ collector.WindowCollector = (*datasetCollector)(nil)
