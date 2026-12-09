package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

type repositoryFake struct {
	register     func(context.Context, works.MediaInput) (works.MediaRegistration, error)
	lookup       func(context.Context, string) (bool, error)
	sourceExists bool
}

func (r repositoryFake) RegisterImportedMedia(ctx context.Context, in works.MediaInput) (works.MediaRegistration, error) {
	return r.register(ctx, in)
}
func (r repositoryFake) RegisterUploadedMedia(ctx context.Context, in works.MediaInput) (works.MediaRegistration, error) {
	return r.register(ctx, in)
}
func (r repositoryFake) MediaSourceExists(context.Context, string, string) (bool, error) {
	return r.sourceExists, nil
}
func (r repositoryFake) MediaStorageKeyExists(ctx context.Context, key string) (bool, error) {
	return r.lookup(ctx, key)
}
func (r repositoryFake) UpdateMedia(context.Context, string, works.MediaUpdate) (works.ManagedMedia, error) {
	return works.ManagedMedia{}, nil
}
func (r repositoryFake) DeleteMedia(context.Context, string) error { return nil }

type objectFake struct {
	putKey, deletedKey, contentType string
	putErr, deleteErr               error
}

func (o *objectFake) Put(_ context.Context, key string, _ []byte, mime string) error {
	o.putKey = key
	o.contentType = mime
	return o.putErr
}
func (o *objectFake) Delete(ctx context.Context, key string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	o.deletedKey = key
	return o.deleteErr
}

type fetchFunc func(context.Context, string) ([]byte, error)

func (f fetchFunc) Fetch(ctx context.Context, url string) ([]byte, error) { return f(ctx, url) }

