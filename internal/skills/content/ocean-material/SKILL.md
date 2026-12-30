---
name: ocean-material
description: Video/image MD5 upload, async upload fallback, cross-account 2D matrix push, and safe promotion material updates.
---
# Ocean Engine Material & Asset Operations

## 1. Video Upload (`material +upload-video`)
- `2/file/video/ad` (`UPLOAD_BY_FILE`) requires lowercase hex MD5 (`video_signature`) and enforces a **10-second hard timeout**.
- `ocean material +upload-video --advertiser-id <id> --file ./video.mp4` automatically computes MD5 and uploads via multipart.
- For large videos or slow links, pass `--by-url <https_url>` (uses `UPLOAD_BY_URL` or async `2/file/video/ad/async/`).

## 2. Cross-Account Material Push (`material +push`)
- `2/file/material/bind` enforces a 2D matrix constraint:
  - `len(target_advertiser_ids) <= 50`
  - `len(material_ids) <= 50`
  - `len(target_advertiser_ids) * len(material_ids) <= 1000`
- `ocean material +push --advertiser-id <src> --targets <id1,id2,...> --video-ids <v1,v2,...>` automatically tiles requests into valid batches and merges results into a single partial-failure ledger.

## 3. Safe Material Replacement (`promotion +update-materials`)
- Raw `v3.0/promotion/update` overwrites the entire `video_material_list` or `title_material_list`.
- Use `ocean promotion +update-materials --advertiser-id <id> --promotion-id <pid> --append-videos <v1,v2>` (read-modify-write) to preserve existing approved creatives.
