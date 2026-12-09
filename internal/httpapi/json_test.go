package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

func TestDecodeJSON(t *testing.T) {
	for _, tt := range []struct {
		name     string
		body     string
		limit    int64
		invalid  bool
		tooLarge bool
	}{
		{"valid", `{"title":"Moon"}`, 64, false, false},
		{"exact limit", `{"title":"Moon"}`, 16, false, false},
		{"trailing whitespace", "{\"title\":\"Moon\"} \n\t", 64, false, false},
		{"unknown field", `{"title":"Moon","unknown":true}`, 64, true, false},
		{"empty body", "", 64, true, false},
		{"whitespace only", " \n\t", 64, true, false},
		{"malformed JSON", `{"title":`, 64, true, false},
		{"wrong field type", `{"title":123}`, 64, true, false},
		{"second JSON value", `{"title":"Moon"} {}`, 64, true, false},
		{"adjacent JSON values", `{"title":"Moon"}{}`, 64, true, false},
		{"trailing null", `{"title":"Moon"} null`, 64, true, false},
		{"trailing junk", `{"title":"Moon"} nope`, 64, true, false},
		{"body too large", `{"title":"Moon"}`, 15, true, true},
		{"whitespace over limit", "{\"title\":\"Moon\"} ", 16, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var decodeErr error
			var input struct {
				Title string `json:"title"`
			}
			router := gin.New()
			router.Use(httpapi.RequestID())
			router.POST("/", func(c *gin.Context) {
				decodeErr = httpapi.DecodeJSON(c, &input, tt.limit)
				if decodeErr != nil {
					httpapi.WriteError(c, slog.New(slog.NewJSONHandler(io.Discard, nil)), decodeErr)
					return
				}
				c.Status(http.StatusNoContent)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)))
			var invalid *httpapi.InvalidRequestError
			if got := errors.As(decodeErr, &invalid); got != tt.invalid {
				t.Fatalf("invalid request: got %v (%v), want %v", got, decodeErr, tt.invalid)
			}
			var sizeErr *http.MaxBytesError
			if got := errors.As(decodeErr, &sizeErr); got != tt.tooLarge {
				t.Fatalf("body limit: got %v (%v), want %v", got, decodeErr, tt.tooLarge)
			}
			if tt.invalid {
				var body httpapi.ErrorResponse
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatalf("unmarshal response: got err=%v, want nil", err)
				}
				if response.Code != http.StatusBadRequest || body.Code != "invalid_request" || body.RequestId != response.Header().Get("X-Request-Id") {
					t.Fatalf("decode error response: got status=%d body=%+v, want correlated 400 invalid_request", response.Code, body)
				}
			} else if decodeErr != nil || response.Code != http.StatusNoContent || input.Title != "Moon" {
				t.Fatalf("decode: got err=%v status=%d title=%q, want nil, 204 and Moon", decodeErr, response.Code, input.Title)
			}
		})
	}
}

func TestDecodeJSONProgrammerError(t *testing.T) {
	type payload struct {
		Title string `json:"title"`
	}
	for _, tt := range []struct {
		name                 string
		dst                  func() any
		limit                int64
		wantInvalidUnmarshal bool
	}{
		{"zero maxBytes", func() any { return new(payload) }, 0, false},
		{"negative maxBytes", func() any { return new(payload) }, -1, false},
		{"nil destination", func() any { return nil }, 64, true},
		{"non-pointer destination", func() any { return payload{} }, 64, true},
		{"typed nil pointer destination", func() any { return (*payload)(nil) }, 64, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var decodeErr error
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			router := gin.New()
			router.Use(httpapi.RequestID())
			router.POST("/", func(c *gin.Context) {
				decodeErr = httpapi.DecodeJSON(c, tt.dst(), tt.limit)
				if decodeErr != nil {
					httpapi.WriteError(c, logger, decodeErr)
					return
				}
				c.Status(http.StatusNoContent)
			})
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"title":"Moon"}`))
			request.Header.Set("X-Request-Id", "decode-programmer-err")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if decodeErr == nil {
				t.Fatal("decode error: got nil, want non-nil programmer error")
			}
			var invalid *httpapi.InvalidRequestError
			if errors.As(decodeErr, &invalid) {
				t.Fatalf("invalid request error: got %v, want unclassified programmer error (not 400)", decodeErr)
			}
			var unmarshalErr *json.InvalidUnmarshalError
			if got := errors.As(decodeErr, &unmarshalErr); got != tt.wantInvalidUnmarshal {
				t.Fatalf("InvalidUnmarshalError: got %v (%v), want %v", got, decodeErr, tt.wantInvalidUnmarshal)
			}
			var body httpapi.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: got err=%v, want nil", err)
			}
			if response.Code != http.StatusInternalServerError || body.Code != "internal_error" || body.Message != "internal server error" || body.RequestId != "decode-programmer-err" {
				t.Fatalf("response: got status=%d body=%+v, want correlated 500 internal_error", response.Code, body)
			}
			if strings.Contains(response.Body.String(), decodeErr.Error()) {
				t.Fatalf("response leaked internal error %q: %s", decodeErr.Error(), response.Body.String())
			}
			decoder := json.NewDecoder(&output)
			var entry struct {
				Level     string `json:"level"`
				Err       string `json:"err"`
				RequestID string `json:"request_id"`
			}
			if err := decoder.Decode(&entry); err != nil {
				t.Fatalf("decode error log: got err=%v, want nil", err)
			}
			if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
				t.Fatalf("extra error logs: got err=%v, want io.EOF", err)
			}
			if entry.Level != "ERROR" || entry.Err != decodeErr.Error() || entry.RequestID != body.RequestId {
				t.Fatalf("error log: got %+v, want correlated ERROR with %q", entry, decodeErr.Error())
			}
		})
	}
}
