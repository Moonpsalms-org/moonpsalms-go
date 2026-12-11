package works

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

func adminSummary(row store.Work) AdminWorkSummary {
	return AdminWorkSummary{PublicWorkSummary: PublicWorkSummary{ID: formatID(row.ID),
		Slug:          row.Slug,
		Channel:       row.Channel,
		Title:         row.Title,
		ContentRating: row.ContentRating,
		ReleaseDate:   optionalValue(row.ReleaseDate.String, row.ReleaseDate.Valid),
		UpdatedAt:     row.UpdatedAt.Time},
		CoverMediaID:     optionalID(row.CoverMediaID),
		PublicationState: row.PublicationState,
		PublishedAt:      optionalValue(row.PublishedAt.Time, row.PublishedAt.Valid)}
}
func adminWork(row store.Work) (AdminWork, error) {
	result := AdminWork{AdminWorkSummary: adminSummary(row),
		Aliases:      array(row.Aliases),
		LockedFields: array(row.LockedFields),
		Media:        []ManagedMedia{},
		Releases:     []AdminRelease{},
		ExternalRefs: []AdminExternalRef{},
		CreatedAt:    row.CreatedAt.Time}
	for _, field := range []struct {
		raw    []byte
		target any
	}{{row.Titles, &result.Titles}, {row.Intros, &result.Intros}, {row.Companies, &result.Companies}, {row.OfficialLinks, &result.OfficialLinks}, {row.FieldProvenance, &result.FieldProvenance}} {
		if err := json.Unmarshal(field.raw, field.target); err != nil {
			return AdminWork{}, err
		}
	}
	result.Titles = array(result.Titles)
	result.Intros = array(result.Intros)
	result.Companies = array(result.Companies)
	result.OfficialLinks = array(result.OfficialLinks)
	return result, nil
}
func adminRelease(row store.ResourceRelease) AdminRelease {
	return AdminRelease{ID: formatID(row.ID),
		Title:              row.Title,
		ResourceRole:       row.ResourceRole,
		LocalizationType:   row.LocalizationType,
		Platform:           row.Platform,
		Censorship:         row.Censorship,
		Languages:          array(row.Languages),
		LocalizationGroups: array(row.LocalizationGroups),
		EditionTags:        array(row.EditionTags),
		GameVersion:        optionalValue(row.GameVersion.String, row.GameVersion.Valid),
		Notes:              optionalValue(row.Notes.String, row.Notes.Valid),
		DisplayGroup:       row.DisplayGroup,
		WorkID:             formatID(row.WorkID),
		PublicationState:   row.PublicationState,
		PublishedAt:        optionalValue(row.PublishedAt.Time, row.PublishedAt.Valid),
		LockedFields:       array(row.LockedFields),
		Imported:           row.ReleaseKey.Valid,
		SortOrder:          row.SortOrder,
		Mirrors:            []AdminMirror{},
		CreatedAt:          row.CreatedAt.Time,
		UpdatedAt:          row.UpdatedAt.Time}
}
func adminMirror(row store.DownloadMirror) (AdminMirror, error) {
	result := AdminMirror{PublicMirror: PublicMirror{ID: formatID(row.ID),
		Provider:        row.Provider,
		URL:             optionalValue(row.Url.String, row.Url.Valid),
		ExtractCode:     optionalValue(row.ExtractCode.String, row.ExtractCode.Valid),
		ExtractPassword: optionalValue(row.ExtractPassword.String, row.ExtractPassword.Valid),
		Note:            optionalValue(row.Note.String, row.Note.Valid),
		FileSizeBytes:   optionalValue(row.FileSizeBytes.Int64, row.FileSizeBytes.Valid),
		IsRecommended:   row.IsRecommended},
		ReleaseID:         formatID(row.ReleaseID),
		AvailabilityState: row.AvailabilityState,
		LockedFields:      array(row.LockedFields),
		Imported:          row.SourceKey.Valid,
		SortOrder:         row.SortOrder,
		CreatedAt:         row.CreatedAt.Time,
		UpdatedAt:         row.UpdatedAt.Time}
	err := json.Unmarshal(row.Files, &result.Files)
	result.Files = array(result.Files)
	return result, err
}

