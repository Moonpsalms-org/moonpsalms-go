//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/metadata"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func metadataSuggestion() works.MetadataSuggestion {
	return works.MetadataSuggestion{
		Title: " Metadata title ", Titles: []works.LocalizedText{{Lang: "ja", Value: "Original", Source: "other"}}, Aliases: []string{"Alias"}, Intros: []works.LocalizedText{{Lang: "en", Value: "Introduction"}}, ReleaseDate: " 2025-01 ", Companies: []works.Company{{Name: "Studio", Role: "developer"}}, OfficialLinks: []works.ImportLink{{URL: "https://official.example.test", Source: "other"}, {URL: "https://private.example.test?token=hidden"}}, ContentRating: "nsfw",
	}
}
func TestMetadataFillPreviewApplyAndNoop(t *testing.T) {
	pool, s := integrationDB(t)
	work := adminDraft(t, s, "Blank metadata")
	execSQL(t, pool, `UPDATE works SET title=' ',release_date='  ',locked_fields='{}',field_provenance='{"keep":"manual","content_rating":"manual"}',updated_at='2020-01-01' WHERE id=$1`, work.ID)
	const state = `SELECT to_jsonb(w)::text FROM works w WHERE id=$1`
	before := scalar[string](t, pool, state, work.ID)
	fields := []string{"title", "titles", "aliases", "intros", "release_date", "companies", "official_links"}
	input := works.MetadataFillInput{Source: " VNDB ", Suggestion: metadataSuggestion()}
	preview, err := s.FillWorkMetadata(t.Context(), work.ID, input)
	if err != nil || preview.Applied || len(preview.FilledFields) != 0 || !slices.Equal(preview.CandidateFields, fields) || len(preview.SkippedFields) != 0 || preview.Work.Title != " " {
		t.Fatalf("preview: %+v err=%v", preview, err)
	}
	if after := scalar[string](t, pool, state, work.ID); after != before {
		t.Fatal("preview changed persistent row")
	}
	input.Apply = true
	result, err := s.FillWorkMetadata(t.Context(), work.ID, input)
	if err != nil || !result.Applied || !slices.Equal(result.FilledFields, fields) || !slices.Equal(result.CandidateFields, fields) {
		t.Fatalf("apply: %+v %v", result, err)
	}
	if result.Work.Title != "Metadata title" || result.Work.ContentRating != "sfw" || result.Suggestion.ContentRating != "nsfw" || len(result.Work.LockedFields) != 0 || len(result.Work.OfficialLinks) != 1 || result.Work.OfficialLinks[0].Origin != "import" || result.Work.Titles[0].Source != "vndb" || result.Work.ReleaseDate == nil || *result.Work.ReleaseDate != "2025-01" {
		t.Fatalf("incorrect applied data: %+v", result)
	}
	var provenance map[string]string
	if err := json.Unmarshal([]byte(scalar[string](t, pool, "SELECT field_provenance::text FROM works WHERE id=$1", work.ID)), &provenance); err != nil {
		t.Fatal(err)
	}
	if provenance["keep"] != "manual" || provenance["content_rating"] != "manual" {
		t.Fatalf("existing provenance overwritten: %v", provenance)
	}
	for _, field := range fields {
		if provenance[field] != "vndb" {
			t.Fatalf("field %s provenance=%q", field, provenance[field])
		}
	}
	if !result.Work.UpdatedAt.After(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("actual fill did not advance timestamp")
	}
	afterFill := scalar[string](t, pool, state, work.ID)
	input.Source = "bangumi"
	again, err := s.FillWorkMetadata(t.Context(), work.ID, input)
	if err != nil || again.Applied || len(again.FilledFields) != 0 || len(again.CandidateFields) != 0 || len(again.SkippedFields) != 7 {
		t.Fatalf("all-present no-op: %+v %v", again, err)
	}
	for i, skip := range again.SkippedFields {
		if skip.Field != fields[i] || skip.Reason != "present" {
			t.Fatalf("wrong skip[%d]: %+v", i, skip)
		}
	}
	if after := scalar[string](t, pool, state, work.ID); after != afterFill {
		t.Fatal("no-op fill rewrote timestamp or provenance")
	}
	empty := adminDraft(t, s, "Empty suggestion")
	execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", empty.ID)
	noSuggestion, err := s.FillWorkMetadata(t.Context(), empty.ID, works.MetadataFillInput{Source: "nextmoe", Apply: true})
	if err != nil || noSuggestion.Applied || len(noSuggestion.CandidateFields) != 0 || noSuggestion.SkippedFields[0].Reason != "present" {
		t.Fatalf("empty suggestion: %+v %v", noSuggestion, err)
	}
	for _, skip := range noSuggestion.SkippedFields[1:] {
		if skip.Reason != "empty_suggestion" {
			t.Fatalf("wrong empty-suggestion skip: %+v", skip)
		}
	}
	if !scalar[bool](t, pool, "SELECT updated_at='2020-01-01' FROM works WHERE id=$1", empty.ID) {
		t.Fatal("empty suggestion refreshed timestamp")
	}
}

