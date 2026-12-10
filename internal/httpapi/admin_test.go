package httpapi_test

import (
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
	"time"

	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type adminStub struct {
	listFn         func(context.Context, works.AdminWorkFilter) (works.AdminWorkList, error)
	getFn          func(context.Context, string) (works.AdminWork, error)
	createWorkFn   func(context.Context, works.WorkInput) (works.AdminWork, error)
	updateWorkFn   func(context.Context, string, works.WorkPatch) (works.AdminWork, error)
	deleteWorkFn   func(context.Context, string) error
	publishFn      func(context.Context, string) (works.AdminWork, error)
	takedownFn     func(context.Context, string) (works.AdminWork, error)
	fillMetadataFn func(context.Context, string, works.MetadataFillInput) (works.MetadataFillResult, error)
	createRelFn    func(context.Context, string, works.ReleaseInput) (works.AdminRelease, error)
	updateRelFn    func(context.Context, string, works.ReleasePatch) (works.AdminRelease, error)
	deleteRelFn    func(context.Context, string) error
	reorderRelFn   func(context.Context, string, []string) error
	createMirFn    func(context.Context, string, works.MirrorInput) (works.AdminMirror, error)
	updateMirFn    func(context.Context, string, works.MirrorPatch) (works.AdminMirror, error)
	deleteMirFn    func(context.Context, string) error
	reorderMirFn   func(context.Context, string, []string) error
	patch          works.WorkPatch
	calls          int
	mirrorPatch    works.MirrorPatch
	mirrorErr      error
	releasePatch   works.ReleasePatch
}

func (s *adminStub) ListAdminWorks(ctx context.Context, f works.AdminWorkFilter) (works.AdminWorkList, error) {
	if s.listFn != nil {
		return s.listFn(ctx, f)
	}
	return works.AdminWorkList{Page: f.Page, PageSize: f.PageSize}, nil
}
func (s *adminStub) GetAdminWork(ctx context.Context, id string) (works.AdminWork, error) {
	if s.getFn != nil {
		return s.getFn(ctx, id)
	}
	return sampleAdminWork(), nil
}
func (s *adminStub) CreateWork(ctx context.Context, in works.WorkInput) (works.AdminWork, error) {
	s.calls++
	if s.createWorkFn != nil {
		return s.createWorkFn(ctx, in)
	}
	return sampleAdminWork(), nil
}
func (s *adminStub) UpdateWork(ctx context.Context, id string, p works.WorkPatch) (works.AdminWork, error) {
	s.patch = p
	s.calls++
	if s.updateWorkFn != nil {
		return s.updateWorkFn(ctx, id, p)
	}
	return sampleAdminWork(), nil
}
func (s *adminStub) DeleteWork(ctx context.Context, id string) error {
	s.calls++
	if s.deleteWorkFn != nil {
		return s.deleteWorkFn(ctx, id)
	}
	return nil
}

func (s *adminStub) PublishWork(ctx context.Context, id string) (works.AdminWork, error) {
	s.calls++
	if s.publishFn != nil {
		return s.publishFn(ctx, id)
	}
	work := sampleAdminWork()
	work.PublicationState = "published"
	work.PublishedAt = &work.UpdatedAt
	return work, nil
}

func (s *adminStub) TakeDownWork(ctx context.Context, id string) (works.AdminWork, error) {
	s.calls++
	if s.takedownFn != nil {
		return s.takedownFn(ctx, id)
	}
	work := sampleAdminWork()
	work.PublicationState = "taken_down"
	return work, nil
}
func (s *adminStub) FillWorkMetadata(ctx context.Context, id string, in works.MetadataFillInput) (works.MetadataFillResult, error) {
	s.calls++
	if s.fillMetadataFn != nil {
		return s.fillMetadataFn(ctx, id, in)
	}
	return works.MetadataFillResult{Suggestion: in.Suggestion, Work: sampleAdminWork()}, nil
}

func (s *adminStub) CreateRelease(ctx context.Context, workID string, in works.ReleaseInput) (works.AdminRelease, error) {
	s.calls++
	if s.createRelFn != nil {
		return s.createRelFn(ctx, workID, in)
	}
	return sampleAdminRelease(), nil
}
func (s *adminStub) UpdateRelease(ctx context.Context, id string, p works.ReleasePatch) (works.AdminRelease, error) {
	s.releasePatch = p
	s.calls++
	if s.updateRelFn != nil {
		return s.updateRelFn(ctx, id, p)
	}
	return sampleAdminRelease(), nil
}
func (s *adminStub) DeleteRelease(ctx context.Context, id string) error {
	s.calls++
	if s.deleteRelFn != nil {
		return s.deleteRelFn(ctx, id)
	}
	return nil
}
func (s *adminStub) ReorderReleases(ctx context.Context, workID string, ids []string) error {
	s.calls++
	if s.reorderRelFn != nil {
		return s.reorderRelFn(ctx, workID, ids)
	}
	return nil
}
func (s *adminStub) CreateMirror(ctx context.Context, releaseID string, in works.MirrorInput) (works.AdminMirror, error) {
	s.calls++
	if s.createMirFn != nil {
		return s.createMirFn(ctx, releaseID, in)
	}
	return sampleAdminMirror(), nil
}
func (s *adminStub) UpdateMirror(ctx context.Context, id string, p works.MirrorPatch) (works.AdminMirror, error) {
	s.mirrorPatch = p
	s.calls++
	if s.updateMirFn != nil {
		return s.updateMirFn(ctx, id, p)
	}
	return sampleAdminMirror(), s.mirrorErr
}
func (s *adminStub) DeleteMirror(ctx context.Context, id string) error {
	s.calls++
	if s.deleteMirFn != nil {
		return s.deleteMirFn(ctx, id)
	}
	return nil
}
func (s *adminStub) ReorderMirrors(ctx context.Context, releaseID string, ids []string) error {
	s.calls++
	if s.reorderMirFn != nil {
		return s.reorderMirFn(ctx, releaseID, ids)
	}
	return nil
}

func sampleAdminMirror() works.AdminMirror {
	now := time.Unix(0, 0).UTC()
	return works.AdminMirror{
		PublicMirror: works.PublicMirror{
			ID: "00000000-0000-4000-8000-000000000003", Provider: "openlist",
			Files: []works.ImportFile{{PartNo: 1, Name: "game.7z", URL: "https://download.example.test/1"}},
		},
		ReleaseID: "00000000-0000-4000-8000-000000000002", AvailabilityState: "active",
		LockedFields: []string{"endpoints"}, CreatedAt: now, UpdatedAt: now,
	}
}

func sampleAdminRelease() works.AdminRelease {
	now := time.Unix(0, 0).UTC()
	return works.AdminRelease{
		ID: "00000000-0000-4000-8000-000000000002", WorkID: "00000000-0000-4000-8000-000000000001",
		Title: "Main", DisplayGroup: "base", ResourceRole: "main", LocalizationType: "raw",
		Platform: "pc", Censorship: "unknown", PublicationState: "draft",
		Languages: []string{"ja"}, LocalizationGroups: []string{}, EditionTags: []string{},
		LockedFields: []string{}, Mirrors: []works.AdminMirror{sampleAdminMirror()},
		CreatedAt: now, UpdatedAt: now,
	}
}

func sampleAdminWork() works.AdminWork {
	now := time.Unix(0, 0).UTC()
	label := "Site"
	coverID := "00000000-0000-4000-8000-000000000004"
	return works.AdminWork{
		AdminWorkSummary: works.AdminWorkSummary{
			PublicWorkSummary: works.PublicWorkSummary{
				ID: "00000000-0000-4000-8000-000000000001", Slug: "moon", Channel: "galgame",
				Title: "Moon", ContentRating: "sfw", UpdatedAt: now,
				Cover: &works.PublicMedia{ID: coverID, StorageKey: "works/cover.png", ContentType: "image/png", SafetyLevel: "safe"},
			},
			CoverMediaID: &coverID, PublicationState: "draft",
		},
		Titles:          []works.LocalizedText{{Lang: "ja", Value: "月", Source: "vndb"}},
		Aliases:         []string{"Tsuki"},
		Intros:          []works.LocalizedText{{Lang: "zh", Value: "简介", Source: "manual"}},
		Companies:       []works.Company{{Name: "Studio", Role: "developer"}},
		OfficialLinks:   []works.OfficialLink{{ImportLink: works.ImportLink{URL: "https://example.test", Source: "vndb", Label: &label}, Origin: "manual"}},
		LockedFields:    []string{"title"},
		FieldProvenance: map[string]json.RawMessage{"title": json.RawMessage(`"manual"`)},
		Media:           []works.ManagedMedia{sampleManagedMedia()},
		Releases:        []works.AdminRelease{sampleAdminRelease()},
		ExternalRefs: []works.AdminExternalRef{{
			ID: "00000000-0000-4000-8000-000000000005", EntityID: "00000000-0000-4000-8000-000000000001",
			EntityType: "work", Source: "vndb", ExternalEntityKind: "work", ExternalID: "v1", Origin: "manual",
			CreatedAt: now, UpdatedAt: now,
		}},
		CreatedAt: now,
	}
}

type adminSessions struct{ httpapi.SessionService }

func (adminSessions) Authenticate(context.Context, string) (auth.User, error) {
	return auth.User{ID: "admin", Username: "admin", Role: "admin"}, nil
}
func TestAdminPatchNullBoundary(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		status     int
		check      func(*testing.T, works.WorkPatch)
	}{
		{"missing", `{}`, 200, func(t *testing.T, p works.WorkPatch) {
			if p.Title.Set || p.ReleaseDate.Set {
				t.Fatal("absent fields were set")
			}
		}},
		{"nullable clear", `{"release_date":null,"cover_media_id":null}`, 200, func(t *testing.T, p works.WorkPatch) {
			if !p.ReleaseDate.Set || p.ReleaseDate.Valid || !p.CoverMediaID.Set || p.CoverMediaID.Valid {
				t.Fatal("null did not reach domain as explicit clear")
			}
		}},
		{"value", `{"release_date":"2026","aliases":[]}`, 200, func(t *testing.T, p works.WorkPatch) {
			if !p.ReleaseDate.Valid || p.ReleaseDate.Value != "2026" || !p.Aliases.Set || p.Aliases.Value == nil {
				t.Fatal("values or empty array lost")
			}
		}},
		{"scalar null", `{"title":null}`, 400, nil}, {"enum null", `{"channel":null}`, 400, nil}, {"array null", `{"aliases":null}`, 400, nil}, {"unlock null", `{"unlock_fields":null}`, 400, nil},
		{"nested null", `{"titles":[{"lang":null,"value":"a","is_machine":false,"source":"test"}]}`, 400, nil},
		{"element null", `{"aliases":[null]}`, 400, nil}, {"unknown", `{"publication_state":"published"}`, 400, nil}, {"whole null", `null`, 400, nil}, {"trailing", `{} {}`, 400, nil}, {"missing nested", `{"titles":[{"lang":"ja"}]}`, 400, nil},
		{"size limit", `{"title":"` + strings.Repeat("a", 1<<20) + `"}`, 400, nil},
		{"unknown nested", `{"companies":[{"name":"a","role":"dev","other":1}]}`, 400, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &adminStub{}
			router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/api/admin/works/00000000-0000-4000-8000-000000000001", strings.NewReader(tt.body))
			req.Header.Set("Origin", "https://admin.example.test")
			req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tt.status {
				t.Fatalf("got %d %s, want %d", res.Code, res.Body.String(), tt.status)
			}
			if tt.check != nil {
				tt.check(t, svc.patch)
			}
			if tt.status == 400 && svc.calls != 0 {
				t.Fatal("invalid JSON reached business layer")
			}
		})
	}
}

