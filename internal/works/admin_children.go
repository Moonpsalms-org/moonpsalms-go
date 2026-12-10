package works

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

func (s *Service) withRelease(ctx context.Context, raw string, fn func(*store.Queries, store.Work, store.ResourceRelease) error) error {
	id, err := adminID(raw)
	if err != nil {
		return err
	}
	locator, err := store.New(s.pool).GetAdminRelease(ctx, id)
	if err != nil {
		return adminError(err)
	}
	return adminError(store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, locator.WorkID)
		if err != nil {
			return err
		}
		row, err := q.GetAdminRelease(ctx, id)
		if err != nil {
			return err
		}
		return fn(q, work, row)
	}))
}
func (s *Service) withMirror(ctx context.Context, raw string, fn func(*store.Queries, store.Work, store.ResourceRelease, store.DownloadMirror) error) error {
	id, err := adminID(raw)
	if err != nil {
		return err
	}
	locator, err := store.New(s.pool).LocateMirrorWork(ctx, id)
	if err != nil {
		return adminError(err)
	}
	return adminError(store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		work, err := q.LockMediaWork(ctx, locator.WorkID)
		if err != nil {
			return err
		}
		release, err := q.GetAdminRelease(ctx, locator.ReleaseID)
		if err != nil {
			return err
		}
		row, err := q.GetAdminMirror(ctx, id)
		if err != nil {
			return err
		}
		return fn(q, work, release, row)
	}))
}
func guardActiveMirrors(ctx context.Context, q *store.Queries, work store.Work) error {
	if work.PublicationState != "published" {
		return nil
	}
	count, err := q.CountActivePublicMirrors(ctx, work.ID)
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrLastActiveMirror
	}
	return nil
}
func releaseInput(row store.ResourceRelease) ReleaseInput {
	return ReleaseInput{DisplayGroup: row.DisplayGroup,
		ResourceRole:       row.ResourceRole,
		Title:              row.Title,
		LocalizationType:   row.LocalizationType,
		Languages:          row.Languages,
		Platform:           row.Platform,
		GameVersion:        optionalValue(row.GameVersion.String, row.GameVersion.Valid),
		LocalizationGroups: row.LocalizationGroups,
		EditionTags:        row.EditionTags,
		Censorship:         row.Censorship,
		Notes:              optionalValue(row.Notes.String, row.Notes.Valid),
		SortOrder:          row.SortOrder}
}
func mirrorInput(row store.DownloadMirror) (MirrorInput, error) {
	in := MirrorInput{Provider: row.Provider,
		AvailabilityState: row.AvailabilityState,
		URL:               optionalValue(row.Url.String, row.Url.Valid),
		ExtractCode:       optionalValue(row.ExtractCode.String, row.ExtractCode.Valid),
		ExtractPassword:   optionalValue(row.ExtractPassword.String, row.ExtractPassword.Valid),
		Note:              optionalValue(row.Note.String, row.Note.Valid),
		FileSizeBytes:     optionalValue(row.FileSizeBytes.Int64, row.FileSizeBytes.Valid),
		IsRecommended:     row.IsRecommended,
		SortOrder:         row.SortOrder}
	err := json.Unmarshal(row.Files, &in.Files)
	return in, err
}
func releaseView(ctx context.Context, q *store.Queries, row store.ResourceRelease) (AdminRelease, error) {
	result := adminRelease(row)
	mirrors, err := q.ListAdminMirrors(ctx, row.WorkID)
	if err != nil {
		return result, err
	}
	for _, m := range mirrors {
		if m.ReleaseID == row.ID {
			v, err := adminMirror(m)
			if err != nil {
				return result, err
			}
			result.Mirrors = append(result.Mirrors, v)
		}
	}
	return result, nil
}

