package batch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/manhphugiang/go-image-pipeline/internal/metrics"
	"github.com/manhphugiang/go-image-pipeline/internal/pipeline"
	"github.com/manhphugiang/go-image-pipeline/internal/processor"
	"github.com/manhphugiang/go-image-pipeline/internal/storage"
)

// Config configures a batch PVC processing run for Argo Workflows.
type Config struct {
	InputDir     string
	OutputDir    string
	ManifestPath string
	Workers      int
	ShardIndex   int
	ShardTotal   int
	Options      processor.Options
	FailOnError  bool
}

// Manifest summarizes the results of a batch worker execution.
type Manifest struct {
	ProcessedAt    time.Time             `json:"processed_at"`
	InputDir       string                `json:"input_dir"`
	OutputDir      string                `json:"output_dir"`
	ShardIndex     int                   `json:"shard_index"`
	ShardTotal     int                   `json:"shard_total"`
	TotalMatched   int                   `json:"total_matched"`
	ProcessedCount int                   `json:"processed_count"`
	ErrorCount     int                   `json:"error_count"`
	Items          []storage.GalleryItem `json:"items"`
	Errors         []string              `json:"errors,omitempty"`
}

// Run scans InputDir, processes assigned shard files concurrently, and writes ManifestPath if set.
func Run(ctx context.Context, cfg Config, reg *metrics.Registry, logger *slog.Logger) (Manifest, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.ShardTotal <= 0 {
		cfg.ShardTotal = 1
	}
	if cfg.ShardIndex < 0 || cfg.ShardIndex >= cfg.ShardTotal {
		return Manifest{}, fmt.Errorf("invalid shard %d/%d", cfg.ShardIndex, cfg.ShardTotal)
	}

	store, err := storage.NewStore(cfg.OutputDir)
	if err != nil {
		return Manifest{}, fmt.Errorf("init output store: %w", err)
	}

	files, err := discoverImages(cfg.InputDir)
	if err != nil {
		return Manifest{}, fmt.Errorf("scan input dir: %w", err)
	}

	selected := make([]string, 0, len(files))
	for idx, f := range files {
		if idx%cfg.ShardTotal == cfg.ShardIndex {
			selected = append(selected, f)
		}
	}

	pipe := pipeline.New(store, cfg.Workers)
	jobs := make(chan pipeline.Job, len(selected))

	go func() {
		defer close(jobs)
		for _, path := range selected {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				logger.Warn("failed reading input file", "path", path, "err", readErr)
				continue
			}
			if reg != nil {
				reg.IncInFlight()
			}
			select {
			case jobs <- pipeline.Job{
				Filename: filepath.Base(path),
				Data:     data,
				Options:  cfg.Options,
			}:
			case <-ctx.Done():
				return
			}
		}
	}()

	manifest := Manifest{
		ProcessedAt:  time.Now().UTC(),
		InputDir:     cfg.InputDir,
		OutputDir:    cfg.OutputDir,
		ShardIndex:   cfg.ShardIndex,
		ShardTotal:   cfg.ShardTotal,
		TotalMatched: len(selected),
		Items:        make([]storage.GalleryItem, 0, len(selected)),
	}

	for out := range pipe.Run(ctx, jobs) {
		if reg != nil {
			reg.DecInFlight()
		}
		if out.Err != nil {
			if reg != nil {
				reg.RecordFailure("batch")
			}
			manifest.ErrorCount++
			manifest.Errors = append(manifest.Errors, fmt.Sprintf("%s: %v", out.Filename, out.Err))
			logger.Warn("batch item failed", "file", out.Filename, "err", out.Err)
			continue
		}
		if reg != nil {
			reg.RecordSuccess(
				"batch",
				time.Duration(out.Item.DurationMs)*time.Millisecond,
				out.Item.InputBytes,
				out.Item.ThumbBytes,
				out.Item.WatermarkedBytes,
				out.Item.EXIF.HasEXIF,
			)
		}
		manifest.ProcessedCount++
		manifest.Items = append(manifest.Items, out.Item)
	}

	if cfg.ManifestPath != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.ManifestPath), 0o755); err != nil {
			return manifest, fmt.Errorf("create manifest dir: %w", err)
		}
		raw, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return manifest, fmt.Errorf("marshal manifest: %w", err)
		}
		if err := os.WriteFile(cfg.ManifestPath, raw, 0o644); err != nil {
			return manifest, fmt.Errorf("write manifest: %w", err)
		}
	}

	if cfg.FailOnError && manifest.ErrorCount > 0 {
		return manifest, fmt.Errorf("batch completed with %d error(s)", manifest.ErrorCount)
	}
	return manifest, nil
}

func discoverImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".gif":
			out = append(out, filepath.Join(dir, entry.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}
