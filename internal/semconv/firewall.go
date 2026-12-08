package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	EventFirewallEvent   = gensemconv.CloudflareFirewallEventEvent
	MetricFirewallEvents = gensemconv.CloudflareFirewallEventsName

	AttrFirewallBotScoreBucket       = string(gensemconv.CloudflareFirewallBotScoreBucketKey)
	AttrFirewallBotScoreSource       = string(gensemconv.CloudflareFirewallBotScoreSourceKey)
	AttrFirewallZone                 = string(gensemconv.CloudflareFirewallZoneKey)
	AttrFirewallAction               = string(gensemconv.CloudflareFirewallActionKey)
	AttrFirewallSource               = string(gensemconv.CloudflareFirewallSourceKey)
	AttrFirewallKind                 = string(gensemconv.CloudflareFirewallKindKey)
	AttrFirewallClientIP             = string(gensemconv.CloudflareFirewallClientIpKey)
	AttrFirewallCountry              = string(gensemconv.CloudflareFirewallClientCountryKey)
	AttrFirewallASN                  = string(gensemconv.CloudflareFirewallClientAsnKey)
	AttrFirewallASNDescription       = string(gensemconv.CloudflareFirewallClientAsnDescriptionKey)
	AttrFirewallHost                 = string(gensemconv.CloudflareFirewallHostKey)
	AttrFirewallMethod               = string(gensemconv.CloudflareFirewallMethodKey)
	AttrFirewallPath                 = string(gensemconv.CloudflareFirewallPathKey)
	AttrFirewallQuery                = string(gensemconv.CloudflareFirewallQueryKey)
	AttrFirewallProtocol             = string(gensemconv.CloudflareFirewallProtocolKey)
	AttrFirewallEdgeResponseStatus   = string(gensemconv.CloudflareFirewallEdgeStatusCodeKey)
	AttrFirewallOriginResponseStatus = string(gensemconv.CloudflareFirewallOriginStatusCodeKey)
	AttrFirewallAttackScoreClass     = string(gensemconv.CloudflareFirewallWafAttackScoreClassKey)
	AttrFirewallRuleID               = string(gensemconv.CloudflareFirewallRuleIDKey)
	AttrFirewallRulesetID            = string(gensemconv.CloudflareFirewallRulesetIDKey)
	AttrFirewallRayID                = string(gensemconv.CloudflareFirewallRayIDKey)
	AttrFirewallColo                 = string(gensemconv.CloudflareFirewallColoKey)
	AttrFirewallUserAgent            = string(gensemconv.CloudflareFirewallUserAgentKey)
	AttrFirewallRuleDescription      = string(gensemconv.CloudflareFirewallRuleDescriptionKey)
)
