package pipeline

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/manhphugiang/go-image-pipeline/internal/processor"
	"github.com/manhphugiang/go-image-pipeline/internal/storage"
)

func makeSamplePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 50, G: 150, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestPipelineConcurrentProcessing(t *testing.T) {
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	p := New(store, 4)
	jobs := make(chan Job, 6)
	sample := makeSamplePNG(t, 200, 100)

	for i := 0; i < 5; i++ {
		jobs <- Job{
			Filename: "photo.png",
			Data:     sample,
			Options: processor.Options{
				ThumbWidth:  100,
				ThumbHeight: 100,
				Watermark:   "PIPE",
			},
		}
	}
	// Include one invalid job to verify error isolation without stalling other workers.
	jobs <- Job{
		Filename: "broken.png",
		Data:     []byte("corrupt"),
		Options:  processor.DefaultOptions(),
	}
	close(jobs)

	var okCount, errCount int
	for out := range p.Run(context.Background(), jobs) {
		if out.Err != nil {
			errCount++
		} else {
			okCount++
		}
	}

	if okCount != 5 || errCount != 1 {
		t.Fatalf("expected 5 successes and 1 error, got ok=%d err=%d", okCount, errCount)
	}

	items, err := store.List()
	if err != nil {
		t.Fatalf("store.List failed: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("expected 5 stored items, got %d", len(items))
	}
}
