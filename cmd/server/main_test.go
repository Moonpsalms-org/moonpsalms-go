package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type failingConnector struct{ err error }

func (c failingConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.err }
func (c failingConnector) Driver() driver.Driver                        { return c }
func (c failingConnector) Open(string) (driver.Conn, error)             { return nil, c.err }

func TestApplyMigrationsPreservesError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	db := sql.OpenDB(failingConnector{err: wantErr})
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: got %v, want nil", err)
		}
	})
	err := applyMigrations(context.Background(), db)
	if !errors.Is(err, wantErr) {
		t.Fatalf("apply migrations error: got %v, want wrapped %v", err, wantErr)
	}
}

func TestMigrateInvalidURLDoesNotExposeCredentials(t *testing.T) {
	const exampleURL = "postgres://example:example-password@[invalid"
	err := migrate(context.Background(), exampleURL, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err == nil || strings.Contains(err.Error(), exampleURL) || strings.Contains(err.Error(), "example-password") {
		t.Fatalf("migrate error: got %v, want a sanitized error without the example URL or password", err)
	}
}

func TestShutdownServer(t *testing.T) {
	for _, tt := range []struct {
		name          string
		activeRequest bool
		wantErr       error
	}{
		{"graceful", false, nil},
		{"forced close after canceled shutdown", true, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: got %v, want nil", err)
			}
			entered := make(chan struct{}, 1)
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				entered <- struct{}{}
				<-r.Context().Done()
			})}
			t.Cleanup(func() {
				if err := server.Close(); err != nil {
					t.Errorf("close server: got %v, want nil", err)
				}
			})
			failures := make(chan error, 1)
			serveDone := make(chan struct{})
			go func() { failures <- server.Serve(listener); close(serveDone) }()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if tt.activeRequest {
				clientCtx, cancelClient := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancelClient()
				request, err := http.NewRequestWithContext(clientCtx, http.MethodGet, "http://"+listener.Addr().String(), nil)
				if err != nil {
					t.Fatalf("new request: got %v, want nil", err)
				}
				requestDone := make(chan struct{})
				go func() {
					defer close(requestDone)
					response, err := http.DefaultClient.Do(request)
					if err == nil {
						if closeErr := response.Body.Close(); closeErr != nil {
							t.Errorf("close response: got %v, want nil", closeErr)
						}
					}
				}()
				t.Cleanup(func() { cancelClient(); <-requestDone })
				select {
				case <-entered:
				case <-clientCtx.Done():
					t.Fatalf("active handler: got %v, want a started request", clientCtx.Err())
				}
				cancel()
			}
			if err := shutdownServer(shutdownCtx, server, failures); !errors.Is(err, tt.wantErr) {
				t.Fatalf("shutdown error: got %v, want %v", err, tt.wantErr)
			}
			select {
			case <-serveDone:
			case <-time.After(time.Second):
				t.Fatal("serve goroutine: got running, want stopped")
			}
			if got := len(failures); got != 0 {
				t.Fatalf("uncollected serve errors: got %d, want 0", got)
			}
		})
	}
}
