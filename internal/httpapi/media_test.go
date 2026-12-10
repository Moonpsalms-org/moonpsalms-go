package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type mediaStub struct {
	upload func(context.Context, io.Reader, media.UploadOptions) (works.ManagedMedia, error)
	update func(context.Context, string, works.MediaUpdate) (works.ManagedMedia, error)
	del    func(context.Context, string) error
}

func (m mediaStub) Upload(ctx context.Context, r io.Reader, o media.UploadOptions) (works.ManagedMedia, error) {
	return m.upload(ctx, r, o)
}
func (m mediaStub) Update(ctx context.Context, id string, patch works.MediaUpdate) (works.ManagedMedia, error) {
	return m.update(ctx, id, patch)
}
func (m mediaStub) Delete(ctx context.Context, id string) error { return m.del(ctx, id) }

func mediaAdminRouter(t *testing.T, svc httpapi.MediaManager, mediaBase string) http.Handler {
	t.Helper()
	sessions := sessionStub{authenticate: func(context.Context, string) (auth.User, error) {
		return auth.User{ID: "admin-id", Username: "admin", Role: "admin"}, nil
	}}
	router, err := httpapi.NewRouter(nil, nil, sessions, svc, nil, httpapi.RouterOptions{
		PublicMediaBaseURL:  mediaBase,
		AllowedOrigins:      []string{adminOrigin},
		SessionCookieSecure: true,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func mediaRequest(method, path string, body io.Reader, contentType string) *http.Request {
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Origin", adminOrigin)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-Request-Id", "media-test")
	req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "opaque-token"})
	return req
}

