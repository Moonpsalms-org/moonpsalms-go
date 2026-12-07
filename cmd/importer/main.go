package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/sayafx/moonpsalms-go/internal/config"
	"github.com/sayafx/moonpsalms-go/internal/importer"
	"github.com/sayafx/moonpsalms-go/internal/logging"
	"github.com/sayafx/moonpsalms-go/internal/store"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	file := flag.String("file", "data/exports/mvp_sample_v2.jsonl", "JSONL v1.0 export file")
	channel := flag.String("default-channel", "galgame", "channel for newly inserted works")
	syncMedia := flag.Bool("sync-media", false, "transfer media candidates (not yet implemented)")
	flag.Parse()
	if *syncMedia {
		return errors.New("--sync-media=true is not implemented; media transfer is outside the current database importer")
	}
	if flag.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *channel != "galgame" && *channel != "rpg" {
		return errors.New("--default-channel must be galgame or rpg")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger, err := logging.New(os.Stderr, cfg.LogLevel)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	input, err := os.Open(*file)
	if err != nil {
		return fmt.Errorf("open JSONL file: %w", err)
	}
	defer input.Close()
	report, err := importer.Run(ctx, input, works.NewService(pool), *channel)
	if writeErr := importer.WriteReport(os.Stdout, report); writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	logger.Info(
		"import completed",
		"total", report.Total,
		"created", report.Created,
		"updated", report.Updated,
		"unchanged", report.Unchanged,
		"skipped_tombstones", report.SkippedTombstones,
		"failed", report.Failed,
	)
	if report.Failed > 0 {
		return errors.New("import completed with failed rows; see JSON report")
	}
	return nil
}
