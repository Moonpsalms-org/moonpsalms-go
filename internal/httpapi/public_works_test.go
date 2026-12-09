package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type catalogStub struct {
	list func(context.Context, works.PublicWorkFilter) (works.PublicWorkList, error)
	get  func(context.Context, string) (works.PublicWork, error)
}

func (s catalogStub) ListPublicWorks(ctx context.Context, filter works.PublicWorkFilter) (works.PublicWorkList, error) {
	return s.list(ctx, filter)
}
func (s catalogStub) GetPublicWorkBySlug(ctx context.Context, slug string) (works.PublicWork, error) {
	return s.get(ctx, slug)
}

func TestPublicWorkQueryValidation(t *testing.T) {
	for _, tt := range []struct{ name, query, field string }{
		{"zero page", "page=0", "page"},
		{"negative page", "page=-1", "page"},
		{"empty page", "page=", "page"},
		{"nonnumeric page", "page=x", "page"},
		{"overflow page", "page=9223372036854775808", "page"},
		{"overflow offset", "page=9223372036854775807", "page"},
		{"size over max boundary", "page_size=51", "page_size"},
		{"size too large", "page_size=999", "page_size"},
		{"size zero", "page_size=0", "page_size"},
		{"negative size", "page_size=-1", "page_size"},
		{"empty size", "page_size=", "page_size"},
		{"nonnumeric size", "page_size=abc", "page_size"},
		{"unknown channel", "channel=unknown", "channel"},
		{"empty channel", "channel=", "channel"},
		{"unknown rating", "content_rating=unknown", "content_rating"},
		{"empty rating", "content_rating=", "content_rating"},
		{"long keyword", "q=" + strings.Repeat("a", 101), "q"},
		{"long unicode keyword", url.Values{"q": {strings.Repeat("月", 101)}}.Encode(), "q"},
		{"long whitespace keyword", url.Values{"q": {strings.Repeat(" ", 101)}}.Encode(), "q"},
		{"NUL keyword", "q=%00", "q"},
		{"invalid UTF8", "q=%FF", "q"},
		{"bad query escape", "q=%ZZ", "query"},
		{"duplicate page", "page=1&page=2", "page"},
		{"duplicate channel", "channel=galgame&channel=rpg", "channel"},
		{"duplicate q", "q=a&q=b", "q"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalog := catalogStub{list: func(context.Context, works.PublicWorkFilter) (works.PublicWorkList, error) {
				t.Fatal("invalid query reached catalog")
				return works.PublicWorkList{}, nil
			}}
			router := httpapi.NewRouter(nil, catalog, "", slog.New(slog.NewJSONHandler(io.Discard, nil)))
			request := httptest.NewRequest(http.MethodGet, "/api/v1/works?"+tt.query, nil)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			var body httpapi.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: got err=%v, want nil", err)
			}
			if response.Code != http.StatusBadRequest || body.Code != "invalid_request" || body.Fields == nil || (*body.Fields)[tt.field] == "" {
				t.Fatalf("query error: got status=%d body=%+v, want 400 with field %q", response.Code, body, tt.field)
			}
			validateResponseContract(t, request, response)
		})
	}
}

