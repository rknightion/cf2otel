package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricHealthCheckEvents        = gensemconv.CloudflareHealthCheckEventsName
	MetricHealthCheckRTT           = gensemconv.CloudflareHealthCheckRttName
	MetricHealthCheckTTFB          = gensemconv.CloudflareHealthCheckTtfbName
	MetricHealthCheckTCPConnection = gensemconv.CloudflareHealthCheckTcpConnectionName
	MetricHealthCheckTLSHandshake  = gensemconv.CloudflareHealthCheckTlsHandshakeName
	AttrHealthCheckZone            = string(gensemconv.CloudflareHealthCheckZoneKey)
	AttrHealthCheckStatus          = string(gensemconv.CloudflareHealthCheckStatusKey)
	AttrHealthCheckFailureReason   = string(gensemconv.CloudflareHealthCheckFailureReasonKey)
	AttrHealthCheckOrigin          = string(gensemconv.CloudflareHealthCheckOriginKey)
)
