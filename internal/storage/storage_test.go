package storage

import (
	"testing"
	"time"

	"github.com/manhphugiang/go-image-pipeline/internal/exif"
)

func TestStoreSaveListGetAndPathSafety(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	item := GalleryItem{
		ID:              "abc123",
		OriginalName:    "test.png",
		OriginalFile:    "abc123.png",
		ThumbnailFile:   "abc123_thumb.png",
		WatermarkedFile: "abc123_wm.png",
		ThumbWidth:      100,
		ThumbHeight:     80,
		ProcessedAt:     time.Now().UTC(),
		EXIF:            exif.Metadata{Format: "png", Width: 200, Height: 160},
	}

	if _, err := store.Save(item, []byte("orig"), []byte("thumb"), []byte("wm")); err != nil {
		t.Fatalf("Save: %v", err)
	}

	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("List: err=%v len=%d", err, len(items))
	}

	got, err := store.Get("abc123")
	if err != nil || got.OriginalName != "test.png" {
		t.Fatalf("Get: err=%v got=%+v", err, got)
	}

	if _, err := store.FilePath("thumbnails", "../secret.txt"); err == nil {
		t.Fatal("expected path traversal error")
	}
	if _, err := store.FilePath("unknown", "abc123.png"); err == nil {
		t.Fatal("expected unsupported kind error")
	}
}