func TestPublicWorkList(t *testing.T) {
	releaseDate := "2025-01-01"
	width, height := int32(640), int32(360)
	for _, tt := range []struct {
		name, query, base string
		want              works.PublicWorkFilter
		items             []works.PublicWorkSummary
		err               error
		status            int
		wantCoverURL      string
	}{
		{name: "defaults", want: works.PublicWorkFilter{Page: 1, PageSize: 20}, status: http.StatusOK},
		{name: "filters", query: "page=2&page_size=50&channel=rpg&content_rating=nsfw&q=Moon%25", want: works.PublicWorkFilter{Page: 2, PageSize: 50, Channel: "rpg", ContentRating: "nsfw", Q: "Moon%"}, status: http.StatusOK},
		{name: "unicode keyword boundary", query: url.Values{"q": {strings.Repeat("月", 100)}}.Encode(), want: works.PublicWorkFilter{Page: 1, PageSize: 20, Q: strings.Repeat("月", 100)}, status: http.StatusOK},
		{name: "whitespace keyword", query: "q=%20%20%09", want: works.PublicWorkFilter{Page: 1, PageSize: 20, Q: ""}, status: http.StatusOK},
		{name: "trimmed keyword", query: "q=%20Moon%20", want: works.PublicWorkFilter{Page: 1, PageSize: 20, Q: "Moon"}, status: http.StatusOK},
		{
			name: "summary with cover", base: "/assets/", want: works.PublicWorkFilter{Page: 1, PageSize: 20}, status: http.StatusOK,
			items: []works.PublicWorkSummary{{
				ID: "work-1", Slug: "moon", Channel: "galgame", Title: "Moon", ContentRating: "sfw",
				UpdatedAt: time.Unix(0, 0).UTC(), ReleaseDate: &releaseDate,
				Cover: &works.PublicMedia{ID: "media-1", StorageKey: "works/cover.png", ContentType: "image/png", SafetyLevel: "safe", Width: &width, Height: &height},
			}},
			wantCoverURL: "/assets/works/cover.png",
		},
		{name: "internal error", want: works.PublicWorkFilter{Page: 1, PageSize: 20}, err: errors.New("private list error"), status: http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			catalog := catalogStub{list: func(ctx context.Context, filter works.PublicWorkFilter) (works.PublicWorkList, error) {
				called = true
				if filter != tt.want || httpapi.RequestIDFromContext(ctx) != "catalog-test" {
					t.Fatalf("catalog call: got %+v id=%q, want %+v and request ID", filter, httpapi.RequestIDFromContext(ctx), tt.want)
				}
				if tt.err != nil {
					return works.PublicWorkList{}, tt.err
				}
				return works.PublicWorkList{Page: filter.Page, PageSize: filter.PageSize, Total: int64(len(tt.items)), Items: tt.items}, nil
			}}
			router := httpapi.NewRouter(nil, catalog, tt.base, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			request := httptest.NewRequest(http.MethodGet, "/api/v1/works?"+tt.query, nil)
			request.Header.Set("X-Request-Id", "catalog-test")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tt.status || !called {
				t.Fatalf("list: got status=%d called=%t body=%s, want %d and called", response.Code, called, response.Body.String(), tt.status)
			}
			validateResponseContract(t, request, response)
			if tt.status != http.StatusOK {
				if strings.Contains(response.Body.String(), "private") {
					t.Fatalf("internal detail leaked: %s", response.Body.String())
				}
				return
			}
			if len(tt.items) == 0 {
				if !strings.Contains(response.Body.String(), `"items":[]`) {
					t.Fatalf("empty items: got %s, want []", response.Body.String())
				}
				return
			}
			var body httpapi.WorkListResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: got err=%v, want nil", err)
			}
			if len(body.Items) != 1 || body.Items[0].Cover == nil || body.Items[0].Cover.Url != tt.wantCoverURL {
				t.Fatalf("list items: got %+v, want cover URL %q", body.Items, tt.wantCoverURL)
			}
		})
	}
}

