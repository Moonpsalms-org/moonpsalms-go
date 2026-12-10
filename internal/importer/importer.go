package importer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

type Detail struct {
	Line               int                `json:"line"`
	WorkKey            string             `json:"work_key,omitempty"`
	Status             string             `json:"status"`
	Error              string             `json:"error,omitempty"`
	ReviewBasis        []ReviewBasis      `json:"review_basis,omitempty"`
	Skipped            []works.ImportSkip `json:"skipped,omitempty"`
	MediaWarnings      []string           `json:"media_warnings,omitempty"`
	AutoPublish        string             `json:"auto_publish,omitempty"`
	AutoPublishMissing []string           `json:"auto_publish_missing,omitempty"`
}

type Report struct {
	Total             int      `json:"total"`
	Created           int      `json:"created"`
	Updated           int      `json:"updated"`
	Unchanged         int      `json:"unchanged"`
	SkippedTombstones int      `json:"skipped_tombstones"`
	SkippedRows       int      `json:"skipped_rows"`
	Failed            int      `json:"failed"`
	MediaWarnings     int      `json:"media_warnings"`
	Published         int      `json:"published"`
	Details           []Detail `json:"details"`
}

// Upserter applies one aggregate atomically and honors context cancellation.
type Upserter interface {
	UpsertFromImport(context.Context, works.ImportAggregate) (works.ImportResult, error)
}

// AutoPublisher attempts publication after import and optional media sync.
// Implementations honor cancellation; not-ready work returns missing items and
// nil error, with temporary release promotions already rolled back.
type AutoPublisher interface {
	AutoPublishImportedWork(context.Context, string) (works.AutoPublishResult, error)
}

// RunOptions enables optional post-import stages. A nil Syncer or AutoPublisher
// disables that stage; when both are enabled, media always completes first.
type RunOptions struct {
	Syncer         MediaSyncer
	MaxScreenshots int
	AutoPublisher  AutoPublisher
}

// Run processes JSONL records sequentially, committing each aggregate independently.
// Invalid rows are reported and processing continues; cancellation or reader errors stop the run.
// Optional media and publication stages follow committed imports. A publication
// error counts as Failed while preserving the committed Status and import count.
// The caller must unblock a pending input.Read if the input can block during cancellation.
// Each scanner token is limited to 16 MiB, including any delimiter buffered by the scanner.
func Run(ctx context.Context, input io.Reader, service Upserter, channel string, options RunOptions) (Report, error) {
	report := Report{Details: []Detail{}}
	if channel != "galgame" && channel != "rpg" {
		return report, errors.New("default-channel must be galgame or rpg")
	}
	if options.MaxScreenshots < 0 {
		return report, errors.New("max-screenshots must be nonnegative")
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	if err := ctx.Err(); err != nil {
		return report, err
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		report.Total++
		detail := Detail{Line: report.Total, Status: "failed"}
		row, err := Parse(scanner.Bytes())
		if err == nil {
			detail.WorkKey, detail.ReviewBasis = row.WorkKey, row.ReviewBasis
			agg := row.Aggregate(channel)
			var result works.ImportResult
			result, err = service.UpsertFromImport(ctx, agg)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return report, err
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return report, ctxErr
			}
			if err == nil {
				detail.Status, detail.Skipped = result.Status, result.Skipped
				report.SkippedTombstones += len(result.Skipped)
				switch result.Status {
				case "created":
					report.Created++
				case "updated":
					report.Updated++
				case "unchanged":
					report.Unchanged++
				case "skipped_tombstone":
					report.SkippedRows++
				}
				eligible := result.Status == "created" || result.Status == "updated" || result.Status == "unchanged"
				if options.Syncer != nil && eligible {
					for _, candidate := range selectMediaCandidates(row.MediaCandidates, options.MaxScreenshots) {
						_, syncErr := options.Syncer.Import(ctx, result.WorkID, candidate)
						if ctxErr := ctx.Err(); ctxErr != nil {
							syncErr = ctxErr
						}
						if errors.Is(syncErr, context.Canceled) || errors.Is(syncErr, context.DeadlineExceeded) {
							report.Details = append(report.Details, detail)
							return report, syncErr
						}
						if syncErr != nil {
							detail.MediaWarnings = append(detail.MediaWarnings, syncErr.Error())
							report.MediaWarnings++
						}
					}
				}
				if options.AutoPublisher != nil && eligible {
					var publication works.AutoPublishResult
					publication, err = options.AutoPublisher.AutoPublishImportedWork(ctx, result.WorkID)
					if ctxErr := ctx.Err(); ctxErr != nil {
						err = ctxErr
					}
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						report.Details = append(report.Details, detail)
						return report, err
					}
					if err != nil {
						detail.AutoPublish = "failed"
						err = fmt.Errorf("auto-publish work: %w", err)
					} else {
						detail.AutoPublish, detail.AutoPublishMissing = publication.Status, publication.Missing
						if publication.Status == "published" {
							report.Published++
						}
					}
				}
			}
		}
		if err != nil {
			detail.Error = err.Error()
			report.Failed++
		}
		report.Details = append(report.Details, detail)
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return report, fmt.Errorf("read JSONL (maximum line size: 16 MiB): %w", err)
		}
		return report, fmt.Errorf("read JSONL: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	return report, nil
}

// WriteReport writes one indented JSON report and returns any encoding or writer error.
func WriteReport(output io.Writer, report Report) error {
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