func buildMultipart(t *testing.T, files map[string][][]byte, fields map[string][]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, payloads := range files {
		for _, payload := range payloads {
			part, err := w.CreateFormFile(name, "upload.png")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(payload); err != nil {
				t.Fatal(err)
			}
		}
	}
	for k, vals := range fields {
		for _, v := range vals {
			if err := w.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, w.FormDataContentType()
}

func sampleManagedMedia() works.ManagedMedia {
	w, h := int32(2), int32(3)
	now := time.Unix(0, 0).UTC()
	return works.ManagedMedia{
		PublicMedia: works.PublicMedia{
			ID: "media-1", StorageKey: "works/w1/cover.png", ContentType: "image/png",
			SafetyLevel: "unrated", Width: &w, Height: &h,
		},
		WorkID: "w1", Role: "cover", SizeBytes: 128, SortOrder: 0, CreatedAt: now, UpdatedAt: now,
	}
}

func TestAdminMediaUploadValidationAndResponses(t *testing.T) {
	for _, tt := range []struct {
		name        string
		rawBody     string
		contentType string
		files       map[string][][]byte
		fields      map[string][]string
		nilService  bool
		mediaBase   string
		svcErr      error
		wantStatus  int
		wantOpts    media.UploadOptions
		wantURL     string
	}{
		{
			name: "valid default safety", files: map[string][][]byte{"file": {[]byte("png")}},
			fields: map[string][]string{"role": {"cover"}, "set_as_cover": {"true"}}, mediaBase: "https://cdn.example.test/assets/",
			wantStatus: http.StatusCreated, wantOpts: media.UploadOptions{WorkID: "w1", Role: "cover", SafetyLevel: "unrated", SetAsCover: true},
			wantURL: "https://cdn.example.test/assets/works/w1/cover.png",
		},
		{
			name: "valid explicit safety", files: map[string][][]byte{"file": {[]byte("png")}},
			fields:     map[string][]string{"role": {"screenshot"}, "safety_level": {"explicit"}, "set_as_cover": {"false"}},
			wantStatus: http.StatusCreated, wantOpts: media.UploadOptions{WorkID: "w1", Role: "screenshot", SafetyLevel: "explicit", SetAsCover: false},
			wantURL: "/media/works/w1/cover.png",
		},
		{name: "malformed multipart", rawBody: "not-multipart", contentType: "application/json", wantStatus: http.StatusBadRequest},
		{name: "missing file", fields: map[string][]string{"role": {"cover"}}, wantStatus: http.StatusBadRequest},
		{name: "multiple files", files: map[string][][]byte{"file": {[]byte("a"), []byte("b")}}, fields: map[string][]string{"role": {"cover"}}, wantStatus: http.StatusBadRequest},
		{name: "wrong file field name", files: map[string][][]byte{"other": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}}, wantStatus: http.StatusBadRequest},
		{name: "unknown form field", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}, "extra": {"1"}}, wantStatus: http.StatusBadRequest},
		{name: "duplicate form field", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover", "banner"}}, wantStatus: http.StatusBadRequest},
		{name: "invalid role", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"avatar"}}, wantStatus: http.StatusBadRequest},
		{name: "invalid safety level", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}, "safety_level": {"nsfw"}}, wantStatus: http.StatusBadRequest},
		{name: "invalid set_as_cover value", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}, "set_as_cover": {"yes"}}, wantStatus: http.StatusBadRequest},
		{name: "set_as_cover with non-cover role", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"screenshot"}, "set_as_cover": {"true"}}, wantStatus: http.StatusBadRequest},
		{name: "oversized multipart payload", files: map[string][][]byte{"file": {make([]byte, media.MaxImageBytes+(64<<10)+1)}}, fields: map[string][]string{"role": {"cover"}}, wantStatus: http.StatusBadRequest},
		{name: "nil media service", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}}, nilService: true, wantStatus: http.StatusServiceUnavailable},
		{name: "invalid image from service", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}}, svcErr: media.ErrInvalidImage, wantStatus: http.StatusBadRequest},
		{name: "missing work", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}}, svcErr: works.ErrNotFound, wantStatus: http.StatusNotFound},
		{name: "internal error", files: map[string][][]byte{"file": {[]byte("a")}}, fields: map[string][]string{"role": {"cover"}}, svcErr: errors.New("private s3 failure"), wantStatus: http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			var svc httpapi.MediaManager
			if !tt.nilService {
				svc = mediaStub{upload: func(_ context.Context, _ io.Reader, o media.UploadOptions) (works.ManagedMedia, error) {
					called = true
					if tt.wantStatus == http.StatusCreated && o != tt.wantOpts {
						t.Fatalf("upload options: got %+v, want %+v", o, tt.wantOpts)
					}
					if tt.svcErr != nil {
						return works.ManagedMedia{}, tt.svcErr
					}
					return sampleManagedMedia(), nil
				}}
			}
			var body io.Reader
			contentType := tt.contentType
			if tt.rawBody != "" {
				body = strings.NewReader(tt.rawBody)
			} else {
				body, contentType = buildMultipart(t, tt.files, tt.fields)
			}
			router := mediaAdminRouter(t, svc, tt.mediaBase)
			req := mediaRequest(http.MethodPost, "/api/admin/works/w1/media", body, contentType)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			if resp.Code != tt.wantStatus {
				t.Fatalf("status: got %d body=%s, want %d", resp.Code, resp.Body.String(), tt.wantStatus)
			}
			validateResponseContract(t, req, resp)
			if tt.wantStatus == http.StatusCreated {
				if !called {
					t.Fatal("upload service was not called")
				}
				var got httpapi.AdminMedia
				if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
					t.Fatalf("unmarshal response: got err=%v, want nil", err)
				}
				if got.Url != tt.wantURL {
					t.Fatalf("media URL: got %q, want %q", got.Url, tt.wantURL)
				}
			} else if strings.Contains(resp.Body.String(), "private") {
				t.Fatalf("response leaked internal error: %s", resp.Body.String())
			}
		})
	}
}

