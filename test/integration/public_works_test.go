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
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func publicWorkFixture(t *testing.T, pool *pgxpool.Pool, slug, title, channel, rating, state string, deleted bool) string {
	t.Helper()
	return scalar[string](t, pool, `INSERT INTO works (slug,title,channel,content_rating,publication_state,deleted_at,aliases,titles,intros,companies,official_links,work_key,locked_fields,field_provenance,last_import_hash)
VALUES ($1,$2,$3,$4,$5,CASE WHEN $6 THEN now() END,ARRAY['AliasUP'], '[{"lang":"ja","value":"月","is_machine":false,"source":"vndb"}]', '[{"lang":"zh","value":"简介","is_machine":false,"source":"nextmoe"}]', '[{"name":"Studio","role":"developer"}]', '[{"url":"https://example.test/official","source":"vndb","origin":"import"}]',gen_random_uuid(),ARRAY['title'],'{"title":"manual"}','private-hash') RETURNING id::text`, slug, title, channel, rating, state, deleted)
}

func publicMediaFixture(t *testing.T, pool *pgxpool.Pool, workID, role, key string, deleted bool, order int) string {
	t.Helper()
	return scalar[string](t, pool, `INSERT INTO media_assets (work_id,role,storage_key,content_type,size_bytes,safety_level,origin,source_url,source_provider,sha256,deleted_at,sort_order,created_at)
VALUES ($1,$2,$3,'image/png',123,'explicit','import','https://source.example.test/' || $3,'vndb','private-sha',CASE WHEN $4 THEN now() END,$5,'2025-01-01') RETURNING id::text`, workID, role, key, deleted, order)
}

func publicReleaseFixture(t *testing.T, pool *pgxpool.Pool, workID, title, group, state string, deleted bool, order int) string {
	t.Helper()
	return scalar[string](t, pool, `INSERT INTO resource_releases (work_id,title,display_group,resource_role,publication_state,deleted_at,sort_order,created_at,release_key,locked_fields)
VALUES ($1,$2,$3,'main',$4,CASE WHEN $5 THEN now() END,$6,'2025-01-01',$2,ARRAY['title']) RETURNING id::text`, workID, title, group, state, deleted, order)
}

func publicMirrorFixture(t *testing.T, pool *pgxpool.Pool, releaseID, state string, deleted, files bool, order int) string {
	t.Helper()
	return scalar[string](t, pool, `INSERT INTO download_mirrors (release_id,provider,availability_state,deleted_at,url,files,sort_order,created_at,extract_code,extract_password,note,is_recommended,file_size_bytes,source_key,locked_fields)
VALUES ($1,'openlist',$2,CASE WHEN $3 THEN now() END,CASE WHEN $4 THEN NULL ELSE 'https://download.example.test/manual' END,CASE WHEN $4 THEN '[{"part_no":1,"name":"game.7z.001","url":"https://download.example.test/1"},{"part_no":2,"name":"game.7z.002","url":"https://download.example.test/2"}]'::jsonb ELSE '[]'::jsonb END,$5,'2025-01-01','code','password','note',true,2048,gen_random_uuid()::text,ARRAY['endpoints']) RETURNING id::text`, releaseID, state, deleted, files, order)
}

func publicRequest(t *testing.T, router http.Handler, path string, status int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s: got status=%d body=%s, want %d", path, response.Code, response.Body.String(), status)
	}
	validateHTTPContract(t, request, response)
	assertNoPrivatePublicFields(t, response.Body.Bytes())
	return response
}

func validateHTTPContract(t *testing.T, request *http.Request, response *httptest.ResponseRecorder) {
	t.Helper()
	loader := openapi3.NewLoader()
	loader.Context = t.Context()
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(t.Context()); err != nil {
		t.Fatal(err)
	}
	contract, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	route, params, err := contract.FindRoute(request)
	if err != nil {
		t.Fatal(err)
	}
	input := &openapi3filter.ResponseValidationInput{RequestValidationInput: &openapi3filter.RequestValidationInput{Request: request, PathParams: params, Route: route}, Status: response.Code, Header: response.Header(), Options: &openapi3filter.Options{IncludeResponseStatus: true}}
	input.SetBodyBytes(response.Body.Bytes())
	if err := openapi3filter.ValidateResponse(t.Context(), input); err != nil {
		t.Fatalf("%s %s contract: %v", request.Method, request.URL.Path, err)
	}
}

