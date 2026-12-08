package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricGatewayDNSQueries = gensemconv.CloudflareGatewayDnsQueriesName

	AttrGatewayDNSDecision  = string(gensemconv.CloudflareGatewayDnsDecisionKey)
	AttrGatewayDNSQueryType = string(gensemconv.CloudflareGatewayDnsQueryTypeKey)
	AttrGatewayDNSCountry   = string(gensemconv.CloudflareGatewayDnsCountryKey)
)
