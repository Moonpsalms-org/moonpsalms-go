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
	Line          int                `json:"line"`
	WorkKey       string             `json:"work_key,omitempty"`
	Status        string             `json:"status"`
	Error         string             `json:"error,omitempty"`
	ReviewBasis   []ReviewBasis      `json:"review_basis,omitempty"`
	Skipped       []works.ImportSkip `json:"skipped,omitempty"`
	MediaWarnings []string           `json:"media_warnings,omitempty"`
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
	Details           []Detail `json:"details"`
}

// Upserter applies one aggregate atomically and honors context cancellation.
type Upserter interface {
	UpsertFromImport(context.Context, works.ImportAggregate) (works.ImportResult, error)
}

// Run processes JSONL records sequentially, committing or rolling back each row independently.
// Invalid rows are reported and processing continues; cancellation or reader errors stop the run.
// The caller must unblock a pending input.Read if the input can block during cancellation.
// Each scanner token is limited to 16 MiB, including any delimiter buffered by the scanner.
func Run(ctx context.Context, input io.Reader, service Upserter, channel string, mediaOptions MediaOptions) (Report, error) {
	report := Report{Details: []Detail{}}
	if channel != "galgame" && channel != "rpg" {
		return report, errors.New("default-channel must be galgame or rpg")
	}
	if mediaOptions.MaxScreenshots < 0 {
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
				if mediaOptions.Syncer != nil && (result.Status == "created" || result.Status == "updated" || result.Status == "unchanged") {
					for _, candidate := range selectMediaCandidates(row.MediaCandidates, mediaOptions.MaxScreenshots) {
						_, syncErr := mediaOptions.Syncer.Import(ctx, result.WorkID, candidate)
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
