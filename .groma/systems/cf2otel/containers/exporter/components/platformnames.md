---
type: C4 Component
title: Platform resource names
status: stable
groma:
  id: platformnames
  parent: exporter
  code:
    - scanner: go
      file: internal/platformnames/platformnames.go
  technology: Go
description: Name lookup and label caps for platform collectors
---

Shared by the D1, Durable Objects, Workers KV and Queues collectors: resolves resource IDs to names over paginated REST lists, caches them for an hour, and caps the names a metric can carry.

## Relationships

| Source | Target | Description | Technology |
| --- | --- | --- | --- |
| [internal/platformnames/platformnames.go](../../../../../../internal/platformnames/platformnames.go) | [internal/cfapi/client.go](../../../../../../internal/cfapi/client.go) | Queries Cloudflare | cfapi REST/GraphQL |