// CreateRelease adds a manual draft beneath a locked non-deleted work.
func (s *Service) CreateRelease(ctx context.Context, raw string, in ReleaseInput) (AdminRelease, error) {
	id, err := adminID(raw)
	if err != nil {
		return AdminRelease{}, err
	}
	in.Title = strings.TrimSpace(in.Title)
	if err = validateRelease(in); err != nil {
		return AdminRelease{}, err
	}
	var result AdminRelease
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		if _, err := q.LockMediaWork(ctx, id); err != nil {
			return err
		}
		row, err := q.CreateAdminRelease(ctx, store.CreateAdminReleaseParams{WorkID: id,
			DisplayGroup:       in.DisplayGroup,
			ResourceRole:       in.ResourceRole,
			Title:              in.Title,
			LocalizationType:   in.LocalizationType,
			Languages:          array(in.Languages),
			Platform:           in.Platform,
			GameVersion:        normalizedText(in.GameVersion),
			LocalizationGroups: array(in.LocalizationGroups),
			EditionTags:        array(in.EditionTags),
			Censorship:         in.Censorship,
			Notes:              normalizedText(in.Notes),
			SortOrder:          in.SortOrder})
		if err != nil {
			return err
		}
		result = adminRelease(row)
		return q.TouchMediaWork(ctx, id)
	})
	return result, adminError(err)
}

// UpdateRelease locks the aggregate root and rejects changes that hide its last
// active public download. Actual child or lock changes advance the parent time.
func (s *Service) UpdateRelease(ctx context.Context, raw string, p ReleasePatch) (AdminRelease, error) {
	var result AdminRelease
	err := s.withRelease(ctx, raw, func(q *store.Queries, work store.Work, row store.ResourceRelease) error {
		oldState := row.PublicationState
		c := newChanges(row.LockedFields)
		patchString(c, "display_group", p.DisplayGroup, &row.DisplayGroup)
		patchString(c, "resource_role", p.ResourceRole, &row.ResourceRole)
		patchString(c, "title", p.Title, &row.Title)
		patchString(c, "localization_type", p.LocalizationType, &row.LocalizationType)
		patchString(c, "platform", p.Platform, &row.Platform)
		patchString(c, "censorship", p.Censorship, &row.Censorship)
		patchString(c, "publication_state", p.PublicationState, &row.PublicationState)
		patchText(c, "game_version", p.GameVersion, &row.GameVersion)
		patchText(c, "notes", p.Notes, &row.Notes)
		patchSlice(c, "languages", p.Languages, &row.Languages)
		patchSlice(c, "localization_groups", p.LocalizationGroups, &row.LocalizationGroups)
		patchSlice(c, "edition_tags", p.EditionTags, &row.EditionTags)
		patchValue(c, "sort_order", p.SortOrder, &row.SortOrder)
		var changed bool
		var err error
		row.LockedFields, changed, err = c.finish(ReleaseLockKeys(), p.UnlockFields)
		if err != nil {
			return err
		}
		if err = validateRelease(releaseInput(row)); err != nil {
			return err
		}
		if err = validState(row.PublicationState); err != nil {
			return err
		}
		if changed {
			row, err = q.UpdateAdminRelease(ctx, store.UpdateAdminReleaseParams{ID: row.ID,
				DisplayGroup:       row.DisplayGroup,
				ResourceRole:       row.ResourceRole,
				Title:              row.Title,
				LocalizationType:   row.LocalizationType,
				Languages:          row.Languages,
				Platform:           row.Platform,
				GameVersion:        row.GameVersion,
				LocalizationGroups: row.LocalizationGroups,
				EditionTags:        row.EditionTags,
				Censorship:         row.Censorship,
				Notes:              row.Notes,
				SortOrder:          row.SortOrder,
				PublicationState:   row.PublicationState,
				LockedFields:       row.LockedFields})
			if err != nil {
				return err
			}
			if oldState == "published" && row.PublicationState != "published" {
				if err = guardActiveMirrors(ctx, q, work); err != nil {
					return err
				}
			}
			if err = q.TouchMediaWork(ctx, work.ID); err != nil {
				return err
			}
		}
		result, err = releaseView(ctx, q, row)
		return err
	})
	return result, err
}

// DeleteRelease retains imported or once-published rows as tombstones. Manual
// unpublished rows and their polymorphic references are removed together.
func (s *Service) DeleteRelease(ctx context.Context, raw string) error {
	return s.withRelease(ctx, raw, func(q *store.Queries, work store.Work, row store.ResourceRelease) error {
		var err error
		if row.PublishedAt.Valid || row.ReleaseKey.Valid {
			err = q.SoftDeleteRelease(ctx, row.ID)
		} else {
			err = q.DeleteReleaseExternalRefs(ctx, row.ID)
			if err == nil {
				err = q.HardDeleteRelease(ctx, row.ID)
			}
		}
		if err != nil {
			return err
		}
		if row.PublicationState == "published" {
			if err = guardActiveMirrors(ctx, q, work); err != nil {
				return err
			}
		}
		return q.TouchMediaWork(ctx, work.ID)
	})
}

