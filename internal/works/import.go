package works

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

var workImportProvenanceFields = []string{
	WorkFieldTitle,
	WorkFieldTitles,
	WorkFieldAliases,
	WorkFieldIntros,
	WorkFieldReleaseDate,
	WorkFieldCompanies,
	WorkFieldOfficialLinks,
	WorkFieldContentRating,
}

// UpsertFromImport applies an aggregate atomically, locking its work before child rows.
func (s *Service) UpsertFromImport(ctx context.Context, a ImportAggregate) (ImportResult, error) {
	var key pgtype.UUID
	if err := key.Scan(a.WorkKey); err != nil || !key.Valid || strings.TrimSpace(a.Title) == "" || (a.Channel != "galgame" && a.Channel != "rpg") {
		return ImportResult{}, fmt.Errorf("%w: work_key, title and channel are required", ErrInvalidImport)
	}
	if err := validateImport(a); err != nil {
		return ImportResult{}, err
	}
	a.Companies = NormalizeImportCompanies(a.Companies)
	fields, err := marshalWorkFields(a)
	if err != nil {
		return ImportResult{}, err
	}

	for attempt := uint32(0); attempt < slugAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return ImportResult{}, err
		}
		result := ImportResult{}
		err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
			work, created, err := lockOrCreateImportedWork(ctx, q, key, a, fields, attempt)
			if err != nil {
				return err
			}

			result.WorkID = formatID(work.ID)
			if work.DeletedAt.Valid {
				result.Status = "skipped_tombstone"
				result.Skipped = append(result.Skipped, ImportSkip{
					Entity: "work",
					Key:    a.WorkKey,
					Reason: "soft_deleted",
				})
				return nil
			}

			if err := ensureWorkExternalIdentities(ctx, q, work.ID, a.ExternalRefs); err != nil {
				return err
			}

			changed := false
			if !created {
				links := work.OfficialLinks
				if !IsLocked(work.LockedFields, WorkFieldOfficialLinks) {
					links, err = mergeLinks(work.OfficialLinks, a.OfficialLinks)
					if err != nil {
						return err
					}
				}
				provenance, err := mergeProvenance(work.FieldProvenance, a.FieldProvenance, work.LockedFields)
				if err != nil {
					return err
				}
				params := store.UpdateImportedWorkParams{
					ID:              work.ID,
					Title:           a.Title,
					Titles:          fields.titles,
					Aliases:         a.Aliases,
					Intros:          fields.intros,
					ReleaseDate:     nullable(a.ReleaseDate),
					Companies:       fields.companies,
					OfficialLinks:   links,
					ContentRating:   a.ContentRating,
					FieldProvenance: provenance,
					LastImportHash:  text(a.ContentHash),
				}
				if IsLocked(work.LockedFields, WorkFieldTitle) {
					params.Title = work.Title
				}
				if IsLocked(work.LockedFields, WorkFieldTitles) {
					params.Titles = work.Titles
				}
				if IsLocked(work.LockedFields, WorkFieldAliases) {
					params.Aliases = work.Aliases
				}
				if IsLocked(work.LockedFields, WorkFieldIntros) {
					params.Intros = work.Intros
				}
				if IsLocked(work.LockedFields, WorkFieldReleaseDate) {
					params.ReleaseDate = work.ReleaseDate
				}
				if IsLocked(work.LockedFields, WorkFieldCompanies) {
					params.Companies = work.Companies
				}
				if IsLocked(work.LockedFields, WorkFieldContentRating) {
					params.ContentRating = work.ContentRating
				}
				affected, err := q.UpdateImportedWork(ctx, params)
				if err != nil {
					return err
				}
				if affected > 0 {
					changed = true
				} else if err := q.UpdateLastImportHash(ctx, store.UpdateLastImportHashParams{ID: work.ID, LastImportHash: text(a.ContentHash)}); err != nil {
					return err
				}
			}

			refsChanged, err := syncImportedRefs(ctx, q, work.ID, a.ExternalRefs)
			if err != nil {
				return err
			}
			if refsChanged {
				changed = true
			}

			// Locked content_rating is also the rating used to derive release censorship.
			rating := a.ContentRating
			if IsLocked(work.LockedFields, WorkFieldContentRating) {
				rating = work.ContentRating
			}
			for index, release := range a.Releases {
				releaseChanged, err := importRelease(ctx, q, work.ID, release, rating, int32(index), &result)
				if err != nil {
					return err
				}
				if releaseChanged {
					changed = true
				}
			}

			switch {
			case created:
				result.Status = "created"
			case changed:
				result.Status = "updated"
			default:
				result.Status = "unchanged"
			}
			return nil
		})
		var collision *slugCollisionError
		if errors.As(err, &collision) {
			continue
		}
		if err != nil {
			return ImportResult{}, importError(err)
		}
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	return ImportResult{}, fmt.Errorf("%w: automatic slug generation exhausted after %d attempts", ErrConflict, slugAttempts)
}

