package works

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

type MediaInput struct {
	WorkID, Role, StorageKey, ContentType, SHA256, SafetyLevel, SourceURL, SourceProvider string
	SizeBytes                                                                             int64
	Width, Height, SortOrder                                                              int32
	SetAsCover                                                                            bool
}
type ManagedMedia struct {
	PublicMedia
	WorkID, Role         string
	SizeBytes            int64
	SortOrder            int32
	CreatedAt, UpdatedAt time.Time
}
type MediaRegistration struct {
	Asset   ManagedMedia
	Created bool
}
type MediaUpdate struct {
	SafetyLevel *string
	SortOrder   *int32
	SetAsCover  bool
}

func mediaID(raw string) (int64, error) {
	if raw == "" || raw[0] < '1' || raw[0] > '9' {
		return 0, ErrInvalidMedia
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, ErrInvalidMedia
		}
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, ErrInvalidMedia
	}
	return id, nil
}

func formatID(id int64) string { return strconv.FormatInt(id, 10) }

func optionalID(id pgtype.Int8) *string {
	if !id.Valid {
		return nil
	}
	value := formatID(id.Int64)
	return &value
}
func ValidMediaRole(role string) bool {
	return slices.Contains([]string{"cover", "banner", "screenshot", "body"}, role)
}
func ValidMediaSafety(level string) bool {
	return slices.Contains([]string{"safe", "suggestive", "explicit", "unrated"}, level)
}

// ValidateMediaInput checks metadata before an object upload or database write.
func ValidateMediaInput(in MediaInput) error {
	if _, err := mediaID(in.WorkID); err != nil {
		return err
	}
	hash, err := hex.DecodeString(in.SHA256)
	if !ValidMediaRole(in.Role) || !ValidMediaSafety(in.SafetyLevel) || in.StorageKey == "" || in.SizeBytes <= 0 || in.SizeBytes > 15<<20 || in.Width <= 0 || in.Height <= 0 || in.Width > 10000 || in.Height > 10000 || int64(in.Width)*int64(in.Height) > 40_000_000 || err != nil || len(hash) != 32 || !slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, in.ContentType) || (in.SetAsCover && in.Role != "cover") {
		return ErrInvalidMedia
	}
	return nil
}

func managedMedia(row store.MediaAsset) ManagedMedia {
	return ManagedMedia{PublicMedia: publicMedia(row), WorkID: formatID(row.WorkID), Role: row.Role, SizeBytes: row.SizeBytes, SortOrder: row.SortOrder, CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time}
}

// RegisterImportedMedia preserves source tombstones and binds an unlocked,
// missing/deleted cover. Created=false means the caller owns a redundant upload.
func (s *Service) RegisterImportedMedia(ctx context.Context, in MediaInput) (MediaRegistration, error) {
	return s.registerMedia(ctx, in, true)
}

// RegisterUploadedMedia records a manual upload and optionally locks its cover binding.
func (s *Service) RegisterUploadedMedia(ctx context.Context, in MediaInput) (MediaRegistration, error) {
	return s.registerMedia(ctx, in, false)
}

func (s *Service) registerMedia(ctx context.Context, in MediaInput, imported bool) (MediaRegistration, error) {
	if err := ValidateMediaInput(in); err != nil {
		return MediaRegistration{}, &MediaNotCommittedError{Err: err}
	}
	if imported && in.SourceURL == "" {
		return MediaRegistration{}, &MediaNotCommittedError{Err: ErrInvalidMedia}
	}
	id, _ := mediaID(in.WorkID)
	var result MediaRegistration
	prepared := false
	err := store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if imported {
			prior, err := q.FindMediaSource(ctx, store.FindMediaSourceParams{WorkID: id, SourceUrl: text(in.SourceURL)})
			if err == nil {
				result.Asset = managedMedia(prior)
				prepared = true
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		origin := "manual"
		var sourceURL, provider pgtype.Text
		if imported {
			origin = "import"
			sourceURL = text(in.SourceURL)
			provider = text(in.SourceProvider)
		}
		row, err := q.InsertMedia(ctx, store.InsertMediaParams{WorkID: id, Role: in.Role, StorageKey: in.StorageKey, ContentType: in.ContentType, SizeBytes: in.SizeBytes, Width: pgtype.Int4{Int32: in.Width, Valid: true}, Height: pgtype.Int4{Int32: in.Height, Valid: true}, Sha256: text(in.SHA256), SafetyLevel: in.SafetyLevel, Origin: origin, SourceUrl: sourceURL, SourceProvider: provider, SortOrder: in.SortOrder})
		if err != nil {
			return err
		}
		bind := !imported && in.SetAsCover
		if imported && in.Role == "cover" && !IsLocked(work.LockedFields, WorkFieldCoverMediaID) {
			valid := false
			if work.CoverMediaID.Valid {
				valid, err = q.HasValidCover(ctx, store.HasValidCoverParams{WorkID: id, ID: work.CoverMediaID.Int64})
				if err != nil {
					return err
				}
			}
			bind = !valid
		}
		if bind {
			if err := q.BindWorkCover(ctx, store.BindWorkCoverParams{WorkID: id, CoverID: pgtype.Int8{Int64: row.ID, Valid: true}, LockCover: !imported}); err != nil {
				return err
			}
		}
		if in.Role != "body" {
			if err := q.TouchMediaWork(ctx, id); err != nil {
				return err
			}
		}
		result = MediaRegistration{Asset: managedMedia(row), Created: true}
		prepared = true
		return nil
	})
	if err != nil {
		var postgres *pgconn.PgError
		if errors.As(err, &postgres) && postgres.Code == "23505" {
			err = fmt.Errorf("%w: media identity", ErrConflict)
		}
		if !prepared || errors.Is(err, pgx.ErrTxCommitRollback) {
			err = &MediaNotCommittedError{Err: err}
		}
		return MediaRegistration{}, err
	}
	return result, nil
}

