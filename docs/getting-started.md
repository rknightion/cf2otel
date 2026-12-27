---
kind: guide
reader: operator
---

# Getting started

cf2otel needs a Cloudflare API token with [read permissions for the collectors you enable](security.md#cloudflare-permission-groups), an account ID, and an OTLP destination. Supply the Cloudflare token and any OTLP credentials through environment variables. Put non-secret settings in a YAML file based on [`config.example.yaml`](https://github.com/rknightion/cf2otel/blob/main/config.example.yaml).

## Run the container

Create a writable state directory owned by the container user (UID 65532), and a configuration file readable by that user. Supply the Cloudflare token and, for Grafana Cloud, the OTLP token at runtime:

```sh
docker run --rm --read-only --user 65532:65532 \
  -v /path/to/config.yaml:/etc/cf2otel/config.yaml:ro \
  -v /path/to/state:/var/lib/cf2otel \
  -e CF2OTEL_CLOUDFLARE__API_TOKEN \
  -e CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN \
  ghcr.io/rknightion/cf2otel:<release-tag> \
  -config /etc/cf2otel/config.yaml
```

Run `cf2otel --help` or `cf2otel -h` to list the command-line flags without loading configuration. Other arguments are still validated, so invalid flags or incompatible options cause an error instead of showing help.

Set `cloudflare.account_id` and `otlp.endpoint` in YAML, or use the matching environment variables. For Grafana Cloud also set `otlp.grafana_cloud.instance_id` (and the token above). For a plain OTLP collector, such as `http://collector.example:4318`, omit both: no credentials are needed and no `Authorization` header is sent. The OTLP endpoint is the root URL of the destination's OTLP gateway. The default protocol is HTTP; gRPC is also supported.

The example enables the default collectors and leaves opt-in collectors disabled. AI Gateway metrics are supplied by the REST log collector because GraphQL Groups ingestion lag is unbounded. Start with the default `http.scope: access_protected` so request events are restricted to hosts found in Access applications. See [Configuration](configuration.md) before using the broader `hosts` or `all` scopes.

The [Compose example](https://github.com/rknightion/cf2otel/blob/main/deploy/docker-compose.yaml) labels the container for a five-minute Watchtower schedule and zero cooldown when per-container schedules are enabled. It does not run Watchtower or change the configured image tag. If your Watchtower instance uses the `fastlane` scope, restore the `com.centurylinklabs.watchtower.scope: fastlane` label when adopting this example; otherwise that instance will not select the container.

## Verify release binaries

Each GitHub Release (both stable releases and `v<version>-rc.<n>` release candidates) publishes `cf2otel_<version>_SHA256SUMS` alongside a keyless Cosign Sigstore bundle (`cf2otel_<version>_SHA256SUMS.sigstore.json`). Verify the signature on `cf2otel_<version>_SHA256SUMS` before checking any archive against it.

Signing runs inside the pinned `rknightion/.github` reusable workflow (`binaries.yml`) using GitHub Actions OIDC (`https://token.actions.githubusercontent.com`), so the certificate Subject Alternative Name names that reusable workflow rather than `rknightion/cf2otel`. Always constrain `--certificate-github-workflow-repository` and `--certificate-github-workflow-ref` alongside `--certificate-identity-regexp` so only runs from this repository's `main` branch pass.

Download your platform archive, `cf2otel_<version>_SHA256SUMS` and `cf2otel_<version>_SHA256SUMS.sigstore.json` (where `<version>` is the release version without the leading `v`, for example `0.23.3` or `0.23.3-rc.2`), then verify the manifest and archive with Cosign v3+:

```sh
cosign verify-blob \
  --bundle "cf2otel_<version>_SHA256SUMS.sigstore.json" \
  --certificate-identity-regexp '^https://github\.com/rknightion/\.github/\.github/workflows/binaries\.yml@[0-9a-f]{40}$' \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  --certificate-github-workflow-repository "rknightion/cf2otel" \
  --certificate-github-workflow-ref "refs/heads/main" \
  "cf2otel_<version>_SHA256SUMS"

sha256sum --ignore-missing -c "cf2otel_<version>_SHA256SUMS"
```

On macOS, replace `sha256sum` with `shasum -a 256`. `cosign verify-blob` prints `Verified OK`.

To restrict verification to a specific release path or pin a single `rknightion/.github` commit SHA, add `--certificate-github-workflow-name` (and optionally `--certificate-github-workflow-trigger`) or replace `--certificate-identity-regexp` with `--certificate-identity` pointing at the exact reusable workflow ref pinned in the release workflow:

| Release type | Calling workflow | `--certificate-github-workflow-name` | `--certificate-github-workflow-trigger` |
| --- | --- | --- | --- |
| Stable release | [`release-please.yml`](https://github.com/rknightion/cf2otel/blob/main/.github/workflows/release-please.yml) | `Release` | `push` |
| Release asset rebuild | [`release-assets.yml`](https://github.com/rknightion/cf2otel/blob/main/.github/workflows/release-assets.yml) | `Release assets` | `workflow_dispatch` |
| Release candidate | [`auto-rc.yml`](https://github.com/rknightion/cf2otel/blob/main/.github/workflows/auto-rc.yml) | `auto-rc` | `workflow_run` |

You can also verify archive SLSA build provenance with `gh attestation verify` (`--signer-repo rknightion/.github` is required because provenance is attested by the same reusable workflow, and the subject must be an archive rather than `SHA256SUMS`):

```sh
gh attestation verify "cf2otel_<version>_linux_amd64.tar.gz" \
  -R rknightion/cf2otel \
  --signer-repo rknightion/.github
```

## Check output

The state directory holds checkpoints. Keep it on persistent storage across restarts. The loopback health endpoint defaults to `127.0.0.1:9464`: `/healthz` reports process liveness for the image's `-healthcheck` CLI probe, and `/statusz` reports poll freshness and per-signal OTLP delivery status (see [health and pipeline status endpoints](troubleshooting.md#health-and-pipeline-status-endpoints)). In Loki, OTLP log attributes are structured metadata. A query starts with the service label, for example:

```logql
{service_name="cf2otel"} | event_name="cloudflare.access.login"
```

Check [Signals](signals.md) for metric names and the GenAI trace mapping. A successful poll with no new events may emit no event log; inspect scrape and checkpoint metrics before treating that as a failure.
