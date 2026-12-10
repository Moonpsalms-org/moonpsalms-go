//go:build integration

package integration_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func testPublicRouter(t *testing.T, pinger httpapi.Pinger, catalog httpapi.WorkCatalog, mediaBase string, logger *slog.Logger) http.Handler {
	t.Helper()
	router, err := httpapi.NewRouter(pinger, catalog, nil, nil, nil, httpapi.RouterOptions{PublicMediaBaseURL: mediaBase, SessionCookieSecure: true}, logger)
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func TestHealthzWithPostgres(t *testing.T) {
	pool, _ := integrationDB(t)
	router := testPublicRouter(t, pool, works.NewService(pool), "", slog.New(slog.NewJSONHandler(io.Discard, nil)))

	connected := httptest.NewRecorder()
	router.ServeHTTP(connected, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if connected.Code != http.StatusOK {
		t.Fatalf("connected status=%d want=%d", connected.Code, http.StatusOK)
	}
	if got := connected.Body.String(); got != `{"status":"ok"}` || connected.Header().Get("X-Request-Id") == "" {
		t.Fatalf("connected response: got body=%q request_id=%q, want ok and a request ID", got, connected.Header().Get("X-Request-Id"))
	}

	pool.Close()
	unavailable := httptest.NewRecorder()
	router.ServeHTTP(unavailable, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if unavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable status=%d want=%d", unavailable.Code, http.StatusServiceUnavailable)
	}
	if got := unavailable.Body.String(); got != `{"status":"unavailable"}` || unavailable.Header().Get("X-Request-Id") == "" {
		t.Fatalf("unavailable response: got body=%q request_id=%q, want unavailable and a request ID", got, unavailable.Header().Get("X-Request-Id"))
	}

	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/does-not-exist", nil))
	var body httpapi.ErrorResponse
	if err := json.Unmarshal(missing.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if missing.Code != http.StatusNotFound || body.Code != "not_found" || body.Message != "not found" || body.RequestId == "" || body.RequestId != missing.Header().Get("X-Request-Id") {
		t.Fatalf("unknown route: got status=%d body=%+v, want correlated 404 not_found", missing.Code, body)
	}
}
