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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

const adminOrigin = "https://admin.example.test"

type sessionStub struct {
	login        func(context.Context, string, string) (auth.Session, error)
	authenticate func(context.Context, string) (auth.User, error)
	logout       func(context.Context, string) error
}

func (s sessionStub) Login(ctx context.Context, u, p string) (auth.Session, error) {
	return s.login(ctx, u, p)
}
func (s sessionStub) Authenticate(ctx context.Context, token string) (auth.User, error) {
	return s.authenticate(ctx, token)
}
func (s sessionStub) Logout(ctx context.Context, token string) error { return s.logout(ctx, token) }

func adminRouter(t *testing.T, s httpapi.SessionService, secure bool, proxies []string, output io.Writer) http.Handler {
	t.Helper()
	router, err := httpapi.NewRouter(nil, nil, s, nil, nil, httpapi.RouterOptions{AllowedOrigins: []string{adminOrigin}, SessionCookieSecure: secure, TrustedProxies: proxies}, slog.New(slog.NewJSONHandler(output, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func sessionRequest(method, body string) *http.Request {
	r := httptest.NewRequest(method, "/api/admin/session", strings.NewReader(body))
	r.Header.Set("Origin", adminOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Request-Id", "session-test")
	return r
}

func checkSessionCookie(t *testing.T, response *httptest.ResponseRecorder, secure, cleared bool) {
	t.Helper()
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies: got %d, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != httpapi.SessionCookieName || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != secure {
		t.Fatalf("Cookie policy: got %+v", c)
	}
	if cleared {
		if c.MaxAge != -1 || c.Value != "" || !c.Expires.Before(time.Now()) {
			t.Fatalf("cleared Cookie: got %+v", c)
		}
	} else if c.MaxAge < 604790 || c.MaxAge > 604800 || c.Value != "opaque-test-token" {
		t.Fatalf("issued Cookie: got %+v", c)
	}
}

func TestSessionLogin(t *testing.T) {
	for _, secure := range []bool{true, false} {
		t.Run(fmt.Sprintf("secure=%t", secure), func(t *testing.T) {
			var output bytes.Buffer
			expires := time.Now().Add(7 * 24 * time.Hour).UTC()
			stub := sessionStub{login: func(ctx context.Context, u, p string) (auth.Session, error) {
				if u != "admin" || p != "private-test-password" || httpapi.RequestIDFromContext(ctx) != "session-test" {
					t.Fatal("login call did not preserve credentials and request context")
				}
				return auth.Session{User: auth.User{ID: "admin-id", Username: "admin", Role: "admin"}, Token: "opaque-test-token", ExpiresAt: expires}, nil
			}}
			router := adminRouter(t, stub, secure, nil, &output)
			request := sessionRequest("POST", `{"username":"admin","password":"private-test-password"}`)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != 200 {
				t.Fatalf("login status: got %d body=%s", response.Code, response.Body.String())
			}
			validateResponseContract(t, request, response)
			checkSessionCookie(t, response, secure, false)
			var body httpapi.LoginResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.User.Username != "admin" || body.User.Role != "admin" || !body.ExpiresAt.Equal(expires) {
				t.Fatalf("login response: got %+v", body)
			}
			for _, text := range []string{response.Body.String(), output.String()} {
				if strings.Contains(text, "private-test-password") || strings.Contains(text, "opaque-test-token") {
					t.Fatal("password or raw session token leaked into JSON/logs")
				}
			}
		})
	}
}

func TestSessionLoginErrors(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		session    auth.Session
		err        error
		status     int
	}{
		{"bad password", `{"username":"admin","password":"incorrect"}`, auth.Session{}, auth.ErrUnauthenticated, 401},
		{"non admin", `{"username":"admin","password":"password"}`, auth.Session{}, auth.ErrForbidden, 403},
		{"internal", `{"username":"admin","password":"password"}`, auth.Session{}, errors.New("private server detail"), 500},
		{"expired session returned", `{"username":"admin","password":"password"}`, auth.Session{User: auth.User{ID: "admin-id", Username: "admin", Role: "admin"}, Token: "opaque-test-token", ExpiresAt: time.Now().Add(-time.Second)}, nil, 500},
		{"unknown field", `{"username":"admin","password":"password","extra":true}`, auth.Session{}, nil, 400},
		{"empty username", `{"username":"","password":"password"}`, auth.Session{}, nil, 400},
		{"long username", `{"username":"` + strings.Repeat("站", 65) + `","password":"password"}`, auth.Session{}, nil, 400},
		{"NUL username", `{"username":"ad\u0000min","password":"password"}`, auth.Session{}, nil, 400},
		{"missing password", `{"username":"admin"}`, auth.Session{}, nil, 400},
		{"long password", `{"username":"admin","password":"` + strings.Repeat("p", 129) + `"}`, auth.Session{}, nil, 400},
		{"extra JSON", `{"username":"admin","password":"password"} {}`, auth.Session{}, nil, 400},
		{"too large", `{"username":"admin","password":"` + strings.Repeat("p", 4096) + `"}`, auth.Session{}, nil, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			stub := sessionStub{login: func(context.Context, string, string) (auth.Session, error) {
				called = true
				return tt.session, tt.err
			}}
			router := adminRouter(t, stub, true, nil, io.Discard)
			request := sessionRequest("POST", tt.body)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tt.status || called != (tt.status != 400) {
				t.Fatalf("login error: got status=%d called=%t body=%s, want %d", response.Code, called, response.Body.String(), tt.status)
			}
			validateResponseContract(t, request, response)
			if tt.status == 401 {
				checkSessionCookie(t, response, true, true)
			} else if len(response.Result().Cookies()) != 0 {
				t.Fatalf("unexpected cookies on status %d: got %v, want none", tt.status, response.Result().Cookies())
			}
			if strings.Contains(response.Body.String(), "private") {
				t.Fatal("internal login error leaked")
			}
		})
	}
}

func TestAdminOrigin(t *testing.T) {
	for _, tt := range []struct {
		name    string
		origins []string
	}{
		{"missing", nil}, {"cross origin", []string{"https://evil.example.test"}}, {"null", []string{"null"}}, {"suffix", []string{adminOrigin + ".evil.test"}}, {"path", []string{adminOrigin + "/"}}, {"multiple", []string{adminOrigin, adminOrigin}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, method := range []string{"POST", "DELETE", "PATCH", "PUT"} {
				router := adminRouter(t, nil, true, nil, io.Discard)
				request := sessionRequest(method, `{}`)
				request.Header.Del("Origin")
				for _, origin := range tt.origins {
					request.Header.Add("Origin", origin)
				}
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				if response.Code != 403 || len(response.Result().Cookies()) != 0 {
					t.Fatalf("origin: got status=%d cookies=%v, want 403 without changing Cookie", response.Code, response.Result().Cookies())
				}
				if method == "POST" || method == "DELETE" {
					validateResponseContract(t, request, response)
				}
			}
		})
	}
}

func TestAdminOriginAllowsReadMethods(t *testing.T) {
	for _, tt := range []struct {
		name    string
		method  string
		origins []string
	}{
		{"GET missing origin", http.MethodGet, nil},
		{"GET cross origin", http.MethodGet, []string{"https://evil.example.test"}},
		{"GET multiple origins", http.MethodGet, []string{adminOrigin, adminOrigin}},
		{"HEAD missing origin", http.MethodHead, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			router.Use(httpapi.RequestID(), httpapi.RequireAdminOrigin([]string{adminOrigin}, slog.New(slog.NewJSONHandler(io.Discard, nil))))
			router.GET("/api/admin/probe", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			router.HEAD("/api/admin/probe", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			request := httptest.NewRequest(tt.method, "/api/admin/probe", nil)
			for _, origin := range tt.origins {
				request.Header.Add("Origin", origin)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusNoContent {
				t.Fatalf("read method %s: got status=%d body=%s, want 204", tt.method, response.Code, response.Body.String())
			}
		})
	}
}

func TestLoginRateLimitAndTrustedProxies(t *testing.T) {
	for _, tt := range []struct {
		name          string
		proxies       []string
		varyForwarded bool
		wantLast      int
	}{
		{"untrusted forwarded IPs", nil, true, 429},
		{"trusted proxy distinct clients", []string{"192.0.2.0/24"}, true, 401},
		{"trusted proxy same client", []string{"192.0.2.0/24"}, false, 429},
		{"untrusted peer with configured proxy", []string{"198.51.100.0/24"}, true, 429},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stub := sessionStub{login: func(context.Context, string, string) (auth.Session, error) {
				return auth.Session{}, auth.ErrUnauthenticated
			}}
			router := adminRouter(t, stub, true, tt.proxies, io.Discard)
			for i := range 11 {
				request := sessionRequest("POST", `{"username":"admin","password":"password"}`)
				request.RemoteAddr = "192.0.2.10:1234"
				forwarded := "203.0.113.1"
				if tt.varyForwarded {
					forwarded = fmt.Sprintf("203.0.113.%d", i+1)
				}
				request.Header.Set("X-Forwarded-For", forwarded)
				request.Header.Set("X-Real-Ip", forwarded)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				want := 401
				if i == 10 {
					want = tt.wantLast
				}
				if response.Code != want {
					t.Fatalf("attempt %d: got %d, want %d", i+1, response.Code, want)
				}
				if response.Code == 429 {
					seconds, err := strconv.Atoi(response.Header().Get("Retry-After"))
					if err != nil || seconds < 1 || seconds > 60 {
						t.Fatalf("Retry-After: got %q", response.Header().Get("Retry-After"))
					}
				}
				validateResponseContract(t, request, response)
			}
		})
	}
}

func TestRouterRejectsInvalidTrustedProxy(t *testing.T) {
	router, err := httpapi.NewRouter(nil, nil, nil, nil, nil, httpapi.RouterOptions{TrustedProxies: []string{"invalid"}}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err == nil || router != nil {
		t.Fatalf("invalid trusted proxy: got handler=%v err=%v, want nil handler and error", router, err)
	}
}

func TestRequireAdminIdentity(t *testing.T) {
	stub := sessionStub{authenticate: func(ctx context.Context, token string) (auth.User, error) {
		if token != "token" {
			t.Fatal("unexpected token")
		}
		return auth.User{ID: "admin-id", Username: "admin", Role: "admin"}, nil
	}}
	router := gin.New()
	router.Use(httpapi.RequireAdmin(stub, slog.New(slog.NewJSONHandler(io.Discard, nil))))
	called := false
	router.GET("/protected", func(c *gin.Context) {
		called = true
		user, ok := httpapi.AdminFromContext(c.Request.Context())
		if !ok || user.ID != "admin-id" {
			t.Fatalf("identity: got %+v present=%t", user, ok)
		}
		c.Status(204)
	})
	request := httptest.NewRequest("GET", "/protected", nil)
	request.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 204 || !called {
		t.Fatalf("protected handler: got status=%d called=%t", response.Code, called)
	}
	if _, ok := httpapi.AdminFromContext(context.Background()); ok {
		t.Fatal("unrelated context has an administrator")
	}
}

func TestSessionLogout(t *testing.T) {
	for _, tt := range []struct {
		name               string
		cookie             bool
		authErr, logoutErr error
		status             int
	}{
		{"success", true, nil, nil, 204}, {"missing", false, nil, nil, 401}, {"expired", true, auth.ErrUnauthenticated, nil, 401}, {"forbidden", true, auth.ErrForbidden, nil, 403}, {"storage error", true, nil, errors.New("private storage error"), 500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			loggedOut := false
			stub := sessionStub{authenticate: func(context.Context, string) (auth.User, error) {
				return auth.User{ID: "admin-id", Role: "admin"}, tt.authErr
			}, logout: func(context.Context, string) error { loggedOut = true; return tt.logoutErr }}
			router := adminRouter(t, stub, false, nil, io.Discard)
			request := sessionRequest("DELETE", "")
			if tt.cookie {
				request.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "token"})
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tt.status || loggedOut != (tt.cookie && tt.authErr == nil) {
				t.Fatalf("logout: got status=%d loggedOut=%t, want %d", response.Code, loggedOut, tt.status)
			}
			validateResponseContract(t, request, response)
			if tt.status == 204 || tt.status == 401 {
				checkSessionCookie(t, response, false, true)
			}
			if tt.status == 204 && response.Body.Len() != 0 {
				t.Fatal("204 logout response has a body")
			}
		})
	}
}
