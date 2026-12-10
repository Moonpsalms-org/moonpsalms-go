//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/importer"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// The release deliberately remains a draft so both publication paths can use it.
func publicationDraft(t *testing.T, pool *pgxpool.Pool, s *works.Service) (works.AdminWork, works.AdminRelease, works.AdminMirror) {
	t.Helper()
	w := adminDraft(t, s, "Publication")
	cover := publicMediaFixture(t, pool, w.ID, "cover", "works/"+w.ID+"/cover.png", false, 0)
	execSQL(t, pool, "UPDATE works SET cover_media_id=$2 WHERE id=$1", w.ID, cover)
	r := adminReleaseFixture(t, s, w.ID)
	m := adminMirrorFixture(t, s, r.ID)
	return w, r, m
}

func TestPublishWorkCollectsMissing(t *testing.T) {
	pool, s := integrationDB(t)
	for _, tt := range []struct {
		name                            string
		blankTitle, cover, deletedCover bool
		release                         string
		deletedRelease                  bool
		mirrors                         []string
		missing                         []string
	}{
		{name: "all reachable missing", blankTitle: true, missing: []string{"title", "cover", "published_release", "active_mirror"}},
		{name: "no releases", cover: true, missing: []string{"published_release", "active_mirror"}},
		{name: "active under draft", cover: true, release: "draft", mirrors: []string{"active"}, missing: []string{"published_release", "active_mirror"}},
		{name: "active under taken down", cover: true, release: "taken_down", mirrors: []string{"active"}, missing: []string{"published_release", "active_mirror"}},
		{name: "active under deleted release", cover: true, release: "published", deletedRelease: true, mirrors: []string{"active"}, missing: []string{"published_release", "active_mirror"}},
		{name: "published empty", cover: true, release: "published", missing: []string{"active_mirror"}},
		{name: "hidden mirrors", cover: true, release: "published", mirrors: []string{"broken", "disabled", "deleted"}, missing: []string{"active_mirror"}},
		{name: "cover missing", release: "published", mirrors: []string{"active"}, missing: []string{"cover"}},
		{name: "cover tombstone", cover: true, deletedCover: true, release: "published", mirrors: []string{"active"}, missing: []string{"cover"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := adminDraft(t, s, tt.name)
			if tt.blankTitle {
				execSQL(t, pool, "UPDATE works SET title='  ' WHERE id=$1", w.ID)
			}
			if tt.cover {
				cover := publicMediaFixture(t, pool, w.ID, "cover", w.ID+".png", tt.deletedCover, 0)
				execSQL(t, pool, "UPDATE works SET cover_media_id=$2 WHERE id=$1", w.ID, cover)
			}
			if tt.release != "" {
				r := publicReleaseFixture(t, pool, w.ID, w.ID+"-release", "base", tt.release, tt.deletedRelease, 0)
				for i, state := range tt.mirrors {
					deleted := state == "deleted"
					if deleted {
						state = "active"
					}
					publicMirrorFixture(t, pool, r, state, deleted, false, i)
				}
			}
			execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", w.ID)
			_, err := s.PublishWork(t.Context(), w.ID)
			var requirements *works.PublishRequirementsError
			if !errors.Is(err, works.ErrPublishRequirementsNotMet) || !errors.As(err, &requirements) || !slices.Equal(requirements.Missing, tt.missing) {
				t.Fatalf("got err=%v requirements=%+v, want missing=%v", err, requirements, tt.missing)
			}
			if !scalar[bool](t, pool, "SELECT publication_state='draft' AND published_at IS NULL AND updated_at='2020-01-01' FROM works WHERE id=$1", w.ID) {
				t.Fatal("failed publication changed work")
			}
		})
	}
}