// MediaSourceExists includes soft-deleted tombstones and permits import to skip
// network access. Registration repeats the check under the parent row lock.
func (s *Service) MediaSourceExists(ctx context.Context, workID, source string) (bool, error) {
	id, err := mediaID(workID)
	if err != nil {
		return false, err
	}
	_, err = store.New(s.pool).FindMediaSource(ctx, store.FindMediaSourceParams{WorkID: id, SourceUrl: text(source)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// MediaStorageKeyExists reconciles a possibly committed registration without
// depending on the canceled original request context. Tombstones also count.
func (s *Service) MediaStorageKeyExists(ctx context.Context, key string) (bool, error) {
	return store.New(s.pool).MediaStorageKeyExists(ctx, key)
}

// UpdateMedia locks the parent work before re-reading and modifying the asset.
// No-op updates preserve both media and work timestamps; body-only changes do
// not advance the work unless that asset is its current cover.
func (s *Service) UpdateMedia(ctx context.Context, raw string, update MediaUpdate) (ManagedMedia, error) {
	id, err := mediaID(raw)
	if err != nil {
		return ManagedMedia{}, err
	}
	if update.SafetyLevel != nil && !ValidMediaSafety(*update.SafetyLevel) {
		return ManagedMedia{}, ErrInvalidMedia
	}
	locator, err := store.New(s.pool).GetManagedMedia(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ManagedMedia{}, ErrNotFound
	}
	if err != nil {
		return ManagedMedia{}, err
	}
	var result ManagedMedia
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, locator.WorkID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		row, err := q.GetManagedMedia(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if update.SetAsCover && row.Role != "cover" {
			return ErrInvalidMedia
		}
		safety, order := row.SafetyLevel, row.SortOrder
		if update.SafetyLevel != nil {
			safety = *update.SafetyLevel
		}
		if update.SortOrder != nil {
			order = *update.SortOrder
		}
		changed := safety != row.SafetyLevel || order != row.SortOrder
		if changed {
			row, err = q.UpdateManagedMedia(ctx, store.UpdateManagedMediaParams{ID: id, SafetyLevel: safety, SortOrder: order})
			if err != nil {
				return err
			}
		}
		if update.SetAsCover {
			if err := q.BindWorkCover(ctx, store.BindWorkCoverParams{WorkID: work.ID, CoverID: pgtype.Int8{Int64: id, Valid: true}, LockCover: true}); err != nil {
				return err
			}
		}
		if changed && (row.Role != "body" || (work.CoverMediaID.Valid && work.CoverMediaID.Int64 == id)) {
			if err := q.TouchMediaWork(ctx, work.ID); err != nil {
				return err
			}
		}
		result = managedMedia(row)
		return nil
	})
	return result, err
}

// DeleteMedia soft-deletes an asset while retaining its object and source
// tombstone. Published covers cannot be deleted; other current covers are cleared.
func (s *Service) DeleteMedia(ctx context.Context, raw string) error {
	id, err := mediaID(raw)
	if err != nil {
		return err
	}
	locator, err := store.New(s.pool).GetManagedMedia(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, locator.WorkID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		row, err := q.GetManagedMedia(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if work.CoverMediaID.Valid && work.CoverMediaID.Int64 == id {
			if work.PublicationState == "published" {
				return &PublishRequirementsError{Missing: []string{"cover"}}
			}
			if err := q.BindWorkCover(ctx, store.BindWorkCoverParams{WorkID: work.ID}); err != nil {
				return err
			}
		}
		if err := q.SoftDeleteMedia(ctx, id); err != nil {
			return err
		}
		if row.Role != "body" || (work.CoverMediaID.Valid && work.CoverMediaID.Int64 == id) {
			return q.TouchMediaWork(ctx, work.ID)
		}
		return nil
	})
}
