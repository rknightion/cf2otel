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

The certificate expiry, certificate status, tunnel unhealthy and checkpoint backlog Grafana rules
treat a no-data result as OK. Missing data does not prove that certificates, tunnels or checkpoints
are healthy. Check the collector-stale alert and telemetry delivery when these results are absent.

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
after a restart reads as healthy meanwhile, rather than alerting on the tunnel. An outage shorter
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

## Health and pipeline status endpoints

The loopback health listener (`health.listen`, default `127.0.0.1:9464`) serves two separate endpoints on loopback only and never binds externally:

Set `health.listen` to `localhost` or a loopback IP address and a numeric port from `1` to `65535`, for example `[::1]:9464`. If you have a symbolic, empty, zero or out-of-range port from an earlier configuration, replace it with a valid numeric port before upgrading; otherwise configuration validation fails and cf2otel will not start.

| Path | Purpose | Healthy | Unhealthy or not ready |
| --- | --- | --- | --- |
| `GET /healthz` | Process-only liveness | HTTP `200` with `{"status":"ok"}` | HTTP `503` when configuration is unavailable |
| `GET /statusz` | Pipeline poll freshness and per-signal OTLP delivery status | HTTP `200` with `status: "ok"` | HTTP `503` with `status: "starting"` or `status: "unhealthy"` |

`/healthz`, the `-healthcheck` CLI flag and the Helm chart probes stay process-only liveness checks. They continue to return healthy while `/statusz` reports `503`, so a transient Cloudflare or OTLP outage does not restart the container or drop it from Kubernetes readiness.

Query `/statusz` from the listener's network namespace with an HTTP client, using your configured listen address. For the default address:

```sh
curl -s http://127.0.0.1:9464/statusz
```

The health listener runs in scheduled mode, not in one-shot or bounded-window runs. Status is held in memory and starts afresh when cf2otel restarts.

`/statusz` returns a bounded JSON document without configuration values, raw error bodies, credentials or source identifiers:

```json
{
  "status": "unhealthy",
  "reasons": ["delivery_failure"],
  "started_at": "2026-12-24T12:00:00Z",
  "polls": {
    "status": "ok",
    "starting_collectors": [],
    "stale_collectors": [],
    "collectors": {
      "access.logins": {
        "status": "ok",
        "interval_seconds": 300,
        "stale_after_seconds": 900,
        "last_success_at": "2026-12-24T12:04:12Z",
        "age_seconds": 48,
        "consecutive_failures": 0
      }
    }
  },
  "delivery": {
    "status": "failing",
    "failing_signals": ["logs"],
    "signals": {
      "logs": {
        "status": "failing",
        "last_failure_at": "2026-12-24T12:04:12Z",
        "consecutive_failures": 1
      },
      "metrics": {
        "status": "ok",
        "last_success_at": "2026-12-24T12:04:30Z",
        "consecutive_failures": 0
      },
      "traces": {
        "status": "idle",
        "consecutive_failures": 0
      }
    }
  }
}
```

The `reasons` array distinguishes why `/statusz` returned `503`:

- `starting`: one or more registered collectors have not yet completed an initial successful poll, no collectors are registered, or no OTLP signal export has succeeded yet. Top-level `status` is `"starting"` when no failure condition is active.
- `stale_polls`: one or more registered collectors have exceeded their staleness threshold. Each registered collector uses `3 * interval` derived from its actual registered polling interval (for example 900 seconds for a 5-minute collector or 10800 seconds for an hourly collector). Before a collector's first success, staleness is measured from `started_at`, so a collector that never succeeds transitions from `"starting"` to `"stale"` once its age exceeds the threshold. Disabled collectors are not registered and do not affect `/statusz`.
- `delivery_failure`: the latest OTLP export failed for one or more signals. Signals (`logs`, `metrics`, `traces` and `operational_traces` once observed) are tracked independently, so a healthy signal cannot mask a failing signal. Signals that have not yet attempted an export report `"idle"` and do not block HTTP `200`. A failing signal returns to `"ok"` once a subsequent export for that signal succeeds.

The `cf2otel-collector-stale` Grafana alert also uses three intervals, but its thresholds are set when the alert is generated. Regenerate the alert with the matching `GRAFANA_*_INTERVAL_SECONDS` settings if you change deployment intervals.

After a successful poll, a failed poll remains fresh until the last success exceeds the threshold. For a stale collector, check its failure count and the application logs for the cause. For a delivery failure, check the named signal and the OTLP destination. An idle signal has not confirmed delivery. `/statusz` does not measure checkpoint backlog, so also check [polling and backlog](#slow-polling-or-a-growing-collection-backlog).

## Container is unhealthy

The health listener is loopback-only. Confirm that the config file and persistent state directory are readable or writable respectively by UID 65532, and that both secrets and the required account and OTLP settings are present.