func lockOrCreateImportedWork(ctx context.Context, q *store.Queries, key pgtype.UUID, a ImportAggregate, fields workJSON, attempt uint32) (store.Work, bool, error) {
	// Lock first so reruns avoid unnecessary INSERT ... ON CONFLICT probes.
	work, err := q.LockWorkByKey(ctx, key)
	if err == nil {
		return work, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return store.Work{}, false, err
	}

	initialProvenance, err := mergeProvenance(nil, a.FieldProvenance, nil)
	if err != nil {
		return store.Work{}, false, err
	}
	initialLinks, err := mergeLinks(nil, a.OfficialLinks)
	if err != nil {
		return store.Work{}, false, err
	}

	work, err = q.CreateImportedWork(ctx, store.CreateImportedWorkParams{
		WorkKey:         key,
		Slug:            importSlug(key.Bytes, attempt),
		Channel:         a.Channel,
		Title:           a.Title,
		Titles:          fields.titles,
		Aliases:         a.Aliases,
		Intros:          fields.intros,
		ReleaseDate:     nullable(a.ReleaseDate),
		Companies:       fields.companies,
		OfficialLinks:   initialLinks,
		ContentRating:   a.ContentRating,
		FieldProvenance: initialProvenance,
		LastImportHash:  text(a.ContentHash),
	})
	if err == nil {
		return work, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return store.Work{}, false, markSlugCollision(err)
	}

	// Concurrent transaction inserted the same work_key between lock and insert.
	work, err = q.LockWorkByKey(ctx, key)
	return work, false, err
}

