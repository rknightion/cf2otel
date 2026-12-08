package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	CollectorNameLBHealth = "loadbalancers.health"
	MetricLBPoolHealth    = gensemconv.CloudflareLoadbalancersPoolHealthName
	MetricLBPoolRequests  = gensemconv.CloudflareLoadbalancersPoolRequestsName
	// MetricLBPoolRegionHealth and MetricLBPoolRTT come from GraphQL
	// loadBalancingRequestsAdaptiveGroups, not the REST pool-health route.
	MetricLBPoolRegionHealth = gensemconv.CloudflareLoadbalancersPoolRegionHealthName
	MetricLBPoolRTT          = gensemconv.CloudflareLoadbalancersPoolRttName
	AttrLBPoolName           = string(gensemconv.CloudflareLoadbalancersPoolNameKey)
	// AttrLBRegion is a bounded Cloudflare region code; AttrLBOriginName is an
	// opt-in, capped origin name. Neither is ever an unbounded value.
	AttrLBRegion     = string(gensemconv.CloudflareLoadbalancersRegionKey)
	AttrLBOriginName = string(gensemconv.CloudflareLoadbalancersOriginNameKey)
)
