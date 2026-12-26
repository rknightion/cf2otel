# cf2otel Helm chart

The chart runs one outbound-only cf2otel poller. Its checkpoint directory is a
persistent volume. A second replica would race on checkpoints, so the chart
always renders one StatefulSet replica. It creates only the headless Service
required to govern the StatefulSet, with no exposed port or host networking.

Create a Kubernetes Secret named `cf2otel` with keys `cloudflare-api-token` and
`otlp-token`, or change the `existingSecret` values to reference an existing
Secret. Supply account and Grafana instance identifiers through a private
values file. Keep credentials out of values files by referencing existing
Secrets. The chart never renders a Secret.

```yaml
config:
  cloudflare:
    account_id: "<account-id>"
  otlp:
    endpoint: "https://<otlp-gateway>/otlp"
    grafana_cloud:
      instance_id: "<instance-id>"
```

Install with:

```sh
helm install cf2otel oci://ghcr.io/rknightion/charts/cf2otel -f private-values.yaml
```

The application health listener stays on Pod loopback;
the readiness and liveness probes invoke the binary's `-healthcheck` flag inside
the container. The pod uses non-root UID 65532, a read-only root filesystem,
runtime-default seccomp, no Linux capabilities and no mounted Kubernetes API
token. Keep the checkpoint PVC when replacing the release if continuity matters.

## OTLP headers and TLS files

For an endpoint that needs a custom `Authorization` header, use an `https://`
endpoint and create a Secret named `otlp-headers` in the release namespace.
Store the full header value, including any authentication scheme, under the
`authorization` key. Leave `config.otlp.grafana_cloud.instance_id` and the value
of the required `otlp-token` key in the existing `cf2otel` Secret empty, so
Grafana Cloud authentication does not replace the custom header.

```yaml
extraEnv:
  - name: CF2OTEL_OTLP__HEADERS__AUTHORIZATION
    valueFrom:
      secretKeyRef:
        name: otlp-headers
        key: authorization
```

To import every entry in a dedicated Secret, use `extraEnvFrom` with a
`secretRef` instead. The Secret keys must match the environment variable names.

For a private CA, mount a Secret named `otlp-tls` from the release namespace
and point the exporter at its `ca.crt` file. For mutual TLS, also put `tls.crt`
and `tls.key` in the Secret and set both client environment variables shown
below. Use an `https://` endpoint. If you combine this with the header example,
put all the environment entries in one `extraEnv` list.

```yaml
extraEnv:
  - name: OTEL_EXPORTER_OTLP_CERTIFICATE
    value: /etc/otlp-tls/ca.crt
  - name: OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE
    value: /etc/otlp-tls/tls.crt
  - name: OTEL_EXPORTER_OTLP_CLIENT_KEY
    value: /etc/otlp-tls/tls.key
extraVolumes:
  - name: otlp-tls
    secret:
      secretName: otlp-tls
      defaultMode: 0440
extraVolumeMounts:
  - name: otlp-tls
    mountPath: /etc/otlp-tls
    readOnly: true
```

Restart the pod after changing these Secrets so cf2otel reads the new values
and files.

<!-- x-release-please-start-version -->
Chart and app version: 0.26.1.
<!-- x-release-please-end -->
