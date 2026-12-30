---
name: ocean-shared
description: Core operating protocol, financial guardrails, exit codes, and Ocean Engine API traps for ocean-cli.
---
# Ocean CLI Shared Operating Protocol

Read this skill before executing any mutating command against Ocean Engine (巨量引擎).

## 1. Command Hierarchy
1. **Tier 1 (`+shortcuts`)**: High-frequency business helpers with built-in chunking, MD5 hashing, and safety defaults (e.g. `ocean project +set-budget`, `ocean material +push`).
2. **Tier 2 (`ocean <domain> call <endpoint-id>`)**: Direct typed invocation of any of the 386 embedded Ocean Engine AD endpoints with schema validation and guardrails.
3. **Tier 3 (`ocean api <GET|POST> <path>`)**: Raw Open API escape hatch (still enforces local guardrails and audit logging).

## 2. Exit Codes & Financial Confirmation Gate
- `0`: Full success.
- `1`: Fatal error, API error, or local guardrail block.
- `2`: **Partial batch failure** — HTTP 200 `code=0`, but `data.errors[]` or `data.fail_list[]` contains failed items. Inspect `data.failed` and retry only failed IDs.
- `10`: **Confirmation required** (`spend-write` or `destructive-write` without `--yes`). Always preview with `--dry-run` first, confirm spend impact with the user, then re-run with `--yes`.

## 3. Six Hard-Blocked Ocean Engine Traps
1. **Never pass 336 `'0'`s in `schedule_time`** to pause an ad — Ocean Engine treats all-0s as 24x7 delivery! Use `ocean project +pause`.
2. **Never pass `[]` or `"NONE"` inside `audience`** on `project/update` unless you intend to clear targeting to UNLIMITED (通投). Omit unchanged fields or pass `--confirm-broad-targeting`.
3. **`promotion/update` overwrites the entire `video_material_list` / `title_material_list`**. Use `ocean promotion +update-materials --append/--remove` for read-modify-write.
4. **All creates default to `operation: "DISABLE"`** when `guardrails.default_create_status` is `"DISABLE"`. Verify setup before running `+enable`.
5. **10-item batch cap** on v3.0 status/budget/bid/delete endpoints, and **2D matrix cap** (`<=50 targets`, `<=50 materials`, `targets * materials <= 1000`) on `file/material/bind`. Use `+shortcuts` for automatic chunking.
6. **64-bit IDs**: Always pass `advertiser_id`, `project_id`, `promotion_id`, `material_id`, and `asset_id` as quoted strings or JSON integers — never lose precision in float64.

## 4. Input Safety
- `--params` and `--data` accept inline JSON, `@relative/path.json`, or `-` (stdin).
- Absolute paths and `..` path traversal are rejected by design.