func ensureWorkExternalIdentities(ctx context.Context, q *store.Queries, workID int64, refs []ImportRef) error {
	for _, ref := range refs {
		if ref.EntityKind != "work" {
			continue
		}
		owner, err := q.FindWorkIdentity(ctx, store.FindWorkIdentityParams{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && owner != workID {
			return fmt.Errorf("%w: external work identity %s/%s", ErrConflict, ref.Source, ref.ExternalID)
		}
	}
	return nil
}

func syncImportedRefs(ctx context.Context, q *store.Queries, workID int64, refs []ImportRef) (bool, error) {
	if refs == nil {
		refs = []ImportRef{}
	}
	refsJSON, err := json.Marshal(refs)
	if err != nil {
		return false, err
	}
	deleted, err := q.DeleteStaleImportedRefs(ctx, store.DeleteStaleImportedRefsParams{
		EntityID: workID,
		Refs:     refsJSON,
	})
	if err != nil {
		return false, err
	}
	changed := deleted > 0
	for _, ref := range refs {
		inserted, err := q.InsertImportedRef(ctx, store.InsertImportedRefParams{
			EntityID:           workID,
			Source:             ref.Source,
			ExternalEntityKind: ref.EntityKind,
			ExternalID:         ref.ExternalID,
		})
		if err != nil {
			return false, err
		}
		if inserted > 0 {
			changed = true
		}
	}
	return changed, nil
}

func importRelease(ctx context.Context, q *store.Queries, workID int64, r ImportRelease, rating string, order int32, result *ImportResult) (bool, error) {
	release, err := q.GetReleaseByKey(ctx, text(r.ReleaseKey))
	changed := false
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		values := normalizeRelease(r, rating, store.ResourceRelease{})
		release, err = q.CreateImportedRelease(ctx, store.CreateImportedReleaseParams{
			WorkID:             workID,
			ReleaseKey:         text(r.ReleaseKey),
			DisplayGroup:       values.DisplayGroup,
			ResourceRole:       values.ResourceRole,
			Title:              values.Title,
			LocalizationType:   values.LocalizationType,
			Languages:          values.Languages,
			Platform:           values.Platform,
			GameVersion:        values.GameVersion,
			LocalizationGroups: values.LocalizationGroups,
			EditionTags:        values.EditionTags,
			Censorship:         values.Censorship,
			SortOrder:          order,
		})
		if err != nil {
			return false, err
		}
		changed = true
	case err != nil:
		return false, err
	default:
		if release.WorkID != workID {
			return false, fmt.Errorf("%w: release_key %s belongs to another work", ErrConflict, r.ReleaseKey)
		}
		if release.DeletedAt.Valid {
			result.Skipped = append(result.Skipped, ImportSkip{
				Entity: "resource_release",
				Key:    r.ReleaseKey,
				Reason: "soft_deleted",
			})
			return false, nil
		}
		values := normalizeRelease(r, rating, release)
		affected, err := q.UpdateImportedRelease(ctx, store.UpdateImportedReleaseParams{
			ID:                 release.ID,
			DisplayGroup:       values.DisplayGroup,
			ResourceRole:       values.ResourceRole,
			Title:              values.Title,
			LocalizationType:   values.LocalizationType,
			Languages:          values.Languages,
			Platform:           values.Platform,
			GameVersion:        values.GameVersion,
			LocalizationGroups: values.LocalizationGroups,
			EditionTags:        values.EditionTags,
			Censorship:         values.Censorship,
		})
		if err != nil {
			return false, err
		}
		if affected > 0 {
			changed = true
		}
	}

	for index, mirror := range r.Mirrors {
		mirrorChanged, err := importMirror(ctx, q, release.ID, mirror, int32(index), result)
		if err != nil {
			return false, err
		}
		if mirrorChanged {
			changed = true
		}
	}
	return changed, nil
}

func importMirror(ctx context.Context, q *store.Queries, releaseID int64, m ImportMirror, order int32, result *ImportResult) (bool, error) {
	files, err := json.Marshal(m.Files)
	if err != nil {
		return false, err
	}
	mirror, err := q.GetMirrorBySource(ctx, store.GetMirrorBySourceParams{
		Provider:  m.Provider,
		SourceKey: text(m.SourceKey),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = q.CreateImportedMirror(ctx, store.CreateImportedMirrorParams{
			ReleaseID: releaseID,
			Provider:  m.Provider,
			SourceKey: text(m.SourceKey),
			Files:     files,
			SortOrder: order,
		})
		return err == nil, err
	}
	if err != nil {
		return false, err
	}
	if mirror.ReleaseID != releaseID {
		return false, fmt.Errorf("%w: mirror %s/%s belongs to another release", ErrConflict, m.Provider, m.SourceKey)
	}
	if mirror.DeletedAt.Valid {
		result.Skipped = append(result.Skipped, ImportSkip{
			Entity: "download_mirror",
			Key:    m.Provider + "/" + m.SourceKey,
			Reason: "soft_deleted",
		})
		return false, nil
	}
	affected, err := q.UpdateImportedMirror(ctx, store.UpdateImportedMirrorParams{
		ID:    mirror.ID,
		Files: files,
	})
	return affected > 0, err
}

func mergeLinks(existing []byte, incoming []ImportLink) ([]byte, error) {
	// Keep manual entries as raw JSON, including optional labels and any future metadata.
	var prior []json.RawMessage
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &prior); err != nil {
			return nil, err
		}
	}
	links := make([]json.RawMessage, 0, len(prior)+len(incoming))
	seen := map[string]bool{}
	for _, raw := range prior {
		var entry struct {
			Origin string `json:"origin"`
			URL    string `json:"url"`
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			return nil, err
		}
		if entry.Origin == "manual" {
			links = append(links, raw)
			seen[officialLinkKey(entry.URL)] = true
		}
	}
	for _, link := range incoming {
		key := officialLinkKey(link.URL)
		if seen[key] {
			continue
		}
		seen[key] = true
		if link.Label != nil {
			label := strings.TrimSpace(*link.Label)
			link.Label = nil
			if label != "" {
				link.Label = &label
			}
		}
		raw, err := json.Marshal(struct {
			ImportLink
			Origin string `json:"origin"`
		}{ImportLink: link, Origin: "import"})
		if err != nil {
			return nil, err
		}
		links = append(links, raw)
	}
	return json.Marshal(links)
}

