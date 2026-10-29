package metrics

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

// Registry tracks Prometheus-compatible metrics for the image pipeline.
type Registry struct {
	jobsProcessedHTTP  atomic.Int64
	jobsFailedHTTP     atomic.Int64
	jobsProcessedBatch atomic.Int64
	jobsFailedBatch    atomic.Int64
	jobsInFlight       atomic.Int64

	bytesInput       atomic.Int64
	bytesThumbnail   atomic.Int64
	bytesWatermarked atomic.Int64

	exifPresent atomic.Int64
	exifAbsent  atomic.Int64
	gallerySize atomic.Int64

	histMu      sync.Mutex
	histBuckets [10]uint64
	histCount   uint64
	histSum     float64
}

// NewRegistry creates a new metrics Registry.
func NewRegistry() *Registry {
	return &Registry{}
}

// IncInFlight increments the active in-flight job gauge.
func (r *Registry) IncInFlight() { r.jobsInFlight.Add(1) }

// DecInFlight decrements the active in-flight job gauge.
func (r *Registry) DecInFlight() { r.jobsInFlight.Add(-1) }

// SetGallerySize updates the current gallery item count gauge.
func (r *Registry) SetGallerySize(n int64) { r.gallerySize.Store(n) }

// RecordSuccess records a completed job, its duration, byte sizes, and EXIF presence.
func (r *Registry) RecordSuccess(mode string, d time.Duration, inBytes, thumbBytes, wmBytes int, hasEXIF bool) {
	if mode == "batch" {
		r.jobsProcessedBatch.Add(1)
	} else {
		r.jobsProcessedHTTP.Add(1)
	}
	r.bytesInput.Add(int64(inBytes))
	r.bytesThumbnail.Add(int64(thumbBytes))
	r.bytesWatermarked.Add(int64(wmBytes))
	if hasEXIF {
		r.exifPresent.Add(1)
	} else {
		r.exifAbsent.Add(1)
	}
	r.observeDuration(d.Seconds())
}

// RecordFailure records a failed job for the given mode ("http" or "batch").
func (r *Registry) RecordFailure(mode string) {
	if mode == "batch" {
		r.jobsFailedBatch.Add(1)
	} else {
		r.jobsFailedHTTP.Add(1)
	}
}

func (r *Registry) observeDuration(sec float64) {
	r.histMu.Lock()
	defer r.histMu.Unlock()
	r.histCount++
	r.histSum += sec
	for i, bound := range durationBuckets {
		if sec <= bound {
			r.histBuckets[i]++
		}
	}
}

// Handler returns an http.Handler serving Prometheus exposition format on /metrics.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")

		fmt.Fprintln(w, "# HELP image_pipeline_jobs_total Total number of image processing jobs by mode and status.")
		fmt.Fprintln(w, "# TYPE image_pipeline_jobs_total counter")
		fmt.Fprintf(w, "image_pipeline_jobs_total{mode=\"http\",status=\"processed\"} %d\n", r.jobsProcessedHTTP.Load())
		fmt.Fprintf(w, "image_pipeline_jobs_total{mode=\"http\",status=\"failed\"} %d\n", r.jobsFailedHTTP.Load())
		fmt.Fprintf(w, "image_pipeline_jobs_total{mode=\"batch\",status=\"processed\"} %d\n", r.jobsProcessedBatch.Load())
		fmt.Fprintf(w, "image_pipeline_jobs_total{mode=\"batch\",status=\"failed\"} %d\n", r.jobsFailedBatch.Load())

		fmt.Fprintln(w, "# HELP image_pipeline_jobs_in_flight Number of image processing jobs currently in flight.")
		fmt.Fprintln(w, "# TYPE image_pipeline_jobs_in_flight gauge")
		fmt.Fprintf(w, "image_pipeline_jobs_in_flight %d\n", r.jobsInFlight.Load())

		fmt.Fprintln(w, "# HELP image_pipeline_gallery_items Current number of processed items in the gallery.")
		fmt.Fprintln(w, "# TYPE image_pipeline_gallery_items gauge")
		fmt.Fprintf(w, "image_pipeline_gallery_items %d\n", r.gallerySize.Load())

		fmt.Fprintln(w, "# HELP image_pipeline_bytes_processed_total Total bytes processed by pipeline stage.")
		fmt.Fprintln(w, "# TYPE image_pipeline_bytes_processed_total counter")
		fmt.Fprintf(w, "image_pipeline_bytes_processed_total{stage=\"input\"} %d\n", r.bytesInput.Load())
		fmt.Fprintf(w, "image_pipeline_bytes_processed_total{stage=\"thumbnail\"} %d\n", r.bytesThumbnail.Load())
		fmt.Fprintf(w, "image_pipeline_bytes_processed_total{stage=\"watermarked\"} %d\n", r.bytesWatermarked.Load())

		fmt.Fprintln(w, "# HELP image_pipeline_exif_extracted_total Total images processed grouped by EXIF presence.")
		fmt.Fprintln(w, "# TYPE image_pipeline_exif_extracted_total counter")
		fmt.Fprintf(w, "image_pipeline_exif_extracted_total{has_exif=\"true\"} %d\n", r.exifPresent.Load())
		fmt.Fprintf(w, "image_pipeline_exif_extracted_total{has_exif=\"false\"} %d\n", r.exifAbsent.Load())

		r.histMu.Lock()
		buckets := r.histBuckets
		count := r.histCount
		sum := r.histSum
		r.histMu.Unlock()

		fmt.Fprintln(w, "# HELP image_pipeline_processing_duration_seconds Histogram of image processing durations in seconds.")
		fmt.Fprintln(w, "# TYPE image_pipeline_processing_duration_seconds histogram")
		for i, bound := range durationBuckets {
			fmt.Fprintf(w, "image_pipeline_processing_duration_seconds_bucket{le=\"%g\"} %d\n", bound, buckets[i])
		}
		fmt.Fprintf(w, "image_pipeline_processing_duration_seconds_bucket{le=\"+Inf\"} %d\n", count)
		fmt.Fprintf(w, "image_pipeline_processing_duration_seconds_sum %.6f\n", sum)
		fmt.Fprintf(w, "image_pipeline_processing_duration_seconds_count %d\n", count)
	})
}
