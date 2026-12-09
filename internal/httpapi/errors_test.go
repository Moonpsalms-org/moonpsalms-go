package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestWriteError(t *testing.T) {
	internalErr := errors.New("private database details")
	for _, tt := range []struct {
		name   string
		err    error
		status int
		code   string
		fields map[string]string
		logged bool
	}{
		{"not found", works.ErrNotFound, http.StatusNotFound, "not_found", nil, false},
		{"wrapped not found", fmt.Errorf("read work: %w", works.ErrNotFound), http.StatusNotFound, "not_found", nil, false},
		{"conflict", works.ErrConflict, http.StatusConflict, "conflict", nil, false},
		{"wrapped conflict", fmt.Errorf("write work: %w", works.ErrConflict), http.StatusConflict, "conflict", nil, false},
		{"invalid parameter", &httpapi.InvalidRequestError{Fields: map[string]string{"page": "must be positive"}}, http.StatusBadRequest, "invalid_request", map[string]string{"page": "must be positive"}, false},
		{"invalid request without fields", &httpapi.InvalidRequestError{}, http.StatusBadRequest, "invalid_request", nil, false},
		{"invalid request empty fields", &httpapi.InvalidRequestError{Fields: map[string]string{}}, http.StatusBadRequest, "invalid_request", nil, false},
		{"wrapped invalid request", fmt.Errorf("request: %w", &httpapi.InvalidRequestError{Err: errors.New("private decode details")}), http.StatusBadRequest, "invalid_request", nil, false},
		{"unclassified", internalErr, http.StatusInternalServerError, "internal_error", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			router := gin.New()
			router.Use(httpapi.RequestID())
			ranAfterError := false
			router.GET("/healthz", func(c *gin.Context) { httpapi.WriteError(c, logger, tt.err) }, func(*gin.Context) { ranAfterError = true })
			request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			request.Header.Set("X-Request-Id", "error-test")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			var body httpapi.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: got err=%v, want nil", err)
			}
			if response.Code != tt.status || body.Code != tt.code || body.RequestId != "error-test" || body.Message == "" || ranAfterError {
				t.Fatalf("error response: got status=%d body=%+v next=%t, want status=%d code=%q request_id=error-test and aborted", response.Code, body, ranAfterError, tt.status, tt.code)
			}
			if len(tt.fields) == 0 {
				if body.Fields != nil || bytes.Contains(response.Body.Bytes(), []byte(`"fields"`)) {
					t.Fatalf("fields: got %v (body=%s), want omitted", body.Fields, response.Body.String())
				}
			} else if body.Fields == nil || !maps.Equal(*body.Fields, tt.fields) {
				t.Fatalf("fields: got %v, want %v", body.Fields, tt.fields)
			}
			if strings.Contains(response.Body.String(), "private") {
				t.Fatalf("response exposes internal details: %s", response.Body.String())
			}
			if tt.logged {
				if strings.Contains(response.Body.String(), tt.err.Error()) {
					t.Fatalf("response exposes unclassified error %q: %s", tt.err.Error(), response.Body.String())
				}
				decoder := json.NewDecoder(&output)
				var entry struct {
					Level, Err string
					RequestID  string `json:"request_id"`
				}
				if err := decoder.Decode(&entry); err != nil {
					t.Fatalf("decode error log: got err=%v, want nil", err)
				}
				if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
					t.Fatalf("extra error logs: got err=%v, want io.EOF", err)
				}
				if entry.Level != "ERROR" || entry.Err != tt.err.Error() || entry.RequestID != body.RequestId {
					t.Fatalf("error log: got %+v, want one correlated ERROR with %q", entry, tt.err.Error())
				}
				validateResponseContract(t, request, response)
			} else if output.Len() != 0 {
				t.Fatalf("classified error log: got %q, want empty", output.String())
			}
		})
	}
}

func TestInvalidRequestErrorChain(t *testing.T) {
	cause := errors.New("decode failed")
	for _, tt := range []struct {
		name      string
		err       *httpapi.InvalidRequestError
		wantCause bool
	}{
		{"with cause", &httpapi.InvalidRequestError{Err: cause}, true},
		{"without cause", &httpapi.InvalidRequestError{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := errors.Is(tt.err, cause); got != tt.wantCause {
				t.Fatalf("errors.Is(cause): got %v, want %v", got, tt.wantCause)
			}
			if msg := tt.err.Error(); msg == "" || (tt.wantCause && !strings.Contains(msg, cause.Error())) {
				t.Fatalf("Error(): got %q, want non-empty message (contains cause=%v)", msg, tt.wantCause)
			}
		})
	}
}
