package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
	otelsemconv "go.opentelemetry.io/otel/semconv/v1.40.0"
)

// GenAI names are pinned by spec/genai-mapping.md. Cloudflare names retain
// fields which have no equivalent in the frozen upstream conventions.
const (
	EventAIGatewayRequest                = gensemconv.CloudflareAiGatewayRequestEvent
	EventGenAIContent                    = gensemconv.GenAiClientInferenceOperationDetailsEvent
	MetricAIGatewayRequests              = gensemconv.CloudflareAiGatewayRequestsName
	MetricAIGatewayErrors                = gensemconv.CloudflareAiGatewayErrorsName
	MetricAIGatewayBodyNonJSON           = gensemconv.CloudflareAiGatewayBodyNonJsonName
	MetricAIGatewayCacheHits             = gensemconv.CloudflareAiGatewayCacheHitsName
	MetricAIGatewayCost                  = gensemconv.CloudflareAiGatewayCostName
	MetricAIGatewayDLPRequests           = gensemconv.CloudflareAiGatewayDlpRequestsName
	MetricAIGatewayLogCoverageGap        = gensemconv.CloudflareAiGatewayLogCoverageGapName
	MetricGenAIDuration                  = gensemconv.GenAiClientOperationDurationName
	MetricGenAIInputTokens               = gensemconv.GenAiClientInferenceUsageInputTokensName
	MetricGenAIOutputTokens              = gensemconv.GenAiClientInferenceUsageOutputTokensName
	MetricGenAICacheReadTokens           = gensemconv.GenAiClientInferenceUsageCacheReadInputTokensName
	MetricGenAIReasoningTokens           = gensemconv.GenAiClientInferenceUsageReasoningOutputTokensName
	MetricGenAIInputOperationTokens      = gensemconv.GenAiClientInferenceOperationInputTokensName
	MetricGenAIOutputOperationTokens     = gensemconv.GenAiClientInferenceOperationOutputTokensName
	AttrGenAIOperation                   = string(gensemconv.GenAiOperationNameKey)
	AttrGenAIProvider                    = string(gensemconv.GenAiProviderNameKey)
	AttrGenAIModel                       = string(gensemconv.GenAiRequestModelKey)
	AttrGenAIInputTokens                 = string(gensemconv.GenAiUsageInputTokensKey)
	AttrGenAIOutputTokens                = string(gensemconv.GenAiUsageOutputTokensKey)
	AttrGenAICacheReadTokens             = string(gensemconv.GenAiUsageCacheReadInputTokensKey)
	AttrGenAIReasoningTokens             = string(gensemconv.GenAiUsageReasoningOutputTokensKey)
	AttrGenAIInputMessages               = string(gensemconv.GenAiInputMessagesKey)
	AttrGenAIOutputMessages              = string(gensemconv.GenAiOutputMessagesKey)
	AttrGenAILegacyCost                  = string(gensemconv.GenAiUsageCostKey)
	AttrErrorType                        = string(otelsemconv.ErrorTypeKey)
	AttrAIGatewayName                    = string(gensemconv.CloudflareAiGatewayGatewayNameKey)
	AttrAIGatewayLogID                   = string(gensemconv.CloudflareAiGatewayLogIDKey)
	AttrAIGatewayCreatedAt               = string(gensemconv.CloudflareAiGatewayCreatedAtKey)
	AttrAIGatewayEventID                 = string(gensemconv.CloudflareAiGatewayEventIDKey)
	AttrAIGatewayProvider                = string(gensemconv.CloudflareAiGatewayProviderKey)
	AttrAIGatewayModelType               = string(gensemconv.CloudflareAiGatewayModelTypeKey)
	AttrAIGatewayPath                    = string(gensemconv.CloudflareAiGatewayPathKey)
	AttrAIGatewayOperation               = string(gensemconv.CloudflareAiGatewayOperationKey)
	AttrAIGatewayDurationMS              = string(gensemconv.CloudflareAiGatewayDurationMsKey)
	AttrAIGatewayRequestType             = string(gensemconv.CloudflareAiGatewayRequestTypeKey)
	AttrAIGatewayStatusCode              = string(gensemconv.CloudflareAiGatewayStatusCodeKey)
	AttrAIGatewaySuccess                 = string(gensemconv.CloudflareAiGatewaySuccessKey)
	AttrAIGatewayCached                  = string(gensemconv.CloudflareAiGatewayCachedKey)
	AttrAIGatewayUsageSource             = string(gensemconv.CloudflareAiGatewayUsageSourceKey)
	AttrAIGatewayTotalTokens             = string(gensemconv.CloudflareAiGatewayUsageTotalTokensKey)
	AttrAIGatewayTimingTotalMS           = string(gensemconv.CloudflareAiGatewayTimingsTotalMsKey)
	AttrAIGatewayTimingLatencyMS         = string(gensemconv.CloudflareAiGatewayTimingsLatencyMsKey)
	AttrAIGatewayRegion                  = string(gensemconv.CloudflareAiGatewayLocationRegionKey)
	AttrAIGatewayColo                    = string(gensemconv.CloudflareAiGatewayLocationColoKey)
	AttrAIGatewayCost                    = string(gensemconv.CloudflareAiGatewayCostKey)
	AttrAIGatewayCustomCost              = string(gensemconv.CloudflareAiGatewayCustomCostKey)
	AttrAIGatewayMetadata                = string(gensemconv.CloudflareAiGatewayMetadataKey)
	AttrAIGatewayStep                    = string(gensemconv.CloudflareAiGatewayStepKey)
	AttrAIGatewayFeedback                = string(gensemconv.CloudflareAiGatewayFeedbackKey)
	AttrAIGatewayScore                   = string(gensemconv.CloudflareAiGatewayScoreKey)
	AttrAIGatewayPrompts                 = string(gensemconv.CloudflareAiGatewayPromptsKey)
	AttrAIGatewayGuardrails              = string(gensemconv.CloudflareAiGatewayGuardrailsKey)
	AttrAIGatewayAuthenticationPresent   = string(gensemconv.CloudflareAiGatewayAuthenticationPresentKey)
	AttrAIGatewayWholesale               = string(gensemconv.CloudflareAiGatewayWholesaleKey)
	AttrAIGatewayBYOK                    = string(gensemconv.CloudflareAiGatewayByokKey)
	AttrAIGatewayUserAgent               = string(gensemconv.CloudflareAiGatewayUserAgentKey)
	AttrAIGatewayDLPAction               = string(gensemconv.CloudflareAiGatewayDlpActionKey)
	AttrAIGatewayDLPProfiles             = string(gensemconv.CloudflareAiGatewayDlpProfilesKey)
	AttrAIGatewayDLPDirection            = string(gensemconv.CloudflareAiGatewayDlpDirectionKey)
	AttrAIGatewayDLPPolicyID             = string(gensemconv.CloudflareAiGatewayDlpPolicyIDKey)
	AttrAIGatewayDLPProfileID            = string(gensemconv.CloudflareAiGatewayDlpProfileIDKey)
	AttrAIGatewayRequestHead             = string(gensemconv.CloudflareAiGatewayRequestHeadKey)
	AttrAIGatewayResponseHead            = string(gensemconv.CloudflareAiGatewayResponseHeadKey)
	AttrAIGatewayRequestHeadComplete     = string(gensemconv.CloudflareAiGatewayRequestHeadCompleteKey)
	AttrAIGatewayResponseHeadComplete    = string(gensemconv.CloudflareAiGatewayResponseHeadCompleteKey)
	AttrAIGatewayRequestSize             = string(gensemconv.CloudflareAiGatewayRequestSizeKey)
	AttrAIGatewayResponseSize            = string(gensemconv.CloudflareAiGatewayResponseSizeKey)
	AttrAIGatewayRequestContentType      = string(gensemconv.CloudflareAiGatewayRequestContentTypeKey)
	AttrAIGatewayBodySide                = string(gensemconv.CloudflareAiGatewayBodySideKey)
	AttrAIGatewayRequestBodyNonJSON      = string(gensemconv.CloudflareAiGatewayRequestBodyNonJsonKey)
	AttrAIGatewayResponseBodyNonJSON     = string(gensemconv.CloudflareAiGatewayResponseBodyNonJsonKey)
	AttrAIGatewayRequestBody             = string(gensemconv.CloudflareAiGatewayRequestBodyKey)
	AttrAIGatewayResponseBody            = string(gensemconv.CloudflareAiGatewayResponseBodyKey)
	AttrAIGatewayRequestBodyTruncated    = string(gensemconv.CloudflareAiGatewayRequestBodyTruncatedKey)
	AttrAIGatewayResponseBodyTruncated   = string(gensemconv.CloudflareAiGatewayResponseBodyTruncatedKey)
	AttrAIGatewayResponseBodyUnavailable = string(gensemconv.CloudflareAiGatewayResponseBodyUnavailableKey)
	AttrAIGatewayRequestBodyUnavailable  = string(gensemconv.CloudflareAiGatewayRequestBodyUnavailableKey)
	AttrAIGatewayContentSide             = string(gensemconv.CloudflareAiGatewayContentSideKey)
	AttrAIGatewayContentLength           = string(gensemconv.CloudflareAiGatewayContentLengthKey)
)
