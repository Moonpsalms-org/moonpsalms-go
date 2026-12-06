//go:build integration

package integration_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

func TestHealthzWithPostgres(t *testing.T) {
	httpapi.SetTestMode()
	pool, _ := integrationDB(t)
	router := httpapi.NewRouter(pool, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	connected := httptest.NewRecorder()
	router.ServeHTTP(connected, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if connected.Code != http.StatusOK {
		t.Fatalf("connected status=%d want=%d", connected.Code, http.StatusOK)
	}

	pool.Close()
	unavailable := httptest.NewRecorder()
	router.ServeHTTP(unavailable, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if unavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable status=%d want=%d", unavailable.Code, http.StatusServiceUnavailable)
	}
}