func TestMetadataFillRespectsExplicitClearsAndTombstones(t *testing.T) {
	pool, s := integrationDB(t)
	w := adminDraft(t, s, "Locked metadata")
	execSQL(t, pool, "UPDATE works SET aliases=ARRAY['old'],release_date='old' WHERE id=$1", w.ID)
	patched, err := s.UpdateWork(t.Context(), w.ID, works.WorkPatch{Aliases: adminField([]string{}), ReleaseDate: adminClear[string]()})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.FillWorkMetadata(t.Context(), w.ID, works.MetadataFillInput{Source: "nextmoe", Apply: true, Suggestion: metadataSuggestion()})
	if err != nil || !result.Applied || len(result.Work.Aliases) != 0 || result.Work.ReleaseDate != nil || !slices.Equal(result.Work.LockedFields, patched.LockedFields) || slices.Contains(result.FilledFields, "aliases") || slices.Contains(result.FilledFields, "release_date") {
		t.Fatalf("locked clear was refilled or locks changed: %+v %v", result, err)
	}
	reasons := map[string]string{}
	for _, skip := range result.SkippedFields {
		reasons[skip.Field] = skip.Reason
	}
	if reasons["title"] != "present" || reasons["aliases"] != "locked" || reasons["release_date"] != "locked" {
		t.Fatalf("incorrect skip reasons: %v", reasons)
	}
	for _, field := range []string{"aliases", "release_date"} {
		if _, ok := result.Work.FieldProvenance[field]; ok {
			t.Fatalf("skipped field %s gained provenance", field)
		}
	}
	for _, apply := range []bool{false, true} {
		for _, id := range []string{"invalid", "9007199254740991"} {
			if _, err := s.FillWorkMetadata(t.Context(), id, works.MetadataFillInput{Source: "vndb", Apply: apply}); !errors.Is(err, works.ErrNotFound) {
				t.Fatalf("absent/invalid work apply=%t: %v", apply, err)
			}
		}
		if _, err := s.FillWorkMetadata(t.Context(), w.ID, works.MetadataFillInput{Source: "unknown", Apply: apply}); !errors.Is(err, works.ErrInvalidRequest) {
			t.Fatalf("invalid source: %v", err)
		}
	}
	execSQL(t, pool, "UPDATE works SET deleted_at=now() WHERE id=$1", w.ID)
	for _, apply := range []bool{false, true} {
		if _, err := s.FillWorkMetadata(t.Context(), w.ID, works.MetadataFillInput{Source: "bangumi", Apply: apply}); !errors.Is(err, works.ErrNotFound) {
			t.Fatalf("tombstone apply=%t: %v", apply, err)
		}
	}
}

