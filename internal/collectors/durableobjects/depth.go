package durableobjects

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/semconv"
	"github.com/rknightion/cf2otel/internal/telemetry"
)

type depthField struct {
	field, metric, statistic string
	divisor                  float64
}

func invocationDepthFields() []depthField {
	fields := []depthField{{field: "sum.errors", metric: semconv.MetricDurableObjectsErrors, divisor: 1}}
	for _, stat := range []string{"p50", "p75", "p99", "p999"} {
		suffix := strings.ToUpper(stat[:1]) + stat[1:]
		fields = append(fields, depthField{"quantiles.wallTime" + suffix, semconv.MetricDurableObjectsWallTime, stat, 1e6}, depthField{"quantiles.responseBodySize" + suffix, semconv.MetricDurableObjectsResponseSize, stat, 1})
	}
	return fields
}

// Each selection has exactly script/bucket grouping, never status or object ID.
// Separate bounded field chunks have identical grouping but are not numerically
// combined: every quantile remains the source's latest complete bucket value.
func (c *datasetCollector) collectDepth(ctx context.Context, request cfapi.GraphQLRequest, settings cfapi.DatasetSettings, from, to time.Time) ([]metricPoint, error) {
	if c.Name() != "durableobjects.invocations" {
		return nil, nil
	}
	dims := []string{durableObjectsTimeField, "dimensions.scriptName"}
	var points []metricPoint
	for _, chunk := range cfapi.ChunkBudgetFields(settings, dims, invocationDepthFields(), func(f depthField) string { return f.field }) {
		request.WantedFields = chunk.Fields
		rows, err := c.queryDepthRows(ctx, request, settings, from, to)
		if err != nil {
			return nil, err
		}
		latest := map[string]time.Time{}
		seen := map[string]bool{}
		for _, row := range rows {
			for _, f := range chunk.Items {
				if f.statistic == "" {
					if _, err := cfapi.DepthCount(row, f.field); err != nil {
						return nil, err
					}
				}
			}
			bucket, err := rowBucket(row)
			if err != nil {
				return nil, err
			}
			d := row["dimensions"].(map[string]any)
			script, ok := d["scriptName"].(string)
			script = strings.TrimSpace(script)
			if !ok || script == "" || utf8.RuneCountInString(script) > 128 {
				continue
			}
			keyBytes, _ := json.Marshal([]string{script, bucket.Format(time.RFC3339Nano)})
			key := string(keyBytes)
			if seen[key] {
				return nil, errors.New("duplicate ambiguous Durable Objects script bucket")
			}
			seen[key] = true
			if bucket.After(latest[script]) {
				latest[script] = bucket
			}
		}
		totals := map[string]float64{}
		counterSeen := map[string]bool{}
		for _, row := range rows {
			bucket, _ := rowBucket(row)
			d := row["dimensions"].(map[string]any)
			script, _ := d["scriptName"].(string)
			script = strings.TrimSpace(script)
			if _, ok := latest[script]; !ok {
				continue
			}
			for _, f := range chunk.Items {
				var value float64
				var exists bool
				var err error
				if f.statistic == "" {
					value, err = cfapi.DepthCount(row, f.field)
					exists = err == nil
				} else {
					value, exists, err = cfapi.DepthNumber(row, f.field)
				}
				if err != nil {
					return nil, err
				}
				if !exists {
					continue
				}
				attrs := []telemetry.Attr{{Key: semconv.AttrWorkersScriptName, Value: script}}
				if f.statistic == "" {
					totals[script] += value
					if math.IsInf(totals[script], 0) {
						return nil, errors.New("durable objects error count overflow")
					}
					counterSeen[script] = true
				} else if bucket.Equal(latest[script]) {
					attrs = append(attrs, telemetry.Attr{Key: semconv.AttrStatistic, Value: f.statistic})
					points = append(points, metricPoint{name: f.metric, kind: gaugeMetric, value: value / f.divisor, attrs: attrs})
				}
			}
		}
		for script, value := range totals {
			if counterSeen[script] {
				points = append(points, metricPoint{name: semconv.MetricDurableObjectsErrors, kind: counterMetric, value: value, attrs: []telemetry.Attr{{Key: semconv.AttrWorkersScriptName, Value: script}}})
			}
		}
	}
	return points, nil
}

func (c *datasetCollector) queryDepthRows(ctx context.Context, request cfapi.GraphQLRequest, settings cfapi.DatasetSettings, from, to time.Time) ([]map[string]any, error) {
	duration := time.Duration(settings.MaxDuration) * time.Second / durableObjectsBucket * durableObjectsBucket
	if duration < durableObjectsBucket {
		return nil, errors.New("durable objects duration limit cannot cover a complete bucket")
	}
	var all []map[string]any
	for start := from; start.Before(to); {
		end := start.Add(duration)
		if end.After(to) {
			end = to
		}
		rows, err := c.queryRowsMode(ctx, request, start, end, true)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			bucket, err := rowBucket(row)
			if err != nil {
				return nil, err
			}
			if !collector.InFiveMinuteWindow(bucket, start, end) {
				return nil, errors.New("durable objects depth returned an incomplete or out-of-window bucket")
			}
		}
		all = append(all, rows...)
		start = end
	}
	return all, nil
}

func metricPointKey(point metricPoint) string {
	data, _ := json.Marshal([]any{point.name, point.attrs})
	return string(data)
}