func TestAdminMediaPatchAndDelete(t *testing.T) {
	for _, tt := range []struct {
		name       string
		method     string
		body       string
		nilService bool
		svcErr     error
		wantStatus int
		wantField  string
	}{
		{name: "patch safety and sort_order", method: http.MethodPatch, body: `{"safety_level":"explicit","sort_order":3,"set_as_cover":true}`, wantStatus: http.StatusOK},
		{name: "patch empty object", method: http.MethodPatch, body: `{}`, wantStatus: http.StatusOK},
		{name: "patch null body", method: http.MethodPatch, body: `null`, wantStatus: http.StatusBadRequest, wantField: "body"},
		{name: "patch null safety_level", method: http.MethodPatch, body: `{"safety_level":null}`, wantStatus: http.StatusBadRequest, wantField: "safety_level"},
		{name: "patch null sort_order", method: http.MethodPatch, body: `{"sort_order":null}`, wantStatus: http.StatusBadRequest, wantField: "sort_order"},
		{name: "patch null set_as_cover", method: http.MethodPatch, body: `{"set_as_cover":null}`, wantStatus: http.StatusBadRequest, wantField: "set_as_cover"},
		{name: "patch set_as_cover false", method: http.MethodPatch, body: `{"set_as_cover":false}`, wantStatus: http.StatusBadRequest, wantField: "set_as_cover"},
		{name: "patch wrong sort_order type", method: http.MethodPatch, body: `{"sort_order":"first"}`, wantStatus: http.StatusBadRequest, wantField: "sort_order"},
		{name: "patch unknown field", method: http.MethodPatch, body: `{"unknown":true}`, wantStatus: http.StatusBadRequest},
		{name: "patch nil service", method: http.MethodPatch, body: `{}`, nilService: true, wantStatus: http.StatusServiceUnavailable},
		{name: "patch invalid media", method: http.MethodPatch, body: `{}`, svcErr: works.ErrInvalidMedia, wantStatus: http.StatusBadRequest},
		{name: "patch not found", method: http.MethodPatch, body: `{}`, svcErr: works.ErrNotFound, wantStatus: http.StatusNotFound},
		{name: "patch internal error", method: http.MethodPatch, body: `{}`, svcErr: errors.New("private db error"), wantStatus: http.StatusInternalServerError},
		{name: "delete success", method: http.MethodDelete, wantStatus: http.StatusNoContent},
		{name: "delete published cover blocked", method: http.MethodDelete, svcErr: &works.PublishRequirementsError{Missing: []string{"cover"}}, wantStatus: http.StatusUnprocessableEntity},
		{name: "delete nil service", method: http.MethodDelete, nilService: true, wantStatus: http.StatusServiceUnavailable},
		{name: "delete not found", method: http.MethodDelete, svcErr: works.ErrNotFound, wantStatus: http.StatusNotFound},
		{name: "delete internal error", method: http.MethodDelete, svcErr: errors.New("private db error"), wantStatus: http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var svc httpapi.MediaManager
			if !tt.nilService {
				svc = mediaStub{
					update: func(_ context.Context, id string, patch works.MediaUpdate) (works.ManagedMedia, error) {
						if id != "m1" {
							t.Fatalf("update id: got %q, want m1", id)
						}
						if tt.svcErr != nil {
							return works.ManagedMedia{}, tt.svcErr
						}
						return sampleManagedMedia(), nil
					},
					del: func(_ context.Context, id string) error {
						if id != "m1" {
							t.Fatalf("delete id: got %q, want m1", id)
						}
						return tt.svcErr
					},
				}
			}
			router := mediaAdminRouter(t, svc, "")
			var reader io.Reader
			contentType := ""
			if tt.method == http.MethodPatch {
				reader = strings.NewReader(tt.body)
				contentType = "application/json"
			}
			req := mediaRequest(tt.method, "/api/admin/media/m1", reader, contentType)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			if resp.Code != tt.wantStatus {
				t.Fatalf("status: got %d body=%s, want %d", resp.Code, resp.Body.String(), tt.wantStatus)
			}
			if !tt.nilService {
				validateResponseContract(t, req, resp)
			} else {
				var errResp httpapi.ErrorResponse
				if err := json.Unmarshal(resp.Body.Bytes(), &errResp); err != nil {
					t.Fatalf("unmarshal error: got err=%v, want nil", err)
				}
				if errResp.Code != "media_unavailable" || errResp.RequestId != "media-test" {
					t.Fatalf("nil service error: got %+v, want media_unavailable with request_id=media-test", errResp)
				}
			}
			if tt.wantField != "" {
				var errResp httpapi.ErrorResponse
				if err := json.Unmarshal(resp.Body.Bytes(), &errResp); err != nil {
					t.Fatalf("unmarshal error: got err=%v, want nil", err)
				}
				if errResp.Fields == nil || (*errResp.Fields)[tt.wantField] == "" {
					t.Fatalf("error fields: got %+v, want field %q", errResp.Fields, tt.wantField)
				}
			}
			if tt.wantStatus == http.StatusNoContent && resp.Body.Len() != 0 {
				t.Fatalf("204 body: got %q, want empty", resp.Body.String())
			}
			if strings.Contains(resp.Body.String(), "private") {
				t.Fatalf("response leaked internal error: %s", resp.Body.String())
			}
		})
	}
}
