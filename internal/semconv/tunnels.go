package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricTunnelStatus         = gensemconv.CloudflareTunnelStatusName
	MetricTunnelConnections    = gensemconv.CloudflareTunnelConnectionsName
	MetricTunnelConnectors     = gensemconv.CloudflareTunnelConnectorsName
	AttrTunnelID               = string(gensemconv.CloudflareTunnelIDKey)
	AttrTunnelName             = string(gensemconv.CloudflareTunnelNameKey)
	AttrTunnelStatus           = string(gensemconv.CloudflareTunnelStatusKey)
	AttrTunnelPreviousStatus   = string(gensemconv.CloudflareTunnelPreviousStatusKey)
	AttrTunnelColo             = string(gensemconv.CloudflareTunnelColoKey)
	AttrTunnelConnectorVersion = string(gensemconv.CloudflareTunnelConnectorVersionKey)
	EventTunnelStatusChange    = gensemconv.CloudflareTunnelStatusChangeEvent
)
