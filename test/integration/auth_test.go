//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

func TestAdminCredentialsAndSessionLifecycle(t *testing.T) {
	pool, _ := integrationDB(t)
	service := auth.NewService(pool)
	const password = "initial-test-password"
	if err := service.UpsertAdmin(t.Context(), " admin ", password); err != nil {
		t.Fatal(err)
	}
	stored := scalar[string](t, pool, "SELECT password_hash FROM users WHERE username='admin'")
	if !strings.HasPrefix(stored, "$argon2id$v=19$m=65536,t=3,p=1$") || strings.Contains(stored, password) {
		t.Fatal("stored password is not the expected Argon2id PHC hash")
	}
	for _, tt := range []struct{ name, username, password string }{
		{"wrong password", "admin", "incorrect"},
		{"unknown user", "missing", password},
		{"unknown user dummy password", "missing", "moonpsalms-dummy-password"},
		{"overlong password", "admin", strings.Repeat("p", 129)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.Login(t.Context(), tt.username, tt.password); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Fatalf("login: got %v, want unauthenticated", err)
			}
		})
	}
	session, err := service.Login(t.Context(), "admin", password)
	if err != nil {
		t.Fatal(err)
	}
	if session.User.Username != "admin" || session.User.Role != "admin" || len(session.Token) != 43 || time.Until(session.ExpiresAt) < 7*24*time.Hour-time.Minute || time.Until(session.ExpiresAt) > 7*24*time.Hour+time.Minute {
		t.Fatal("created session has unexpected identity, token size or expiry")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(session.Token)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(decoded)
	storedToken := scalar[[]byte](t, pool, "SELECT token_hash FROM sessions")
	if len(storedToken) != 32 || !bytes.Equal(storedToken, digest[:]) {
		t.Fatal("database session must contain only the 32-byte SHA-256 token digest")
	}
	initialSeen := scalar[time.Time](t, pool, "SELECT last_seen_at FROM sessions")
	if user, err := service.Authenticate(t.Context(), session.Token); err != nil || user != session.User {
		t.Fatalf("authenticate: got user=%+v err=%v", user, err)
	}
	if seen := scalar[time.Time](t, pool, "SELECT last_seen_at FROM sessions"); !seen.Equal(initialSeen) {
		t.Fatal("recent last_seen_at was unnecessarily updated")
	}
	execSQL(t, pool, "UPDATE sessions SET last_seen_at=now()-interval '2 minutes'")
	if _, err := service.Authenticate(t.Context(), session.Token); err != nil {
		t.Fatal(err)
	}
	refreshed := scalar[time.Time](t, pool, "SELECT last_seen_at FROM sessions")
	if time.Since(refreshed) > time.Minute {
		t.Fatal("stale last_seen_at was not refreshed")
	}
	if _, err := service.Authenticate(t.Context(), session.Token); err != nil {
		t.Fatal(err)
	}
	if seen := scalar[time.Time](t, pool, "SELECT last_seen_at FROM sessions"); !seen.Equal(refreshed) {
		t.Fatal("last_seen_at refresh was not throttled")
	}
	extraSession, err := service.Login(t.Context(), "admin", password)
	if err != nil {
		t.Fatal(err)
	}
	if count := scalar[int64](t, pool, "SELECT count(*) FROM sessions"); count != 2 {
		t.Fatalf("sessions before reset: got %d, want 2", count)
	}
	execSQL(t, pool, "UPDATE users SET is_active=false")
	if _, err := service.Authenticate(t.Context(), session.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("disabled session: got %v", err)
	}
	if _, err := service.Login(t.Context(), "admin", password); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("disabled login: got %v", err)
	}
	execSQL(t, pool, "UPDATE users SET is_active=true,role='user'")
	if _, err := service.Authenticate(t.Context(), session.Token); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("non-admin session: got %v", err)
	}
	if _, err := service.Login(t.Context(), "admin", password); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("non-admin login: got %v", err)
	}
	execSQL(t, pool, "UPDATE users SET is_active=false")
	if err := service.UpsertAdmin(t.Context(), "admin", "replacement-test-password"); err != nil {
		t.Fatal(err)
	}
	if count := scalar[int64](t, pool, "SELECT count(*) FROM sessions"); count != 0 {
		t.Fatalf("sessions after reset: got %d, want 0", count)
	}
	if _, err := service.Authenticate(t.Context(), session.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("reset session: got %v", err)
	}
	if _, err := service.Authenticate(t.Context(), extraSession.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("second reset session: got %v", err)
	}
	if _, err := service.Login(t.Context(), "admin", password); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("old password after reset: got %v", err)
	}
	newSession, err := service.Login(t.Context(), "admin", "replacement-test-password")
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, "UPDATE sessions SET expires_at=now()-interval '1 second'")
	if _, err := service.Authenticate(t.Context(), newSession.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("expired session: got %v", err)
	}
	active, err := service.Login(t.Context(), "admin", "replacement-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if count := scalar[int64](t, pool, "SELECT count(*) FROM sessions"); count != 1 {
		t.Fatalf("expired cleanup: got %d sessions, want 1", count)
	}
	if err := service.Logout(t.Context(), active.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(t.Context(), active.Token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("logged out session: got %v", err)
	}
}

