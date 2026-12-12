package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestCandidatePriorityQuotaAndSafety(t *testing.T) {
	input := []MediaCandidate{
		{Kind: "screenshot", URL: "same", Sexual: json.RawMessage(`"safe"`), Violence: json.RawMessage(`0`)},
		{Kind: "banner", URL: "same", Sexual: json.RawMessage(`1`), Violence: json.RawMessage(`0`)},
		{Kind: "cover", URL: "same", Sexual: json.RawMessage(`"explicit"`), Violence: json.RawMessage(`null`)},
		{Kind: "cover_sfw", URL: "fallback", Sexual: json.RawMessage(`0`), Violence: json.RawMessage(`0`)},
		{Kind: "unknown_kind", URL: "ignored", Sexual: json.RawMessage(`0`), Violence: json.RawMessage(`0`)},
		{Kind: "screenshot", URL: "banner-win", Sexual: json.RawMessage(`0`), Violence: json.RawMessage(`0`)},
		{Kind: "banner", URL: "banner-win", Sexual: json.RawMessage(`null`), Violence: json.RawMessage(`0`)},
		{Kind: "screenshot", URL: "shot1", Sexual: json.RawMessage(`0`), Violence: json.RawMessage(`null`)},
		{Kind: "screenshot", URL: "shot1", Sexual: json.RawMessage(`"suggestive"`), Violence: json.RawMessage(`0`)},
		{Kind: "screenshot", URL: "shot2", Sexual: json.RawMessage(`2`), Violence: json.RawMessage(`0`)},
	}
	got := selectMediaCandidates(input, 1)
	if len(got) != 3 ||
		got[0].Role != "cover" || got[0].URL != "same" || got[0].SafetyLevel != "explicit" ||
		got[1].Role != "banner" || got[1].URL != "banner-win" || got[1].SafetyLevel != "safe" ||
		got[2].Role != "screenshot" || got[2].URL != "shot1" || got[2].SafetyLevel != "suggestive" {
		t.Fatalf("selected candidates: got %+v", got)
	}
	if fallback := selectMediaCandidates(input[3:4], 0); len(fallback) != 1 || fallback[0].Role != "cover" {
		t.Fatalf("cover_sfw fallback: got %+v", fallback)
	}
	for _, tt := range []struct{ raw, want string }{
		{`0`, "safe"}, {`0.5`, "suggestive"}, {`1`, "suggestive"}, {`1.1`, "explicit"}, {`2`, "explicit"}, {`null`, "unrated"}, {`-1`, "unrated"}, {`"safe"`, "safe"},
	} {
		if got := safetyLevel(json.RawMessage(tt.raw)); got != tt.want {
			t.Fatalf("safety %s: got %s, want %s", tt.raw, got, tt.want)
		}
	}
	for _, tt := range []struct{ a, b, want string }{
		{"safe", "unrated", "unrated"},
		{"unrated", "suggestive", "suggestive"},
		{"suggestive", "explicit", "explicit"},
		{"explicit", "safe", "explicit"},
	} {
		if got := stricterSafety(tt.a, tt.b); got != tt.want {
			t.Fatalf("stricterSafety(%q, %q): got %q, want %q", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCandidateSafetyMissingDimensions(t *testing.T) {
	for _, tt := range []struct{ name, sexual, violence, want string }{
		{"both absent", "", "", "unrated"},
		{"both null", "null", " null ", "unrated"},
		{"safe and null", `"safe"`, "null", "safe"},
		{"safe and absent", `"safe"`, "", "safe"},
		{"null and zero", "null", "0", "safe"},
		{"invalid and null", `"invalid"`, "null", "unrated"},
		{"safe and unknown", `"safe"`, `"unknown_str"`, "unrated"},
		{"safe and unrated", `"safe"`, `"unrated"`, "unrated"},
		{"safe and explicit", `"safe"`, `"explicit"`, "explicit"},
		{"suggestive and null", `"suggestive"`, "null", "suggestive"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := selectMediaCandidates([]MediaCandidate{{Kind: "cover", URL: "image", Sexual: json.RawMessage(tt.sexual), Violence: json.RawMessage(tt.violence)}}, 0)
			if len(got) != 1 || got[0].SafetyLevel != tt.want {
				t.Fatalf("candidate safety: got %+v, want %q", got, tt.want)
			}
		})
	}
	got := selectMediaCandidates([]MediaCandidate{
		{Kind: "cover", URL: "same", Sexual: json.RawMessage(`"safe"`)},
		{Kind: "screenshot", URL: "same", Sexual: json.RawMessage(`null`)},
	}, 1)
	if len(got) != 1 || got[0].SafetyLevel != "unrated" {
		t.Fatalf("cross-candidate conservative merge: got %+v, want unrated", got)
	}
}

func TestScreenshotQuotaPrefersAreaStably(t *testing.T) {
	dimension := func(v int) *int { return &v }
	input := []MediaCandidate{
		{Kind: "cover_sfw", URL: "fallback"},
		{Kind: "screenshot", URL: "thumb", Width: dimension(320), Height: dimension(240)},
		{Kind: "screenshot", URL: "hd-first", Width: dimension(1280), Height: dimension(720)},
		{Kind: "screenshot", URL: "banner", Width: dimension(3840), Height: dimension(2160)},
		{Kind: "banner", URL: "banner"},
		{Kind: "screenshot", URL: "hd-second", Width: dimension(1280), Height: dimension(720)},
		{Kind: "screenshot", URL: "no-height", Width: dimension(9999)},
		{Kind: "screenshot", URL: "zero", Width: dimension(9999), Height: dimension(0)},
		{Kind: "screenshot", URL: "negative", Width: dimension(-1), Height: dimension(-1)},
	}
	for _, tt := range []struct {
		name  string
		quota int
		want  []string
	}{
		{"overflow", 2, []string{"fallback", "hd-first", "hd-second", "banner"}},
		{"room for unknown sizes", 5, []string{"fallback", "hd-first", "hd-second", "banner", "thumb", "no-height", "zero"}},
		{"within quota preserves input order", 6, []string{"fallback", "thumb", "hd-first", "banner", "hd-second", "no-height", "zero", "negative"}},
		{"zero quota", 0, []string{"fallback", "banner"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := selectMediaCandidates(input, tt.quota)
			urls := make([]string, 0, len(got))
			for i, c := range got {
				urls = append(urls, c.URL)
				if c.SortOrder != int32(i) {
					t.Fatalf("sort order[%d]: got %d, want %d", i, c.SortOrder, i)
				}
			}
			if !slices.Equal(urls, tt.want) {
				t.Fatalf("selected URLs: got %v, want %v", urls, tt.want)
			}
		})
	}
}

type syncFunc func(context.Context, string, media.Candidate) (works.MediaRegistration, error)

func (f syncFunc) Import(ctx context.Context, id string, c media.Candidate) (works.MediaRegistration, error) {
	return f(ctx, id, c)
}

func TestMediaSyncRunsForUnchangedAndWarnings(t *testing.T) {
	for _, status := range []string{"created", "updated", "unchanged", "skipped_tombstone"} {
		t.Run(status, func(t *testing.T) {
			calls := 0
			syncer := syncFunc(func(context.Context, string, media.Candidate) (works.MediaRegistration, error) {
				calls++
				if calls == 1 {
					return works.MediaRegistration{}, errors.New("image unavailable")
				}
				return works.MediaRegistration{}, nil
			})
			service := upsertFunc(func(context.Context, works.ImportAggregate) (works.ImportResult, error) {
				return works.ImportResult{Status: status, WorkID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}, nil
			})
			report, err := Run(t.Context(), bytes.NewReader(goldenLines(t)[0]), service, "galgame", RunOptions{Syncer: syncer, MaxScreenshots: 1})
			if err != nil || report.Failed != 0 {
				t.Fatalf("media sync report: got %+v err=%v", report, err)
			}
			if status == "skipped_tombstone" {
				if calls != 0 || report.MediaWarnings != 0 {
					t.Fatal("tombstone work triggered media sync")
				}
			} else if calls != 2 || report.MediaWarnings != 1 || len(report.Details[0].MediaWarnings) != 1 {
				t.Fatalf("media sync: got calls=%d report=%+v", calls, report)
			}
		})
	}
}

func TestMediaSyncCancellationStopsRun(t *testing.T) {
	for _, tt := range []struct {
		name           string
		cancelOnCall   bool
		syncErr        error
		wantAbortErr   error
		wantUpserts    int
		wantSyncCalls  int
		wantWarnings   int
		wantDetailRows int
	}{
		{
			name:           "per-image timeout warns and continues remaining images and works",
			syncErr:        errors.New("media download timed out"),
			wantUpserts:    2,
			wantSyncCalls:  4,
			wantWarnings:   1,
			wantDetailRows: 2,
		},
		{
			name:           "caller canceled aborts immediately",
			cancelOnCall:   true,
			syncErr:        errors.New("connection reset"),
			wantAbortErr:   context.Canceled,
			wantUpserts:    1,
			wantSyncCalls:  1,
			wantDetailRows: 1,
		},
		{
			name:           "caller context canceled error aborts immediately",
			syncErr:        context.Canceled,
			wantAbortErr:   context.Canceled,
			wantUpserts:    1,
			wantSyncCalls:  1,
			wantDetailRows: 1,
		},
		{
			name:           "caller deadline exceeded aborts immediately",
			syncErr:        context.DeadlineExceeded,
			wantAbortErr:   context.DeadlineExceeded,
			wantUpserts:    1,
			wantSyncCalls:  1,
			wantDetailRows: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			upserts := 0
			syncCalls := 0
			service := upsertFunc(func(context.Context, works.ImportAggregate) (works.ImportResult, error) {
				upserts++
				return works.ImportResult{Status: "unchanged", WorkID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}, nil
			})
			line := goldenLines(t)[0]
			input := bytes.Join([][]byte{line, line}, []byte("\n"))
			report, err := Run(ctx, bytes.NewReader(input), service, "galgame", RunOptions{
				MaxScreenshots: 1,
				Syncer: syncFunc(func(context.Context, string, media.Candidate) (works.MediaRegistration, error) {
					syncCalls++
					if syncCalls == 1 {
						if tt.cancelOnCall {
							cancel()
						}
						return works.MediaRegistration{}, tt.syncErr
					}
					return works.MediaRegistration{Created: true}, nil
				}),
			})
			if tt.wantAbortErr != nil {
				if !errors.Is(err, tt.wantAbortErr) {
					t.Fatalf("abort error: got %v, want %v", err, tt.wantAbortErr)
				}
			} else if err != nil {
				t.Fatalf("Run: got err=%v, want nil", err)
			}
			if upserts != tt.wantUpserts || syncCalls != tt.wantSyncCalls || report.MediaWarnings != tt.wantWarnings || report.Failed != 0 || len(report.Details) != tt.wantDetailRows {
				t.Fatalf("media sync run: got upserts=%d syncCalls=%d warnings=%d failed=%d details=%d, want upserts=%d syncCalls=%d warnings=%d failed=0 details=%d", upserts, syncCalls, report.MediaWarnings, report.Failed, len(report.Details), tt.wantUpserts, tt.wantSyncCalls, tt.wantWarnings, tt.wantDetailRows)
			}
		})
	}
}
