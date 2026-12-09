package objstore_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/objstore"
)

func TestS3PutDelete(t *testing.T) {
	for _, tt := range []struct {
		name           string
		pathStyle      bool
		wantPath       string
		wantHostPrefix string
	}{
		{name: "path style", pathStyle: true, wantPath: "/bucket/works/test.png"},
		{name: "virtual hosted", pathStyle: false, wantPath: "/works/test.png", wantHostPrefix: "bucket.localhost:"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			methods := make(chan string, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				methods <- r.Method
				if r.URL.Path != tt.wantPath {
					t.Errorf("object path: got %q, want %q", r.URL.Path, tt.wantPath)
				}
				if tt.wantHostPrefix != "" && !strings.HasPrefix(r.Host, tt.wantHostPrefix) {
					t.Errorf("host: got %q, want prefix %q", r.Host, tt.wantHostPrefix)
				}
				if r.Method == http.MethodPut {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					if string(body) != "image bytes" || r.ContentLength != 11 || r.Header.Get("Content-Type") != "image/png" || r.Header.Get("Content-Encoding") != "" || len(r.TransferEncoding) != 0 {
						t.Errorf("put encoding: got length=%d type=%q encoding=%q transfer=%v body=%q", r.ContentLength, r.Header.Get("Content-Type"), r.Header.Get("Content-Encoding"), r.TransferEncoding, body)
					}
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			endpoint := server.URL
			if !tt.pathStyle {
				parsed, err := url.Parse(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				endpoint = "http://localhost:" + parsed.Port()
			}
			client := objstore.New(objstore.Options{Endpoint: endpoint, Region: "auto", Bucket: "bucket", AccessKeyID: "example-access", SecretAccessKey: "example-secret", UsePathStyle: tt.pathStyle})
			if err := client.Put(t.Context(), "works/test.png", []byte("image bytes"), "image/png"); err != nil {
				t.Fatalf("Put: got %v, want nil", err)
			}
			if err := client.Delete(t.Context(), "works/test.png"); err != nil {
				t.Fatalf("Delete: got %v, want nil", err)
			}
			if got := strings.Join([]string{<-methods, <-methods}, ","); got != "PUT,DELETE" {
				t.Fatalf("methods: got %s, want PUT,DELETE", got)
			}
		})
	}
}

func TestS3ErrorsAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	client := objstore.New(objstore.Options{Endpoint: server.URL, Region: "auto", Bucket: "bucket", AccessKeyID: "example-access", SecretAccessKey: "example-secret", UsePathStyle: true})

	for _, tt := range []struct {
		name      string
		cancelCtx bool
		run       func(context.Context) error
	}{
		{name: "put server error", run: func(ctx context.Context) error { return client.Put(ctx, "works/test.png", []byte("x"), "image/png") }},
		{name: "delete server error", run: func(ctx context.Context) error { return client.Delete(ctx, "works/test.png") }},
		{name: "put canceled", cancelCtx: true, run: func(ctx context.Context) error { return client.Put(ctx, "works/test.png", nil, "image/png") }},
		{name: "delete canceled", cancelCtx: true, run: func(ctx context.Context) error { return client.Delete(ctx, "works/test.png") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.cancelCtx {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := tt.run(ctx)
			if err == nil {
				t.Fatal("operation: got err=nil, want error")
			}
			if tt.cancelCtx && !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled operation: got %v, want %v", err, context.Canceled)
			}
		})
	}
}