func TestPublicWorkDetail(t *testing.T) {
	label := "Official Site"
	version := "1.0"
	notes := "Main build"
	mirrorURL := "https://download.example.test/manual"
	for _, tt := range []struct {
		name, base, wantURL string
		result              works.PublicWork
		err                 error
		status              int
		emptyFields         []string
	}{
		{
			name: "empty arrays", status: http.StatusOK,
			result:      works.PublicWork{PublicWorkSummary: works.PublicWorkSummary{Slug: "moon", UpdatedAt: time.Unix(0, 0)}},
			emptyFields: []string{"titles", "aliases", "intros", "companies", "official_links", "screenshots", "release_groups"},
		},
		{
			name: "default media prefix", status: http.StatusOK, wantURL: "/media/works/cover%20%23%3F.png",
			result: works.PublicWork{
				PublicWorkSummary: works.PublicWorkSummary{Slug: "moon", UpdatedAt: time.Unix(0, 0), Cover: &works.PublicMedia{StorageKey: "works/cover #?.png"}},
				ReleaseGroups:     []works.PublicReleaseGroup{{DisplayGroup: "base", Releases: []works.PublicRelease{{Mirrors: []works.PublicMirror{{Files: nil}}}}}},
			},
			emptyFields: []string{"titles", "aliases", "intros", "companies", "official_links", "screenshots", "languages", "localization_groups", "edition_tags", "files"},
		},
		{
			name: "custom media prefix", base: "https://cdn.example.test/images/", wantURL: "https://cdn.example.test/images/cover.png", status: http.StatusOK,
			result:      works.PublicWork{PublicWorkSummary: works.PublicWorkSummary{UpdatedAt: time.Unix(0, 0), Cover: &works.PublicMedia{StorageKey: "cover.png"}}},
			emptyFields: []string{"titles", "aliases", "intros", "companies", "official_links", "screenshots", "release_groups"},
		},
		{
			name: "full detail", base: "https://cdn.example.test/media/", wantURL: "https://cdn.example.test/media/cover.png", status: http.StatusOK,
			result: works.PublicWork{
				PublicWorkSummary: works.PublicWorkSummary{
					ID: "work-1", Slug: "moon", Channel: "galgame", Title: "Moon", ContentRating: "sfw",
					UpdatedAt: time.Unix(0, 0).UTC(),
					Cover:     &works.PublicMedia{ID: "cover-1", StorageKey: "cover.png", ContentType: "image/png", SafetyLevel: "safe"},
				},
				Banner:        &works.PublicMedia{ID: "banner-1", StorageKey: "banner.png", ContentType: "image/png", SafetyLevel: "safe"},
				Aliases:       []string{"Tsuki"},
				Titles:        []works.LocalizedText{{Lang: "ja", Value: "月", Source: "vndb"}},
				Intros:        []works.LocalizedText{{Lang: "zh", Value: "简介", Source: "nextmoe"}},
				Companies:     []works.Company{{Name: "Studio", Role: "developer"}},
				OfficialLinks: []works.ImportLink{{URL: "https://example.test", Source: "vndb", Label: &label}},
				Screenshots:   []works.PublicMedia{{ID: "shot-1", StorageKey: "shots/1.png", ContentType: "image/png", SafetyLevel: "safe"}},
				ReleaseGroups: []works.PublicReleaseGroup{{
					DisplayGroup: "base",
					Releases: []works.PublicRelease{{
						ID: "rel-1", Title: "Base", ResourceRole: "main", LocalizationType: "official_zh",
						Platform: "windows", Censorship: "uncensored", GameVersion: &version, Notes: &notes,
						Languages: []string{"zh-Hans"}, LocalizationGroups: []string{"Official"}, EditionTags: []string{"complete"},
						Mirrors: []works.PublicMirror{
							{ID: "mir-1", Provider: "openlist", URL: &mirrorURL, IsRecommended: true},
							{ID: "mir-2", Provider: "openlist", Files: []works.ImportFile{{PartNo: 1, Name: "game.7z.001", URL: "https://download.example.test/1"}}},
						},
					}},
				}},
			},
		},
		{name: "missing", err: works.ErrNotFound, status: http.StatusNotFound},
		{name: "internal error", err: errors.New("private database error"), status: http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalog := catalogStub{get: func(ctx context.Context, slug string) (works.PublicWork, error) {
				if slug != "moon" || httpapi.RequestIDFromContext(ctx) == "" {
					t.Fatalf("detail call: got slug=%q id=%q", slug, httpapi.RequestIDFromContext(ctx))
				}
				return tt.result, tt.err
			}}
			router := httpapi.NewRouter(nil, catalog, tt.base, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			request := httptest.NewRequest(http.MethodGet, "/api/v1/works/moon", nil)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tt.status {
				t.Fatalf("status: got %d body=%s, want %d", response.Code, response.Body.String(), tt.status)
			}
			validateResponseContract(t, request, response)
			if tt.status == http.StatusOK {
				for _, name := range tt.emptyFields {
					if !strings.Contains(response.Body.String(), `"`+name+`":[]`) {
						t.Errorf("empty %s: got %s, want []", name, response.Body.String())
					}
				}
				if tt.wantURL != "" {
					var body httpapi.WorkDetail
					if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
						t.Fatalf("unmarshal response: got err=%v, want nil", err)
					}
					if body.Cover == nil || body.Cover.Url != tt.wantURL {
						t.Fatalf("cover: got %+v, want URL %q", body.Cover, tt.wantURL)
					}
				}
			} else if strings.Contains(response.Body.String(), "private") {
				t.Fatalf("internal detail leaked: %s", response.Body.String())
			}
		})
	}
}

func TestInvalidPublicWorkSlug(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
	}{
		{"NUL byte", "/api/v1/works/%00"},
		{"whitespace only", "/api/v1/works/%20%09"},
		{"invalid UTF-8", "/api/v1/works/%FF"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalog := catalogStub{get: func(context.Context, string) (works.PublicWork, error) {
				t.Fatal("invalid slug reached catalog")
				return works.PublicWork{}, nil
			}}
			request := httptest.NewRequest(http.MethodGet, tt.path, nil)
			response := httptest.NewRecorder()
			httpapi.NewRouter(nil, catalog, "", slog.New(slog.NewJSONHandler(io.Discard, nil))).ServeHTTP(response, request)
			var body httpapi.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: got err=%v, want nil", err)
			}
			if response.Code != http.StatusBadRequest || body.Code != "invalid_request" || body.Fields == nil || (*body.Fields)["slug"] == "" {
				t.Fatalf("invalid slug: got status=%d body=%+v, want 400 with field slug", response.Code, body)
			}
			validateResponseContract(t, request, response)
		})
	}
}