func assertNoPrivatePublicFields(t *testing.T, body []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"work_key", "release_key", "source_key", "locked_fields", "field_provenance", "last_import_hash", "storage_key", "source_url", "source_provider", "sha256", "deleted_at", "origin"}
	var visit func(any)
	visit = func(value any) {
		switch item := value.(type) {
		case map[string]any:
			for key, value := range item {
				if slices.Contains(forbidden, key) {
					t.Errorf("public field leaked: %s", key)
				}
				visit(value)
			}
		case []any:
			for _, value := range item {
				visit(value)
			}
		}
	}
	visit(value)
}

func TestPublicWorkVisibility(t *testing.T) {
	pool, service := integrationDB(t)
	router := testPublicRouter(t, pool, service, "https://cdn.example.test/assets", slog.New(slog.NewJSONHandler(io.Discard, nil)))
	workID := publicWorkFixture(t, pool, "visible", "Visible", "galgame", "sfw", "published", false)
	for _, tt := range []struct {
		slug, state string
		deleted     bool
	}{{"draft", "draft", false}, {"taken-down", "taken_down", false}, {"deleted", "published", true}} {
		hiddenID := publicWorkFixture(t, pool, tt.slug, tt.slug, "galgame", "sfw", tt.state, tt.deleted)
		publicMediaFixture(t, pool, hiddenID, "screenshot", "hidden-"+tt.slug+".png", false, -1)
		hiddenRelease := publicReleaseFixture(t, pool, hiddenID, "hidden-"+tt.slug, "base", "published", false, -1)
		publicMirrorFixture(t, pool, hiddenRelease, "active", false, false, -1)
		if _, err := service.GetPublicWorkBySlug(t.Context(), tt.slug); !errors.Is(err, works.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound", tt.slug, err)
		}
		publicRequest(t, router, "/api/v1/works/"+tt.slug, 404)
	}
	publicRequest(t, router, "/api/v1/works/missing", 404)
	coverID := publicMediaFixture(t, pool, workID, "cover", "cover.png", false, 0)
	execSQL(t, pool, "UPDATE works SET cover_media_id=$2 WHERE id=$1", workID, coverID)
	shotA := publicMediaFixture(t, pool, workID, "screenshot", "a.png", false, 0)
	shotB := publicMediaFixture(t, pool, workID, "screenshot", "b.png", false, 0)
	publicMediaFixture(t, pool, workID, "screenshot", "deleted-shot.png", true, -1)
	publicMediaFixture(t, pool, workID, "body", "body.png", false, -1)
	banner := publicMediaFixture(t, pool, workID, "banner", "banner.png", false, 0)
	publicMediaFixture(t, pool, workID, "banner", "other-banner.png", false, 1)
	publicMediaFixture(t, pool, workID, "banner", "deleted-banner.png", true, -1)
	baseA := publicReleaseFixture(t, pool, workID, "base-a", "base", "published", false, 0)
	baseB := publicReleaseFixture(t, pool, workID, "base-b", "base", "published", false, 0)
	patch := publicReleaseFixture(t, pool, workID, "patch", "patch_tool", "published", false, -1)
	extra := publicReleaseFixture(t, pool, workID, "extra", "extra", "published", false, -1)
	fileMirror := publicMirrorFixture(t, pool, baseA, "active", false, true, 0)
	urlMirror := publicMirrorFixture(t, pool, baseA, "active", false, false, 0)
	for _, state := range []string{"broken", "disabled"} {
		publicMirrorFixture(t, pool, baseA, state, false, false, -1)
	}
	publicMirrorFixture(t, pool, baseA, "active", true, false, -1)
	for _, id := range []string{baseB, patch, extra} {
		publicMirrorFixture(t, pool, id, "active", false, false, 0)
	}
	for _, tt := range []struct {
		name, state string
		deleted     bool
	}{{"draft-release", "draft", false}, {"down-release", "taken_down", false}, {"deleted-release", "published", true}} {
		id := publicReleaseFixture(t, pool, workID, tt.name, "base", tt.state, tt.deleted, -1)
		publicMirrorFixture(t, pool, id, "active", false, false, 0)
	}
	publicReleaseFixture(t, pool, workID, "empty-release", "base", "published", false, -1)
	brokenRelease := publicReleaseFixture(t, pool, workID, "broken-only", "base", "published", false, -1)
	publicMirrorFixture(t, pool, brokenRelease, "broken", false, false, 0)
	list := publicRequest(t, router, "/api/v1/works", 200)
	var page httpapi.WorkListResponse
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Cover == nil || page.Items[0].Cover.Id != coverID {
		t.Fatalf("visible list: got %+v, want one work with cover", page)
	}
	response := publicRequest(t, router, "/api/v1/works/visible", 200)
	var detail httpapi.WorkDetail
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Cover == nil || detail.Cover.Url != "https://cdn.example.test/assets/cover.png" || detail.Cover.SafetyLevel != "explicit" || detail.Banner == nil || detail.Banner.Id != banner {
		t.Fatalf("media: got cover=%+v banner=%+v", detail.Cover, detail.Banner)
	}
	wantShots := []string{shotA, shotB}
	slices.Sort(wantShots)
	gotShots := []string{}
	for _, shot := range detail.Screenshots {
		gotShots = append(gotShots, shot.Id)
	}
	if !slices.Equal(gotShots, wantShots) {
		t.Fatalf("screenshots: got %v, want %v", gotShots, wantShots)
	}
	if len(detail.ReleaseGroups) != 3 || detail.ReleaseGroups[0].DisplayGroup != "base" || detail.ReleaseGroups[1].DisplayGroup != "patch_tool" || detail.ReleaseGroups[2].DisplayGroup != "extra" {
		t.Fatalf("groups: got %+v, want base, patch_tool, extra", detail.ReleaseGroups)
	}
	wantBase := []string{baseA, baseB}
	slices.Sort(wantBase)
	gotBase := []string{}
	for _, release := range detail.ReleaseGroups[0].Releases {
		gotBase = append(gotBase, release.Id)
		if release.Id == baseA {
			ids := []string{}
			for _, mirror := range release.Mirrors {
				ids = append(ids, mirror.Id)
				if mirror.Id == fileMirror && (len(mirror.Files) != 2 || mirror.Files[1].PartNo != 2) {
					t.Errorf("files: got %+v, want two ordered parts", mirror.Files)
				}
				if mirror.Id == urlMirror && (mirror.Url == nil || len(mirror.Files) != 0) {
					t.Errorf("manual mirror: got %+v", mirror)
				}
			}
			want := []string{fileMirror, urlMirror}
			slices.Sort(want)
			if !slices.Equal(ids, want) {
				t.Fatalf("mirrors: got %v, want %v", ids, want)
			}
		}
	}
	if !slices.Equal(gotBase, wantBase) {
		t.Fatalf("base releases: got %v, want %v", gotBase, wantBase)
	}
	execSQL(t, pool, "UPDATE media_assets SET deleted_at=now() WHERE id=$1", coverID)
	list = publicRequest(t, router, "/api/v1/works", 200)
	page = httpapi.WorkListResponse{}
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Items[0].Cover != nil {
		t.Fatalf("deleted cover leaked in list: %+v", page.Items[0].Cover)
	}
	response = publicRequest(t, router, "/api/v1/works/visible", 200)
	detail = httpapi.WorkDetail{}
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Cover != nil {
		t.Fatalf("deleted cover leaked in detail: %+v", detail.Cover)
	}
	execSQL(t, pool, "UPDATE download_mirrors SET availability_state='disabled' WHERE release_id=$1", patch)
	response = publicRequest(t, router, "/api/v1/works/visible", 200)
	detail = httpapi.WorkDetail{}
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatalf("unmarshal detail: got err=%v, want nil", err)
	}
	if len(detail.ReleaseGroups) != 2 || detail.ReleaseGroups[0].DisplayGroup != "base" || detail.ReleaseGroups[1].DisplayGroup != "extra" {
		t.Fatalf("omitted empty group: got %+v, want only base and extra", detail.ReleaseGroups)
	}
	execSQL(t, pool, "UPDATE download_mirrors SET availability_state='disabled' WHERE release_id IN (SELECT id FROM resource_releases WHERE work_id=$1)", workID)
	response = publicRequest(t, router, "/api/v1/works/visible", 200)
	if !strings.Contains(response.Body.String(), `"release_groups":[]`) {
		t.Fatalf("empty groups: got %s, want []", response.Body.String())
	}
}

