package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	SpanPoll                   = gensemconv.PollSpan
	EventPoll                  = gensemconv.PollCompletedEvent
	AttrPollOutcome            = string(gensemconv.PollOutcomeKey)
	AttrPollPhase              = string(gensemconv.PollPhaseKey)
	MetricPollPhaseDuration    = gensemconv.PollPhaseDurationName
	MetricPollCommitted        = gensemconv.PollCommittedItemsName
	AttrErrorClass             = string(gensemconv.ErrorClassKey)
	AttrIdentityOutcome        = string(gensemconv.IdentityOutcomeKey)
	MetricCardinalityOverflows = gensemconv.MetricCardinalityOverflowsName
	MetricIdentityOutcomes     = gensemconv.IdentityOutcomesName
	AttrInstrument             = string(gensemconv.InstrumentKey)

	MetricScrapeSuccess        = gensemconv.ScrapeSuccessName
	EventWindowGap             = gensemconv.WindowGapEvent
	EventProcessLog            = gensemconv.ProcessLogEvent
	MetricWindowGap            = gensemconv.WindowGapName
	MetricWindowCommitFailures = gensemconv.WindowCommitFailuresName
	MetricWindowCatchupWindows = gensemconv.WindowCatchupWindowsName // #nosec G101 -- fixed telemetry name, not a credential
	AttrWindowFrom             = string(gensemconv.WindowFromKey)
	AttrWindowFloor            = string(gensemconv.WindowFloorKey)
	AttrWindowGapSeconds       = string(gensemconv.WindowGapSecondsKey)
	AttrWindowOutcome          = string(gensemconv.OutcomeKey)
	MetricCollectorDuration    = gensemconv.IoM7kniExporterCollectorDurationName
	MetricCollectorErrors      = gensemconv.IoM7kniExporterCollectorErrorsName
	MetricCollectorLastSuccess = gensemconv.IoM7kniExporterCollectorLastSuccessTimestampName
	MetricExportSuccess        = gensemconv.ExportSuccessName
	MetricExportErrors         = gensemconv.ExportErrorsName
	MetricBuildInfo            = gensemconv.BuildInfoName
	MetricProcessStartTime     = gensemconv.ProcessStartTimeName
	AttrCollector              = string(gensemconv.IoM7kniExporterCollectorNameKey)
	AttrVersion                = string(gensemconv.VersionKey)
	AttrCommit                 = string(gensemconv.CommitKey)
	AttrExportSignal           = string(gensemconv.ExportSignalKey)
	AttrBuildVersion           = string(gensemconv.BuildVersionKey)
	AttrBuildCommit            = string(gensemconv.BuildCommitKey)
	MetricScrapeInterval       = gensemconv.ScrapeIntervalName
	MetricScrapeElapsed        = gensemconv.ScrapeElapsedName
	MetricCheckpointBacklog    = gensemconv.CheckpointBacklogName
	MetricCheckpointAge        = gensemconv.CheckpointAgeName
	MetricAPIRequests          = gensemconv.APIRequestsName
	MetricAPIEnvelopeErrors    = gensemconv.APIEnvelopeErrorsName
	MetricAPIDuration          = gensemconv.APIDurationName
	MetricAPILimiterWait       = gensemconv.APILimiterWaitName
	MetricAPIRetries           = gensemconv.APIRetriesName
	SpanAPIRequest             = gensemconv.APIRequestSpan
	AttrAPIMethod              = string(gensemconv.APIMethodKey)

	MetricHTTPLatencyHostVariants = gensemconv.HTTPLatencyHostVariantsName

	MetricZonesDiscovered = gensemconv.ZonesDiscoveredName
	MetricZonesFiltered   = gensemconv.ZonesFilteredName
	MetricZonesProcessed  = gensemconv.ZonesProcessedName
	MetricZonesSkipped    = gensemconv.ZonesSkippedName
	AttrZoneReason        = string(gensemconv.ZoneReasonKey)
)
