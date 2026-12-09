package httpapi_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/httpapi"
)

func TestRequestID(t *testing.T) {
	for _, tt := range []struct {
		name       string
		id         string
		omitHeader bool
		adopt      bool
	}{
		{"valid characters", "Az09._-", false, true},
		{"minimum length", "a", false, true},
		{"maximum length", strings.Repeat("a", 64), false, true},
		{"absent", "", true, false},
		{"empty", "", false, false},
		{"too long", strings.Repeat("a", 65), false, false},
		{"space", "two words", false, false},
		{"newline", "line1\nline2", false, false},
		{"crlf", "unsafe\r\nheader", false, false},
		{"control character", "bad\x00id", false, false},
		{"non ASCII", "请求", false, false},
		{"punctuation", "bad/id", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			var contextID string
			router := httpapi.NewRouter(pingFunc(func(ctx context.Context) error {
				contextID = httpapi.RequestIDFromContext(ctx)
				return nil
			}), nil, "", slog.New(slog.NewJSONHandler(&output, nil)))
			request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			if !tt.omitHeader {
				request.Header.Set("X-Request-Id", tt.id)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			id := response.Header().Get("X-Request-Id")
			if tt.adopt {
				if id != tt.id {
					t.Fatalf("adopted ID: got %q, want %q", id, tt.id)
				}
			} else {
				decoded, err := hex.DecodeString(id)
				if err != nil || len(decoded) != 16 || id != strings.ToLower(id) {
					t.Fatalf("generated ID: got %q (%v), want 32 lowercase hex characters", id, err)
				}
				if tt.id != "" && strings.Contains(output.String(), tt.id) {
					t.Fatalf("request log leaked rejected ID %q: %s", tt.id, output.String())
				}
			}
			decoder := json.NewDecoder(&output)
			var entry struct {
				RequestID string `json:"request_id"`
			}
			if err := decoder.Decode(&entry); err != nil {
				t.Fatalf("decode request log: got err=%v, want nil", err)
			}
			if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
				t.Fatalf("extra request logs: got err=%v, want io.EOF", err)
			}
			if contextID != id || entry.RequestID != id {
				t.Fatalf("correlation: got context=%q log=%q, want %q", contextID, entry.RequestID, id)
			}
			validateResponseContract(t, request, response)
		})
	}
	if id := httpapi.RequestIDFromContext(context.Background()); id != "" {
		t.Fatalf("ID outside middleware: got %q, want empty", id)
	}
}

func TestRequestIDGeneratedPerRequest(t *testing.T) {
	var output bytes.Buffer
	router := httpapi.NewRouter(pingFunc(func(context.Context) error { return nil }), nil, "", slog.New(slog.NewJSONHandler(&output, nil)))
	first, second := httptest.NewRecorder(), httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	router.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if id := first.Header().Get("X-Request-Id"); id == "" || id == second.Header().Get("X-Request-Id") {
		t.Fatalf("generated IDs: got %q and %q, want distinct IDs", id, second.Header().Get("X-Request-Id"))
	}
}
