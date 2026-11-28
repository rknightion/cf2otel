package semconv

const (
	CollectorNameLBHealth = "loadbalancers.health"
	MetricLBPoolHealth    = "cloudflare.loadbalancers.pool.health"
	MetricLBPoolRequests  = "cloudflare.loadbalancers.pool.requests"
	// MetricLBPoolRegionHealth and MetricLBPoolRTT come from GraphQL
	// loadBalancingRequestsAdaptiveGroups, not the REST pool-health route.
	MetricLBPoolRegionHealth = "cloudflare.loadbalancers.pool.region.health"
	MetricLBPoolRTT          = "cloudflare.loadbalancers.pool.rtt"
	AttrLBPoolName           = "cloudflare.loadbalancers.pool.name"
	// AttrLBRegion is a bounded Cloudflare region code; AttrLBOriginName is an
	// opt-in, capped origin name. Neither is ever an unbounded value.
	AttrLBRegion     = "cloudflare.loadbalancers.region"
	AttrLBOriginName = "cloudflare.loadbalancers.origin.name"
)
