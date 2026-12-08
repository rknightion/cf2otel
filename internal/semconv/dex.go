package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	CollectorNameDEXTests   = "dex.tests"
	MetricDEXHTTPFetchTime  = gensemconv.CloudflareDexHTTPFetchTimeName
	MetricDEXTracerouteRTT  = gensemconv.CloudflareDexTracerouteRttName
	MetricDEXTracerouteHops = gensemconv.CloudflareDexTracerouteHopsName
	MetricDEXPacketLoss     = gensemconv.CloudflareDexPacketLossName
	MetricDEXAvailability   = gensemconv.CloudflareDexAvailabilityName
	AttrDEXTestName         = string(gensemconv.CloudflareDexTestNameKey)
	AttrDEXTestKind         = string(gensemconv.CloudflareDexTestKindKey)
)
