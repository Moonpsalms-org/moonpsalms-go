package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

// Repository owns all media transactions. MediaNotCommittedError confirms that
// compensation is safe; every other write error requires reconciliation first.
// Implementations must support concurrent calls and honor context cancellation.
type Repository interface {
	RegisterImportedMedia(context.Context, works.MediaInput) (works.MediaRegistration, error)
	RegisterUploadedMedia(context.Context, works.MediaInput) (works.MediaRegistration, error)
	MediaSourceExists(context.Context, string, string) (bool, error)
	MediaStorageKeyExists(context.Context, string) (bool, error)
	UpdateMedia(context.Context, string, works.MediaUpdate) (works.ManagedMedia, error)
	DeleteMedia(context.Context, string) error
}

// ObjectStore operations must honor the supplied context and support concurrent calls.
type ObjectStore interface {
	Put(context.Context, string, []byte, string) error
	Delete(context.Context, string) error
}

// SourceFetcher returns bounded response bytes and honors context cancellation.
// Implementations used by a shared Service must support concurrent calls.
type SourceFetcher interface {
	Fetch(context.Context, string) ([]byte, error)
}
type Candidate struct {
	URL, Role, SafetyLevel, Source string
	SortOrder                      int32
}
type UploadOptions struct {
	WorkID, Role, SafetyLevel string
	SetAsCover                bool
}
type Service struct {
	repo    Repository
	objects ObjectStore
	fetcher SourceFetcher
	logger  *slog.Logger
}

// NewService borrows dependencies. A nil ObjectStore disables uploads/imports;
// metadata updates and soft deletion remain available without S3 configuration.
func NewService(repo Repository, objects ObjectStore, fetcher SourceFetcher, logger *slog.Logger) *Service {
	return &Service{repo: repo, objects: objects, fetcher: fetcher, logger: logger}
}

// Upload reads at most 15 MiB plus one sentinel byte. The caller must unblock a
// blocking reader on cancellation, as net/http request bodies do.
func (s *Service) Upload(ctx context.Context, reader io.Reader, o UploadOptions) (works.ManagedMedia, error) {
	if s.objects == nil {
		return works.ManagedMedia{}, ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return works.ManagedMedia{}, err
	}
	body, err := io.ReadAll(io.LimitReader(reader, MaxImageBytes+1))
	if err != nil {
		return works.ManagedMedia{}, err
	}
	result, err := s.store(ctx, body, works.MediaInput{WorkID: o.WorkID, Role: o.Role, SafetyLevel: o.SafetyLevel, SetAsCover: o.SetAsCover}, false)
	return result.Asset, err
}

func (s *Service) Import(ctx context.Context, workID string, c Candidate) (works.MediaRegistration, error) {
	if s.objects == nil {
		return works.MediaRegistration{}, ErrUnavailable
	}
	exists, err := s.repo.MediaSourceExists(ctx, workID, c.URL)
	if err != nil || exists {
		return works.MediaRegistration{}, err
	}
	body, err := s.fetcher.Fetch(ctx, c.URL)
	if err != nil {
		return works.MediaRegistration{}, err
	}
	return s.store(ctx, body, works.MediaInput{WorkID: workID, Role: c.Role, SafetyLevel: c.SafetyLevel, SourceURL: c.URL, SourceProvider: c.Source, SortOrder: c.SortOrder}, true)
}

func (s *Service) store(ctx context.Context, body []byte, in works.MediaInput, imported bool) (works.MediaRegistration, error) {
	if err := ctx.Err(); err != nil {
		return works.MediaRegistration{}, err
	}
	contentType, ext, w, h, err := imageInfo(body)
	if err != nil {
		return works.MediaRegistration{}, err
	}
	if err := ctx.Err(); err != nil {
		return works.MediaRegistration{}, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return works.MediaRegistration{}, err
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	in.StorageKey = fmt.Sprintf("works/%s/%x-%x-%x-%x-%x.%s", in.WorkID, id[:4], id[4:6], id[6:8], id[8:10], id[10:], ext)
	hash := sha256.Sum256(body)
	in.SHA256 = hex.EncodeToString(hash[:])
	in.Width, in.Height, in.ContentType, in.SizeBytes = w, h, contentType, int64(len(body))
	if err := works.ValidateMediaInput(in); err != nil {
		return works.MediaRegistration{}, err
	}
	if err := s.objects.Put(ctx, in.StorageKey, body, contentType); err != nil {
		s.cleanup(in.StorageKey)
		return works.MediaRegistration{}, err
	}
	var result works.MediaRegistration
	if imported {
		result, err = s.repo.RegisterImportedMedia(ctx, in)
	} else {
		result, err = s.repo.RegisterUploadedMedia(ctx, in)
	}
	if err == nil {
		if !result.Created {
			s.cleanup(in.StorageKey)
		}
		return result, nil
	}
	var definite *works.MediaNotCommittedError
	if errors.As(err, &definite) {
		s.cleanup(in.StorageKey)
		return works.MediaRegistration{}, err
	}
	checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	exists, checkErr := s.repo.MediaStorageKeyExists(checkCtx, in.StorageKey)
	if checkErr == nil && !exists {
		s.cleanup(in.StorageKey)
	} else {
		s.logger.WarnContext(checkCtx, "media commit uncertain; retaining object", "storage_key", in.StorageKey, "err", checkErr)
	}
	return works.MediaRegistration{}, err
}

func (s *Service) cleanup(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.objects.Delete(ctx, key); err != nil {
		s.logger.WarnContext(ctx, "media object cleanup failed", "storage_key", key, "err", err)
	}
}
func (s *Service) Update(ctx context.Context, id string, patch works.MediaUpdate) (works.ManagedMedia, error) {
	return s.repo.UpdateMedia(ctx, id, patch)
}
func (s *Service) Delete(ctx context.Context, id string) error { return s.repo.DeleteMedia(ctx, id) }
