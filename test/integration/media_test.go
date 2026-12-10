//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/importer"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type memoryObjects struct {
	mu      sync.Mutex
	items   map[string][]byte
	deletes int
}

func (m *memoryObjects) Put(_ context.Context, key string, b []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items == nil {
		m.items = map[string][]byte{}
	}
	m.items[key] = bytes.Clone(b)
	return nil
}
func (m *memoryObjects) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	m.deletes++
	return nil
}

type mediaFetchFunc func(context.Context, string) ([]byte, error)

func (f mediaFetchFunc) Fetch(ctx context.Context, url string) ([]byte, error) { return f(ctx, url) }
func mediaPNG(t *testing.T) []byte {
	t.Helper()
	var body bytes.Buffer
	if err := png.Encode(&body, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}

func TestMediaTransactionsGuardsAndTimestamps(t *testing.T) {
	pool, service := integrationDB(t)
	workID := publicWorkFixture(t, pool, "media", "Media", "galgame", "sfw", "draft", false)
	objects := &memoryObjects{}
	fetches := 0
	body := mediaPNG(t)
	mediaService := media.NewService(service, objects, mediaFetchFunc(func(context.Context, string) ([]byte, error) { fetches++; return body, nil }), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	resetTime := func() { execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", workID) }
	changed := func(want bool) {
		t.Helper()
		got := scalar[bool](t, pool, "SELECT updated_at>'2020-01-01' FROM works WHERE id=$1", workID)
		if got != want {
			t.Fatalf("parent updated_at: got changed=%t, want %t", got, want)
		}
	}
	resetTime()
	cover, err := mediaService.Import(t.Context(), workID, media.Candidate{URL: "https://source.example.test/cover.webp", Role: "cover", SafetyLevel: "safe", Source: "vndb"})
	if err != nil || !cover.Created {
		t.Fatalf("import cover: got created=%t err=%v", cover.Created, err)
	}
	changed(true)
	if id := scalar[string](t, pool, "SELECT cover_media_id::text FROM works WHERE id=$1", workID); id != cover.Asset.ID {
		t.Fatal("unlocked import cover was not bound")
	}
	resetTime()
	if _, err := service.UpdateMedia(t.Context(), cover.Asset.ID, works.MediaUpdate{SetAsCover: true}); err != nil {
		t.Fatal(err)
	}
	changed(false)
	if !scalar[bool](t, pool, "SELECT 'cover_media_id'=ANY(locked_fields) FROM works WHERE id=$1", workID) {
		t.Fatal("set_as_cover update did not lock the cover field")
	}
	execSQL(t, pool, "UPDATE works SET locked_fields='{}' WHERE id=$1", workID)
	manual, err := mediaService.Upload(t.Context(), bytes.NewReader(body), media.UploadOptions{WorkID: workID, Role: "cover", SafetyLevel: "unrated", SetAsCover: true})
	if err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, "SELECT 'cover_media_id'=ANY(locked_fields) FROM works WHERE id=$1", workID) {
		t.Fatal("manual cover was not locked")
	}
	if _, err := mediaService.Import(t.Context(), workID, media.Candidate{URL: "https://source.example.test/second.webp", Role: "cover", SafetyLevel: "explicit", Source: "vndb"}); err != nil {
		t.Fatal(err)
	}
	if id := scalar[string](t, pool, "SELECT cover_media_id::text FROM works WHERE id=$1", workID); id != manual.ID {
		t.Fatal("import replaced the manually locked cover")
	}
	execSQL(t, pool, "UPDATE works SET publication_state='published' WHERE id=$1", workID)
	resetTime()
	err = service.DeleteMedia(t.Context(), manual.ID)
	var missing *works.PublishRequirementsError
	if !errors.Is(err, works.ErrPublishRequirementsNotMet) || !errors.As(err, &missing) || len(missing.Missing) != 1 || missing.Missing[0] != "cover" {
		t.Fatalf("published cover deletion: got %v", err)
	}
	changed(false)
	execSQL(t, pool, "UPDATE works SET publication_state='draft' WHERE id=$1", workID)
	if err := service.DeleteMedia(t.Context(), manual.ID); err != nil {
		t.Fatal(err)
	}
	changed(true)
	if !scalar[bool](t, pool, "SELECT cover_media_id IS NULL FROM works WHERE id=$1", workID) {
		t.Fatal("draft cover reference was not cleared")
	}
	if _, ok := objects.items[manual.StorageKey]; !ok || objects.deletes != 0 {
		t.Fatal("soft delete removed the stored object")
	}
	if err := service.DeleteMedia(t.Context(), cover.Asset.ID); err != nil {
		t.Fatal(err)
	}
	before := fetches
	resetTime()
	duplicate, err := mediaService.Import(t.Context(), workID, media.Candidate{URL: "https://source.example.test/cover.webp", Role: "cover", SafetyLevel: "safe", Source: "vndb"})
	if err != nil || duplicate.Created || fetches != before {
		t.Fatal("source tombstone triggered another fetch")
	}
	changed(false)
	resetTime()
	bodyAsset, err := mediaService.Upload(t.Context(), bytes.NewReader(body), media.UploadOptions{WorkID: workID, Role: "body", SafetyLevel: "safe"})
	if err != nil {
		t.Fatal(err)
	}
	changed(false)
	level := "explicit"
	if _, err := service.UpdateMedia(t.Context(), bodyAsset.ID, works.MediaUpdate{SafetyLevel: &level}); err != nil {
		t.Fatal(err)
	}
	changed(false)
	if _, err := service.UpdateMedia(t.Context(), bodyAsset.ID, works.MediaUpdate{SetAsCover: true}); !errors.Is(err, works.ErrInvalidMedia) {
		t.Fatalf("body set-as-cover: got %v", err)
	}
	bodyToDelete, err := mediaService.Upload(t.Context(), bytes.NewReader(body), media.UploadOptions{WorkID: workID, Role: "body", SafetyLevel: "safe"})
	if err != nil {
		t.Fatal(err)
	}
	changed(false)
	if err := service.DeleteMedia(t.Context(), bodyToDelete.ID); err != nil {
		t.Fatal(err)
	}
	changed(false)
	shot, err := mediaService.Upload(t.Context(), bytes.NewReader(body), media.UploadOptions{WorkID: workID, Role: "screenshot", SafetyLevel: "safe"})
	if err != nil {
		t.Fatal(err)
	}
	changed(true)
	resetTime()
	order := int32(4)
	updated, err := service.UpdateMedia(t.Context(), shot.ID, works.MediaUpdate{SafetyLevel: &level, SortOrder: &order})
	if err != nil {
		t.Fatal(err)
	}
	changed(true)
	resetTime()
	noop, err := service.UpdateMedia(t.Context(), shot.ID, works.MediaUpdate{SafetyLevel: &level, SortOrder: &order})
	if err != nil || !noop.UpdatedAt.Equal(updated.UpdatedAt) {
		t.Fatal("no-op media update changed media timestamp")
	}
	changed(false)
	if err := service.DeleteMedia(t.Context(), shot.ID); err != nil {
		t.Fatal(err)
	}
	changed(true)
	if _, err := service.UpdateMedia(t.Context(), shot.ID, works.MediaUpdate{}); !errors.Is(err, works.ErrNotFound) {
		t.Fatalf("deleted media update: got %v", err)
	}
	execSQL(t, pool, "UPDATE works SET deleted_at=now() WHERE id=$1", workID)
	if err := service.DeleteMedia(t.Context(), bodyAsset.ID); !errors.Is(err, works.ErrNotFound) {
		t.Fatalf("deleted parent media: got %v", err)
	}
}

func TestImportedCoverBindingPolicy(t *testing.T) {
	for _, tt := range []struct {
		name                         string
		prior, deleted, locked, bind bool
	}{
		{"missing", false, false, false, true}, {"deleted", true, true, false, true}, {"valid", true, false, false, false}, {"locked missing", false, false, true, false}, {"locked deleted", true, true, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pool, service := integrationDB(t)
			id := publicWorkFixture(t, pool, "cover-policy", "Cover", "galgame", "sfw", "draft", false)
			if tt.prior {
				old := publicMediaFixture(t, pool, id, "cover", "old.png", tt.deleted, 0)
				execSQL(t, pool, "UPDATE works SET cover_media_id=$2 WHERE id=$1", id, old)
			}
			if tt.locked {
				execSQL(t, pool, "UPDATE works SET locked_fields=ARRAY['cover_media_id'] WHERE id=$1", id)
			}
			body := mediaPNG(t)
			m := media.NewService(service, &memoryObjects{}, mediaFetchFunc(func(context.Context, string) ([]byte, error) { return body, nil }), slog.New(slog.NewJSONHandler(io.Discard, nil)))
			result, err := m.Import(t.Context(), id, media.Candidate{URL: "https://example.test/new.png", Role: "cover", SafetyLevel: "safe", Source: "vndb"})
			if err != nil {
				t.Fatal(err)
			}
			bound := scalar[bool](t, pool, "SELECT COALESCE(cover_media_id=$2::uuid,false) FROM works WHERE id=$1", id, result.Asset.ID)
			if bound != tt.bind {
				t.Fatalf("import cover binding: got %t, want %t", bound, tt.bind)
			}
		})
	}
}

func TestImportMediaConcurrentDedupe(t *testing.T) {
	pool, service := integrationDB(t)
	id := publicWorkFixture(t, pool, "race-media", "Race", "galgame", "sfw", "draft", false)
	objects := &memoryObjects{}
	ready := make(chan struct{}, 2)
	resume := make(chan struct{})
	body := mediaPNG(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	mediaService := media.NewService(service, objects, mediaFetchFunc(func(ctx context.Context, _ string) ([]byte, error) {
		ready <- struct{}{}
		select {
		case <-resume:
			return body, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, err := mediaService.Import(ctx, id, media.Candidate{URL: "https://example.test/same.webp", Role: "cover", SafetyLevel: "safe", Source: "vndb"})
			errs <- err
		})
	}
	t.Cleanup(func() { cancel(); wg.Wait() })
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("both imports did not reach fetch")
		}
	}
	close(resume)
	wg.Wait()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if count := scalar[int64](t, pool, "SELECT count(*) FROM media_assets"); count != 1 || len(objects.items) != 1 || objects.deletes != 1 {
		t.Fatalf("concurrent dedupe: rows=%d objects=%d deletes=%d", count, len(objects.items), objects.deletes)
	}
}

func multipartMedia(t *testing.T, body []byte, role string, setCover bool) (*bytes.Buffer, string) {
	t.Helper()
	var output bytes.Buffer
	writer := multipart.NewWriter(&output)
	part, err := writer.CreateFormFile("file", "untrusted-name.webp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(body); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"role": role, "set_as_cover": map[bool]string{true: "true", false: "false"}[setCover]} {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return &output, writer.FormDataContentType()
}
func mediaHTTPRequest(t *testing.T, router http.Handler, cookie *http.Cookie, method, path string, body io.Reader, contentType string, status int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, body)
	request.Header.Set("Origin", "https://admin.example.test")
	request.Header.Set("Content-Type", contentType)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("media HTTP: got status=%d body=%s, want %d", response.Code, response.Body.String(), status)
	}
	validateHTTPContract(t, request, response)
	return response
}

