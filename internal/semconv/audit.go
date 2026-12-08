package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	EventAuditEvent            = gensemconv.CloudflareAuditEventEvent
	MetricAuditEvents          = gensemconv.CloudflareAuditEventsName
	AttrAuditID                = string(gensemconv.CloudflareAuditIDKey)
	AttrAuditActorID           = string(gensemconv.CloudflareAuditActorIDKey)
	AttrAuditActorEmail        = string(gensemconv.CloudflareAuditActorEmailKey)
	AttrAuditActorIP           = string(gensemconv.CloudflareAuditActorIpKey)
	AttrAuditActorTokenID      = string(gensemconv.CloudflareAuditActorTokenIDKey)
	AttrAuditActorTokenName    = string(gensemconv.CloudflareAuditActorTokenNameKey)
	AttrAuditActorType         = string(gensemconv.CloudflareAuditActorTypeKey)
	AttrAuditActionType        = string(gensemconv.CloudflareAuditActionTypeKey)
	AttrAuditActionTime        = string(gensemconv.CloudflareAuditActionTimeKey)
	AttrAuditActionDescription = string(gensemconv.CloudflareAuditActionDescriptionKey)
	AttrAuditActionResult      = string(gensemconv.CloudflareAuditActionResultKey)
	AttrAuditResourceType      = string(gensemconv.CloudflareAuditResourceTypeKey)
	AttrAuditResourceID        = string(gensemconv.CloudflareAuditResourceIDKey)
	AttrAuditResourceProduct   = string(gensemconv.CloudflareAuditResourceProductKey)
	AttrAuditRayID             = string(gensemconv.CloudflareAuditRawRayIDKey)
	AttrAuditMethod            = string(gensemconv.CloudflareAuditRawMethodKey)
	AttrAuditStatusCode        = string(gensemconv.CloudflareAuditRawStatusCodeKey)
	AttrAuditURI               = string(gensemconv.CloudflareAuditRawUriKey)
	AttrAuditUserAgent         = string(gensemconv.CloudflareAuditRawUserAgentKey)
)