// ListAdminWorks returns all non-deleted states with a count from the same snapshot.
func (s *Service) ListAdminWorks(ctx context.Context, filter AdminWorkFilter) (AdminWorkList, error) {
	if filter.Page == 0 {
		filter.Page = 1
	}
	if filter.PageSize == 0 {
		filter.PageSize = 20
	}
	if filter.Page < 1 || filter.PageSize < 1 || filter.PageSize > 50 || filter.Page-1 > math.MaxInt64/filter.PageSize {
		return AdminWorkList{}, invalid("page", "invalid pagination")
	}
	if filter.PublicationState != "" {
		if err := validState(filter.PublicationState); err != nil {
			return AdminWorkList{}, err
		}
	}
	if filter.Channel != "" {
		if err := enum("channel", filter.Channel, "galgame", "rpg"); err != nil {
			return AdminWorkList{}, err
		}
	}
	if filter.ContentRating != "" {
		if err := enum("content_rating", filter.ContentRating, "sfw", "nsfw"); err != nil {
			return AdminWorkList{}, err
		}
	}
	if !utf8.ValidString(filter.Q) || strings.ContainsRune(filter.Q, 0) || utf8.RuneCountInString(filter.Q) > 100 {
		return AdminWorkList{}, invalid("q", "must be at most 100 characters")
	}
	p := store.ListAdminWorksParams{PublicationState: optionalFilter(filter.PublicationState),
		Channel:       optionalFilter(filter.Channel),
		ContentRating: optionalFilter(filter.ContentRating),
		Keyword:       literalKeyword(filter.Q),
		PageSize:      filter.PageSize,
		PageOffset:    (filter.Page - 1) * filter.PageSize}
	result := AdminWorkList{Items: []AdminWorkSummary{},
		Page:     filter.Page,
		PageSize: filter.PageSize}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly,
		IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		result.Total, err = q.CountAdminWorks(ctx, store.CountAdminWorksParams{PublicationState: p.PublicationState,
			Channel:       p.Channel,
			ContentRating: p.ContentRating,
			Keyword:       p.Keyword})
		if err != nil {
			return err
		}
		rows, err := q.ListAdminWorks(ctx, p)
		if err != nil {
			return err
		}
		for _, row := range rows {
			item := adminSummary(row)
			if row.CoverMediaID.Valid {
				asset, err := q.GetManagedMedia(ctx, row.CoverMediaID.Int64)
				if err != nil && err != pgx.ErrNoRows {
					return err
				}
				if err == nil {
					v := publicMedia(asset)
					item.Cover = &v
				}
			}
			result.Items = append(result.Items, item)
		}
		return nil
	})
	return result, adminError(err)
}

// GetAdminWork returns the complete non-deleted aggregate from a read-only,
// repeatable-read snapshot, including hidden children and external references.
func (s *Service) GetAdminWork(ctx context.Context, raw string) (AdminWork, error) {
	id, err := adminID(raw)
	if err != nil {
		return AdminWork{}, err
	}
	var result AdminWork
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly,
		IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetAdminWork(ctx, id)
		if err != nil {
			return err
		}
		result, err = loadAdminWork(ctx, q, row)
		return err
	})
	return result, adminError(err)
}

// loadAdminWork also constructs mutation responses before releasing the root
// lock, so a later concurrent update cannot replace the response's own values.
func loadAdminWork(ctx context.Context, q *store.Queries, row store.Work) (AdminWork, error) {
	result, err := adminWork(row)
	if err != nil {
		return AdminWork{}, err
	}
	media, err := q.ListPublicWorkMedia(ctx, row.ID)
	if err != nil {
		return AdminWork{}, err
	}
	for _, asset := range media {
		result.Media = append(result.Media, managedMedia(asset))
		if row.CoverMediaID.Valid && asset.ID == row.CoverMediaID.Int64 {
			v := publicMedia(asset)
			result.Cover = &v
		}
	}
	releases, err := q.ListAdminReleases(ctx, row.ID)
	if err != nil {
		return AdminWork{}, err
	}
	mirrors, err := q.ListAdminMirrors(ctx, row.ID)
	if err != nil {
		return AdminWork{}, err
	}
	for _, r := range releases {
		release := adminRelease(r)
		for _, m := range mirrors {
			if m.ReleaseID == r.ID {
				v, err := adminMirror(m)
				if err != nil {
					return AdminWork{}, err
				}
				release.Mirrors = append(release.Mirrors, v)
			}
		}
		result.Releases = append(result.Releases, release)
	}
	refs, err := q.ListAdminExternalRefs(ctx, row.ID)
	if err != nil {
		return AdminWork{}, err
	}
	for _, r := range refs {
		result.ExternalRefs = append(result.ExternalRefs, AdminExternalRef{ID: formatID(r.ID),
			EntityType:         r.EntityType,
			EntityID:           formatID(r.EntityID),
			Source:             r.Source,
			ExternalEntityKind: r.ExternalEntityKind,
			ExternalID:         r.ExternalID,
			Origin:             r.Origin,
			CreatedAt:          r.CreatedAt.Time,
			UpdatedAt:          r.UpdatedAt.Time})
	}
	return result, nil
}