func TestAdminMediaHTTPAndPublishGuard(t *testing.T) {
	pool, service := integrationDB(t)
	id := publicWorkFixture(t, pool, "http-media", "HTTP", "galgame", "sfw", "draft", false)
	objects := &memoryObjects{}
	sessions := auth.NewService(pool)
	if err := sessions.UpsertAdmin(t.Context(), "admin", "integration-test-password"); err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Login(t.Context(), "admin", "integration-test-password")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: httpapi.SessionCookieName, Value: session.Token}
	mediaService := media.NewService(service, objects, nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	router, err := httpapi.NewRouter(pool, service, sessions, mediaService, service, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, SessionCookieSecure: true}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body, contentType := multipartMedia(t, mediaPNG(t), "cover", true)
	response := mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+id+"/media", body, contentType, 201)
	var asset httpapi.AdminMedia
	if err := json.Unmarshal(response.Body.Bytes(), &asset); err != nil {
		t.Fatal(err)
	}
	if asset.ContentType != "image/png" || asset.Width == nil || *asset.Width != 2 || asset.SafetyLevel != "unrated" {
		t.Fatalf("uploaded media: got %+v", asset)
	}
	assertNoPrivatePublicFields(t, response.Body.Bytes())
	response = mediaHTTPRequest(t, router, cookie, "PATCH", "/api/admin/media/"+asset.Id, bytes.NewBufferString(`{"safety_level":"explicit","sort_order":2}`), "application/json", 200)
	if err := json.Unmarshal(response.Body.Bytes(), &asset); err != nil {
		t.Fatal(err)
	}
	if asset.SafetyLevel != "explicit" || asset.SortOrder != 2 {
		t.Fatal("media patch did not apply")
	}
	for _, invalid := range []string{`null`, `{"safety_level":null}`, `{"sort_order":null}`, `{"set_as_cover":null}`, `{"set_as_cover":false}`, `{"unknown":true}`, `{"sort_order":"first"}`} {
		mediaHTTPRequest(t, router, cookie, "PATCH", "/api/admin/media/"+asset.Id, bytes.NewBufferString(invalid), "application/json", 400)
	}
	execSQL(t, pool, "UPDATE works SET publication_state='published' WHERE id=$1", id)
	response = mediaHTTPRequest(t, router, cookie, "DELETE", "/api/admin/media/"+asset.Id, nil, "", 422)
	var failure httpapi.ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
		t.Fatal(err)
	}
	if failure.Code != "publish_requirements_not_met" || failure.Missing == nil || len(*failure.Missing) != 1 || (*failure.Missing)[0] != "cover" {
		t.Fatalf("cover guard response: got %+v", failure)
	}
	execSQL(t, pool, "UPDATE works SET publication_state='taken_down' WHERE id=$1", id)
	mediaHTTPRequest(t, router, cookie, "DELETE", "/api/admin/media/"+asset.Id, nil, "", 204)
	mediaHTTPRequest(t, router, cookie, "PATCH", "/api/admin/media/"+asset.Id, bytes.NewBufferString(`{}`), "application/json", 404)
	body, contentType = multipartMedia(t, mediaPNG(t), "screenshot", true)
	mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+id+"/media", body, contentType, 400)
	body, contentType = multipartMedia(t, make([]byte, media.MaxImageBytes+(64<<10)+1), "cover", false)
	mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+id+"/media", body, contentType, 400)
	body, contentType = multipartMedia(t, mediaPNG(t), "cover", false)
	mediaHTTPRequest(t, router, nil, "POST", "/api/admin/works/"+id+"/media", body, contentType, 401)
	disabled := media.NewService(service, nil, nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	router, err = httpapi.NewRouter(pool, service, sessions, disabled, service, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, SessionCookieSecure: true}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	body, contentType = multipartMedia(t, mediaPNG(t), "cover", false)
	mediaHTTPRequest(t, router, cookie, "POST", "/api/admin/works/"+id+"/media", body, contentType, 503)
}