func TestCompensationReconcilesCommitOutcome(t *testing.T) {
	unknown := errors.New("connection interrupted during commit")
	for _, tt := range []struct {
		name                                 string
		err                                  error
		created, exists, lookupFails, cancel bool
		wantDelete, wantLookup               bool
	}{
		{name: "committed", created: true},
		{name: "duplicate", wantDelete: true},
		{name: "known rollback", err: &works.MediaNotCommittedError{Err: works.ErrNotFound}, wantDelete: true},
		{name: "commit succeeded but connection lost", err: unknown, exists: true, wantLookup: true},
		{name: "commit not present", err: unknown, wantDelete: true, wantLookup: true},
		{name: "lookup failed retains object", err: unknown, lookupFails: true, wantLookup: true},
		{name: "canceled request uses independent lookup", err: context.Canceled, cancel: true, exists: true, wantLookup: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			objects := &objectFake{}
			looked := false
			var log bytes.Buffer
			repo := repositoryFake{register: func(_ context.Context, in works.MediaInput) (works.MediaRegistration, error) {
				if in.Width != 2 || in.Height != 3 || len(in.SHA256) != 64 || !strings.HasSuffix(in.StorageKey, ".png") {
					t.Fatal("image metadata was not computed from bytes")
				}
				if tt.cancel {
					cancel()
				}
				return works.MediaRegistration{Created: tt.created, Asset: works.ManagedMedia{PublicMedia: works.PublicMedia{StorageKey: "existing-object"}}}, tt.err
			}, lookup: func(check context.Context, key string) (bool, error) {
				looked = true
				if check.Err() != nil {
					t.Fatal("reconciliation inherited canceled context")
				}
				if _, ok := check.Deadline(); !ok {
					t.Fatal("reconciliation has no timeout")
				}
				if tt.lookupFails {
					return false, errors.New("lookup unavailable")
				}
				return tt.exists, nil
			}}
			service := NewService(repo, objects, nil, slog.New(slog.NewJSONHandler(&log, nil)))
			_, err := service.Upload(ctx, bytes.NewReader(pngImage(t)), UploadOptions{WorkID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", Role: "cover", SafetyLevel: "safe"})
			if !errors.Is(err, tt.err) || looked != tt.wantLookup || (objects.deletedKey != "") != tt.wantDelete {
				t.Fatalf("compensation: got err=%v lookup=%t deleted=%q, want err=%v lookup=%t delete=%t", err, looked, objects.deletedKey, tt.err, tt.wantLookup, tt.wantDelete)
			}
			if tt.wantDelete && (objects.deletedKey != objects.putKey || objects.deletedKey == "existing-object") {
				t.Fatal("compensation targeted the preexisting object")
			}
			if tt.wantLookup && !tt.wantDelete && !strings.Contains(log.String(), "storage_key") {
				t.Fatal("retained uncertain object lacks a storage-key warning")
			}
		})
	}
}

func TestSourceTombstoneSkipsNetwork(t *testing.T) {
	fetched := false
	objects := &objectFake{}
	service := NewService(repositoryFake{sourceExists: true}, objects, fetchFunc(func(context.Context, string) ([]byte, error) { fetched = true; return nil, nil }), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	result, err := service.Import(t.Context(), "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", Candidate{URL: "https://example.test/image", Role: "cover", SafetyLevel: "unrated"})
	if err != nil || result.Created || fetched || objects.putKey != "" {
		t.Fatal("existing source/tombstone was downloaded or uploaded again")
	}
}

func TestServiceUnavailableAndDelegates(t *testing.T) {
	const workID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	service := NewService(repositoryFake{}, nil, nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if _, err := service.Upload(t.Context(), bytes.NewReader(pngImage(t)), UploadOptions{WorkID: workID, Role: "cover", SafetyLevel: "safe"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Upload without object store: got %v, want %v", err, ErrUnavailable)
	}
	if _, err := service.Import(t.Context(), workID, Candidate{URL: "https://example.test/image.png", Role: "cover", SafetyLevel: "safe"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Import without object store: got %v, want %v", err, ErrUnavailable)
	}
	if _, err := service.Update(t.Context(), workID, works.MediaUpdate{}); err != nil {
		t.Fatalf("Update without object store: got %v, want nil", err)
	}
	if err := service.Delete(t.Context(), workID); err != nil {
		t.Fatalf("Delete without object store: got %v, want nil", err)
	}
}

func TestServiceImportAndUploadEdgeCases(t *testing.T) {
	const workID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	fetchTimeoutErr := errors.New("media download timed out")
	putFailErr := errors.New("s3 unavailable")
	cleanupErr := errors.New("delete failed")

	for _, tt := range []struct {
		name       string
		imported   bool
		cancelCtx  bool
		fetchErr   error
		putErr     error
		deleteErr  error
		role       string
		body       []byte
		wantErr    error
		wantDelete bool
		wantLog    bool
	}{
		{name: "import success", imported: true, role: "cover", body: pngImage(t)},
		{name: "import fetch timeout preserves non-context error", imported: true, role: "cover", fetchErr: fetchTimeoutErr, wantErr: fetchTimeoutErr},
		{name: "upload canceled context", cancelCtx: true, role: "cover", body: pngImage(t), wantErr: context.Canceled},
		{name: "upload invalid image", role: "cover", body: []byte("not-an-image"), wantErr: ErrInvalidImage},
		{name: "upload invalid role", role: "avatar", body: pngImage(t), wantErr: works.ErrInvalidMedia},
		{name: "put failure triggers cleanup and logs cleanup error", role: "cover", body: pngImage(t), putErr: putFailErr, deleteErr: cleanupErr, wantErr: putFailErr, wantDelete: true, wantLog: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelCtx {
				cancel()
			}
			var logBuf bytes.Buffer
			objects := &objectFake{putErr: tt.putErr, deleteErr: tt.deleteErr}
			repo := repositoryFake{register: func(_ context.Context, in works.MediaInput) (works.MediaRegistration, error) {
				return works.MediaRegistration{Created: true, Asset: works.ManagedMedia{PublicMedia: works.PublicMedia{StorageKey: in.StorageKey}}}, nil
			}}
			fetcher := fetchFunc(func(context.Context, string) ([]byte, error) { return tt.body, tt.fetchErr })
			service := NewService(repo, objects, fetcher, slog.New(slog.NewJSONHandler(&logBuf, nil)))

			var err error
			if tt.imported {
				_, err = service.Import(ctx, workID, Candidate{URL: "https://example.test/cover.png", Role: tt.role, SafetyLevel: "safe", Source: "vndb"})
			} else {
				_, err = service.Upload(ctx, bytes.NewReader(tt.body), UploadOptions{WorkID: workID, Role: tt.role, SafetyLevel: "safe"})
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error: got %v, want %v", err, tt.wantErr)
			}
			if (objects.deletedKey != "") != tt.wantDelete {
				t.Fatalf("deletedKey: got %q, wantDelete=%t", objects.deletedKey, tt.wantDelete)
			}
			if tt.wantLog && !strings.Contains(logBuf.String(), "storage_key") {
				t.Fatalf("cleanup warning log: got %q, want storage_key", logBuf.String())
			}
		})
	}
}
