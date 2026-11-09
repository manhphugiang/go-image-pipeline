package batch

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/manhphugiang/go-image-pipeline/internal/metrics"
	"github.com/manhphugiang/go-image-pipeline/internal/processor"
)

func writeSamplePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 100, 60))
	img.SetRGBA(10, 10, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}
}

func TestBatchRunShardedAndManifest(t *testing.T) {
	inDir := t.TempDir()
	outDir := t.TempDir()
	manifestPath := filepath.Join(outDir, "manifest.json")

	writeSamplePNG(t, filepath.Join(inDir, "a.png"))
	writeSamplePNG(t, filepath.Join(inDir, "b.png"))
	writeSamplePNG(t, filepath.Join(inDir, "c.png"))
	_ = os.WriteFile(filepath.Join(inDir, "ignore.txt"), []byte("text"), 0o644)

	reg := metrics.NewRegistry()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	m0, err := Run(context.Background(), Config{
		InputDir:     inDir,
		OutputDir:    outDir,
		ManifestPath: manifestPath,
		Workers:      2,
		ShardIndex:   0,
		ShardTotal:   2,
		Options:      processor.DefaultOptions(),
		FailOnError:  true,
	}, reg, logger)
	if err != nil {
		t.Fatalf("shard 0 failed: %v", err)
	}
	// Sorted files: [a.png, b.png, c.png] -> shard 0 gets index 0 and 2 (2 files).
	if m0.ProcessedCount != 2 || m0.TotalMatched != 2 {
		t.Fatalf("expected 2 processed on shard 0, got %+v", m0)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected manifest file at %s: %v", manifestPath, err)
	}
}
