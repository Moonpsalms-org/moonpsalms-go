package works

import (
	"context"
	"errors"
	"strings"

	"github.com/sayafx/moonpsalms-go/internal/store"
)

// AutoPublishResult reports an import-only publication attempt. Not-ready work
// retains its draft releases because their temporary promotion is rolled back.
type AutoPublishResult struct {
	Status  string
	Missing []string
}

// publicationMissing has a fixed order, shared by manual and import publication.
func publicationMissing(work store.Work, cover bool, releases, mirrors int64) []string {
	missing := []string{}
	if strings.TrimSpace(work.Title) == "" {
		missing = append(missing, "title")
	}
	if work.Channel != "galgame" && work.Channel != "rpg" {
		missing = append(missing, "channel")
	}
	if work.ContentRating != "sfw" && work.ContentRating != "nsfw" {
		missing = append(missing, "content_rating")
	}
	if !cover {
		missing = append(missing, "cover")
	}
	if releases == 0 {
		missing = append(missing, "published_release")
	}
	if mirrors == 0 {
		missing = append(missing, "active_mirror")
	}
	return missing
}

// publishLockedWork requires the caller's parent FOR UPDATE lock and never
// opens a transaction. All eligibility checks and the transition share it.
func publishLockedWork(ctx context.Context, q *store.Queries, work store.Work) (store.Work, error) {
	cover := false
	if work.CoverMediaID.Valid {
		var err error
		cover, err = q.HasValidCover(ctx, store.HasValidCoverParams{WorkID: work.ID, ID: work.CoverMediaID.Int64})
		if err != nil {
			return store.Work{}, err
		}
	}
	releases, err := q.CountPublishedReleases(ctx, work.ID)
	if err != nil {
		return store.Work{}, err
	}
	mirrors, err := q.CountActivePublicMirrors(ctx, work.ID)
	if err != nil {
		return store.Work{}, err
	}
	if missing := publicationMissing(work, cover, releases, mirrors); len(missing) > 0 {
		return store.Work{}, &PublishRequirementsError{Missing: missing}
	}
	if work.PublicationState == "published" {
		return work, nil
	}
	return q.PublishWork(ctx, work.ID)
}

// PublishWork checks every publication prerequisite under the parent lock.
// Repeated publication revalidates integrity and preserves an unchanged work's
// timestamps. Its AdminWork response is assembled before releasing the lock.
func (s *Service) PublishWork(ctx context.Context, raw string) (AdminWork, error) {
	id, err := adminID(raw)
	if err != nil {
		return AdminWork{}, err
	}
	var result AdminWork
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, id)
		if err != nil {
			return err
		}
		work, err = publishLockedWork(ctx, q, work)
		if err != nil {
			return err
		}
		result, err = loadAdminWork(ctx, q, work)
		return err
	})
	return result, adminError(err)
}

// TakeDownWork hides a work without clearing its first publication time or
// changing children. Repeated takedowns preserve timestamps.
func (s *Service) TakeDownWork(ctx context.Context, raw string) (AdminWork, error) {
	id, err := adminID(raw)
	if err != nil {
		return AdminWork{}, err
	}
	var result AdminWork
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, id)
		if err != nil {
			return err
		}
		if work.PublicationState != "taken_down" {
			work, err = q.TakeDownWork(ctx, id)
			if err != nil {
				return err
			}
		}
		result, err = loadAdminWork(ctx, q, work)
		return err
	})
	return result, adminError(err)
}

// AutoPublishImportedWork publishes a ready draft in one transaction, including
// eligible draft releases. It never republishes taken-down works or releases.
// Not-ready attempts return nil error only after rolling back all promotions.
func (s *Service) AutoPublishImportedWork(ctx context.Context, raw string) (AutoPublishResult, error) {
	id, err := adminID(raw)
	if err != nil {
		return AutoPublishResult{}, err
	}
	notReady := errors.New("auto-publication requirements not met")
	var result AutoPublishResult
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, id)
		if err != nil {
			return err
		}
		switch work.PublicationState {
		case "published":
			result.Status = "already_published"
			return nil
		case "taken_down":
			result.Status = "skipped_taken_down"
			return nil
		}
		if err := q.PublishEligibleDraftReleases(ctx, id); err != nil {
			return err
		}
		if _, err := publishLockedWork(ctx, q, work); err != nil {
			var requirements *PublishRequirementsError
			if errors.As(err, &requirements) {
				result = AutoPublishResult{Status: "not_ready", Missing: requirements.Missing}
				return notReady
			}
			return err
		}
		result.Status = "published"
		return nil
	})
	if errors.Is(err, notReady) {
		return result, nil
	}
	if err != nil {
		return AutoPublishResult{}, adminError(err)
	}
	return result, nil
}
