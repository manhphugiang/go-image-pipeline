package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/manhphugiang/go-image-pipeline/internal/metrics"
	"github.com/manhphugiang/go-image-pipeline/internal/pipeline"
	"github.com/manhphugiang/go-image-pipeline/internal/storage"
)

func createTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 100, G: 180, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestServerUploadGalleryAndMetrics(t *testing.T) {
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	reg := metrics.NewRegistry()
	pipe := pipeline.New(store, 2)
	srv := New(store, pipe, reg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. UI & healthz
	resp, err := http.Get(ts.URL + "/")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: %v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	// 2. Multipart upload
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("files", "sample.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = fw.Write(createTestPNGBytes(t))
	_ = mw.WriteField("watermark", "CLUSTER-OK")
	_ = mw.WriteField("thumb_width", "60")
	_ = mw.WriteField("thumb_height", "60")
	_ = mw.Close()

	upResp, err := http.Post(ts.URL+"/api/upload", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST /api/upload: %v", err)
	}
	defer upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on upload, got %d", upResp.StatusCode)
	}

	var parsed struct {
		Items  []storage.GalleryItem `json:"items"`
		Errors []string              `json:"errors"`
	}
	if err := json.NewDecoder(upResp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if len(parsed.Items) != 1 || len(parsed.Errors) != 0 {
		t.Fatalf("unexpected upload response: %+v", parsed)
	}

	// 3. Fetch thumbnail file
	thumbResp, err := http.Get(ts.URL + "/files/thumbnails/" + parsed.Items[0].ThumbnailFile)
	if err != nil || thumbResp.StatusCode != http.StatusOK {
		t.Fatalf("GET thumbnail failed: %v", err)
	}
	_ = thumbResp.Body.Close()

	// 4. Verify Prometheus /metrics reflects the processed job
	mResp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer mResp.Body.Close()
	mBytes, _ := io.ReadAll(mResp.Body)
	if !strings.Contains(string(mBytes), `image_pipeline_jobs_total{mode="http",status="processed"} 1`) {
		t.Fatalf("metrics missing processed counter:\n%s", string(mBytes))
	}
}
