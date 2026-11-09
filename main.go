package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/manhphugiang/go-image-pipeline/internal/batch"
	"github.com/manhphugiang/go-image-pipeline/internal/metrics"
	"github.com/manhphugiang/go-image-pipeline/internal/pipeline"
	"github.com/manhphugiang/go-image-pipeline/internal/processor"
	"github.com/manhphugiang/go-image-pipeline/internal/server"
	"github.com/manhphugiang/go-image-pipeline/internal/storage"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	mode := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		mode = args[0]
		args = args[1:]
	}

	var exitCode int
	switch mode {
	case "serve":
		exitCode = runServe(args, logger)
	case "batch":
		exitCode = runBatch(args, logger)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (supported: serve, batch)\n", mode)
		exitCode = 2
	}
	os.Exit(exitCode)
}

func runServe(args []string, logger *slog.Logger) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	defaultAddr := ":8080"
	if p := os.Getenv("PORT"); p != "" {
		defaultAddr = ":" + p
	}
	defaultData := "./data"
	if d := os.Getenv("DATA_DIR"); d != "" {
		defaultData = d
	}

	addr := fs.String("addr", defaultAddr, "HTTP listen address")
	dataDir := fs.String("data-dir", defaultData, "Storage directory / PVC mount path")
	workers := fs.Int("workers", runtime.NumCPU(), "Concurrent pipeline worker count")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	store, err := storage.NewStore(*dataDir)
	if err != nil {
		logger.Error("failed to initialize storage", "err", err)
		return 1
	}

	reg := metrics.NewRegistry()
	pipe := pipeline.New(store, *workers)
	srv := server.New(store, pipe, reg, logger)

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting go-image-pipeline server", "addr", *addr, "data_dir", *dataDir, "workers", *workers)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("server error", "err", err)
			return 1
		}
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining in-flight requests")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "err", err)
			return 1
		}
		logger.Info("server stopped cleanly")
	}
	return 0
}

func runBatch(args []string, logger *slog.Logger) int {
	fs := flag.NewFlagSet("batch", flag.ContinueOnError)
	inputDir := fs.String("input-dir", "/pvc/input", "Input directory containing source images")
	outputDir := fs.String("output-dir", "/pvc/output", "Output directory for processed artifacts")
	manifestPath := fs.String("manifest", "", "Optional path to write batch manifest JSON")
	workers := fs.Int("workers", runtime.NumCPU(), "Concurrent pipeline worker count")
	thumbW := fs.Int("thumb-width", 320, "Thumbnail max width")
	thumbH := fs.Int("thumb-height", 320, "Thumbnail max height")
	watermark := fs.String("watermark", "go-image-pipeline", "Watermark text")
	shardIdx := fs.Int("shard-index", 0, "Zero-based shard index for Argo fan-out")
	shardTotal := fs.Int("shard-total", 1, "Total number of shards")
	failOnErr := fs.Bool("fail-on-error", true, "Exit non-zero if any image fails")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	reg := metrics.NewRegistry()
	manifest, err := batch.Run(ctx, batch.Config{
		InputDir:     *inputDir,
		OutputDir:    *outputDir,
		ManifestPath: *manifestPath,
		Workers:      *workers,
		ShardIndex:   *shardIdx,
		ShardTotal:   *shardTotal,
		FailOnError:  *failOnErr,
		Options: processor.Options{
			ThumbWidth:  *thumbW,
			ThumbHeight: *thumbH,
			Watermark:   *watermark,
			JPEGQuality: 85,
		},
	}, reg, logger)
	if err != nil {
		logger.Error("batch processing failed", "err", err, "processed", manifest.ProcessedCount, "errors", manifest.ErrorCount)
		return 1
	}

	logger.Info("batch processing completed",
		"matched", manifest.TotalMatched,
		"processed", manifest.ProcessedCount,
		"shard", fmt.Sprintf("%d/%d", manifest.ShardIndex, manifest.ShardTotal),
	)
	return 0
}
