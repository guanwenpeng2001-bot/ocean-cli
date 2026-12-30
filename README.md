# ocean-cli

Agent-first single-binary CLI for **Ocean Engine (巨量引擎) Marketing API v3.0 & v2**, modeled on `lark-cli`'s 3-tier architecture with local financial guardrails for real-money ad operations.

## Architecture Highlights

- **3-Tier Command Surface**:
  - **Tier 1 (`+shortcuts`)**: 28 high-frequency Game UA commands (`project +set-budget`, `project +batch-create`, `promotion +update-materials`, `material +upload-video`, `material +push`, `report +daily`, etc.) with automatic 10-item chunking, 2D matrix tiling (`<=50 × <=50, product <= 1000`), MD5 hashing, and read-modify-write material updates.
  - **Tier 2 (`ocean <domain> call <endpoint-id>`)**: Direct typed invocation of **386 embedded Ocean Engine AD endpoints** across 10 domains (`account`, `fund`, `asset`, `material`, `audience`, `project`, `promotion`, `comment`, `report`, `tools`).
  - **Tier 3 (`ocean api <GET|POST> <path>`)**: Raw Open API escape hatch with the same local guardrails, auto-auth, and audit logging.
- **Offline Schema Catalog (`ocean schema`)**: Auto-generated via Go AST from official `github.com/oceanengine/ad_open_sdk_go` and embedded via `embed.FS` (**386 AD endpoints, 657 models, ~99 KB gzipped**).
- **Embedded Agent Skills (`ocean skills`)**: 5 compiled-in operating guides (`ocean-shared`, `ocean-campaign-v3`, `ocean-material`, `ocean-report`, `ocean-openapi-explorer`).
- **Financial Safety & Ocean Engine Trap Protection**:
  - 4-level risk classification (`read` / `write` / `spend-write` / `destructive-write`).
  - **Exit Code `10`** confirmation gate for `spend-write` & `destructive-write` unless `--yes` is passed; `--dry-run` always returns Exit `0` with full spend impact preview.
  - **Exit Code `2`** partial batch failure ledger (`data.succeeded` / `data.failed`) when Ocean Engine returns HTTP 200 `code=0` with `data.errors[]`.
  - Local per-profile guardrails (`read_only`, `default_create_status: "DISABLE"`, `max_single_budget_cny`, `max_budget_increase_pct`, `max_batch_size`, `allowed_advertiser_ids`).
  - Hard-blocks Ocean Engine's real-money traps (336-zero `schedule_time`, empty `audience` clearing to UNLIMITED on `project/update`, `BUDGET_MODE_INFINITE`).
  - OS Keychain secret storage (Windows Credential Manager) + `~/.ocean-cli/locks/` cross-process file lock protecting single-use `refresh_token`.
  - Append-only `~/.ocean-cli/audit.jsonl` audit log for all write/dry-run/blocked attempts.

## Installation & Build

```bash
# Install directly via Go (Go 1.22+)
go install github.com/guanwenpeng2001-bot/ocean-cli/cmd/ocean@latest
```

Or build from source:

```powershell
# Run all unit tests
go test ./...

# Build standalone binary
go build -o bin/ocean.exe ./cmd/ocean

# (Optional) Regenerate embedded schema catalog from official ad_open_sdk_go
git clone --depth 1 https://github.com/oceanengine/ad_open_sdk_go .sdk_cache/ad_open_sdk_go
go run ./cmd/gen-schema -sdk .sdk_cache/ad_open_sdk_go -out internal/schema/catalog.json.gz
```

## Quick Start

```powershell
# 1. Add profile (secret is saved to OS Keychain, never plaintext config)
ocean profile add prod --app-id <APP_ID> --app-secret <APP_SECRET> --default-advertiser-id <ADV_ID>

# 2. Generate OAuth2 authorize URL, approve in browser, then exchange auth_code
ocean auth login --no-wait --redirect-uri http://127.0.0.1:8765/callback
ocean auth exchange --code <AUTH_CODE>

# 3. Verify setup
ocean doctor

# 4. Explore 386 embedded schemas & Agent skills offline
ocean schema
ocean schema --domain project --format table
ocean schema project.create.v3.0
ocean skills list
ocean skills read ocean-shared
```

## License

[MIT](./LICENSE)
