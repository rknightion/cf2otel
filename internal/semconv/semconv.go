package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
	otelsemconv "go.opentelemetry.io/otel/semconv/v1.40.0"
)

const (
	AttrStatistic = string(gensemconv.CloudflareStatisticKey)

	ServiceName           = "cf2otel"
	AttrServiceName       = string(otelsemconv.ServiceNameKey)
	AttrServiceVersion    = string(otelsemconv.ServiceVersionKey)
	AttrServiceInstanceID = string(otelsemconv.ServiceInstanceIDKey)
	AttrEventName         = string(gensemconv.EventNameKey)
	AttrCollectorName     = string(gensemconv.CollectorNameKey)
	AttrStatusClass       = string(gensemconv.StatusClassKey)
)
