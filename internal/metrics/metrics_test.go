package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegistryPrometheusOutput(t *testing.T) {
	reg := NewRegistry()
	reg.IncInFlight()
	reg.RecordSuccess("http", 20*time.Millisecond, 1024, 256, 900, true)
	reg.RecordFailure("batch")
	reg.DecInFlight()
	reg.SetGallerySize(1)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	expected := []string{
		`image_pipeline_jobs_total{mode="http",status="processed"} 1`,
		`image_pipeline_jobs_total{mode="batch",status="failed"} 1`,
		`image_pipeline_jobs_in_flight 0`,
		`image_pipeline_gallery_items 1`,
		`image_pipeline_bytes_processed_total{stage="input"} 1024`,
		`image_pipeline_exif_extracted_total{has_exif="true"} 1`,
		`image_pipeline_processing_duration_seconds_count 1`,
	}
	for _, want := range expected {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q\nbody:\n%s", want, body)
		}
	}
}