func TestUnchangedImporterBackfillsMediaAndHonorsTombstones(t *testing.T) {
	pool, service := integrationDB(t)
	line := goldenLines(t)[0]
	if _, err := importer.Run(t.Context(), bytes.NewReader(line), service, "galgame", importer.MediaOptions{}); err != nil {
		t.Fatal(err)
	}
	objects := &memoryObjects{}
	calls := 0
	body := mediaPNG(t)
	mediaService := media.NewService(service, objects, mediaFetchFunc(func(context.Context, string) ([]byte, error) { calls++; return body, nil }), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	options := importer.MediaOptions{Syncer: mediaService, MaxScreenshots: 1}
	report, err := importer.Run(t.Context(), bytes.NewReader(line), service, "galgame", options)
	if err != nil || report.Unchanged != 1 || report.MediaWarnings != 0 || calls != 2 || scalar[int64](t, pool, "SELECT count(*) FROM media_assets") != 2 {
		t.Fatalf("unchanged backfill: got report=%+v calls=%d err=%v", report, calls, err)
	}
	shot := scalar[string](t, pool, "SELECT id::text FROM media_assets WHERE role='screenshot'")
	if err := service.DeleteMedia(t.Context(), shot); err != nil {
		t.Fatal(err)
	}
	report, err = importer.Run(t.Context(), bytes.NewReader(line), service, "galgame", options)
	if err != nil || report.Unchanged != 1 || calls != 2 || scalar[int64](t, pool, "SELECT count(*) FROM media_assets") != 2 {
		t.Fatal("unchanged rerun re-fetched a stored source/tombstone")
	}
}
