package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/manhphugiang/go-image-pipeline/internal/exif"
)

// GalleryItem describes a processed image and its generated artifacts.
type GalleryItem struct {
	ID               string        `json:"id"`
	OriginalName     string        `json:"original_name"`
	OriginalFile     string        `json:"original_file"`
	ThumbnailFile    string        `json:"thumbnail_file"`
	WatermarkedFile  string        `json:"watermarked_file"`
	ThumbWidth       int           `json:"thumb_width"`
	ThumbHeight      int           `json:"thumb_height"`
	InputBytes       int           `json:"input_bytes"`
	ThumbBytes       int           `json:"thumb_bytes"`
	WatermarkedBytes int           `json:"watermarked_bytes"`
	Watermark        string        `json:"watermark"`
	ProcessedAt      time.Time     `json:"processed_at"`
	DurationMs       int64         `json:"duration_ms"`
	EXIF             exif.Metadata `json:"exif"`
}

// Store persists originals, thumbnails, watermarked outputs, and JSON metadata on disk or PVC.
type Store struct {
	baseDir string
	mu      sync.RWMutex
}

// NewStore initializes a Store at baseDir, creating required subdirectories.
func NewStore(baseDir string) (*Store, error) {
	if baseDir == "" {
		baseDir = "./data"
	}
	for _, sub := range []string{"originals", "thumbnails", "watermarked", "meta"} {
		if err := os.MkdirAll(filepath.Join(baseDir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create %s dir: %w", sub, err)
		}
	}
	return &Store{baseDir: baseDir}, nil
}

// BaseDir returns the root directory of the store.
func (s *Store) BaseDir() string {
	return s.baseDir
}

// Save writes the image artifacts and metadata JSON atomically.
func (s *Store) Save(item GalleryItem, origData, thumbData, wmData []byte) (GalleryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.WriteFile(filepath.Join(s.baseDir, "originals", item.OriginalFile), origData, 0o644); err != nil {
		return GalleryItem{}, fmt.Errorf("write original: %w", err)
	}
	if err := os.WriteFile(filepath.Join(s.baseDir, "thumbnails", item.ThumbnailFile), thumbData, 0o644); err != nil {
		return GalleryItem{}, fmt.Errorf("write thumbnail: %w", err)
	}
	if err := os.WriteFile(filepath.Join(s.baseDir, "watermarked", item.WatermarkedFile), wmData, 0o644); err != nil {
		return GalleryItem{}, fmt.Errorf("write watermarked: %w", err)
	}

	metaBytes, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return GalleryItem{}, fmt.Errorf("marshal metadata: %w", err)
	}
	if err := os.WriteFile(filepath.Join(s.baseDir, "meta", item.ID+".json"), metaBytes, 0o644); err != nil {
		return GalleryItem{}, fmt.Errorf("write metadata: %w", err)
	}

	return item, nil
}

// List returns all processed gallery items sorted newest first.
func (s *Store) List() ([]GalleryItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	metaDir := filepath.Join(s.baseDir, "meta")
	entries, err := os.ReadDir(metaDir)
	if err != nil {
		return nil, fmt.Errorf("read meta dir: %w", err)
	}

	items := make([]GalleryItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(metaDir, entry.Name()))
		if err != nil {
			continue
		}
		var item GalleryItem
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].ProcessedAt.After(items[j].ProcessedAt)
	})
	return items, nil
}

// Get retrieves a single GalleryItem by ID.
func (s *Store) Get(id string) (GalleryItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cleanID := filepath.Base(id)
	if cleanID == "." || cleanID == "/" || strings.Contains(cleanID, "..") {
		return GalleryItem{}, fmt.Errorf("invalid item id")
	}

	raw, err := os.ReadFile(filepath.Join(s.baseDir, "meta", cleanID+".json"))
	if err != nil {
		return GalleryItem{}, err
	}
	var item GalleryItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return GalleryItem{}, err
	}
	return item, nil
}

// FilePath resolves a safe filesystem path for a stored artifact kind and filename.
func (s *Store) FilePath(kind, filename string) (string, error) {
	switch kind {
	case "originals", "thumbnails", "watermarked":
	default:
		return "", fmt.Errorf("unsupported artifact kind: %s", kind)
	}
	cleanName := filepath.Base(filename)
	if cleanName == "." || cleanName == "/" || cleanName != filename {
		return "", fmt.Errorf("invalid filename")
	}
	return filepath.Join(s.baseDir, kind, cleanName), nil
}
