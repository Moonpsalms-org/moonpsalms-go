package works

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

// CreateWork inserts a manual draft. An omitted slug uses a random eight-character
// Base36 code with bounded collision retries; explicit slugs are tried once.
func (s *Service) CreateWork(ctx context.Context, in WorkInput) (AdminWork, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Slug = strings.TrimSpace(in.Slug)
	automatic := in.Slug == ""
	if automatic {
		var err error
		in.Slug, err = randomSlug()
		if err != nil {
			return AdminWork{}, err
		}
	}
	in.OfficialLinks = slices.Clone(in.OfficialLinks)
	for i := range in.OfficialLinks {
		if in.OfficialLinks[i].Origin == "" {
			in.OfficialLinks[i].Origin = "manual"
		}
	}
	if err := validateWork(in); err != nil {
		return AdminWork{}, err
	}

	encoded := make([][]byte, 4)
	for i, value := range []any{array(in.Titles), array(in.Intros), array(in.Companies), array(in.OfficialLinks)} {
		var err error
		encoded[i], err = json.Marshal(value)
		if err != nil {
			return AdminWork{}, err
		}
	}
	for attempt := range slugAttempts {
		if err := ctx.Err(); err != nil {
			return AdminWork{}, err
		}
		if automatic && attempt > 0 {
			var err error
			in.Slug, err = randomSlug()
			if err != nil {
				return AdminWork{}, err
			}
		}
		var result AdminWork
		err := store.WithTx(ctx, s.pool, func(q *store.Queries) error {
			row, err := q.CreateAdminWork(ctx, store.CreateAdminWorkParams{Slug: in.Slug,
				Channel:       in.Channel,
				Title:         in.Title,
				Titles:        encoded[0],
				Aliases:       array(in.Aliases),
				Intros:        encoded[1],
				ReleaseDate:   normalizedText(in.ReleaseDate),
				Companies:     encoded[2],
				OfficialLinks: encoded[3],
				ContentRating: in.ContentRating})
			if err != nil {
				return markSlugCollision(err)
			}
			result, err = adminWork(row)
			return err
		})
		var collision *slugCollisionError
		if automatic && errors.As(err, &collision) {
			continue
		}
		return result, adminError(err)
	}
	if err := ctx.Err(); err != nil {
		return AdminWork{}, err
	}
	return AdminWork{}, fmt.Errorf("%w: automatic slug generation exhausted after %d attempts", ErrConflict, slugAttempts)
}

