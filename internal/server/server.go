package server

import (
	"embed"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/manhphugiang/go-image-pipeline/internal/metrics"
	"github.com/manhphugiang/go-image-pipeline/internal/pipeline"
	"github.com/manhphugiang/go-image-pipeline/internal/processor"
	"github.com/manhphugiang/go-image-pipeline/internal/storage"
)

//go:embed web/index.html
var webFS embed.FS

// Server exposes the HTTP upload, gallery UI, REST API, and Prometheus /metrics endpoints.
type Server struct {
	store    *storage.Store
	pipeline *pipeline.Pipeline
	metrics  *metrics.Registry
	logger   *slog.Logger
	mux      *http.ServeMux
}

// New creates a configured Server with all routes registered.
func New(store *storage.Store, pipe *pipeline.Pipeline, reg *metrics.Registry, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	if reg == nil {
		reg = metrics.NewRegistry()
	}

	s := &Server{
		store:    store,
		pipeline: pipe,
		metrics:  reg,
		logger:   logger,
		mux:      http.NewServeMux(),
	}

	// Seed gallery gauge on startup.
	if items, err := store.List(); err == nil {
		reg.SetGallerySize(int64(len(items)))
	}

	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleIndex)
	s.mux.HandleFunc("POST /api/upload", s.handleUpload)
	s.mux.HandleFunc("GET /api/images", s.handleListImages)
	s.mux.HandleFunc("GET /api/images/{id}", s.handleGetImage)
	s.mux.HandleFunc("GET /files/{kind}/{filename}", s.handleServeFile)
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /readyz", s.handleHealth)
	s.mux.Handle("GET /metrics", s.metrics.Handler())
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "ui not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart form"})
		return
	}

	opts := processor.DefaultOptions()
	if wm := strings.TrimSpace(r.FormValue("watermark")); wm != "" {
		opts.Watermark = wm
	}
	if tw, err := strconv.Atoi(r.FormValue("thumb_width")); err == nil && tw > 0 {
		opts.ThumbWidth = tw
	}
	if th, err := strconv.Atoi(r.FormValue("thumb_height")); err == nil && th > 0 {
		opts.ThumbHeight = th
	}

	fileHeaders := r.MultipartForm.File["files"]
	if len(fileHeaders) == 0 {
		fileHeaders = r.MultipartForm.File["file"]
	}
	if len(fileHeaders) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no image files provided"})
		return
	}

	jobs := make(chan pipeline.Job, len(fileHeaders))
	for _, fh := range fileHeaders {
		f, err := fh.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, 32<<20))
		_ = f.Close()
		if err != nil {
			continue
		}
		s.metrics.IncInFlight()
		jobs <- pipeline.Job{
			Filename: fh.Filename,
			Data:     data,
			Options:  opts,
		}
	}
	close(jobs)

	items := make([]storage.GalleryItem, 0, len(fileHeaders))
	errs := make([]string, 0)

	for out := range s.pipeline.Run(r.Context(), jobs) {
		s.metrics.DecInFlight()
		if out.Err != nil {
			s.metrics.RecordFailure("http")
			errs = append(errs, out.Filename+": "+out.Err.Error())
			s.logger.Warn("upload processing failed", "file", out.Filename, "err", out.Err)
			continue
		}
		s.metrics.RecordSuccess(
			"http",
			time.Duration(out.Item.DurationMs)*time.Millisecond,
			out.Item.InputBytes,
			out.Item.ThumbBytes,
			out.Item.WatermarkedBytes,
			out.Item.EXIF.HasEXIF,
		)
		items = append(items, out.Item)
	}

	if all, err := s.store.List(); err == nil {
		s.metrics.SetGallerySize(int64(len(all)))
	}

	status := http.StatusOK
	if len(items) == 0 && len(errs) > 0 {
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, map[string]any{
		"items":  items,
		"errors": errs,
	})
}

func (s *Server) handleListImages(w http.ResponseWriter, _ *http.Request) {
	items, err := s.store.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	item, err := s.store.Get(id)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleServeFile(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	filename := r.PathValue("filename")
	path, err := s.store.FilePath(kind, filename)
	if err != nil {
		http.Error(w, "invalid file path", http.StatusBadRequest)
		return
	}
	http.ServeFile(w, r, path)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
