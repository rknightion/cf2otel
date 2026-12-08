package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricLogpushFailedUploads             = gensemconv.CloudflareLogpushFailedUploadsName
	AttrLogpushScope                       = string(gensemconv.CloudflareLogpushScopeKey)
	AttrLogpushZone                        = string(gensemconv.CloudflareLogpushZoneKey)
	AttrLogpushJobID                       = string(gensemconv.CloudflareLogpushJobIDKey)
	AttrLogpushDestinationType             = string(gensemconv.CloudflareLogpushDestinationTypeKey)
	AttrLogpushStatusCode                  = string(gensemconv.CloudflareLogpushStatusCodeKey)
	AttrLogpushFinalAttempt                = string(gensemconv.CloudflareLogpushFinalAttemptKey)
	MetricDurableObjectsErrors             = gensemconv.CloudflareDurableobjectsErrorsName
	MetricDurableObjectsWallTime           = gensemconv.CloudflareDurableobjectsWallTimeName
	MetricDurableObjectsResponseSize       = gensemconv.CloudflareDurableobjectsResponseSizeName
	MetricD1RowsRead                       = gensemconv.CloudflareD1RowsReadName
	MetricD1RowsWritten                    = gensemconv.CloudflareD1RowsWrittenName
	MetricD1QueryBatchTime                 = gensemconv.CloudflareD1QueryBatchTimeName
	MetricD1QueryBatchResponseSize         = gensemconv.CloudflareD1QueryBatchResponseSizeName
	MetricQueuesMessageLag                 = gensemconv.CloudflareQueuesMessageMaxQueueAvgLagName
	MetricQueuesMessageRetries             = gensemconv.CloudflareQueuesMessageMaxQueueAvgRetriesName
	MetricQueuesBillableOperationsByAction = gensemconv.CloudflareQueuesMessageBillableOperationsByActionName
	AttrQueuesActionType                   = string(gensemconv.CloudflareQueuesActionTypeKey)
	AttrQueuesConsumerType                 = string(gensemconv.CloudflareQueuesConsumerTypeKey)
	AttrQueuesOutcome                      = string(gensemconv.CloudflareQueuesOutcomeKey)
	MetricWorkersInvocations               = gensemconv.CloudflareWorkersInvocationsName
	MetricWorkersErrors                    = gensemconv.CloudflareWorkersErrorsName
	MetricWorkersSubrequests               = gensemconv.CloudflareWorkersSubrequestsName
	MetricWorkersCPUTime                   = gensemconv.CloudflareWorkersCpuTimeName
	MetricWorkersWallTime                  = gensemconv.CloudflareWorkersWallTimeName
	MetricWorkersRequestDuration           = gensemconv.CloudflareWorkersRequestDurationName
	AttrWorkersStatus                      = string(gensemconv.CloudflareWorkersStatusKey)

	MetricWorkersRequests                = gensemconv.CloudflareWorkersRequestsName
	MetricTurnstileEvents                = gensemconv.CloudflareTurnstileEventsName
	MetricLogpushUploads                 = gensemconv.CloudflareLogpushUploadsName
	MetricLogpushRecords                 = gensemconv.CloudflareLogpushRecordsName
	MetricD1ReadQueries                  = gensemconv.CloudflareD1ReadQueriesName
	MetricD1WriteQueries                 = gensemconv.CloudflareD1WriteQueriesName
	MetricD1Queries                      = gensemconv.CloudflareD1QueriesName
	MetricD1StorageBytes                 = gensemconv.CloudflareD1StorageMaxDatabaseBytesName
	MetricKVRequests                     = gensemconv.CloudflareKvRequestsName
	MetricKVStorageBytes                 = gensemconv.CloudflareKvStorageMaxNamespaceBytesName
	MetricKVStorageKeys                  = gensemconv.CloudflareKvStorageMaxNamespaceKeysName
	MetricR2BandwidthDownloadBytes       = gensemconv.CloudflareR2BandwidthDownloadBytesName
	MetricR2BandwidthUploadBytes         = gensemconv.CloudflareR2BandwidthUploadBytesName
	MetricR2CatalogDataOperations        = gensemconv.CloudflareR2CatalogDataOperationsName
	MetricR2CatalogMaintenanceJobs       = gensemconv.CloudflareR2CatalogMaintenanceJobsName
	MetricR2Requests                     = gensemconv.CloudflareR2RequestsName
	MetricR2StoragePayloadBytes          = gensemconv.CloudflareR2StoragePayloadBytesName
	MetricR2StorageObjects               = gensemconv.CloudflareR2StorageObjectsName
	MetricR2SQLQueries                   = gensemconv.CloudflareR2sqlQueriesName
	MetricDurableObjectsRequests         = gensemconv.CloudflareDurableobjectsRequestsName
	MetricDurableObjectsSubrequests      = gensemconv.CloudflareDurableobjectsSubrequestsName
	MetricDurableObjectsSQLStorageBytes  = gensemconv.CloudflareDurableobjectsSqlStorageMaxNamespaceBytesName
	MetricDurableObjectsRequestBodyBytes = gensemconv.CloudflareDurableobjectsSubrequestsRequestBodyBytesName
	MetricQueuesBacklogMessages          = gensemconv.CloudflareQueuesBacklogMaxQueueAvgMessagesName
	MetricQueuesBacklogBytes             = gensemconv.CloudflareQueuesBacklogMaxQueueAvgBytesName
	MetricQueuesConsumerConcurrency      = gensemconv.CloudflareQueuesConsumerMaxQueueAvgConcurrencyName
	MetricQueuesDelayedBacklogMessages   = gensemconv.CloudflareQueuesDelayedBacklogMaxQueueAvgMessagesName
	MetricQueuesMessageOperations        = gensemconv.CloudflareQueuesMessageOperationsName
	MetricQueuesBillableOperations       = gensemconv.CloudflareQueuesMessageBillableOperationsName

	AttrWorkersScriptName      = string(gensemconv.CloudflareWorkersScriptNameKey)
	AttrR2BucketName           = string(gensemconv.CloudflareR2BucketNameKey)
	AttrR2CatalogNamespaceName = string(gensemconv.CloudflareR2CatalogNamespaceNameKey)
	AttrR2SQLBucketName        = string(gensemconv.CloudflareR2sqlBucketNameKey)

	AttrD1DatabaseName              = string(gensemconv.CloudflareD1DatabaseNameKey)
	AttrKVNamespaceName             = string(gensemconv.CloudflareKvNamespaceNameKey)
	AttrQueuesQueueName             = string(gensemconv.CloudflareQueuesQueueNameKey)
	AttrDurableObjectsNamespaceName = string(gensemconv.CloudflareDurableobjectsNamespaceNameKey)
	AttrR2ActionType                = string(gensemconv.CloudflareR2ActionTypeKey)
)
