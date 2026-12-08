package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	CollectorNameWorkersAIMetrics = "workersai.metrics"
	MetricWorkersAIInferences     = gensemconv.CloudflareWorkersAiInferencesName
	MetricWorkersAIInputTokens    = gensemconv.CloudflareWorkersAiInputTokensName
	MetricWorkersAIOutputTokens   = gensemconv.CloudflareWorkersAiOutputTokensName
	MetricWorkersAIInferenceTime  = gensemconv.CloudflareWorkersAiInferenceTimeName
)