func TestAdminNonNullableFieldsRejectNull(t *testing.T) {
	for _, tt := range []struct {
		entity string
		fields []string
	}{
		{"works", []string{"slug", "channel", "title", "titles", "aliases", "intros", "companies", "official_links", "content_rating", "unlock_fields"}},
		{"releases", []string{"display_group", "resource_role", "title", "localization_type", "languages", "platform", "localization_groups", "edition_tags", "censorship", "sort_order", "publication_state", "unlock_fields"}},
		{"mirrors", []string{"provider", "files", "is_recommended", "sort_order", "availability_state", "unlock_fields"}},
	} {
		for _, field := range tt.fields {
			t.Run(tt.entity+"/"+field, func(t *testing.T) {
				router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, &adminStub{}, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPatch, "/api/admin/"+tt.entity+"/00000000-0000-4000-8000-000000000001", strings.NewReader(`{"`+field+`":null}`))
				req.Header.Set("Origin", "https://admin.example.test")
				req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				if res.Code != 400 {
					t.Fatalf("got status=%d body=%s, want 400", res.Code, res.Body.String())
				}
				validateResponseContract(t, req, res)
			})
		}
	}
}

func TestAdminMirrorProviderValidationMapping(t *testing.T) {
	validation := &works.ValidationError{Field: "provider", Message: "imported mirror source identifier cannot be changed"}
	for _, tt := range []struct {
		name string
		err  error
	}{{"validation", validation}, {"wrapped validation", fmt.Errorf("update mirror: %w", validation)}} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &adminStub{mirrorErr: tt.err}
			router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/api/admin/mirrors/00000000-0000-4000-8000-000000000001", strings.NewReader(`{"provider":"changed"}`))
			req.Header.Set("Origin", "https://admin.example.test")
			req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != http.StatusBadRequest {
				t.Fatalf("got status=%d body=%s, want 400", res.Code, res.Body.String())
			}
			var response httpapi.ErrorResponse
			if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Code != "invalid_request" || response.Fields == nil || (*response.Fields)["provider"] == "" {
				t.Fatalf("got %+v, want invalid_request with fields.provider", response)
			}
			if !svc.mirrorPatch.Provider.Set || !svc.mirrorPatch.Provider.Valid || svc.mirrorPatch.Provider.Value != "changed" {
				t.Fatalf("provider patch lost in adapter: %+v", svc.mirrorPatch.Provider)
			}
			validateResponseContract(t, req, res)
		})
	}
}