func validateImport(a ImportAggregate) error {
	if a.ContentRating != "sfw" && a.ContentRating != "nsfw" {
		return fmt.Errorf("%w: invalid content_rating", ErrInvalidImport)
	}
	if len(a.Releases) == 0 {
		return fmt.Errorf("%w: releases are required", ErrInvalidImport)
	}
	for _, company := range a.Companies {
		if strings.TrimSpace(company.Name) == "" || !slices.Contains([]string{"developer", "publisher", "circle", "brand"}, company.Role) {
			return fmt.Errorf("%w: invalid company", ErrInvalidImport)
		}
	}
	for _, r := range a.Releases {
		if strings.TrimSpace(r.ReleaseKey) == "" {
			return fmt.Errorf("%w: release_key is required", ErrInvalidImport)
		}
		if _, ok := resourceRoleLabels[r.ResourceRole]; !ok {
			return fmt.Errorf("%w: invalid resource_role", ErrInvalidImport)
		}
		if !slices.Contains([]string{"raw", "fan_zh", "official_zh", "ai_or_mtl", "none", "unknown", "multi"}, r.LocalizationType) {
			return fmt.Errorf("%w: invalid localization_type", ErrInvalidImport)
		}
		if !slices.Contains([]string{"pc", "krkr", "tyranor", "ons", "android", "psp", "switch", "macos", "linux", "other", "none", "steam", "dl", "dvd_bd", "emulator"}, r.PlatformOrSource) {
			return fmt.Errorf("%w: invalid platform_or_source", ErrInvalidImport)
		}
		if len(r.Mirrors) == 0 {
			return fmt.Errorf("%w: mirrors are required", ErrInvalidImport)
		}
		for _, m := range r.Mirrors {
			if strings.TrimSpace(m.Provider) == "" || strings.TrimSpace(m.SourceKey) == "" {
				return fmt.Errorf("%w: mirror provider and source_key are required", ErrInvalidImport)
			}
		}
	}
	return nil
}

// NormalizeImportCompanies maps legacy JSONL v1.0 producer roles to developer
// and removes duplicate (name, role) pairs in source order without mutating input.
// Callers must validate roles before accepting untrusted import data.
func NormalizeImportCompanies(input []Company) []Company {
	companies := make([]Company, 0, len(input))
	seen := map[Company]bool{}
	for _, company := range input {
		if company.Role == "circle" || company.Role == "brand" {
			company.Role = "developer"
		}
		if !seen[company] {
			seen[company] = true
			companies = append(companies, company)
		}
	}
	return companies
}

type workJSON struct{ titles, intros, companies []byte }

func marshalWorkFields(a ImportAggregate) (workJSON, error) {
	if a.Titles == nil {
		a.Titles = []LocalizedText{}
	}
	if a.Intros == nil {
		a.Intros = []LocalizedText{}
	}
	if a.Companies == nil {
		a.Companies = []Company{}
	}
	var fields workJSON
	var err error
	if fields.titles, err = json.Marshal(a.Titles); err != nil {
		return workJSON{}, fmt.Errorf("marshal titles: %w", err)
	}
	if fields.intros, err = json.Marshal(a.Intros); err != nil {
		return workJSON{}, fmt.Errorf("marshal intros: %w", err)
	}
	if fields.companies, err = json.Marshal(a.Companies); err != nil {
		return workJSON{}, fmt.Errorf("marshal companies: %w", err)
	}
	return fields, nil
}

func mergeProvenance(existing []byte, incoming map[string]json.RawMessage, locks []string) ([]byte, error) {
	result := map[string]json.RawMessage{}
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &result); err != nil {
			return nil, err
		}
	}
	// Export uses title_primary; the business column and its lock are named title.
	for _, field := range workImportProvenanceFields {
		if IsLocked(locks, field) {
			continue
		}
		sourceField := field
		if field == WorkFieldTitle {
			sourceField = "title_primary"
		}
		value, ok := incoming[sourceField]
		if !ok {
			value = json.RawMessage(`"import"`)
		}
		result[field] = value
	}
	return json.Marshal(result)
}

func text(value string) pgtype.Text {
	return pgtype.Text{String: value, Valid: true}
}

func nullable(value *string) pgtype.Text {
	if value == nil {
		return pgtype.Text{}
	}
	return text(*value)
}

func importError(err error) error {
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidImport) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		if postgres.Code == "23505" {
			return fmt.Errorf("%w: unique constraint %s", ErrConflict, postgres.ConstraintName)
		}
	}
	return fmt.Errorf("database import failed: %w", err)
}
