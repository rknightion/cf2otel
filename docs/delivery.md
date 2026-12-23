---
kind: reference
reader: user
---

# Delivery semantics

Collected logs and spans have at-least-once delivery when their window is ultimately committed. The
scheduler advances a window checkpoint after a successful commit or after it drops the window
following three payload rejections. Other failed commits leave the checkpoint unchanged and allow
the window to be retried. The scheduler flushes windows in chunks; if a later chunk fails, retrying
the uncommitted window can resend records from chunks the backend already accepted. OTLP partial
success is reported as an export error, so accepted records in that response can also be sent again
when the window is retried. Records rejected by OTLP can therefore be lost. cf2otel does not attach
a universal delivery ID or guarantee exactly-once delivery.

Use the event family and these source fields as deduplication keys. `event_name` identifies the log
family; the record timestamp is the OTLP log timestamp. For a key that includes multiple fields,
keep each field as a separate tuple element rather than concatenating ambiguous strings. When a
listed source ID is absent, use a deterministic hash of the event name, timestamp, body and complete
set of event attributes. The `EventGenAIContent` span event is part of its parent AI Gateway request
span; its content logs use the content side to distinguish request and response records.

| Event constant | Signal use | Dedupe key |
| --- | --- | --- |
| `EventAccessLogin` | Log | `cloudflare.access.ray_id`, record timestamp and all emitted event attributes. A ray ID and timestamp can identify more than one login row. |
| `EventAccessSCIM` | Log | `cloudflare.access.scim.idp_id`, `cloudflare.access.scim.resource_type`, `cloudflare.access.scim.resource_id`, record timestamp, `cloudflare.access.scim.method`, `cloudflare.access.scim.status` and `cloudflare.access.scim.user_email`. |
| `EventAuditEvent` | Log | `cloudflare.audit.id`. |
| `EventAIGatewayRequest` | Log | `cloudflare.ai_gateway.gateway.name` and `cloudflare.ai_gateway.log.id`. |
| `EventGenAIContent` | Content log and span event | Content logs: `cloudflare.ai_gateway.gateway.name`, `cloudflare.ai_gateway.log.id` and `cloudflare.ai_gateway.content.side`. Span event: parent request identity, `cloudflare.ai_gateway.gateway.name` and `cloudflare.ai_gateway.log.id`. |
| `EventHTTPRequest` | Log | `cloudflare.http.zone`, `cloudflare.http.ray_id` and record timestamp. |
| `EventFirewallEvent` | Log | `cloudflare.firewall.zone`, `cloudflare.firewall.ray_id` and record timestamp. |
| `EventDNSQuery` | Log | `cloudflare.dns.zone`, record timestamp and a deterministic hash of the complete event body and attributes; the source row has no event ID, so this is best-effort and cannot distinguish identical queries. Do not rely on it for exact query counts. |
| `EventTunnelStatusChange` | Log | `cloudflare.tunnel.id`, `cloudflare.tunnel.status` and observed time (record timestamp). |
| `EventStatusIncidentUpdate` | Log | `cloudflare.status.update.id` and source `updated_at` (record timestamp); edited updates retain their ID with a new timestamp. |
| `EventPoll` | Log | None: one diagnostic summary per scheduler run, outside checkpoint commits. Correlate with its operational trace ID; retries are separate polls, not duplicate source events. |
| `EventProcessLog` | Log | None: diagnostic process log, not source data. Records are batched outside checkpoint commits and may be lost or repeated across restarts; a commit never re-emits one. |
| `EventWindowGap` | Log | `io.m7kni.exporter.collector.name`, `cf2otel.window.from`, `cf2otel.window.floor` and `cloudflare.dns.zone` when present. |

cf2otel also emits two span families. Deduplicate the AI Gateway request span by
`cloudflare.ai_gateway.gateway.name` and `cloudflare.ai_gateway.log.id`. Deduplicate the
`cf2otel.api.request` span by its OpenTelemetry `trace_id` and `span_id`; each observed API call is a
separate span.

## Metric HTTP partial-success reporting

An offline reproduction through `NewProviders`, metric emission, `Shutdown` and the CLI's
self-observability callback verifies the pinned `otlpmetrichttp` v1.48.0 contract. The fake
OTLP endpoint decodes an actual protobuf request containing at least two datapoints and returns
HTTP 200 with `Content-Type: application/x-protobuf`. A full-acceptance response produces no
caller or observer error and increments `cf2otel.export.success` for `signal=metrics`. A valid
`partial_success` response with `rejected_data_points=1` and an error message produces an error
at both boundaries and increments `cf2otel.export.errors`, not the success counter. cf2otel
omits the backend message from that error. `TestMetricHTTPPartialSuccessOutcome` pins these
outcomes; the silent-acceptance hypothesis failed by assertion on the unchanged pinned SDK.
No SDK defect or dependency correction was demonstrated for this response contract.

HTTP 200 alone does not prove that all datapoints were accepted. Nor does an absent diagnostic
prove acceptance of individual datapoints: these counters describe export outcomes, not backend
storage or per-datapoint receipts. Metrics are exported by a periodic reader outside window
commits; their failures do not prevent log/span checkpoint advancement, and this reproduction
does not establish metric replay or at-least-once metric delivery. The verified result is limited
to protobuf metric HTTP responses, not other encodings, protocols or signals.