func TestPublicationAndTakedownAreIdempotent(t *testing.T) {
	pool, s := integrationDB(t)
	w, r, m := publicationDraft(t, pool, s)
	if _, err := s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{PublicationState: adminField("published")}); err != nil {
		t.Fatal(err)
	}
	releaseBefore := scalar[string](t, pool, "SELECT to_jsonb(r)::text FROM resource_releases r WHERE id=$1", r.ID)
	mirrorBefore := scalar[string](t, pool, "SELECT to_jsonb(m)::text FROM download_mirrors m WHERE id=$1", m.ID)
	execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", w.ID)
	published, err := s.PublishWork(t.Context(), w.ID)
	if err != nil || published.PublicationState != "published" || published.PublishedAt == nil || !published.UpdatedAt.After(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("publish: got %+v %v", published, err)
	}
	again, err := s.PublishWork(t.Context(), w.ID)
	if err != nil || !again.UpdatedAt.Equal(published.UpdatedAt) || again.PublishedAt == nil || !again.PublishedAt.Equal(*published.PublishedAt) {
		t.Fatalf("publish no-op: %+v %v", again, err)
	}
	down, err := s.TakeDownWork(t.Context(), w.ID)
	if err != nil || down.PublicationState != "taken_down" || down.PublishedAt == nil || !down.PublishedAt.Equal(*published.PublishedAt) || !down.UpdatedAt.After(published.UpdatedAt) {
		t.Fatalf("takedown: %+v %v", down, err)
	}
	repeated, err := s.TakeDownWork(t.Context(), w.ID)
	if err != nil || !repeated.UpdatedAt.Equal(down.UpdatedAt) || repeated.PublishedAt == nil || !repeated.PublishedAt.Equal(*published.PublishedAt) {
		t.Fatalf("takedown no-op: %+v %v", repeated, err)
	}
	// Republishing a taken-down work fails when requirements are not met and preserves state/timestamps.
	execSQL(t, pool, "UPDATE resource_releases SET publication_state='draft' WHERE id=$1", r.ID)
	execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", w.ID)
	var missingErr *works.PublishRequirementsError
	if _, err := s.PublishWork(t.Context(), w.ID); !errors.Is(err, works.ErrPublishRequirementsNotMet) || !errors.As(err, &missingErr) || !slices.Equal(missingErr.Missing, []string{"published_release", "active_mirror"}) {
		t.Fatalf("republish unmet requirements: got err=%v missing=%+v, want published_release and active_mirror", err, missingErr)
	}
	if !scalar[bool](t, pool, "SELECT publication_state='taken_down' AND published_at=$2 AND updated_at='2020-01-01' FROM works WHERE id=$1", w.ID, *published.PublishedAt) {
		t.Fatal("failed republish modified taken-down work")
	}
	execSQL(t, pool, "UPDATE resource_releases SET publication_state='published' WHERE id=$1", r.ID)
	republished, err := s.PublishWork(t.Context(), w.ID)
	if err != nil || republished.PublishedAt == nil || !republished.PublishedAt.Equal(*published.PublishedAt) {
		t.Fatalf("manual republish lost history: %+v %v", republished, err)
	}
	if got := scalar[string](t, pool, "SELECT to_jsonb(r)::text FROM resource_releases r WHERE id=$1", r.ID); got != releaseBefore {
		t.Fatal("work transitions changed release")
	}
	if got := scalar[string](t, pool, "SELECT to_jsonb(m)::text FROM download_mirrors m WHERE id=$1", m.ID); got != mirrorBefore {
		t.Fatal("work transitions changed mirror")
	}
	draft := adminDraft(t, s, "Never public")
	hidden, err := s.TakeDownWork(t.Context(), draft.ID)
	if err != nil || hidden.PublishedAt != nil {
		t.Fatalf("draft takedown invented history: %+v %v", hidden, err)
	}
	for _, run := range []struct {
		name string
		fn   func(context.Context, string) error
	}{
		{"publish", func(ctx context.Context, id string) error { _, err := s.PublishWork(ctx, id); return err }},
		{"takedown", func(ctx context.Context, id string) error { _, err := s.TakeDownWork(ctx, id); return err }},
		{"auto", func(ctx context.Context, id string) error { _, err := s.AutoPublishImportedWork(ctx, id); return err }},
	} {
		t.Run(run.name, func(t *testing.T) {
			if err := run.fn(t.Context(), "invalid"); !errors.Is(err, works.ErrInvalidRequest) {
				t.Fatalf("bad ID: %v", err)
			}
			if err := run.fn(t.Context(), "00000000-0000-4000-8000-000000000001"); !errors.Is(err, works.ErrNotFound) {
				t.Fatalf("missing work: %v", err)
			}
			deleted := adminDraft(t, s, "Deleted")
			execSQL(t, pool, "UPDATE works SET deleted_at=now() WHERE id=$1", deleted.ID)
			if err := run.fn(t.Context(), deleted.ID); !errors.Is(err, works.ErrNotFound) {
				t.Fatalf("deleted work: %v", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := run.fn(ctx, w.ID); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled operation: %v", err)
			}
		})
	}
}