// UpdateWork applies normalized actual changes under the parent lock. Import
// fields lock only when changed; unlock conflicts and invalid covers roll back.
func (s *Service) UpdateWork(ctx context.Context, raw string, p WorkPatch) (AdminWork, error) {
	id, err := adminID(raw)
	if err != nil {
		return AdminWork{}, err
	}
	var result AdminWork
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		row, err := q.LockMediaWork(ctx, id)
		if err != nil {
			return err
		}
		c := newChanges(row.LockedFields)
		patchString(c, "slug", p.Slug, &row.Slug)
		patchString(c, "channel", p.Channel, &row.Channel)
		patchString(c, "title", p.Title, &row.Title)
		patchString(c, "content_rating", p.ContentRating, &row.ContentRating)
		patchJSON(c, "titles", p.Titles, &row.Titles)
		patchJSON(c, "intros", p.Intros, &row.Intros)
		patchJSON(c, "companies", p.Companies, &row.Companies)
		if p.OfficialLinks.Valid {
			p.OfficialLinks.Value = slices.Clone(p.OfficialLinks.Value)
			for i := range p.OfficialLinks.Value {
				if p.OfficialLinks.Value[i].Origin == "" {
					p.OfficialLinks.Value[i].Origin = "manual"
				}
			}
		}
		patchJSON(c, "official_links", p.OfficialLinks, &row.OfficialLinks)
		patchSlice(c, "aliases", p.Aliases, &row.Aliases)
		patchText(c, "release_date", p.ReleaseDate, &row.ReleaseDate)
		if p.CoverMediaID.Set {
			next := pgtype.Int8{}
			if p.CoverMediaID.Valid {
				var coverID int64
				coverID, err = adminID(p.CoverMediaID.Value)
				if err != nil {
					return invalid("cover_media_id", "must be a positive integer")
				}
				next = pgtype.Int8{Int64: coverID, Valid: true}
			}
			if next != row.CoverMediaID {
				row.CoverMediaID = next
				c.changed[WorkFieldCoverMediaID] = true
			}
		}
		var changed bool
		row.LockedFields, changed, err = c.finish(WorkLockKeys(), p.UnlockFields)
		if err != nil {
			return err
		}
		view, err := adminWork(row)
		if err != nil {
			return err
		}
		if err = validateWork(WorkInput{Slug: row.Slug,
			Channel:       row.Channel,
			Title:         row.Title,
			ContentRating: row.ContentRating,
			Companies:     view.Companies,
			OfficialLinks: view.OfficialLinks}); err != nil {
			return err
		}
		if p.CoverMediaID.Set {
			valid := false
			if row.CoverMediaID.Valid {
				valid, err = q.HasValidCover(ctx, store.HasValidCoverParams{WorkID: id,
					ID: row.CoverMediaID.Int64})
				if err != nil {
					return err
				}
			}
			if !valid {
				if row.PublicationState == "published" {
					return &PublishRequirementsError{Missing: []string{"cover"}}
				}
				if row.CoverMediaID.Valid {
					return invalid("cover_media_id", "media must belong to this work and be visible")
				}
			}
		}
		if !changed {
			result, err = loadAdminWork(ctx, q, row)
			return err
		}
		row, err = q.UpdateAdminWork(ctx, store.UpdateAdminWorkParams{ID: id,
			Slug:            row.Slug,
			Channel:         row.Channel,
			Title:           row.Title,
			Titles:          row.Titles,
			Aliases:         row.Aliases,
			Intros:          row.Intros,
			ReleaseDate:     row.ReleaseDate,
			Companies:       row.Companies,
			OfficialLinks:   row.OfficialLinks,
			ContentRating:   row.ContentRating,
			CoverMediaID:    row.CoverMediaID,
			LockedFields:    row.LockedFields,
			FieldProvenance: row.FieldProvenance})
		if err != nil {
			return err
		}
		result, err = loadAdminWork(ctx, q, row)
		return err
	})
	if err != nil {
		return AdminWork{}, adminError(err)
	}
	return result, nil
}

// DeleteWork retains previously published aggregates as tombstones. Never-public
// drafts are deleted atomically with references; objects are removed only after a
// confirmed commit, using an independent bounded context for each key.
func (s *Service) DeleteWork(ctx context.Context, raw string) error {
	id, err := adminID(raw)
	if err != nil {
		return err
	}
	var keys []string
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		row, err := q.LockMediaWork(ctx, id)
		if err != nil {
			return err
		}
		if row.PublishedAt.Valid {
			return q.SoftDeleteWork(ctx, id)
		}
		keys, err = q.AllWorkMediaKeys(ctx, id)
		if err != nil {
			return err
		}
		if err = q.BindWorkCover(ctx, store.BindWorkCoverParams{WorkID: id}); err != nil {
			return err
		}
		if err = q.DeleteWorkExternalRefs(ctx, id); err != nil {
			return err
		}
		return q.HardDeleteWork(ctx, id)
	})
	if err != nil {
		return adminError(err)
	}
	for _, key := range keys {
		if s.objects == nil {
			s.logger.Warn("object cleanup unavailable", "storage_key", key)
			continue
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = s.objects.Delete(cleanup, key)
		cancel()
		if err != nil {
			s.logger.Warn("deleted draft object cleanup failed", "storage_key", key, "err", fmt.Errorf("delete object: %w", err))
		}
	}
	return nil
}
