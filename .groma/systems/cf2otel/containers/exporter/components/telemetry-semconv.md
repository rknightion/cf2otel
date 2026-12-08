---
type: C4 Component
title: Generated semantic conventions (internal/telemetry/semconv)
status: stable
groma:
  id: telemetry-semconv
  parent: exporter
  code:
    - scanner: go
      file: internal/telemetry/semconv/attributes.go
    - scanner: go
      file: internal/telemetry/semconv/events.go
    - scanner: go
      file: internal/telemetry/semconv/metrics.go
    - scanner: go
      file: internal/telemetry/semconv/spans.go
  technology: Go
description: Weaver-generated attribute keys, metric metadata, fixed span names and event names
---