// CreateMirror validates the complete endpoint pair before adding a manual row.
func (s *Service) CreateMirror(ctx context.Context, raw string, in MirrorInput) (AdminMirror, error) {
	in.Provider = strings.TrimSpace(in.Provider)
	if in.AvailabilityState == "" {
		in.AvailabilityState = "active"
	}
	if err := validateMirror(in); err != nil {
		return AdminMirror{}, err
	}
	files, err := json.Marshal(array(in.Files))
	if err != nil {
		return AdminMirror{}, err
	}
	var result AdminMirror
	err = s.withRelease(ctx, raw, func(q *store.Queries, work store.Work, r store.ResourceRelease) error {
		size := pgtype.Int8{}
		if in.FileSizeBytes != nil {
			size = pgtype.Int8{Int64: *in.FileSizeBytes,
				Valid: true}
		}
		row, err := q.CreateAdminMirror(ctx, store.CreateAdminMirrorParams{ReleaseID: r.ID,
			Provider:          in.Provider,
			Url:               normalizedText(in.URL),
			Files:             files,
			ExtractCode:       normalizedText(in.ExtractCode),
			ExtractPassword:   normalizedText(in.ExtractPassword),
			FileSizeBytes:     size,
			Note:              normalizedText(in.Note),
			IsRecommended:     in.IsRecommended,
			SortOrder:         in.SortOrder,
			AvailabilityState: in.AvailabilityState})
		if err != nil {
			return err
		}
		result, err = adminMirror(row)
		if err != nil {
			return err
		}
		return q.TouchMediaWork(ctx, work.ID)
	})
	return result, err
}

// UpdateMirror merges url/files before validation and writes them in one SQL
// statement. Both use the endpoints lock, including an atomic mode switch.
// Imported mirrors retain their provider/source_key identity, so only manual
// mirrors permit an actual provider change. Same-value inputs remain no-ops.
func (s *Service) UpdateMirror(ctx context.Context, raw string, p MirrorPatch) (AdminMirror, error) {
	var result AdminMirror
	err := s.withMirror(ctx, raw, func(q *store.Queries, work store.Work, r store.ResourceRelease, row store.DownloadMirror) error {
		oldState := row.AvailabilityState
		c := newChanges(row.LockedFields)
		patchString(c, "provider", p.Provider, &row.Provider)
		if row.SourceKey.Valid && c.changed["provider"] {
			return invalid("provider", "imported mirror source identifier cannot be changed")
		}
		patchString(c, "availability_state", p.AvailabilityState, &row.AvailabilityState)
		patchText(c, "endpoints", p.URL, &row.Url)
		patchJSON(c, "endpoints", p.Files, &row.Files)
		patchText(c, "extract_code", p.ExtractCode, &row.ExtractCode)
		patchText(c, "extract_password", p.ExtractPassword, &row.ExtractPassword)
		patchText(c, "note", p.Note, &row.Note)
		patchValue(c, "is_recommended", p.IsRecommended, &row.IsRecommended)
		patchValue(c, "sort_order", p.SortOrder, &row.SortOrder)
		if p.FileSizeBytes.Set {
			next := pgtype.Int8{}
			if p.FileSizeBytes.Valid {
				next = pgtype.Int8{Int64: p.FileSizeBytes.Value,
					Valid: true}
			}
			if row.FileSizeBytes != next {
				row.FileSizeBytes = next
				c.changed["file_size_bytes"] = true
			}
		}
		var changed bool
		var err error
		row.LockedFields, changed, err = c.finish(MirrorLockKeys(), p.UnlockFields)
		if err != nil {
			return err
		}
		in, err := mirrorInput(row)
		if err != nil {
			return err
		}
		if err = validateMirror(in); err != nil {
			return err
		}
		if changed {
			row, err = q.UpdateAdminMirror(ctx, store.UpdateAdminMirrorParams{ID: row.ID,
				Provider:          row.Provider,
				Url:               row.Url,
				Files:             row.Files,
				ExtractCode:       row.ExtractCode,
				ExtractPassword:   row.ExtractPassword,
				FileSizeBytes:     row.FileSizeBytes,
				Note:              row.Note,
				IsRecommended:     row.IsRecommended,
				SortOrder:         row.SortOrder,
				AvailabilityState: row.AvailabilityState,
				LockedFields:      row.LockedFields})
			if err != nil {
				return err
			}
			if oldState == "active" && row.AvailabilityState != "active" && r.PublicationState == "published" {
				if err = guardActiveMirrors(ctx, q, work); err != nil {
					return err
				}
			}
			if err = q.TouchMediaWork(ctx, work.ID); err != nil {
				return err
			}
		}
		result, err = adminMirror(row)
		return err
	})
	return result, err
}

