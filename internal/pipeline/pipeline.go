package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/manhphugiang/go-image-pipeline/internal/exif"
	"github.com/manhphugiang/go-image-pipeline/internal/processor"
	"github.com/manhphugiang/go-image-pipeline/internal/storage"
)

// Job represents a single image processing request entering the pipeline.
type Job struct {
	Filename string
	Data     []byte
	Options  processor.Options
}

// Outcome captures the result or error of processing a Job.
type Outcome struct {
	Filename string
	Item     storage.GalleryItem
	Err      error
}

type decodedStage struct {
	job       Job
	meta      exif.Metadata
	startedAt time.Time
}

type transformedStage struct {
	job       Job
	meta      exif.Metadata
	res       *processor.Result
	startedAt time.Time
}

// Pipeline orchestrates multi-stage concurrent image processing over Go channels.
type Pipeline struct {
	store   *storage.Store
	workers int
}

// New creates a Pipeline backed by store with the given worker concurrency.
func New(store *storage.Store, workers int) *Pipeline {
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers < 1 {
		workers = 1
	}
	return &Pipeline{
		store:   store,
		workers: workers,
	}
}

// Run executes the 3-stage concurrent channel pipeline:
// 1) EXIF extraction -> 2) parallel thumbnail/watermark workers -> 3) storage sink.
// It closes the returned Outcome channel once all input jobs have completed or ctx is cancelled.
func (p *Pipeline) Run(ctx context.Context, jobs <-chan Job) <-chan Outcome {
	outcomes := make(chan Outcome, p.workers*2)
	decodedCh := make(chan decodedStage, p.workers*2)
	transformedCh := make(chan transformedStage, p.workers*2)

	// Stage 1: EXIF & image header extraction.
	go func() {
		defer close(decodedCh)
		for {
			select {
			case <-ctx.Done():
				return
			case job, ok := <-jobs:
				if !ok {
					return
				}
				started := time.Now()
				meta, err := exif.Extract(job.Data)
				if err != nil {
					select {
					case outcomes <- Outcome{Filename: job.Filename, Err: err}:
					case <-ctx.Done():
						return
					}
					continue
				}
				select {
				case decodedCh <- decodedStage{job: job, meta: meta, startedAt: started}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	// Stage 2: Fan-out worker pool for CPU-bound thumbnail resize and watermarking.
	var workerWG sync.WaitGroup
	workerWG.Add(p.workers)
	for i := 0; i < p.workers; i++ {
		go func() {
			defer workerWG.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case st, ok := <-decodedCh:
					if !ok {
						return
					}
					res, err := processor.ProcessBytes(st.job.Data, st.job.Options)
					if err != nil {
						select {
						case outcomes <- Outcome{Filename: st.job.Filename, Err: err}:
						case <-ctx.Done():
							return
						}
						continue
					}
					select {
					case transformedCh <- transformedStage{
						job:       st.job,
						meta:      st.meta,
						res:       res,
						startedAt: st.startedAt,
					}:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}

	go func() {
		workerWG.Wait()
		close(transformedCh)
	}()

	// Stage 3: Sink persisting artifacts and metadata to storage.
	go func() {
		defer close(outcomes)
		for st := range transformedCh {
			id := newID()
			ext := "." + st.res.Format
			origExt := strings.ToLower(filepath.Ext(st.job.Filename))
			if origExt == "" {
				origExt = ext
			}

			item := storage.GalleryItem{
				ID:               id,
				OriginalName:     filepath.Base(st.job.Filename),
				OriginalFile:     id + origExt,
				ThumbnailFile:    id + "_thumb" + ext,
				WatermarkedFile:  id + "_wm" + ext,
				ThumbWidth:       st.res.ThumbWidth,
				ThumbHeight:      st.res.ThumbHeight,
				InputBytes:       len(st.job.Data),
				ThumbBytes:       len(st.res.ThumbnailBytes),
				WatermarkedBytes: len(st.res.WatermarkedBytes),
				Watermark:        st.job.Options.Watermark,
				ProcessedAt:      time.Now().UTC(),
				DurationMs:       time.Since(st.startedAt).Milliseconds(),
				EXIF:             st.meta,
			}

			saved, err := p.store.Save(item, st.job.Data, st.res.ThumbnailBytes, st.res.WatermarkedBytes)
			select {
			case outcomes <- Outcome{Filename: st.job.Filename, Item: saved, Err: err}:
			case <-ctx.Done():
				return
			}
		}
	}()

	return outcomes
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
