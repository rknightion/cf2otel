package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	CollectorNameStatuspageComponents = "statuspage.components"
	CollectorNameStatuspageIncidents  = "statuspage.incidents"
	MetricStatusComponentStatus       = gensemconv.CloudflareStatusComponentStatusName
	AttrStatusComponentName           = string(gensemconv.CloudflareStatusComponentNameKey)
	AttrStatusComponentType           = string(gensemconv.CloudflareStatusComponentTypeKey)
	EventStatusIncidentUpdate         = gensemconv.CloudflareStatusIncidentUpdateEvent
	AttrStatusIncidentID              = string(gensemconv.CloudflareStatusIncidentIDKey)
	AttrStatusIncidentName            = string(gensemconv.CloudflareStatusIncidentNameKey)
	AttrStatusIncidentStatus          = string(gensemconv.CloudflareStatusIncidentStatusKey)
	AttrStatusIncidentImpact          = string(gensemconv.CloudflareStatusIncidentImpactKey)
	AttrStatusUpdateID                = string(gensemconv.CloudflareStatusUpdateIDKey)
	AttrStatusUpdateStatus            = string(gensemconv.CloudflareStatusUpdateStatusKey)
	// AttrStatusUpdateTruncated is a string enum ("true"/"false"), not a boolean.
	AttrStatusUpdateTruncated = string(gensemconv.CloudflareStatusUpdateTruncatedKey)
)