func TestAdminEndpointsAndContracts(t *testing.T) {
	const (
		workID    = "00000000-0000-4000-8000-000000000001"
		releaseID = "00000000-0000-4000-8000-000000000002"
		mirrorID  = "00000000-0000-4000-8000-000000000003"
	)
	for _, tt := range []struct {
		name       string
		method     string
		path       string
		body       string
		setup      func(*adminStub)
		wantStatus int
		check      func(*testing.T, *adminStub, *httptest.ResponseRecorder)
	}{
		{
			name: "list works with items", method: http.MethodGet, path: "/api/admin/works?publication_state=draft&page=1&page_size=20",
			setup: func(s *adminStub) {
				s.listFn = func(_ context.Context, f works.AdminWorkFilter) (works.AdminWorkList, error) {
					if f.PublicationState != "draft" {
						t.Fatalf("publication_state: got %q, want draft", f.PublicationState)
					}
					return works.AdminWorkList{Items: []works.AdminWorkSummary{sampleAdminWork().AdminWorkSummary}, Page: 1, PageSize: 20, Total: 1}, nil
				}
			},
			wantStatus: http.StatusOK,
		},
		{name: "list works invalid page", method: http.MethodGet, path: "/api/admin/works?page=0", wantStatus: http.StatusBadRequest},
		{name: "list works duplicate publication_state", method: http.MethodGet, path: "/api/admin/works?publication_state=draft&publication_state=published", wantStatus: http.StatusBadRequest},
		{name: "list works invalid publication_state", method: http.MethodGet, path: "/api/admin/works?publication_state=unknown", wantStatus: http.StatusBadRequest},
		{
			name: "list works internal error", method: http.MethodGet, path: "/api/admin/works",
			setup: func(s *adminStub) {
				s.listFn = func(context.Context, works.AdminWorkFilter) (works.AdminWorkList, error) {
					return works.AdminWorkList{}, errors.New("db down")
				}
			},
			wantStatus: http.StatusInternalServerError,
		},
		{name: "get work full aggregate", method: http.MethodGet, path: "/api/admin/works/" + workID, wantStatus: http.StatusOK},
		{
			name: "get work not found", method: http.MethodGet, path: "/api/admin/works/" + workID,
			setup: func(s *adminStub) {
				s.getFn = func(context.Context, string) (works.AdminWork, error) { return works.AdminWork{}, works.ErrNotFound }
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "create work with nested fields", method: http.MethodPost, path: "/api/admin/works",
			body:       `{"slug":"moon","title":"Moon","channel":"galgame","content_rating":"sfw","titles":[{"lang":"ja","value":"月","is_machine":false,"source":"vndb"}],"intros":[{"lang":"zh","value":"简介","is_machine":false,"source":"manual"}],"companies":[{"name":"Studio","role":"developer"}],"official_links":[{"url":"https://example.test","source":"vndb","origin":"manual"}]}`,
			wantStatus: http.StatusCreated,
		},
		{name: "create work blank slug", method: http.MethodPost, path: "/api/admin/works", body: `{"slug":"   ","title":"Moon","channel":"galgame","content_rating":"sfw"}`, wantStatus: http.StatusBadRequest},
		{name: "create work missing required", method: http.MethodPost, path: "/api/admin/works", body: `{"title":"Moon"}`, wantStatus: http.StatusBadRequest},
		{
			name: "create work conflict", method: http.MethodPost, path: "/api/admin/works", body: `{"title":"Moon","channel":"galgame","content_rating":"sfw"}`,
			setup: func(s *adminStub) {
				s.createWorkFn = func(context.Context, works.WorkInput) (works.AdminWork, error) {
					return works.AdminWork{}, works.ErrConflict
				}
			},
			wantStatus: http.StatusConflict,
		},
		{
			name: "patch work nested fields and enums", method: http.MethodPatch, path: "/api/admin/works/" + workID,
			body:       `{"channel":"rpg","content_rating":"nsfw","titles":[{"lang":"ja","value":"月","is_machine":false,"source":"vndb"}],"companies":[{"name":"Studio","role":"developer"}],"official_links":[{"url":"https://example.test","source":"vndb","origin":"manual"}]}`,
			wantStatus: http.StatusOK,
		},
		{
			name: "patch work service error", method: http.MethodPatch, path: "/api/admin/works/" + workID, body: `{"cover_media_id":null}`,
			setup: func(s *adminStub) {
				s.updateWorkFn = func(context.Context, string, works.WorkPatch) (works.AdminWork, error) {
					return works.AdminWork{}, &works.PublishRequirementsError{Missing: []string{"cover"}}
				}
			},
			wantStatus: http.StatusUnprocessableEntity,
		},
		{name: "delete work", method: http.MethodDelete, path: "/api/admin/works/" + workID, wantStatus: http.StatusNoContent},
		{
			name: "delete work not found", method: http.MethodDelete, path: "/api/admin/works/" + workID,
			setup:      func(s *adminStub) { s.deleteWorkFn = func(context.Context, string) error { return works.ErrNotFound } },
			wantStatus: http.StatusNotFound,
		},
		{
			name: "create release", method: http.MethodPost, path: "/api/admin/works/" + workID + "/releases",
			body:       `{"display_group":"base","resource_role":"main","title":"Main","localization_type":"raw","platform":"pc","censorship":"unknown"}`,
			wantStatus: http.StatusCreated,
		},
		{name: "create release missing required", method: http.MethodPost, path: "/api/admin/works/" + workID + "/releases", body: `{"title":"Main"}`, wantStatus: http.StatusBadRequest},
		{
			name: "create release not found", method: http.MethodPost, path: "/api/admin/works/" + workID + "/releases",
			body: `{"display_group":"base","resource_role":"main","title":"Main","localization_type":"raw","platform":"pc","censorship":"unknown"}`,
			setup: func(s *adminStub) {
				s.createRelFn = func(context.Context, string, works.ReleaseInput) (works.AdminRelease, error) {
					return works.AdminRelease{}, works.ErrNotFound
				}
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "patch release zero sort_order and nullable clear", method: http.MethodPatch, path: "/api/admin/releases/" + releaseID,
			body:       `{"sort_order":0,"notes":null,"languages":[],"publication_state":"published"}`,
			wantStatus: http.StatusOK,
			check: func(t *testing.T, s *adminStub, _ *httptest.ResponseRecorder) {
				if !s.releasePatch.SortOrder.Set || !s.releasePatch.SortOrder.Valid || s.releasePatch.SortOrder.Value != 0 || !s.releasePatch.Notes.Set || s.releasePatch.Notes.Valid {
					t.Fatalf("release patch: got %+v, want sort_order=0 and notes cleared", s.releasePatch)
				}
			},
		},
		{
			name: "patch release last active mirror guard", method: http.MethodPatch, path: "/api/admin/releases/" + releaseID,
			body: `{"publication_state":"draft"}`,
			setup: func(s *adminStub) {
				s.updateRelFn = func(context.Context, string, works.ReleasePatch) (works.AdminRelease, error) {
					return works.AdminRelease{}, works.ErrLastActiveMirror
				}
			},
			wantStatus: http.StatusConflict,
		},
		{name: "delete release", method: http.MethodDelete, path: "/api/admin/releases/" + releaseID, wantStatus: http.StatusNoContent},
		{
			name: "delete release last active mirror", method: http.MethodDelete, path: "/api/admin/releases/" + releaseID,
			setup: func(s *adminStub) {
				s.deleteRelFn = func(context.Context, string) error { return works.ErrLastActiveMirror }
			},
			wantStatus: http.StatusConflict,
		},
		{name: "reorder releases", method: http.MethodPut, path: "/api/admin/works/" + workID + "/releases/order", body: `{"ids":["` + releaseID + `"]}`, wantStatus: http.StatusNoContent},
		{name: "reorder releases missing ids", method: http.MethodPut, path: "/api/admin/works/" + workID + "/releases/order", body: `{}`, wantStatus: http.StatusBadRequest},
		{
			name: "reorder releases invalid ids", method: http.MethodPut, path: "/api/admin/works/" + workID + "/releases/order", body: `{"ids":[]}`,
			setup: func(s *adminStub) {
				s.reorderRelFn = func(context.Context, string, []string) error { return works.ErrInvalidRequest }
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "create mirror with files", method: http.MethodPost, path: "/api/admin/releases/" + releaseID + "/mirrors",
			body:       `{"provider":"openlist","files":[{"part_no":1,"name":"game.7z","url":"https://example.test/1"}],"availability_state":"active"}`,
			wantStatus: http.StatusCreated,
		},
		{name: "create mirror missing provider", method: http.MethodPost, path: "/api/admin/releases/" + releaseID + "/mirrors", body: `{"url":"https://example.test"}`, wantStatus: http.StatusBadRequest},
		{name: "create mirror invalid availability", method: http.MethodPost, path: "/api/admin/releases/" + releaseID + "/mirrors", body: `{"provider":"manual","url":"https://example.test","availability_state":"bad"}`, wantStatus: http.StatusBadRequest},
		{name: "create mirror missing file property", method: http.MethodPost, path: "/api/admin/releases/" + releaseID + "/mirrors", body: `{"provider":"openlist","files":[{"part_no":1,"name":"game.7z"}]}`, wantStatus: http.StatusBadRequest},
		{
			name: "create mirror not found", method: http.MethodPost, path: "/api/admin/releases/" + releaseID + "/mirrors",
			body: `{"provider":"manual","url":"https://example.test"}`,
			setup: func(s *adminStub) {
				s.createMirFn = func(context.Context, string, works.MirrorInput) (works.AdminMirror, error) {
					return works.AdminMirror{}, works.ErrNotFound
				}
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "patch mirror zero values and files", method: http.MethodPatch, path: "/api/admin/mirrors/" + mirrorID,
			body:       `{"url":null,"files":[{"part_no":1,"name":"game.7z","url":"https://example.test/1"}],"is_recommended":false,"sort_order":0}`,
			wantStatus: http.StatusOK,
			check: func(t *testing.T, s *adminStub, _ *httptest.ResponseRecorder) {
				if !s.mirrorPatch.IsRecommended.Set || !s.mirrorPatch.IsRecommended.Valid || s.mirrorPatch.IsRecommended.Value || !s.mirrorPatch.SortOrder.Set || s.mirrorPatch.SortOrder.Value != 0 || !s.mirrorPatch.URL.Set || s.mirrorPatch.URL.Valid || !s.mirrorPatch.Files.Set || len(s.mirrorPatch.Files.Value) != 1 {
					t.Fatalf("mirror patch: got %+v, want zero values, cleared url and 1 file", s.mirrorPatch)
				}
			},
		},
		{name: "delete mirror", method: http.MethodDelete, path: "/api/admin/mirrors/" + mirrorID, wantStatus: http.StatusNoContent},
		{
			name: "delete mirror last active mirror", method: http.MethodDelete, path: "/api/admin/mirrors/" + mirrorID,
			setup: func(s *adminStub) {
				s.deleteMirFn = func(context.Context, string) error { return works.ErrLastActiveMirror }
			},
			wantStatus: http.StatusConflict,
		},
		{
			name: "reorder mirrors", method: http.MethodPut, path: "/api/admin/releases/" + releaseID + "/mirrors/order", body: `{"ids":["` + mirrorID + `"]}`,
			setup: func(s *adminStub) {
				s.reorderMirFn = func(_ context.Context, _ string, ids []string) error {
					if !slices.Equal(ids, []string{mirrorID}) {
						t.Fatalf("reorder mirrors ids: got %v, want [%s]", ids, mirrorID)
					}
					return nil
				}
			},
			wantStatus: http.StatusNoContent,
		},
		{name: "reorder mirrors missing ids", method: http.MethodPut, path: "/api/admin/releases/" + releaseID + "/mirrors/order", body: `{}`, wantStatus: http.StatusBadRequest},
		{
			name: "reorder mirrors invalid ids", method: http.MethodPut, path: "/api/admin/releases/" + releaseID + "/mirrors/order", body: `{"ids":[]}`,
			setup: func(s *adminStub) {
				s.reorderMirFn = func(context.Context, string, []string) error { return works.ErrInvalidRequest }
			},
			wantStatus: http.StatusBadRequest,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &adminStub{}
			if tt.setup != nil {
				tt.setup(svc)
			}
			router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{adminOrigin}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			req.Header.Set("Origin", adminOrigin)
			if tt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tt.wantStatus {
				t.Fatalf("status: got %d body=%s, want %d", res.Code, res.Body.String(), tt.wantStatus)
			}
			validateResponseContract(t, req, res)
			if tt.check != nil {
				tt.check(t, svc, res)
			}
		})
	}
}
