# cf2otel - Cloudflare exporter for OpenTelemetry

[![Docs](https://img.shields.io/badge/docs-m7kni.io-003f40)](https://m7kni.io/cf2otel/)
[![Release](https://img.shields.io/github/v/release/rknightion/cf2otel)](https://github.com/rknightion/cf2otel/releases/latest)
[![CI](https://github.com/rknightion/cf2otel/actions/workflows/ci.yml/badge.svg)](https://github.com/rknightion/cf2otel/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/rknightion/cf2otel/badge)](https://scorecard.dev/viewer/?uri=github.com/rknightion/cf2otel)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue)](LICENSE)

cf2otel polls Cloudflare's REST and GraphQL APIs for Zero Trust Access, HTTP traffic, DNS, WAF
and AI Gateway telemetry. One Go binary sends OpenTelemetry logs, metrics and traces to Grafana
Cloud or another OTLP receiver over HTTP or gRPC without requiring Cloudflare Enterprise Logpush.
It can also expose an [optional Prometheus endpoint](docs/configuration.md#optional-prometheus-pull-endpoint).

It is an outbound-only poller whose Cloudflare client issues read-only REST `GET` and GraphQL queries. Raw HTTP events come from Cloudflare's sampled `httpRequestsAdaptive` dataset (aggregate rates come from `*Groups`), and AI Gateway metrics are derived from the REST log collector while GraphQL Groups ingestion lag remains unbounded.

```mermaid
flowchart LR
  subgraph CF["Cloudflare read APIs"]
    REST["REST GET APIs (Access, AI Gateway, Audit, Inventory)"]
    GQL["GraphQL Analytics API (HTTP, WAF, DNS, Workers, Platform)"]
  end

  subgraph APP["cf2otel (single Go binary)"]
    POLL["Scheduled pollers + shared rate limiter"]
    STATE["Persistent checkpoints"]
    POLL --- STATE
  end

  subgraph OUT["Telemetry backends"]
    OTLP["OTLP HTTP / gRPC (Grafana Cloud or OTLP collector)"]
    PROM["Optional Prometheus /metrics"]
  end

  REST --> POLL
  GQL --> POLL
  POLL -->|"Logs, metrics, GenAI traces"| OTLP
  POLL -->|"Metrics (opt-in)"| PROM
```

## What it collects

Collectors are grouped by domain and configured individually in YAML or via `CF2OTEL_` environment variables. See the [signal catalogue](docs/signals.md) and [configuration reference](docs/configuration.md) for defaults, entitlements and cardinality caps.

| Area | Coverage |
| --- | --- |
| Zero Trust and identity | Access logins, login aggregates, SCIM updates, seats and inventory; Gateway DNS; Tunnels, WARP fleet and DEX tests (opt-in) |
| Edge, security and DNS | Sampled HTTP request events (default `access_protected` scope) and HTTP metrics; Firewall and WAF events and metrics; DNS events and metrics; Web Analytics (RUM); Turnstile; SSL certificate packs, healthchecks and load balancers (opt-in) |
| AI and developer platform | AI Gateway logs, metrics and OpenTelemetry GenAI spans (with optional caller `traceparent` linking and capped opt-in body capture); Workers, Workers AI, D1, KV, R2, Durable Objects, Queues, Email Routing and Email Sending |
| Operations and self-observability | Audit logs, Logpush health and failures, Cloudflare Statuspage (opt-in), and exporter scrape and checkpoint health signals |

A provisioned Grafana dashboard is included at [dashboards/cf2otel.json](dashboards/cf2otel.json), with Grafana-managed alert rules under [alerts/grafana-managed](alerts/grafana-managed).

## Quick start

Create a Cloudflare API token with [read permissions for the collectors you enable](docs/security.md#cloudflare-permission-groups).
Copy [config.example.yaml](config.example.yaml), set `cloudflare.account_id` and `otlp.endpoint`,
and supply secrets through environment variables only. After starting the exporter,
[check for the first signals](docs/getting-started.md#check-output).

### Container

Run the non-root distroless image from GHCR with a writable state directory owned by UID `65532`:

```sh
docker run --rm --read-only --user 65532:65532 \
  -v /path/to/config.yaml:/etc/cf2otel/config.yaml:ro \
  -v /path/to/state:/var/lib/cf2otel \
  -e CF2OTEL_CLOUDFLARE__API_TOKEN \
  -e CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN \
  ghcr.io/rknightion/cf2otel:<release-tag> \
  -config /etc/cf2otel/config.yaml
```

For a plain OTLP collector without Grafana Cloud authentication, omit `CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN` and leave `otlp.grafana_cloud.instance_id` empty. A reference Compose file is in [deploy/docker-compose.yaml](deploy/docker-compose.yaml).

### Kubernetes (Helm)

Install the single-replica StatefulSet chart from GHCR with credentials referenced from a Kubernetes Secret (see [charts/cf2otel/README.md](charts/cf2otel/README.md)):

```sh
helm install cf2otel oci://ghcr.io/rknightion/charts/cf2otel -f private-values.yaml
```

### Release binaries

Prebuilt Linux, macOS and Windows archives with SHA-256 checksums, keyless Cosign signature bundles and SBOMs are published on [GitHub Releases](https://github.com/rknightion/cf2otel/releases). See [Verify release binaries](docs/getting-started.md#verify-release-binaries) before installing an archive.

## Documentation

Full documentation is published at [m7kni.io/cf2otel](https://m7kni.io/cf2otel/):

- [Getting started](docs/getting-started.md) - container setup, permissions and first Loki query
- [Configuration](docs/configuration.md) and [environment variables](docs/env-vars.md) - collectors, scopes, rate limits and denylists
- [Signal catalogue](docs/signals.md) and [telemetry reference](docs/telemetry.md) - OTLP logs, metrics, GenAI spans and semantic conventions
- [Security and PII](docs/security.md) - read-only API posture, secret handling and redaction
- [Comparison](docs/comparison.md) - trade-offs against other Cloudflare exporters and native AI Gateway OTel export
- [Troubleshooting](docs/troubleshooting.md) - entitlements, checkpoints and rate limits

## Build and check

Install Go, just and uv. The setup recipe installs the pinned development tools.

```sh
just setup
just check
```

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request. Report problems and request changes in [GitHub issues](https://github.com/rknightion/cf2otel/issues). Report a security problem privately through the repository's Security tab, never in an issue.

## Licence

Apache-2.0. See [LICENSE](LICENSE).
