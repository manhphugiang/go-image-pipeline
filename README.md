# Go-Image-Pipeline

A concurrent Thumbnail, Watermark & EXIF Processor written in Go using the standard library `image` packages, a channel-based worker pipeline, an HTTP multipart upload + gallery web UI with Prometheus `/metrics` on `:8080`, graceful `SIGTERM` shutdown, and a batch worker CLI mode for Argo Workflows over a shared PVC.
