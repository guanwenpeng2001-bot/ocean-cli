---
name: ocean-campaign-v3
description: Operating Ocean Engine Experience Version (v3.0) two-tier Project + Promotion structure for Game UA.
---
# Ocean Engine v3.0 Campaign Workflow (Project + Promotion)

## Two-Tier Architecture
Ocean Engine v3.0 replaces legacy 3-tier Campaign/Ad/Creative with:
- **Project (项目)** (`/open_api/v3.0/project/*`): Owns `landing_type`, `app_promotion_type`, `delivery_mode` (`MANUAL` / `PROCEDURAL`), `asset_type`, `external_action`, `deep_external_action`, `deep_bid_type`, `audience`, `budget`, `schedule_type`, and `track_url_setting`.
- **Promotion (广告)** (`/open_api/v3.0/promotion/*`): Owns `promotion_materials` (videos, images, titles, call_to_action, anchor), `budget` (when project budget is not set), `bid`, `cpa_bid`, `roi_goal`, and `native_setting`.

## Game UA Standard Creation Flow (Gravity Engine + Ocean Engine)
1. **Verify assets & events first**:
   - `ocean asset +list-apps --advertiser-id <id>`
   - `ocean asset +list-events --advertiser-id <id> --asset-id <asset_id>`
   - Bind Gravity Engine click/impression tracking URLs via `ocean asset +bind-tracking-url` or pass `track_url_setting` inside `project/create`.
2. **Inspect exact v3.0 schema offline**:
   - `ocean schema project.create.v3.0`
   - `ocean schema promotion.create.v3.0`
3. **Dry-run & create in DISABLED state**:
   - `ocean project +batch-create --advertiser-id <id> --file @projects.json --dry-run`
   - `ocean project +batch-create --advertiser-id <id> --file @projects.json` (defaults to `operation: "DISABLE"`).
4. **Attach materials & enable only after audit**:
   - `ocean promotion +batch-create --advertiser-id <id> --file @promotions.json`
   - Check rejections: `ocean promotion +reject-reasons --advertiser-id <id> --ids <id1,id2>`
   - Enable with explicit confirmation: `ocean project +enable --advertiser-id <id> --ids <id1> --yes`

## Live Tuning Guardrails
- Budget adjustment: `ocean project +set-budget --ids <id> --budget 500 --dry-run` then `--yes`.
- ROI goal adjustment: `ocean project +set-roi --ids <id> --roi 0.35 --dry-run` then `--yes`.
- Never pause via `schedule_time`; always use `ocean project +pause --ids <id>`.
