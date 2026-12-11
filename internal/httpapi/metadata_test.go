package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/metadata"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type metadataFetchFunc func(context.Context, string, string) (metadata.Suggestion, error)

func (f metadataFetchFunc) Fetch(ctx context.Context, source, id string) (metadata.Suggestion, error) {
	return f(ctx, source, id)
}
func TestMetadataHTTPContractsAndOrdering(t *testing.T) {
	const validID = "9007199254740993"
	for _, tt := range []struct {
		name, body, pathID, origin       string
		noCookie, nilService, nilFetcher bool
		cancelDuringFetch                bool
		workErr, fetchErr                error
		status                           int
		code                             string
	}{
		{name: "preview", body: `{"source":"VNDB","external_id":"V1"}`, status: 200},
		{name: "apply", body: `{"source":"vndb","external_id":"v1","apply":true}`, status: 200},
		{name: "invalid path before body", pathID: "bad", body: `invalid`, status: 404, code: "not_found"},
		{name: "zero ID", pathID: "0", status: 404, code: "not_found"},
		{name: "negative ID", pathID: "-1", status: 404, code: "not_found"},
		{name: "signed ID", pathID: "+1", status: 404, code: "not_found"},
		{name: "leading zero ID", pathID: "01", status: 404, code: "not_found"},
		{name: "overflow ID", pathID: "9223372036854775808", status: 404, code: "not_found"},
		{name: "UUID ID", pathID: "00000000-0000-4000-8000-000000000001", status: 404, code: "not_found"},
		{name: "missing source", body: `{"external_id":"v1"}`, status: 400, code: "invalid_request"},
		{name: "missing external_id", body: `{"source":"vndb"}`, status: 400, code: "invalid_request"},
		{name: "non-object body", body: `[]`, status: 400, code: "invalid_request"},
		{name: "null source", body: `{"source":null,"external_id":"v1"}`, status: 400, code: "invalid_request"},
		{name: "null external_id", body: `{"source":"vndb","external_id":null}`, status: 400, code: "invalid_request"},
		{name: "unknown field", body: `{"source":"vndb","external_id":"v1","unknown":1}`, status: 400, code: "invalid_request"},
		{name: "null apply", body: `{"source":"vndb","external_id":"v1","apply":null}`, status: 400, code: "invalid_request"},
		{name: "unknown source", body: `{"source":"other","external_id":"1"}`, status: 400, code: "invalid_request"},
		{name: "invalid external ID", body: `{"source":"vndb","external_id":"../1"}`, status: 400, code: "invalid_request"},
		{name: "missing work", workErr: works.ErrNotFound, status: 404, code: "not_found"},
		{name: "unauthenticated", noCookie: true, status: 401, code: "unauthenticated"},
		{name: "cross origin", origin: "https://cross.example.test", status: 403, code: "forbidden"},
		{name: "nil service", nilService: true, status: 503, code: "service_unavailable"},
		{name: "nil fetcher", nilFetcher: true, status: 503, code: "service_unavailable"},
		{name: "caller canceled during fetch", cancelDuringFetch: true, fetchErr: errors.New("private upstream detail"), status: 500, code: "internal_error"},
		{name: "upstream missing", fetchErr: metadata.ErrNotFound, status: 404, code: "not_found"},
		{name: "upstream rate limit", fetchErr: metadata.ErrRateLimited, status: 503, code: "service_unavailable"},
		{name: "upstream auth", fetchErr: fmt.Errorf("private upstream detail: %w", metadata.ErrUpstreamAuth), status: 502, code: "bad_gateway"},
		{name: "upstream error", fetchErr: fmt.Errorf("private upstream detail: %w", metadata.ErrUpstream), status: 502, code: "bad_gateway"},
		{name: "unclassified upstream error", fetchErr: errors.New("private upstream detail"), status: 502, code: "bad_gateway"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			events := []string{}
			workID := validID
			if tt.pathID != "" {
				workID = tt.pathID
			}
			body := tt.body
			if body == "" {
				body = `{"source":"vndb","external_id":"v1"}`
			}
			origin := tt.origin
			if origin == "" {
				origin = "https://admin.example.test"
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var svc httpapi.AdminCatalog = &adminStub{getFn: func(ctx context.Context, id string) (works.AdminWork, error) {
				events = append(events, "exists")
				if id != validID {
					t.Fatal("invalid ID reached work lookup")
				}
				return sampleAdminWork(), tt.workErr
			}, fillMetadataFn: func(ctx context.Context, id string, in works.MetadataFillInput) (works.MetadataFillResult, error) {
				events = append(events, "fill")
				if in.Source != "vndb" || in.Suggestion.Title != "New" || in.Suggestion.ReleaseDate != "2025-01" || in.Suggestion.ContentRating != "nsfw" || len(in.Suggestion.Companies) != 1 || len(in.Suggestion.OfficialLinks) != 1 {
					t.Fatalf("metadata conversion lost suggestion fields: %+v", in.Suggestion)
				}
				result := works.MetadataFillResult{CandidateFields: []string{"titles"}, SkippedFields: []works.MetadataFieldSkip{{Field: "title", Reason: "present"}}, Suggestion: in.Suggestion, Work: sampleAdminWork()}
				if in.Apply {
					result.Applied = true
					result.FilledFields = []string{"titles"}
				}
				return result, nil
			}}
			if tt.nilService {
				svc = nil
			}
			var fetcher httpapi.MetadataFetcher = metadataFetchFunc(func(ctx context.Context, source, id string) (metadata.Suggestion, error) {
				events = append(events, "fetch")
				if source != "vndb" || id != "v1" || httpapi.RequestIDFromContext(ctx) == "" {
					t.Fatal("source, ID or context was not normalized")
				}
				if tt.cancelDuringFetch {
					cancel()
				}
				return metadata.Suggestion{
					Title: "New", ReleaseDate: "2025-01", ContentRating: "nsfw",
					Titles:        []metadata.Text{{Lang: "ja", Value: "New", Source: "vndb"}},
					Aliases:       []string{"Alt"},
					Intros:        []metadata.Text{{Lang: "en", Value: "Intro", Source: "vndb"}},
					Companies:     []metadata.Company{{Name: "Studio", Role: "developer"}},
					OfficialLinks: []metadata.Link{{URL: "https://official.example.test", Source: "vndb"}},
				}, tt.fetchErr
			})
			if tt.nilFetcher {
				fetcher = nil
			}
			var logs bytes.Buffer
			router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, MetadataFetcher: fetcher}, slog.New(slog.NewJSONHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", "/api/admin/works/"+workID+"/metadata-fill", strings.NewReader(body)).WithContext(ctx)
			req.Header.Set("Origin", origin)
			if !tt.noCookie {
				req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != tt.status {
				t.Fatalf("got status=%d body=%s events=%v, want %d", response.Code, response.Body.String(), events, tt.status)
			}
			validateResponseContract(t, req, response)
			if tt.status == 200 {
				if !slices.Equal(events, []string{"exists", "fetch", "fill"}) {
					t.Fatalf("wrong pipeline: %v", events)
				}
				var result httpapi.MetadataFillResponse
				if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				wantApply := tt.name == "apply"
				if result.Applied != wantApply || len(result.FilledFields) != map[bool]int{false: 0, true: 1}[wantApply] || len(result.CandidateFields) != 1 || result.Suggestion.ContentRating != "nsfw" || result.Suggestion.ReleaseDate == nil || *result.Suggestion.ReleaseDate != "2025-01" || len(result.Suggestion.OfficialLinks) != 1 || result.Suggestion.OfficialLinks[0].Url != "https://official.example.test" {
					t.Fatalf("wrong preview/apply response: %+v", result)
				}
			} else {
				var failure httpapi.ErrorResponse
				if err = json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
					t.Fatal(err)
				}
				if failure.Code != tt.code {
					t.Fatalf("got code=%q, want %q", failure.Code, tt.code)
				}
				if tt.status == 400 && tt.name != "unknown field" && (failure.Fields == nil || len(*failure.Fields) == 0) {
					t.Fatal("400 lacks field explanation")
				}
				if slices.Contains(events, "fill") {
					t.Fatal("failed request reached write service")
				}
				if (tt.workErr != nil || tt.status == 400 || tt.name == "invalid path before body" || tt.noCookie || tt.origin != "") && slices.Contains(events, "fetch") {
					t.Fatal("invalid request reached upstream")
				}
			}
			if strings.Contains(logs.String(), "private upstream detail") || strings.Contains(response.Body.String(), "private upstream detail") {
				t.Fatal("upstream detail leaked")
			}
		})
	}
}

func TestMetadataFillFailureAfterFetch(t *testing.T) {
	svc := &adminStub{fillMetadataFn: func(context.Context, string, works.MetadataFillInput) (works.MetadataFillResult, error) {
		return works.MetadataFillResult{}, works.ErrNotFound
	}}
	router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, MetadataFetcher: metadataFetchFunc(func(context.Context, string, string) (metadata.Suggestion, error) { return metadata.Suggestion{}, nil })}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/admin/works/9007199254740991/metadata-fill", strings.NewReader(`{"source":"vndb","external_id":"v1","apply":true}`))
	req.Header.Set("Origin", "https://admin.example.test")
	req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 404 {
		t.Fatalf("concurrent deletion: got %d", res.Code)
	}
	validateResponseContract(t, req, res)
}
