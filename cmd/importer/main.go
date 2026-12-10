package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/sayafx/moonpsalms-go/internal/config"
	"github.com/sayafx/moonpsalms-go/internal/importer"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/objstore"
	"github.com/sayafx/moonpsalms-go/internal/store"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type importerOptions struct {
	File, Channel  string
	SyncMedia      bool
	AutoPublish    bool
	MaxScreenshots int
}

func parseImporterOptions(args []string, output io.Writer) (importerOptions, error) {
	var o importerOptions
	flags := flag.NewFlagSet("importer", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.StringVar(&o.File, "file", "data/exports/mvp_sample_v2.jsonl", "JSONL v1.0 export file")
	flags.StringVar(&o.Channel, "default-channel", "galgame", "channel for newly inserted works")
	flags.BoolVar(&o.SyncMedia, "sync-media", false, "transfer media candidates")
	flags.BoolVar(&o.AutoPublish, "auto-publish", false, "publish ready drafts after import and optional media sync")
	flags.IntVar(&o.MaxScreenshots, "max-screenshots", 8, "maximum screenshots per work")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	if o.MaxScreenshots < 0 {
		return o, errors.New("--max-screenshots must be nonnegative")
	}
	if flags.NArg() != 0 {
		return o, errors.New("unexpected positional arguments")
	}
	if o.Channel != "galgame" && o.Channel != "rpg" {
		return o, errors.New("--default-channel must be galgame or rpg")
	}
	return o, nil
}

func run() error {
	o, err := parseImporterOptions(os.Args[1:], os.Stderr)
	if err != nil {
		return err
	}
	cfg, err := config.LoadBase()
	if err != nil {
		return err
	}
	var s3cfg *config.S3
	if o.SyncMedia {
		s3cfg, err = config.LoadS3(true)
		if err != nil {
			return err
		}
	}
	logger, err := config.NewLogger(os.Stderr, cfg.LogLevel)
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
	input, err := os.Open(o.File)
	if err != nil {
		return fmt.Errorf("open JSONL file: %w", err)
	}
	defer input.Close()
	worksService := works.NewService(pool)
	options := importer.RunOptions{MaxScreenshots: o.MaxScreenshots}
	if o.AutoPublish {
		options.AutoPublisher = worksService
	}
	if s3cfg != nil {
		objects := objstore.New(objstore.Options{Endpoint: s3cfg.Endpoint, Region: s3cfg.Region, Bucket: s3cfg.Bucket, AccessKeyID: s3cfg.AccessKeyID, SecretAccessKey: s3cfg.SecretAccessKey, UsePathStyle: s3cfg.UsePathStyle})
		options.Syncer = media.NewService(worksService, objects, media.NewFetcher(), logger)
	}
	report, err := importer.Run(ctx, input, worksService, o.Channel, options)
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
		"media_warnings", report.MediaWarnings,
		"published", report.Published,
	)
	if report.Failed > 0 {
		return errors.New("import completed with failed rows; see JSON report")
	}
	return nil
}