func authHTTP(t *testing.T, router http.Handler, method, origin, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "/api/admin/session", strings.NewReader(body))
	request.Header.Set("Origin", origin)
	request.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s session: got status=%d body=%s, want %d", method, response.Code, response.Body.String(), status)
	}
	validateHTTPContract(t, request, response)
	if status == 401 || status == 204 {
		cookies := response.Result().Cookies()
		if len(cookies) != 1 || cookies[0].MaxAge != -1 || cookies[0].Value != "" {
			t.Fatal("invalid/revoked session Cookie was not cleared")
		}
	}
	return response
}

func TestSessionHTTPWithPostgres(t *testing.T) {
	pool, worksService := integrationDB(t)
	sessions := auth.NewService(pool)
	if err := sessions.UpsertAdmin(t.Context(), "admin", "integration-test-password"); err != nil {
		t.Fatal(err)
	}
	router, err := httpapi.NewRouter(pool, worksService, sessions, nil, worksService, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, SessionCookieSecure: true}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://admin.example.test"
	const credentials = `{"username":"admin","password":"integration-test-password"}`
	authHTTP(t, router, "POST", "", credentials, nil, 403)
	authHTTP(t, router, "POST", "https://evil.example.test", credentials, nil, 403)
	authHTTP(t, router, "POST", origin, `{"username":"admin","password":"incorrect"}`, nil, 401)
	login := authHTTP(t, router, "POST", origin, credentials, nil, 200)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("login Cookie policy is incorrect")
	}
	var payload httpapi.LoginResponse
	if err := json.Unmarshal(login.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.User.Role != "admin" || strings.Contains(login.Body.String(), cookies[0].Value) {
		t.Fatal("login response exposes a token or has an unexpected role")
	}
	execSQL(t, pool, "UPDATE users SET is_active=false")
	authHTTP(t, router, "DELETE", origin, "", cookies[0], 401)
	execSQL(t, pool, "UPDATE users SET is_active=true,role='user'")
	authHTTP(t, router, "DELETE", origin, "", cookies[0], 403)
	authHTTP(t, router, "POST", origin, credentials, nil, 403)
	execSQL(t, pool, "UPDATE users SET role='admin'")
	execSQL(t, pool, "UPDATE sessions SET expires_at=now()-interval '1 second'")
	authHTTP(t, router, "DELETE", origin, "", cookies[0], 401)
	login = authHTTP(t, router, "POST", origin, credentials, nil, 200)
	cookie := login.Result().Cookies()[0]
	authHTTP(t, router, "DELETE", "", "", cookie, 403)
	authHTTP(t, router, "DELETE", origin, "", cookie, 204)
	authHTTP(t, router, "DELETE", origin, "", cookie, 401)
	for range 6 {
		authHTTP(t, router, "POST", origin, `{"username":"admin","password":"incorrect"}`, nil, 401)
	}
	limited := authHTTP(t, router, "POST", origin, credentials, nil, 429)
	if limited.Header().Get("Retry-After") == "" {
		t.Fatal("rate-limited response lacks Retry-After")
	}
}

type loginBarrierKey struct{}
type loginBarrier struct {
	reached, resume chan struct{}
	once            sync.Once
}

func (b *loginBarrier) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "-- name: GetLoginUser") {
		return context.WithValue(ctx, loginBarrierKey{}, true)
	}
	return ctx
}
func (b *loginBarrier) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if ctx.Value(loginBarrierKey{}) == true && data.Err == nil {
		b.once.Do(func() {
			close(b.reached)
			select {
			case <-b.resume:
			case <-ctx.Done():
			}
		})
	}
}

func TestPasswordResetRejectsConcurrentOldLogin(t *testing.T) {
	pool, _ := integrationDB(t)
	service := auth.NewService(pool)
	if err := service.UpsertAdmin(t.Context(), "admin", "initial-test-password"); err != nil {
		t.Fatal(err)
	}
	barrier := &loginBarrier{reached: make(chan struct{}), resume: make(chan struct{})}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = barrier
	loginPool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(loginPool.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, err := auth.NewService(loginPool).Login(ctx, "admin", "initial-test-password")
		done <- err
	}()
	t.Cleanup(func() { cancel(); <-finished })
	select {
	case <-barrier.reached:
	case <-ctx.Done():
		t.Fatal("login did not read the initial password hash")
	}
	if err := service.UpsertAdmin(ctx, "admin", "replacement-test-password"); err != nil {
		t.Fatal(err)
	}
	close(barrier.resume)
	select {
	case err := <-done:
		if !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("concurrent old login: got %v, want unauthenticated", err)
		}
	case <-ctx.Done():
		t.Fatal("concurrent login did not finish")
	}
	if count := scalar[int64](t, pool, "SELECT count(*) FROM sessions"); count != 0 {
		t.Fatalf("sessions after concurrent reset: got %d, want 0", count)
	}
}
