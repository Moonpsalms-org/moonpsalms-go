package httpapi_test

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
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestPublicationHandlersAndErrorContracts(t *testing.T) {
	for _, tt := range []struct {
		name, operation string
		err             error
		status          int
		code            string
	}{
		{"publish", "publish", nil, 200, ""},
		{"takedown", "takedown", nil, 200, ""},
		{"missing requirements", "publish", &works.PublishRequirementsError{Missing: []string{"cover", "active_mirror"}}, 422, "publish_requirements_not_met"},
		{"publish not found", "publish", works.ErrNotFound, 404, "not_found"},
		{"takedown not found", "takedown", works.ErrNotFound, 404, "not_found"},
		{"invalid id", "takedown", &works.ValidationError{Field: "id", Message: "must be a UUID"}, 400, "invalid_request"},
		{"publish database error", "publish", errors.New("private database detail"), 500, "internal_error"},
		{"takedown database error", "takedown", errors.New("private database detail"), 500, "internal_error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const workID = "00000000-0000-4000-8000-000000000001"
			called := false
			fn := func(ctx context.Context, id string) (works.AdminWork, error) {
				called = true
				if id != workID || httpapi.RequestIDFromContext(ctx) == "" {
					t.Fatalf("lost work id or request context: id=%q", id)
				}
				work := sampleAdminWork()
				work.PublicationState = "taken_down"
				if tt.operation == "publish" {
					work.PublicationState = "published"
					work.PublishedAt = &work.UpdatedAt
				}
				return work, tt.err
			}
			svc := &adminStub{}
			if tt.operation == "publish" {
				svc.publishFn = fn
			} else {
				svc.takedownFn = fn
			}
			router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/admin/works/"+workID+"/"+tt.operation, nil)
			req.Header.Set("Origin", "https://admin.example.test")
			req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tt.status || !called {
				t.Fatalf("got status=%d called=%t body=%s, want %d", res.Code, called, res.Body.String(), tt.status)
			}
			if tt.err != nil {
				var failure httpapi.ErrorResponse
				if err := json.Unmarshal(res.Body.Bytes(), &failure); err != nil {
					t.Fatal(err)
				}
				if failure.Code != tt.code {
					t.Fatalf("got code=%q, want %q", failure.Code, tt.code)
				}
				if tt.status == 422 && (failure.Missing == nil || !slices.Equal(*failure.Missing, []string{"cover", "active_mirror"})) {
					t.Fatalf("lost ordered requirements: %+v", failure)
				}
				if tt.status == 500 && strings.Contains(res.Body.String(), "private database detail") {
					t.Fatal("internal error detail leaked")
				}
			}
			validateResponseContract(t, req, res)
		})
	}
}

func TestPublicationAuthAndOriginGuards(t *testing.T) {
	const workID = "00000000-0000-4000-8000-000000000001"
	for _, op := range []string{"publish", "takedown"} {
		for _, tt := range []struct {
			name       string
			origin     string
			withCookie bool
			wantStatus int
		}{
			{"unauthenticated", adminOrigin, false, http.StatusUnauthorized},
			{"missing origin", "", true, http.StatusForbidden},
			{"cross origin", "https://evil.example.test", true, http.StatusForbidden},
		} {
			t.Run(op+"/"+tt.name, func(t *testing.T) {
				called := false
				fail := func(context.Context, string) (works.AdminWork, error) {
					called = true
					return works.AdminWork{}, nil
				}
				svc := &adminStub{publishFn: fail, takedownFn: fail}
				router, err := httpapi.NewRouter(nil, nil, adminSessions{}, nil, svc, httpapi.RouterOptions{AllowedOrigins: []string{adminOrigin}, SessionCookieSecure: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodPost, "/api/admin/works/"+workID+"/"+op, nil)
				if tt.origin != "" {
					req.Header.Set("Origin", tt.origin)
				}
				if tt.withCookie {
					req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
				}
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				if res.Code != tt.wantStatus || called {
					t.Fatalf("guard: got status=%d called=%t body=%s, want %d and not called", res.Code, called, res.Body.String(), tt.wantStatus)
				}
				if tt.wantStatus == http.StatusUnauthorized {
					checkSessionCookie(t, res, true, true)
				}
				validateResponseContract(t, req, res)
			})
		}
	}
}
