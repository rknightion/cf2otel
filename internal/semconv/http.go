package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricHTTPRequestsByColo            = gensemconv.CloudflareHTTPRequestsByColoName
	MetricHTTPRequestsByASN             = gensemconv.CloudflareHTTPRequestsByAsnName
	MetricHTTPErrorsByRoute             = gensemconv.CloudflareHTTPErrorsByRouteName
	AttrHTTPClientASN                   = string(gensemconv.CloudflareHTTPClientAsnKey)
	AttrHTTPClientASNDescription        = string(gensemconv.CloudflareHTTPClientAsnDescriptionKey)
	AttrHTTPRouteName                   = string(gensemconv.CloudflareHTTPRouteNameKey)
	AttrHTTPStatusClass                 = string(gensemconv.CloudflareHTTPStatusClassKey)
	AttrHTTPBreakdownRemainder          = string(gensemconv.CloudflareHTTPBreakdownRemainderKey)
	MetricHTTPVisits                    = gensemconv.CloudflareHTTPVisitsName
	MetricHTTPThreats                   = gensemconv.CloudflareHTTPThreatsName
	MetricHTTPAccountTransferMTD        = gensemconv.CloudflareHTTPAccountTransferMonthToDateName
	MetricHTTPAccountTransferProjection = gensemconv.CloudflareHTTPAccountTransferProjectedMonthTotalName
	MetricHTTPResponseBytes             = gensemconv.CloudflareHTTPResponseBytesName
	MetricHTTPEdgeTTFB                  = gensemconv.CloudflareHTTPEdgeTtfbName
	MetricHTTPOriginResponseTime        = gensemconv.CloudflareHTTPOriginResponseTimeName
	MetricHTTPRequestsByStatus          = gensemconv.CloudflareHTTPRequestsByStatusName
	MetricHTTPRequestsByCountry         = gensemconv.CloudflareHTTPRequestsByCountryName
	MetricHTTPRequestsByProtocol        = gensemconv.CloudflareHTTPRequestsByProtocolName
	MetricHTTPRequestsByMethod          = gensemconv.CloudflareHTTPRequestsByMethodName
	MetricHTTPRequestsByContentType     = gensemconv.CloudflareHTTPRequestsByContentTypeName
	MetricHTTPResponseBytesByCountry    = gensemconv.CloudflareHTTPResponseBytesByCountryName
	AttrHTTPClientCountry               = string(gensemconv.CloudflareHTTPClientCountryKey)
	AttrHTTPProtocol                    = string(gensemconv.CloudflareHTTPProtocolKey)
	AttrHTTPTLSProtocol                 = string(gensemconv.CloudflareHTTPTlsProtocolKey)
	AttrHTTPContentType                 = string(gensemconv.CloudflareHTTPContentTypeKey)

	EventHTTPRequest         = gensemconv.CloudflareHTTPRequestEvent
	MetricHTTPRequests       = gensemconv.CloudflareHTTPRequestsName
	MetricHTTPOriginDuration = gensemconv.CloudflareHTTPOriginDurationName
	AttrHTTPHost             = string(gensemconv.CloudflareHTTPHostKey)
	AttrHTTPMethod           = string(gensemconv.CloudflareHTTPMethodKey)
	AttrHTTPPath             = string(gensemconv.CloudflareHTTPPathKey)
	AttrHTTPQuery            = string(gensemconv.CloudflareHTTPQueryKey)
	AttrHTTPStatusCode       = string(gensemconv.CloudflareHTTPStatusCodeKey)
	AttrHTTPOriginStatusCode = string(gensemconv.CloudflareHTTPOriginStatusCodeKey)
	AttrHTTPClientIP         = string(gensemconv.CloudflareHTTPClientIpKey)
	AttrHTTPUserAgent        = string(gensemconv.CloudflareHTTPUserAgentKey)
	AttrHTTPRayID            = string(gensemconv.CloudflareHTTPRayIDKey)
	AttrHTTPZone             = string(gensemconv.CloudflareHTTPZoneKey)
	AttrHTTPCacheStatus      = string(gensemconv.CloudflareHTTPCacheStatusKey)
	AttrHTTPSecurityAction   = string(gensemconv.CloudflareHTTPSecurityActionKey)
	AttrHTTPColo             = string(gensemconv.CloudflareHTTPColoKey)
)
