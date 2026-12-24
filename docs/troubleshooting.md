---
kind: guide
reader: operator
---

# Troubleshooting

## No records in Loki

Select the OTLP service label first. Other log attributes are structured metadata, so `{event_name="cloudflare.access.login"}` is not a valid stream selector for these logs. Use:

```logql
{service_name="cf2otel"} | event_name="cloudflare.access.login"
```

Check the collector's `io.m7kni.exporter.collector.duration` and `io.m7kni.exporter.collector.errors` metrics and application logs for the collector name. A successful empty window is possible when no matching Cloudflare activity occurred.

## Slow polling or a growing collection backlog

A successful poll does not prove that a collector has caught up. Compare checkpoint age across
several polls: a falling age shows recovery, while a rising age means collection is losing ground.
Preserve the state file and checkpoints when investigating; resetting them can skip pending records.

Two bundled alerts cover every enabled collector using its actual runtime polling interval:

- **Collector polling exceeds its interval:** `cf2otel.scrape.elapsed` exceeds
  `cf2otel.scrape.interval` for five minutes. Elapsed time follows a running poll and retains the
  last completed duration between polls. This includes snapshot collectors and catches slow
  successful pulls as well as stalled ones.
- **Collector checkpoint backlog exceeds three intervals:** `cf2otel.checkpoint.backlog` exceeds
  three times `cf2otel.scrape.interval` for five minutes. Backlog is unprocessed source time after
  subtracting intentional source holdback and complete-bucket alignment. It therefore tolerates
  normal hourly and bucketed collectors. Snapshot and disabled collectors have no backlog series;
  missing data does not prove health. A falling backlog is catch-up and does not alert. The
  separate collector-stale alert detects missing or stale last-success telemetry.

In Prometheus these metrics are `cf2otel_scrape_elapsed_seconds`,
`cf2otel_scrape_interval_seconds` and `cf2otel_checkpoint_backlog_seconds`, grouped by
`io_m7kni_exporter_collector_name`. Alert ratios are calculated within each instance before taking the worst
value for each collector, so a healthy replica cannot hide another replica's backlog.
The alerts link to the dashboard's collector status and checkpoint age panels.
These gauges require the periodic `selfobs` collector; disabling it removes the observation
surface. Startup checkpoint age is observable before the first completed pull.

The elapsed gauge retains the last completed duration while another poll runs, taking the maximum with current elapsed time. Repeated modest overruns therefore stay alertable; a faster completion clears the retained overrun.

Window collectors can fetch data while another collector is delivering a window. Delivery and
checkpoint commits are serialised across collectors, so a slow export can still delay a commit.
Use `cf2otel.poll.phase.duration` to distinguish collection time from commit-lock wait and delivery.

Check API limiter wait, request errors and retries, and OTLP export latency before changing the
polling interval. AI Gateway body capture reads each log's detail and makes up to two additional
body reads when the detail has no complete body; these reads share the API quota with other collectors.
A larger interval can reduce polling pressure, but also delays
collection; a large backlog needs enough sustained throughput to shrink. Raw checkpoint age still
matters for source retention: the Access login alert warns at 12 hours because its REST history
reaches back only about a day.

## Collectors stale after a network outage

While at least 90% of Cloudflare API requests fail, the **cf2otel cannot reach Cloudflare API** alert
fires once and holds the per-collector stale, slow-poll and backlog alerts at their thresholds. A
partial Cloudflare API incident, where a few requests still succeed, counts. Absent tunnel status
after a restart reads as healthy meanwhile, rather than raising a tunnel NoData alert. An outage shorter
than about ten minutes does not fire it. Collectors resume on their next poll once the network
returns: HTTP/2 connections to Cloudflare and to an OTLP `http` endpoint are health checked with
pings, so a connection silently dropped by a router or firewall restart is replaced rather than
reused. If collectors stay stale after the API alert clears, check OTLP export failures and
checkpoint age; a restart should not be needed to recover.

## Dry run behavior

Run `-dry-run` with `-once` or with both `-since` and `-before`. Dry run polls Cloudflare without
sending OTLP requests and does not require `otlp.endpoint`. Other configuration checks, including
Cloudflare credentials, still apply. It reads the existing checkpoint to choose the window, then keeps checkpoint
advances in memory so the state file remains unchanged and a later run can collect the same window.
It cannot be combined with `-reset-state` or used in daemon mode. `-datasets` also requires a
one-shot or bounded-window run; an unknown collector name reports the valid names.

Each selected collector prints a summary such as `dry-run access.logins: records=4 metrics=7`.
Records count log events and spans; metrics count gauge, counter, and histogram emissions. These
counts describe what the run attempted to emit and are not delivery evidence.

## Inspect configuration and permissions

Run `cf2otel -config /path/to/config.yaml -print-effective-config` to print the loaded settings as
JSON with secrets redacted, even when runtime validation would fail. Loading must still succeed, so
malformed YAML, decoding errors and secrets in YAML must be fixed first. Use `-validate` to check
the settings for normal operation.

Use `-explore access`, `-explore ai_gateway` or `-explore http` to check visibility for those
sources. An unknown target reports the valid names. Explore requires valid runtime configuration,
including `otlp.endpoint`, and reports permission guidance for supported 403 responses.

## GraphQL query fails or returns less than expected

An unentitled field fails the entire Cloudflare GraphQL query. Entitlement varies by zone. cf2otel selects from each zone's `settings.availableFields` and respects its field count, window and retention limits. A permission error can also be transient just after a token is created. Adaptive request events are sampled; rates come from the Groups dataset, not raw row counts.

## Access login gap after an outage

The REST Access log returned only about 30 hours of history in live verification. Preserve checkpoints and poll frequently. Increasing `initial_lookback` cannot recover rows no longer available through that API.

## HTTP event has no user

Per-request Cloudflare HTTP events have no Access identity. Enable `identity.enabled` and the Access login collector for inferred attribution. The match requires compatible host, IP and time and intentionally leaves ambiguous events unattributed.

## AI Gateway bodies are empty

The log list response normally has empty `request` and `response` strings. Body capture is off by default and needs the AI Gateway Read permission, `capture_bodies: true`, and separate body fetches. Review [Security and PII](security.md) before enabling it.

## AI Gateway daily cost alert

The bundled **AIGatewayDailyCostHigh** Grafana alert checks every `15m` and fires when the
rolling `24h` sum of AI Gateway-reported `gen_ai.usage.cost` on request logs exceeds $20 USD.
To investigate, group the same Loki cost query by `gen_ai_request_model` to find the models
driving the total.

Logs without a cost are omitted, and [delivery retries](delivery.md) can
repeat logs, so the sum is not an exact bill. No matching data is treated as zero, and query errors
are treated as OK. Check log delivery and Loki query health independently.

## Container is unhealthy

The health listener is loopback-only. Confirm that the config file and persistent state directory are readable or writable respectively by UID 65532, and that both secrets and the required account and OTLP settings are present.
