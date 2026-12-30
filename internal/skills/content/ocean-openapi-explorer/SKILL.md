---
name: ocean-openapi-explorer
description: Discover any of the 386 embedded Ocean Engine AD endpoints offline via ocean schema and call them safely.
---
# Ocean Engine OpenAPI Explorer (386 Embedded Endpoints)

All 386 Ocean Engine AD & Game UA endpoints are compiled into the binary from the official `ad_open_sdk_go` SDK.

## 1. Discover Endpoints Offline
```bash
# List all domains and counts
ocean schema

# Filter by domain
ocean schema --domain project
ocean schema --domain asset
ocean schema --domain material

# Full-text search across paths, IDs, and descriptions
ocean schema --search roi
ocean schema --search event_manager
ocean schema --search anchor
```

## 2. Inspect Request Parameters, Enums & Nested Models
```bash
ocean schema project.create.v3.0
ocean schema tools.event.all_assets.list.2
ocean schema /open_api/v3.0/promotion/update/
```
The output includes `method`, `path`, `params`, expanded `body` fields with enum values and Chinese descriptions, `_meta.risk`, `_meta.batch_cap`, and `doc_url`.

## 3. Execute Safely
```bash
# Tier 2 typed domain call (schema-aware + guardrails + audit)
ocean project call project.list.v3.0 --params '{"advertiser_id": 123456, "page_size": 20}'

# Tier 3 raw API escape hatch (still enforces guardrails + audit)
ocean api GET /open_api/v3.0/project/list/ --params '{"advertiser_id": 123456}'
```
Always pass `--dry-run` first for any `spend-write` or `destructive-write` endpoint.
