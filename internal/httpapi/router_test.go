package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

type pingFunc func(context.Context) error

func (f pingFunc) Ping(ctx context.Context) error { return f(ctx) }

func TestMain(m *testing.M) {
	httpapi.SetTestMode()
	os.Exit(m.Run())
}

func TestHealthz(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	for _, tt := range []struct {
		name   string
		err    error
		status int
	}{
		{name: "connected", status: http.StatusOK},
		{name: "unavailable", err: errors.New("connection refused"), status: http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			router := httpapi.NewRouter(pingFunc(func(context.Context) error { return tt.err }), logger)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			if response.Code != tt.status {
				t.Fatalf("status: got %d, want %d", response.Code, tt.status)
			}
		})
	}
}

func TestHealthzContext(t *testing.T) {
	var pingCtx context.Context
	router := httpapi.NewRouter(pingFunc(func(ctx context.Context) error {
		pingCtx = ctx
		deadline, ok := ctx.Deadline()
		if remaining := time.Until(deadline); !ok || remaining <= 0 || remaining > 2*time.Second {
			t.Errorf("ping timeout: got deadline=%v remaining=%v, want 0 < remaining <= 2s", ok, remaining)
		}
		return nil
	}), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if pingCtx == nil {
		t.Fatal("ping context: got nil, want a deadline context")
	}
	if err := pingCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("ping context after response: got %v, want %v", err, context.Canceled)
	}
}

func TestRecoverMiddleware(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	router := httpapi.NewRouter(pingFunc(func(context.Context) error {
		panic("unexpected failure")
	}), logger)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want %d", response.Code, http.StatusInternalServerError)
	}
	if got, want := response.Body.String(), `{"error":"internal_error"}`; got != want {
		t.Fatalf("response: got %q, want %q", got, want)
	}
	decoder := json.NewDecoder(&output)
	var panicLog struct {
		Panic string `json:"panic"`
		Stack string `json:"stack"`
	}
	if err := decoder.Decode(&panicLog); err != nil {
		t.Fatalf("decode panic log: got err=%v, want nil", err)
	}
	if panicLog.Panic != "unexpected failure" || panicLog.Stack == "" {
		t.Fatalf("panic log: got panic=%q stack=%q, want panic=%q and nonempty stack", panicLog.Panic, panicLog.Stack, "unexpected failure")
	}
	var requestLog struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Status int    `json:"status"`
	}
	if err := decoder.Decode(&requestLog); err != nil {
		t.Fatalf("decode request log: got err=%v, want nil", err)
	}
	if requestLog.Method != http.MethodGet || requestLog.Path != "/healthz" || requestLog.Status != http.StatusInternalServerError {
		t.Fatalf("request log: got %+v, want method=GET path=/healthz status=500", requestLog)
	}
}