func TestAutoPublishRollsBackAndPreservesHiddenStates(t *testing.T) {
	pool, s := integrationDB(t)
	w, r, _ := publicationDraft(t, pool, s)
	execSQL(t, pool, "UPDATE works SET cover_media_id=NULL,updated_at='2020-01-01' WHERE id=$1", w.ID)
	execSQL(t, pool, "UPDATE resource_releases SET updated_at='2020-01-01' WHERE id=$1", r.ID)
	before := scalar[string](t, pool, "SELECT to_jsonb(r)::text FROM resource_releases r WHERE id=$1", r.ID)
	result, err := s.AutoPublishImportedWork(t.Context(), w.ID)
	if err != nil || result.Status != "not_ready" || !slices.Equal(result.Missing, []string{"cover"}) {
		t.Fatalf("not ready: %+v %v", result, err)
	}
	if got := scalar[string](t, pool, "SELECT to_jsonb(r)::text FROM resource_releases r WHERE id=$1", r.ID); got != before {
		t.Fatal("not-ready attempt committed draft promotion")
	}
	if !scalar[bool](t, pool, "SELECT publication_state='draft' AND published_at IS NULL AND updated_at='2020-01-01' FROM works WHERE id=$1", w.ID) {
		t.Fatal("not-ready attempt changed parent")
	}
	cover := publicMediaFixture(t, pool, w.ID, "cover", w.ID+"-new.png", false, 0)
	execSQL(t, pool, "UPDATE works SET cover_media_id=$2 WHERE id=$1", w.ID, cover)
	// Hidden and inactive children never become public during a successful attempt.
	hidden := publicReleaseFixture(t, pool, w.ID, "hidden-"+w.ID, "base", "taken_down", false, 1)
	publicMirrorFixture(t, pool, hidden, "active", false, false, 0)
	deleted := publicReleaseFixture(t, pool, w.ID, "deleted-"+w.ID, "base", "draft", true, 2)
	publicMirrorFixture(t, pool, deleted, "active", false, false, 0)
	inactive := publicReleaseFixture(t, pool, w.ID, "inactive-"+w.ID, "base", "draft", false, 3)
	publicMirrorFixture(t, pool, inactive, "disabled", false, false, 0)
	publicMirrorFixture(t, pool, inactive, "active", true, false, 1)
	result, err = s.AutoPublishImportedWork(t.Context(), w.ID)
	if err != nil || result.Status != "published" {
		t.Fatalf("ready attempt: %+v %v", result, err)
	}
	if !scalar[bool](t, pool, "SELECT publication_state='published' AND published_at IS NOT NULL FROM resource_releases WHERE id=$1", r.ID) {
		t.Fatal("eligible draft was not published")
	}
	if !scalar[bool](t, pool, "SELECT publication_state='taken_down' FROM resource_releases WHERE id=$1", hidden) || !scalar[bool](t, pool, "SELECT deleted_at IS NOT NULL AND publication_state='draft' FROM resource_releases WHERE id=$1", deleted) || !scalar[bool](t, pool, "SELECT publication_state='draft' AND published_at IS NULL FROM resource_releases WHERE id=$1", inactive) {
		t.Fatal("auto publish changed hidden or inactive releases")
	}
	parentBefore := scalar[string](t, pool, "SELECT to_jsonb(w)::text FROM works w WHERE id=$1", w.ID)
	childBefore := scalar[string](t, pool, "SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM resource_releases r WHERE work_id=$1", w.ID)
	result, err = s.AutoPublishImportedWork(t.Context(), w.ID)
	if err != nil || result.Status != "already_published" {
		t.Fatalf("already public: %+v %v", result, err)
	}
	if parentBefore != scalar[string](t, pool, "SELECT to_jsonb(w)::text FROM works w WHERE id=$1", w.ID) || childBefore != scalar[string](t, pool, "SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM resource_releases r WHERE work_id=$1", w.ID) {
		t.Fatal("already-published attempt performed writes")
	}
	if _, err = s.TakeDownWork(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	eligibleDraftUnderTakenDown := publicReleaseFixture(t, pool, w.ID, "eligible-draft-"+w.ID, "base", "draft", false, 4)
	publicMirrorFixture(t, pool, eligibleDraftUnderTakenDown, "active", false, false, 0)
	parentBefore = scalar[string](t, pool, "SELECT to_jsonb(w)::text FROM works w WHERE id=$1", w.ID)
	childBefore = scalar[string](t, pool, "SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM resource_releases r WHERE work_id=$1", w.ID)
	result, err = s.AutoPublishImportedWork(t.Context(), w.ID)
	if err != nil || result.Status != "skipped_taken_down" {
		t.Fatalf("taken down: %+v %v", result, err)
	}
	if parentBefore != scalar[string](t, pool, "SELECT to_jsonb(w)::text FROM works w WHERE id=$1", w.ID) || childBefore != scalar[string](t, pool, "SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM resource_releases r WHERE work_id=$1", w.ID) {
		t.Fatal("taken-down attempt changed aggregate or promoted draft release")
	}
	for _, state := range []string{"taken_down", "deleted"} {
		t.Run("only hidden release/"+state, func(t *testing.T) {
			w, r, _ := publicationDraft(t, pool, s)
			if state == "deleted" {
				execSQL(t, pool, "UPDATE resource_releases SET deleted_at=now() WHERE id=$1", r.ID)
			} else {
				execSQL(t, pool, "UPDATE resource_releases SET publication_state='taken_down' WHERE id=$1", r.ID)
			}
			result, err := s.AutoPublishImportedWork(t.Context(), w.ID)
			if err != nil || result.Status != "not_ready" || !slices.Equal(result.Missing, []string{"published_release", "active_mirror"}) {
				t.Fatalf("hidden release: %+v %v", result, err)
			}
		})
	}
	history, r, _ := publicationDraft(t, pool, s)
	execSQL(t, pool, "UPDATE works SET published_at='2020-01-01' WHERE id=$1", history.ID)
	execSQL(t, pool, "UPDATE resource_releases SET published_at='2021-01-01' WHERE id=$1", r.ID)
	if _, err = s.AutoPublishImportedWork(t.Context(), history.ID); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, "SELECT published_at='2020-01-01' FROM works WHERE id=$1", history.ID) || !scalar[bool](t, pool, "SELECT published_at='2021-01-01' FROM resource_releases WHERE id=$1", r.ID) {
		t.Fatal("auto publication replaced first publication times")
	}
}