func TestMetadataHTTPFetchPrecedesLockedReevaluation(t *testing.T) {
	pool, s := integrationDB(t)
	w := adminDraft(t, s, "Concurrent metadata")
	execSQL(t, pool, "UPDATE works SET title='',release_date='old' WHERE id=$1", w.ID)
	var calls atomic.Int32
	var concurrentEdit atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if concurrentEdit.Load() {
			// This write would time out if the route held the work lock during HTTP I/O.
			_, err := s.UpdateWork(r.Context(), w.ID, works.WorkPatch{Title: adminField("Concurrent manual title"), Aliases: adminField([]string{"manual alias"}), ReleaseDate: adminClear[string]()})
			if err != nil {
				t.Error("upstream callback could not acquire work lock")
				writer.WriteHeader(500)
				return
			}
		}
		io.WriteString(writer, `{"name_cn":"Upstream title","name":"Original","summary":"Upstream introduction","date":"2025","nsfw":true}`)
	}))
	defer upstream.Close()
	sessions := auth.NewService(pool)
	if err := sessions.UpsertAdmin(t.Context(), "admin", "metadata-test-password"); err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Login(t.Context(), "admin", "metadata-test-password")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: httpapi.SessionCookieName, Value: session.Token}
	client := metadata.NewClient(metadata.Options{BangumiBaseURL: upstream.URL})
	router, err := httpapi.NewRouter(pool, s, sessions, nil, s, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, MetadataFetcher: client}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	before := scalar[string](t, pool, "SELECT to_jsonb(w)::text FROM works w WHERE id=$1", w.ID)
	previewResponse := mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/metadata-fill", strings.NewReader(`{"source":"bangumi","external_id":"12"}`), "application/json", 200)
	var preview httpapi.MetadataFillResponse
	if err := json.Unmarshal(previewResponse.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Applied || preview.Work.Title != "" || len(preview.FilledFields) != 0 || !slices.Contains(preview.CandidateFields, "title") {
		t.Fatalf("empty-title preview lost current state or candidates: %+v", preview)
	}
	if after := scalar[string](t, pool, "SELECT to_jsonb(w)::text FROM works w WHERE id=$1", w.ID); after != before {
		t.Fatal("HTTP preview changed persistence")
	}
	concurrentEdit.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := httptest.NewRequest("POST", "/api/admin/works/"+w.ID+"/metadata-fill", strings.NewReader(`{"source":"BANGUMI","external_id":"12","apply":true}`)).WithContext(ctx)
	request.Header.Set("Origin", "https://admin.example.test")
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("metadata route: got %d %s", response.Code, response.Body.String())
	}
	validateHTTPContract(t, request, response)
	var result httpapi.MetadataFillResponse
	if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Applied || result.Work.Title != "Concurrent manual title" || !slices.Equal(result.Work.Aliases, []string{"manual alias"}) || result.Work.ReleaseDate != nil || result.Work.ContentRating != "sfw" || result.Suggestion.ContentRating != "nsfw" || !slices.Equal(result.FilledFields, []string{"titles", "intros"}) {
		t.Fatalf("stale suggestion overwrote concurrent values or clear: %+v", result)
	}
	mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/9007199254740991/metadata-fill", strings.NewReader(`{"source":"bangumi","external_id":"12"}`), "application/json", 404)
	if calls.Load() != 2 {
		t.Fatalf("missing work triggered upstream request: %d", calls.Load())
	}
}

