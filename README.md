# Go-Image-Pipeline

A concurrent **Thumbnail, Watermark & EXIF Processor** written in Go using the standard library `image` packages, a 3-stage channel-based worker pipeline, an HTTP multipart upload + gallery web UI with Prometheus `/metrics` on `:8080`, graceful `SIGTERM` shutdown, and a sharded batch worker CLI mode for Argo Workflows over a shared PVC.

## Features

- **Pure-Go Image Processing (`internal/processor`)**:
  - Aspect-ratio-preserving bilinear thumbnail resizing (`ResizeFit`).
  - Semi-transparent badge watermarking with embedded 5x7 bitmap glyphs (`Watermark`).
  - Supports JPEG, PNG, and GIF inputs with zero external C/Go dependencies.
- **EXIF & Metadata Extractor (`internal/exif`)**:
  - Parses JPEG `APP1` TIFF IFD0/ExifSubIFD tags (`Make`, `Model`, `Orientation`, `ExposureTime`, `FNumber`, `ISO`, `FocalLength`, `DateTimeOriginal`) and PNG `tEXt` chunks.
- **Concurrent Channel Pipeline (`internal/pipeline`)**:
  - 3-stage fan-out/fan-in pipeline (`EXIF decode` → `worker pool` → `storage sink`) with `context.Context` cancellation.
- **HTTP Server & Gallery UI (`internal/server`)**:
  - `GET /`: Embedded dark-mode Gallery & Multipart Upload Web UI.
  - `POST /api/upload`: Multipart image upload (`files` / `file`, `watermark`, `thumb_width`, `thumb_height`).
  - `GET /api/images`, `GET /api/images/{id}`: JSON gallery metadata & EXIF endpoints.
  - `GET /files/{kind}/{filename}`: Safe artifact serving (`originals`, `thumbnails`, `watermarked`).
  - `GET /healthz`, `GET /readyz`: Kubernetes health probes.
  - `GET /metrics`: Prometheus exposition metrics (`image_pipeline_jobs_total`, `image_pipeline_jobs_in_flight`, `image_pipeline_processing_duration_seconds`, `image_pipeline_bytes_processed_total`, `image_pipeline_exif_extracted_total`, `image_pipeline_gallery_items`).
- **Argo Workflows Batch Mode (`batch` subcommand)**:
  - Processes a shared PVC directory with deterministic `--shard-index` / `--shard-total` fan-out and writes a `manifest.json` summary.

## Usage

### Run HTTP Server
```bash
go run . serve --addr :8080 --data-dir ./data --workers 4
```

### Run Argo Batch Worker
```bash
go run . batch \
  --input-dir /pvc/input \
  --output-dir /pvc/output \
  --manifest /pvc/output/manifest-0.json \
  --shard-index 0 \
  --shard-total 2 \
  --watermark "argo-batch"
```

### Run Tests
```bash
go test -v -race ./...
```

## Container Image

Multi-arch (`linux/amd64`, `linux/arm64`) image built via GitHub Actions:
`ghcr.io/manhphugiang/go-image-pipeline:latest`
