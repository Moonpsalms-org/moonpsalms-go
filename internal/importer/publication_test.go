package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type autoPublishFunc func(context.Context, string) (works.AutoPublishResult, error)

func (f autoPublishFunc) AutoPublishImportedWork(ctx context.Context, id string) (works.AutoPublishResult, error) {
	return f(ctx, id)
}

func TestAutoPublishRunsAfterMedia(t *testing.T) {
	for _, tt := range []struct {
		status, publication string
		missing             []string
		upsertErr           error
	}{
		{"created", "published", nil, nil},
		{"updated", "already_published", nil, nil},
		{"unchanged", "published", nil, nil},
		{"unchanged", "not_ready", []string{"cover"}, nil},
		{"updated", "skipped_taken_down", nil, nil},
		{"skipped_tombstone", "", nil, nil},
		{"failed", "", nil, errors.New("work rejected")},
	} {
		t.Run(tt.status+"/"+tt.publication, func(t *testing.T) {
			events := []string{}
			service := upsertFunc(func(context.Context, works.ImportAggregate) (works.ImportResult, error) {
				events = append(events, "upsert")
				return works.ImportResult{Status: tt.status, WorkID: "work-id"}, tt.upsertErr
			})
			options := RunOptions{
				MaxScreenshots: 1,
				Syncer: syncFunc(func(_ context.Context, id string, _ media.Candidate) (works.MediaRegistration, error) {
					if id != "work-id" {
						t.Fatalf("media work ID: got %q", id)
					}
					events = append(events, "media")
					return works.MediaRegistration{}, errors.New("image unavailable")
				}),
				AutoPublisher: autoPublishFunc(func(_ context.Context, id string) (works.AutoPublishResult, error) {
					if id != "work-id" {
						t.Fatalf("publication work ID: got %q", id)
					}
					events = append(events, "publish")
					return works.AutoPublishResult{Status: tt.publication, Missing: tt.missing}, nil
				}),
			}
			report, err := Run(t.Context(), bytes.NewReader(goldenLines(t)[0]), service, "galgame", options)
			if err != nil {
				t.Fatal(err)
			}
			wantEvents := []string{"upsert"}
			if tt.publication != "" {
				wantEvents = append(wantEvents, "media", "media", "publish")
			}
			if !slices.Equal(events, wantEvents) || len(report.Details) != 1 || report.Details[0].AutoPublish != tt.publication || !slices.Equal(report.Details[0].AutoPublishMissing, tt.missing) {
				t.Fatalf("got events=%v report=%+v, want events=%v publication=%q missing=%v", events, report, wantEvents, tt.publication, tt.missing)
			}
			wantPublished, wantFailed := 0, 0
			if tt.publication == "published" {
				wantPublished = 1
			}
			if tt.upsertErr != nil {
				wantFailed = 1
			}
			if report.Published != wantPublished || report.Failed != wantFailed {
				t.Fatalf("got %+v, want published=%d failed=%d", report, wantPublished, wantFailed)
			}
			var output bytes.Buffer
			if err := WriteReport(&output, report); err != nil {
				t.Fatal(err)
			}
			if tt.publication == "not_ready" && (!strings.Contains(output.String(), `"auto_publish": "not_ready"`) || !strings.Contains(output.String(), `"auto_publish_missing"`)) {
				t.Fatalf("missing publication report: %s", output.String())
			}
		})
	}
}

func TestAutoPublishErrorsAndCancellation(t *testing.T) {
	for _, tt := range []struct {
		name       string
		publishErr error
		cancel     bool
		wantAbort  error
	}{
		{"ordinary error reports and continues", errors.New("publication database unavailable"), false, nil},
		{"wrapped cancellation", fmt.Errorf("publish: %w", context.Canceled), false, context.Canceled},
		{"deadline", context.DeadlineExceeded, false, context.DeadlineExceeded},
		{"canceled context overrides error", errors.New("connection reset"), true, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			upserts, publications := 0, 0
			service := upsertFunc(func(context.Context, works.ImportAggregate) (works.ImportResult, error) {
				upserts++
				return works.ImportResult{Status: "unchanged", WorkID: "work-id"}, nil
			})
			publisher := autoPublishFunc(func(context.Context, string) (works.AutoPublishResult, error) {
				publications++
				if publications == 1 {
					if tt.cancel {
						cancel()
					}
					return works.AutoPublishResult{}, tt.publishErr
				}
				return works.AutoPublishResult{Status: "published"}, nil
			})
			line := goldenLines(t)[0]
			report, err := Run(ctx, bytes.NewReader(bytes.Join([][]byte{line, line}, []byte("\n"))), service, "galgame", RunOptions{AutoPublisher: publisher})
			if tt.wantAbort != nil {
				if !errors.Is(err, tt.wantAbort) || upserts != 1 || publications != 1 || report.Failed != 0 || len(report.Details) != 1 {
					t.Fatalf("got report=%+v err=%v upserts=%d publications=%d, want immediate abort %v", report, err, upserts, publications, tt.wantAbort)
				}
			} else if err != nil || upserts != 2 || publications != 2 || report.Failed != 1 || report.Published != 1 || report.Details[0].AutoPublish != "failed" || report.Details[0].Status != "unchanged" || report.Details[0].Error == "" {
				t.Fatalf("ordinary failure: got report=%+v err=%v upserts=%d publications=%d", report, err, upserts, publications)
			}
		})
	}
}

func TestMediaCancellationPreventsAutoPublish(t *testing.T) {
	published := false
	_, err := Run(t.Context(), bytes.NewReader(goldenLines(t)[0]), upsertFunc(func(context.Context, works.ImportAggregate) (works.ImportResult, error) {
		return works.ImportResult{Status: "created"}, nil
	}), "galgame", RunOptions{
		Syncer: syncFunc(func(context.Context, string, media.Candidate) (works.MediaRegistration, error) {
			return works.MediaRegistration{}, context.Canceled
		}),
		AutoPublisher: autoPublishFunc(func(context.Context, string) (works.AutoPublishResult, error) {
			published = true
			return works.AutoPublishResult{}, nil
		}),
	})
	if !errors.Is(err, context.Canceled) || published {
		t.Fatalf("got err=%v published=%t, want cancellation before publication", err, published)
	}
}