func TestMetadataFillSanitizesUpstreamNULAndMixedPriorities(t *testing.T) {
	pool, s := integrationDB(t)
	w := adminDraft(t, s, "Existing title")
	execSQL(t, pool, `UPDATE works SET aliases=ARRAY['ExistingAlias'],locked_fields=ARRAY['title','titles'],field_provenance='{"title":"manual"}' WHERE id=$1`, w.ID)

	// Verify defensive sanitization directly on FillWorkMetadata (TEXT + JSONB columns).
	direct, err := s.FillWorkMetadata(t.Context(), w.ID, works.MetadataFillInput{
		Source: "nextmoe",
		Apply:  true,
		Suggestion: works.MetadataSuggestion{
			Title:         "Ignored",
			ReleaseDate:   "2025\x00-05",
			Companies:     []works.Company{{Name: "Studio\x00PG", Role: "dev\x00eloper"}},
			OfficialLinks: []works.ImportLink{{URL: "https://official.example.test"}},
			ContentRating: "nsfw",
		},
	})
	if err != nil {
		t.Fatalf("direct NUL fill: got err=%v, want nil", err)
	}
	wantFilled := []string{"release_date", "companies", "official_links"}
	wantSkips := []works.MetadataFieldSkip{
		{Field: "title", Reason: "locked"},
		{Field: "titles", Reason: "locked"},
		{Field: "aliases", Reason: "present"},
		{Field: "intros", Reason: "empty_suggestion"},
	}
	if !direct.Applied || !slices.Equal(direct.FilledFields, wantFilled) || !slices.Equal(direct.CandidateFields, wantFilled) || !slices.Equal(direct.SkippedFields, wantSkips) {
		t.Fatalf("mixed PG fill: got applied=%t filled=%v candidates=%v skipped=%+v", direct.Applied, direct.FilledFields, direct.CandidateFields, direct.SkippedFields)
	}
	if direct.Work.ContentRating != "sfw" || !slices.Equal(direct.Work.LockedFields, []string{"title", "titles"}) || direct.Work.ReleaseDate == nil || *direct.Work.ReleaseDate != "2025-05" || len(direct.Work.Companies) != 1 || direct.Work.Companies[0].Name != "StudioPG" {
		t.Fatalf("persisted mixed/sanitized work: %+v", direct.Work)
	}

	// Verify end-to-end HTTP upstream JSON containing \u0000 persists cleanly into PostgreSQL TEXT & JSONB.
	nulWork := adminDraft(t, s, "NUL target")
	execSQL(t, pool, `UPDATE works SET title=' ',locked_fields='{}' WHERE id=$1`, nulWork.ID)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v2/catalog/works/") {
			io.WriteString(writer, `{"companies":[{"display_name":"Studio","attribution_role":"brand"},{"display_name":"Studio","attribution_role":"developer"},{"display_name":"DLsite","attribution_role":"publisher"}],"links":["https://store.steampowered.com/app/42/index.html?","https://www.store.steampowered.com/app/42/","https://www.wikipedia.org/wiki/42"]}`)
			return
		}
		io.WriteString(writer, `{"name_cn":"Clean\u0000Title","name":"Orig\u0000Title","summary":"Intro\u0000Body","date":"2025\u0000-06","nsfw":true}`)
	}))
	defer upstream.Close()
	sessions := auth.NewService(pool)
	if err := sessions.UpsertAdmin(t.Context(), "admin", "metadata-test-password"); err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Login(t.Context(), "admin", "metadata-test-password")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: httpapi.SessionCookieName, Value: session.Token}
	router, err := httpapi.NewRouter(pool, s, sessions, nil, s, httpapi.RouterOptions{
		AllowedOrigins:  []string{"https://admin.example.test"},
		MetadataFetcher: metadata.NewClient(metadata.Options{BangumiBaseURL: upstream.URL, NextMoeBaseURL: upstream.URL}),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	resp := mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+nulWork.ID+"/metadata-fill", strings.NewReader(`{"source":"bangumi","external_id":"42","apply":true}`), "application/json", 200)
	var fillResp httpapi.MetadataFillResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &fillResp); err != nil {
		t.Fatalf("unmarshal response: got err=%v, want nil", err)
	}
	if !fillResp.Applied || fillResp.Work.Title != "CleanTitle" || fillResp.Work.ReleaseDate == nil || *fillResp.Work.ReleaseDate != "2025-06" || len(fillResp.Work.Intros) != 1 || fillResp.Work.Intros[0].Value != "IntroBody" || fillResp.Work.ContentRating != "sfw" {
		t.Fatalf("HTTP NUL fill result: %+v", fillResp)
	}
	t.Run("NextMoe quality survives HTTP and persistence", func(t *testing.T) {
		work := adminDraft(t, s, "Quality target")
		resp := mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+work.ID+"/metadata-fill", strings.NewReader(`{"source":"nextmoe","external_id":"42","apply":true}`), "application/json", 200)
		var result httpapi.MetadataFillResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !result.Applied || len(result.Suggestion.OfficialLinks) != 1 || len(result.Work.OfficialLinks) != 1 || len(result.Work.Companies) != 1 || result.Work.Companies[0].Role != httpapi.Developer {
			t.Fatalf("HTTP normalized metadata: got %+v", result)
		}
		for _, link := range []*string{result.Suggestion.OfficialLinks[0].Label, result.Work.OfficialLinks[0].Label} {
			if link == nil || *link != "Steam" {
				t.Fatalf("link label: got %v, want Steam", link)
			}
		}
		persisted, err := s.GetAdminWork(t.Context(), work.ID)
		if err != nil || len(persisted.OfficialLinks) != 1 || persisted.OfficialLinks[0].Label == nil || *persisted.OfficialLinks[0].Label != "Steam" || !slices.Equal(persisted.Companies, []works.Company{{Name: "Studio", Role: "developer"}}) {
			t.Fatalf("persisted quality: got %+v err=%v", persisted, err)
		}
	})
}
