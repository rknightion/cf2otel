package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	CollectorNameWARPFleet = "warp.fleet"
	MetricWARPDevices      = gensemconv.CloudflareWarpDevicesName
	AttrWARPStatus         = string(gensemconv.CloudflareWarpStatusKey)
	AttrWARPPlatform       = string(gensemconv.CloudflareWarpPlatformKey)
	AttrWARPClientVersion  = string(gensemconv.CloudflareWarpClientVersionKey)
	AttrWARPMode           = string(gensemconv.CloudflareWarpModeKey)
	AttrWARPColo           = string(gensemconv.CloudflareWarpColoKey)
	AttrWARPRemainder      = string(gensemconv.CloudflareWarpRemainderKey)
)
