package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	EventDNSQuery    = gensemconv.CloudflareDnsQueryEvent
	MetricDNSQueries = gensemconv.CloudflareDnsQueriesName

	AttrDNSZone           = string(gensemconv.CloudflareDnsZoneKey)
	AttrDNSQueryName      = string(gensemconv.CloudflareDnsQueryNameKey)
	AttrDNSQueryType      = string(gensemconv.CloudflareDnsQueryTypeKey)
	AttrDNSResponseCode   = string(gensemconv.CloudflareDnsResponseCodeKey)
	AttrDNSResponseCached = string(gensemconv.CloudflareDnsResponseCachedKey)
	AttrDNSResponseStale  = string(gensemconv.CloudflareDnsResponseStaleKey)
	AttrDNSProtocol       = string(gensemconv.CloudflareDnsProtocolKey)
	AttrDNSColo           = string(gensemconv.CloudflareDnsColoKey)
	AttrDNSSourceIP       = string(gensemconv.CloudflareDnsSourceIpKey)
	AttrDNSDestinationIP  = string(gensemconv.CloudflareDnsDestinationIpKey)
	AttrDNSUpstreamIP     = string(gensemconv.CloudflareDnsUpstreamIpKey)
	AttrDNSIPVersion      = string(gensemconv.CloudflareDnsIpVersionKey)
	AttrDNSSampleInterval = string(gensemconv.CloudflareDnsSampleIntervalKey)
	AttrDNSQuerySize      = string(gensemconv.CloudflareDnsQuerySizeKey)
	AttrDNSResponseSize   = string(gensemconv.CloudflareDnsResponseSizeKey)
)
