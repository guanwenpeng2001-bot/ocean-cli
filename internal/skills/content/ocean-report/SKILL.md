---
name: ocean-report
description: Pull project, promotion, and material performance metrics with pagination, jq filtering, and table/CSV export.
---
# Ocean Engine Reporting & Analytics

## Quick Daily Pull
```bash
ocean report +daily --advertiser-id <id> --start 2026-12-23 --end 2026-12-30 --level project --format table
ocean report +materials --advertiser-id <id> --start 2026-12-23 --end 2026-12-30 --format csv
```

## Pagination & Built-in jq
- Use `--page-all --page-limit 20 --page-delay 150ms` to pull multi-page lists without exceeding QPS.
- Use `-q / --jq` to extract fields directly without spawning external `jq`:
  ```bash
  ocean report +daily --advertiser-id <id> --start 2026-12-29 --end 2026-12-30 \
    --jq '.data.list[] | {id: .project_id, cost: .stat_cost, convert: .convert_cnt}'
  ```

## Notes on Custom Reporting
- For granular breakdowns (`stat_time_day`, `cdp_project_id`, `cdp_promotion_id`, `material_id`), inspect `ocean schema report.custom.get.v3.0`.
- Combine Ocean Engine cost/impressions/clicks with Gravity Engine LTV/ROI reports for full Game UA payback analysis.
