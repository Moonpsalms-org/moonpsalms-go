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
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

type pingFunc func(context.Context) error

func (f pingFunc) Ping(ctx context.Context) error { return f(ctx) }

func testRouter(t *testing.T, pinger httpapi.Pinger, catalog httpapi.WorkCatalog, mediaBase string, logger *slog.Logger) http.Handler {
	t.Helper()
	router, err := httpapi.NewRouter(pinger, catalog, nil, nil, nil, httpapi.RouterOptions{PublicMediaBaseURL: mediaBase, SessionCookieSecure: true}, logger)
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func TestHealthz(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		status int
	}{
		{name: "connected", status: http.StatusOK},
		{name: "unavailable", err: errors.New("connection refused"), status: http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			router := testRouter(t, pingFunc(func(context.Context) error { return tt.err }), nil, "", logger)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			request.Header.Set("X-Request-Id", "health-test")
			router.ServeHTTP(response, request)
			if response.Code != tt.status {
				t.Fatalf("status: got %d, want %d", response.Code, tt.status)
			}
			validateResponseContract(t, request, response)
			if tt.err != nil {
				var entry struct {
					Level, Msg, Err string
					RequestID       string `json:"request_id"`
				}
				if err := json.NewDecoder(&output).Decode(&entry); err != nil {
					t.Fatal(err)
				}
				if entry.Level != "WARN" || entry.Msg != "database health check failed" || entry.Err != tt.err.Error() || entry.RequestID != "health-test" {
					t.Fatalf("health log: got %+v, want warning with database error", entry)
				}
			}
		})
	}
}

func TestRecoverAbortHandler(t *testing.T) {
	for _, abort := range []error{http.ErrAbortHandler, fmt.Errorf("abort response: %w", http.ErrAbortHandler)} {
		t.Run(abort.Error(), func(t *testing.T) {
			var output bytes.Buffer
			router := testRouter(t, pingFunc(func(context.Context) error { panic(abort) }), nil, "", slog.New(slog.NewJSONHandler(&output, nil)))
			response := httptest.NewRecorder()
			defer func() {
				if got := recover(); got != abort {
					t.Errorf("panic: got %v, want original %v", got, abort)
				}
				if output.Len() != 0 || response.Body.Len() != 0 {
					t.Errorf("abort output: got log=%q body=%q, want empty", output.String(), response.Body.String())
				}
			}()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		})
	}
}

func TestRecoverAfterResponseStarted(t *testing.T) {
	for _, body := range []string{"", "partial response"} {
		t.Run(fmt.Sprintf("body=%q", body), func(t *testing.T) {
			var output bytes.Buffer
			router := gin.New()
			router.Use(httpapi.RequestID(), httpapi.Recover(slog.New(slog.NewJSONHandler(&output, nil))))
			var requestContext *gin.Context
			router.GET("/partial", func(c *gin.Context) {
				requestContext = c
				c.Status(http.StatusAccepted)
				c.Writer.WriteHeaderNow()
				if _, err := c.Writer.WriteString(body); err != nil {
					t.Fatal(err)
				}
				panic("after response")
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/partial", nil))
			if response.Code != http.StatusAccepted || response.Body.String() != body || !requestContext.IsAborted() || output.Len() == 0 {
				t.Fatalf("partial response: got status=%d body=%q aborted=%t log=%q, want 202, original body, aborted and panic log", response.Code, response.Body.String(), requestContext.IsAborted(), output.String())
			}
		})
	}
}

func TestHealthzContext(t *testing.T) {
	var pingCtx context.Context
	router := testRouter(t, pingFunc(func(ctx context.Context) error {
		pingCtx = ctx
		deadline, ok := ctx.Deadline()
		if remaining := time.Until(deadline); !ok || remaining <= 0 || remaining > 2*time.Second {
			t.Errorf("ping timeout: got deadline=%v remaining=%v, want 0 < remaining <= 2s", ok, remaining)
		}
		return nil
	}), nil, "", slog.New(slog.NewJSONHandler(io.Discard, nil)))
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
	router := testRouter(t, pingFunc(func(context.Context) error {
		panic("unexpected failure")
	}), nil, "", logger)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Header.Set("X-Request-Id", "panic-test")
	router.ServeHTTP(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d, want %d", response.Code, http.StatusInternalServerError)
	}
	var body httpapi.ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "internal_error" || body.Message != "internal server error" || body.RequestId != "panic-test" {
		t.Fatalf("response: got %+v, want internal_error, safe message and request_id=panic-test", body)
	}
	validateResponseContract(t, request, response)
	decoder := json.NewDecoder(&output)
	var panicLog struct {
		Panic     string `json:"panic"`
		Stack     string `json:"stack"`
		RequestID string `json:"request_id"`
	}
	if err := decoder.Decode(&panicLog); err != nil {
		t.Fatalf("decode panic log: got err=%v, want nil", err)
	}
	if panicLog.Panic != "unexpected failure" || panicLog.Stack == "" || panicLog.RequestID != "panic-test" {
		t.Fatalf("panic log: got panic=%q stack=%q request_id=%q, want panic=%q, nonempty stack and request_id=%q", panicLog.Panic, panicLog.Stack, panicLog.RequestID, "unexpected failure", "panic-test")
	}
	var requestLog struct {
		Method    string `json:"method"`
		Path      string `json:"path"`
		Status    int    `json:"status"`
		RequestID string `json:"request_id"`
	}
	if err := decoder.Decode(&requestLog); err != nil {
		t.Fatalf("decode request log: got err=%v, want nil", err)
	}
	if requestLog.Method != http.MethodGet || requestLog.Path != "/healthz" || requestLog.Status != http.StatusInternalServerError || requestLog.RequestID != "panic-test" {
		t.Fatalf("request log: got %+v, want method=GET path=/healthz status=500", requestLog)
	}
}

func TestNoRoute(t *testing.T) {
	for _, tt := range []struct {
		name      string
		requestID string
	}{
		{"provided request ID", "not-found-test"},
		{"generated request ID", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			router := testRouter(t, pingFunc(func(context.Context) error {
				t.Fatal("unknown route called the health checker")
				return nil
			}), nil, "", slog.New(slog.NewJSONHandler(&output, nil)))
			request := httptest.NewRequest(http.MethodGet, "/does-not-exist", nil)
			if tt.requestID != "" {
				request.Header.Set("X-Request-Id", tt.requestID)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			var body httpapi.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: got err=%v, want nil", err)
			}
			headerID := response.Header().Get("X-Request-Id")
			if response.Code != http.StatusNotFound || body.Code != "not_found" || body.Message != "not found" || body.Fields != nil || body.Missing != nil || headerID == "" || body.RequestId != headerID {
				t.Fatalf("unknown route: got status=%d header_id=%q body=%+v, want correlated 404 not_found", response.Code, headerID, body)
			}
			if tt.requestID != "" && body.RequestId != tt.requestID {
				t.Fatalf("request_id: got %q, want %q", body.RequestId, tt.requestID)
			}
			var entry struct {
				Status    int    `json:"status"`
				RequestID string `json:"request_id"`
			}
			if err := json.NewDecoder(&output).Decode(&entry); err != nil {
				t.Fatalf("decode request log: got err=%v, want nil", err)
			}
			if entry.Status != http.StatusNotFound || entry.RequestID != body.RequestId {
				t.Fatalf("unknown route log: got %+v, want status=404 request_id=%q", entry, body.RequestId)
			}
		})
	}
}