func TestUnchangedImportSyncsMediaThenPublishes(t *testing.T) {
	pool, s := integrationDB(t)
	line := goldenLines(t)[0]
	if _, err := importer.Run(t.Context(), bytes.NewReader(line), s, "galgame", importer.RunOptions{}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	body := mediaPNG(t)
	syncer := media.NewService(s, &memoryObjects{}, mediaFetchFunc(func(context.Context, string) ([]byte, error) { calls++; return body, nil }), slog.New(slog.NewTextHandler(io.Discard, nil)))
	options := importer.RunOptions{Syncer: syncer, MaxScreenshots: 1, AutoPublisher: s}
	report, err := importer.Run(t.Context(), bytes.NewReader(line), s, "galgame", options)
	if err != nil || report.Unchanged != 1 || report.Published != 1 || calls != 2 || report.Details[0].AutoPublish != "published" {
		t.Fatalf("unchanged media/publication: %+v calls=%d err=%v", report, calls, err)
	}
	id := scalar[string](t, pool, "SELECT id::text FROM works")
	before := scalar[time.Time](t, pool, "SELECT updated_at FROM works WHERE id=$1", id)
	if !scalar[bool](t, pool, "SELECT publication_state='published' AND cover_media_id IS NOT NULL FROM works WHERE id=$1", id) || scalar[int64](t, pool, "SELECT count(*) FROM resource_releases WHERE publication_state='published'") != 1 {
		t.Fatal("auto publication ran before media or did not promote release")
	}
	report, err = importer.Run(t.Context(), bytes.NewReader(line), s, "galgame", options)
	if err != nil || report.Unchanged != 1 || report.Published != 0 || report.Details[0].AutoPublish != "already_published" || calls != 2 || !scalar[time.Time](t, pool, "SELECT updated_at FROM works WHERE id=$1", id).Equal(before) {
		t.Fatalf("repeat auto publication: %+v calls=%d err=%v", report, calls, err)
	}
	if _, err = s.TakeDownWork(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	report, err = importer.Run(t.Context(), bytes.NewReader(line), s, "galgame", options)
	if err != nil || report.Published != 0 || report.Details[0].AutoPublish != "skipped_taken_down" {
		t.Fatalf("import re-published taken-down work: %+v %v", report, err)
	}
}

func TestPublicationHTTPContracts(t *testing.T) {
	pool, s := integrationDB(t)
	w, r, _ := publicationDraft(t, pool, s)
	sessions := auth.NewService(pool)
	if err := sessions.UpsertAdmin(t.Context(), "admin", "publication-test-password"); err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Login(t.Context(), "admin", "publication-test-password")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: httpapi.SessionCookieName, Value: session.Token}
	router, err := httpapi.NewRouter(pool, s, sessions, nil, s, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, SessionCookieSecure: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	response := mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/publish", nil, "", 422)
	var failure httpapi.ErrorResponse
	if err = json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
		t.Fatal(err)
	}
	if failure.Missing == nil || !slices.Equal(*failure.Missing, []string{"published_release", "active_mirror"}) {
		t.Fatalf("ordered missing: %+v", failure)
	}
	if _, err = s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{PublicationState: adminField("published")}); err != nil {
		t.Fatal(err)
	}
	var published httpapi.AdminWork
	response = mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/publish", nil, "", 200)
	if err = json.Unmarshal(response.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	if published.PublicationState != "published" || published.PublishedAt == nil {
		t.Fatalf("publish response: %+v", published)
	}
	response = mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/publish", nil, "", 200)
	var again httpapi.AdminWork
	if err = json.Unmarshal(response.Body.Bytes(), &again); err != nil || !again.UpdatedAt.Equal(published.UpdatedAt) {
		t.Fatalf("idempotent publish response: %+v %v", again, err)
	}
	response = mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/takedown", nil, "", 200)
	var down httpapi.AdminWork
	if err = json.Unmarshal(response.Body.Bytes(), &down); err != nil || down.PublicationState != "taken_down" || down.PublishedAt == nil || !down.PublishedAt.Equal(*published.PublishedAt) || down.Releases[0].PublicationState != "published" || down.Releases[0].Mirrors[0].AvailabilityState != "active" {
		t.Fatalf("takedown response: %+v %v", down, err)
	}
	for _, op := range []string{"publish", "takedown"} {
		mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/invalid/"+op, nil, "", 400)
		mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/00000000-0000-4000-8000-000000000001/"+op, nil, "", 404)
		mediaHTTPRequest(t, router, nil, "POST", "/api/admin/works/"+w.ID+"/"+op, nil, "", 401)
		for _, origin := range []string{"", "https://cross.example.test"} {
			req := httptest.NewRequest("POST", "/api/admin/works/"+w.ID+"/"+op, nil)
			req.AddCookie(cookie)
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != 403 {
				t.Fatalf("origin %q: got %d %s", origin, res.Code, res.Body.String())
			}
			validateHTTPContract(t, req, res)
		}
	}
	// The public endpoint observes takedown immediately.
	publicRequest(t, router, "/api/v1/works/"+published.Slug, 404)
	execSQL(t, pool, "UPDATE works SET deleted_at=now() WHERE id=$1", w.ID)
	mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/publish", nil, "", 404)
	mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+w.ID+"/takedown", nil, "", 404)
}