// DeleteMirror preserves imported identities as tombstones and hard-deletes
// manual links, while serializing the last-active-mirror guard on the work.
func (s *Service) DeleteMirror(ctx context.Context, raw string) error {
	return s.withMirror(ctx, raw, func(q *store.Queries, work store.Work, r store.ResourceRelease, row store.DownloadMirror) error {
		var err error
		if row.SourceKey.Valid {
			err = q.SoftDeleteMirror(ctx, row.ID)
		} else {
			err = q.HardDeleteMirror(ctx, row.ID)
		}
		if err != nil {
			return err
		}
		if row.AvailabilityState == "active" && r.PublicationState == "published" {
			if err = guardActiveMirrors(ctx, q, work); err != nil {
				return err
			}
		}
		return q.TouchMediaWork(ctx, work.ID)
	})
}

func permutation(raw []string, current map[pgtype.UUID]int32) ([]pgtype.UUID, error) {
	if len(raw) != len(current) {
		return nil, invalid("ids", "must include every current child exactly once")
	}
	result := make([]pgtype.UUID, 0, len(raw))
	seen := map[pgtype.UUID]bool{}
	for _, value := range raw {
		id, err := adminID(value)
		if err != nil {
			return nil, invalid("ids", "must contain UUIDs")
		}
		if _, ok := current[id]; !ok || seen[id] {
			return nil, invalid("ids", "must be a duplicate-free permutation")
		}
		seen[id] = true
		result = append(result, id)
	}
	return result, nil
}

// ReorderReleases accepts exactly the visible children, including all states.
func (s *Service) ReorderReleases(ctx context.Context, raw string, ids []string) error {
	id, err := adminID(raw)
	if err != nil {
		return err
	}
	return adminError(store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		if _, err := q.LockMediaWork(ctx, id); err != nil {
			return err
		}
		rows, err := q.ListAdminReleases(ctx, id)
		if err != nil {
			return err
		}
		current := map[pgtype.UUID]int32{}
		for _, r := range rows {
			current[r.ID] = r.SortOrder
		}
		order, err := permutation(ids, current)
		if err != nil {
			return err
		}
		changed := false
		for i, key := range order {
			if current[key] != int32(i) {
				changed = true
				if err = q.ReorderRelease(ctx, store.ReorderReleaseParams{ID: key,
					SortOrder: int32(i)}); err != nil {
					return err
				}
			}
		}
		if changed {
			return q.TouchMediaWork(ctx, id)
		}
		return nil
	}))
}

// ReorderMirrors validates the full non-deleted child set under the root lock.
func (s *Service) ReorderMirrors(ctx context.Context, raw string, ids []string) error {
	return s.withRelease(ctx, raw, func(q *store.Queries, work store.Work, r store.ResourceRelease) error {
		rows, err := q.ListAdminMirrors(ctx, work.ID)
		if err != nil {
			return err
		}
		current := map[pgtype.UUID]int32{}
		for _, m := range rows {
			if m.ReleaseID == r.ID {
				current[m.ID] = m.SortOrder
			}
		}
		order, err := permutation(ids, current)
		if err != nil {
			return err
		}
		changed := false
		for i, key := range order {
			if current[key] != int32(i) {
				changed = true
				if err = q.ReorderMirror(ctx, store.ReorderMirrorParams{ID: key,
					SortOrder: int32(i)}); err != nil {
					return err
				}
			}
		}
		if changed {
			return q.TouchMediaWork(ctx, work.ID)
		}
		return nil
	})
}
