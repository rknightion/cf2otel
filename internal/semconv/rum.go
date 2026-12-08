package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricRUMPageViews = gensemconv.CloudflareRumPageViewsName
	MetricRUMSessions  = gensemconv.CloudflareRumSessionsName
	MetricRUMLCPP75    = gensemconv.CloudflareRumLcpP75Name
	MetricRUMINPP75    = gensemconv.CloudflareRumInpP75Name
	MetricRUMFIDP75    = gensemconv.CloudflareRumFidP75Name
	MetricRUMFCPP75    = gensemconv.CloudflareRumFcpP75Name
	MetricRUMTTFBP75   = gensemconv.CloudflareRumTtfbP75Name
	MetricRUMCLSP75    = gensemconv.CloudflareRumClsP75Name

	AttrRUMSiteTag    = string(gensemconv.CloudflareRumSiteTagKey)
	AttrRUMDeviceType = string(gensemconv.CloudflareRumDeviceTypeKey)
	AttrRUMCountry    = string(gensemconv.CloudflareRumCountryKey)
)