func TestPublicWorkFiltersAndPagination(t *testing.T) {
	pool, service := integrationDB(t)
	router := testPublicRouter(t, pool, service, "", slog.New(slog.NewJSONHandler(io.Discard, nil)))
	for _, tt := range []struct{ slug, title, channel, rating string }{{"plain", "Moon Basic", "galgame", "sfw"}, {"percent", "Moon 100%", "galgame", "nsfw"}, {"underscore", "Moon_Extra", "rpg", "sfw"}, {"slash", `Moon\Path`, "rpg", "nsfw"}} {
		publicWorkFixture(t, pool, tt.slug, tt.title, tt.channel, tt.rating, "published", false)
	}
	execSQL(t, pool, "UPDATE works SET updated_at='2025-01-01'")
	execSQL(t, pool, "UPDATE works SET aliases=ARRAY['AliasUP','Alias100%'] WHERE slug='percent'")
	execSQL(t, pool, "UPDATE works SET aliases=ARRAY['AliasUP','Alias_Under'] WHERE slug='underscore'")
	execSQL(t, pool, `UPDATE works SET aliases=ARRAY['AliasUP','Alias\Slash'] WHERE slug='slash'`)
	for _, tt := range []struct {
		name  string
		query url.Values
		slugs []string
	}{
		{"channel", url.Values{"channel": {"rpg"}}, []string{"underscore", "slash"}},
		{"rating", url.Values{"content_rating": {"nsfw"}}, []string{"percent", "slash"}},
		{"combined", url.Values{"channel": {"rpg"}, "content_rating": {"sfw"}}, []string{"underscore"}},
		{"case insensitive title", url.Values{"q": {"mOOn bASIC"}}, []string{"plain"}},
		{"whitespace keyword", url.Values{"q": {"  \t"}}, []string{"plain", "percent", "underscore", "slash"}},
		{"alias", url.Values{"q": {"aliasup"}}, []string{"plain", "percent", "underscore", "slash"}},
		{"literal percent", url.Values{"q": {"%"}}, []string{"percent"}},
		{"literal underscore", url.Values{"q": {"_"}}, []string{"underscore"}},
		{"literal backslash", url.Values{"q": {`\`}}, []string{"slash"}},
		{"alias literal percent", url.Values{"q": {"alias100%"}}, []string{"percent"}},
		{"alias literal underscore", url.Values{"q": {"alias_under"}}, []string{"underscore"}},
		{"alias literal backslash", url.Values{"q": {`alias\slash`}}, []string{"slash"}},
		{"no matches", url.Values{"q": {"missing"}}, []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response := publicRequest(t, router, "/api/v1/works?"+tt.query.Encode(), 200)
			var page httpapi.WorkListResponse
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, item := range page.Items {
				got = append(got, item.Slug)
			}
			slices.Sort(got)
			slices.Sort(tt.slugs)
			if !slices.Equal(got, tt.slugs) || page.Total != int64(len(tt.slugs)) {
				t.Fatalf("filter: got slugs=%v total=%d, want %v", got, page.Total, tt.slugs)
			}
		})
	}
	ids := []string{}
	for pageNo := 1; pageNo <= 2; pageNo++ {
		response := publicRequest(t, router, "/api/v1/works?"+url.Values{"page": {strconv.Itoa(pageNo)}, "page_size": {"2"}}.Encode(), 200)
		var page httpapi.WorkListResponse
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 2 || page.Total != 4 || page.Page != int64(pageNo) || page.PageSize != 2 {
			t.Fatalf("pagination: got %+v", page)
		}
		for _, item := range page.Items {
			ids = append(ids, item.Id)
		}
	}
	wantIDs := slices.Clone(ids)
	slices.Sort(wantIDs)
	slices.Reverse(wantIDs)
	if !slices.Equal(ids, wantIDs) || len(slices.Compact(slices.Clone(ids))) != 4 {
		t.Fatalf("stable order: got %v, want unique IDs descending %v", ids, wantIDs)
	}
	response := publicRequest(t, router, "/api/v1/works?page=3&page_size=2", 200)
	var page httpapi.WorkListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 4 || len(page.Items) != 0 {
		t.Fatalf("empty page: got %+v, want total 4 and []", page)
	}
	publicRequest(t, router, "/api/v1/works?page=0", 400)
	execSQL(t, pool, "UPDATE works SET updated_at='2030-01-01' WHERE slug='plain'")
	response = publicRequest(t, router, "/api/v1/works?page_size=1", 200)
	page = httpapi.WorkListResponse{}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Slug != "plain" {
		t.Fatalf("updated order: got %+v, want newest work plain", page.Items)
	}
}

type publicSnapshotKey struct{}
type publicSnapshotTracer struct {
	reached chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (tr *publicSnapshotTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "-- name: GetPublicWorkBySlug") {
		return context.WithValue(ctx, publicSnapshotKey{}, true)
	}
	return ctx
}
func (tr *publicSnapshotTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if ctx.Value(publicSnapshotKey{}) == true && data.Err == nil {
		tr.once.Do(func() {
			close(tr.reached)
			select {
			case <-tr.resume:
			case <-ctx.Done():
			}
		})
	}
}

func TestPublicWorkConsistentSnapshot(t *testing.T) {
	pool, _ := integrationDB(t)
	workID := publicWorkFixture(t, pool, "snapshot", "Before", "galgame", "sfw", "published", false)
	releaseID := publicReleaseFixture(t, pool, workID, "snapshot-release", "base", "published", false, 0)
	publicMirrorFixture(t, pool, releaseID, "active", false, false, 0)
	tracer := &publicSnapshotTracer{reached: make(chan struct{}), resume: make(chan struct{})}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = tracer
	reader, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type result struct {
		work works.PublicWork
		err  error
	}
	done := make(chan result, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		work, err := works.NewService(reader).GetPublicWorkBySlug(ctx, "snapshot")
		done <- result{work, err}
	}()
	t.Cleanup(func() { cancel(); <-finished })
	select {
	case <-tracer.reached:
	case <-ctx.Done():
		t.Fatal("detail query did not establish snapshot")
	}
	execSQL(t, pool, "UPDATE works SET title='After',publication_state='taken_down' WHERE id=$1", workID)
	execSQL(t, pool, "UPDATE download_mirrors SET availability_state='disabled' WHERE release_id=$1", releaseID)
	close(tracer.resume)
	var got result
	select {
	case got = <-done:
	case <-ctx.Done():
		t.Fatal("detail query did not finish")
	}
	if got.err != nil || got.work.Title != "Before" || len(got.work.ReleaseGroups) != 1 || len(got.work.ReleaseGroups[0].Releases[0].Mirrors) != 1 {
		t.Fatalf("snapshot: got work=%+v err=%v, want old work and old active mirror", got.work, got.err)
	}
	if _, err := works.NewService(reader).GetPublicWorkBySlug(ctx, "snapshot"); !errors.Is(err, works.ErrNotFound) {
		t.Fatalf("subsequent detail: got %v, want ErrNotFound", err)
	}
}
