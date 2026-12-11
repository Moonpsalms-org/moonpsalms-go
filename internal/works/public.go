package works

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

// ListPublicWorks reads a page and its count from the same read-only snapshot.
// Only published, non-deleted works and non-deleted covers are visible.
func (s *Service) ListPublicWorks(ctx context.Context, filter PublicWorkFilter) (PublicWorkList, error) {
	if filter.Page == 0 {
		filter.Page = 1
	}
	if filter.PageSize == 0 {
		filter.PageSize = 20
	}
	if filter.Page < 1 || filter.PageSize < 1 || filter.PageSize > 50 || filter.Page-1 > math.MaxInt64/filter.PageSize {
		return PublicWorkList{}, errors.New("invalid public work pagination")
	}
	params := store.ListPublicWorksParams{
		Channel:       optionalFilter(filter.Channel),
		ContentRating: optionalFilter(filter.ContentRating),
		Keyword:       literalKeyword(filter.Q),
		PageSize:      filter.PageSize,
		PageOffset:    (filter.Page - 1) * filter.PageSize,
	}
	result := PublicWorkList{Items: []PublicWorkSummary{}, Page: filter.Page, PageSize: filter.PageSize}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		result.Total, err = q.CountPublicWorks(ctx, store.CountPublicWorksParams{Channel: params.Channel, ContentRating: params.ContentRating, Keyword: params.Keyword})
		if err != nil {
			return err
		}
		rows, err := q.ListPublicWorks(ctx, params)
		if err != nil {
			return err
		}
		for _, row := range rows {
			item := PublicWorkSummary{
				ID: formatID(row.ID), Slug: row.Slug, Channel: row.Channel, Title: row.Title,
				ContentRating: row.ContentRating, UpdatedAt: row.UpdatedAt.Time,
				ReleaseDate: optionalValue(row.ReleaseDate.String, row.ReleaseDate.Valid),
			}
			if row.CoverID.Valid {
				item.Cover = &PublicMedia{
					ID: formatID(row.CoverID.Int64), StorageKey: row.CoverStorageKey.String,
					ContentType: row.CoverContentType.String, SafetyLevel: row.CoverSafetyLevel.String,
					Width:  optionalValue(row.CoverWidth.Int32, row.CoverWidth.Valid),
					Height: optionalValue(row.CoverHeight.Int32, row.CoverHeight.Valid),
				}
			}
			result.Items = append(result.Items, item)
		}
		return nil
	})
	if err != nil {
		return PublicWorkList{}, fmt.Errorf("list public works: %w", err)
	}
	return result, nil
}

// GetPublicWorkBySlug reads all four visibility levels from one read-only,
// repeatable-read snapshot. Hidden and missing works both return ErrNotFound.
// Releases without any visible active mirrors and empty groups are omitted.
func (s *Service) GetPublicWorkBySlug(ctx context.Context, slug string) (PublicWork, error) {
	var result PublicWork
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetPublicWorkBySlug(ctx, slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		result, err = publicWork(row)
		if err != nil {
			return err
		}
		media, err := q.ListPublicWorkMedia(ctx, row.ID)
		if err != nil {
			return err
		}
		for _, asset := range media {
			value := publicMedia(asset)
			if row.CoverMediaID.Valid && asset.ID == row.CoverMediaID.Int64 {
				result.Cover = &value
			}
			switch asset.Role {
			case "banner":
				if result.Banner == nil {
					result.Banner = &value
				}
			case "screenshot":
				result.Screenshots = append(result.Screenshots, value)
			}
		}
		releases, err := q.ListPublicReleases(ctx, row.ID)
		if err != nil {
			return err
		}
		mirrors, err := q.ListPublicMirrors(ctx, row.ID)
		if err != nil {
			return err
		}
		result.ReleaseGroups, err = publicReleaseGroups(releases, mirrors)
		return err
	})
	if err != nil {
		return PublicWork{}, fmt.Errorf("get public work: %w", err)
	}
	return result, nil
}

func optionalFilter(value string) pgtype.Text { return pgtype.Text{String: value, Valid: value != ""} }

func literalKeyword(value string) pgtype.Text {
	value = strings.TrimSpace(value)
	if value == "" {
		return pgtype.Text{}
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
	return text("%" + escaped + "%")
}

func optionalValue[T any](value T, valid bool) *T {
	if !valid {
		return nil
	}
	return &value
}

func publicMedia(row store.MediaAsset) PublicMedia {
	return PublicMedia{
		ID: formatID(row.ID), StorageKey: row.StorageKey,
		ContentType: row.ContentType, SafetyLevel: row.SafetyLevel,
		Width:  optionalValue(row.Width.Int32, row.Width.Valid),
		Height: optionalValue(row.Height.Int32, row.Height.Valid),
	}
}

func publicWork(row store.Work) (PublicWork, error) {
	work := PublicWork{
		PublicWorkSummary: PublicWorkSummary{
			ID: formatID(row.ID), Slug: row.Slug, Channel: row.Channel, Title: row.Title,
			ContentRating: row.ContentRating, UpdatedAt: row.UpdatedAt.Time,
			ReleaseDate: optionalValue(row.ReleaseDate.String, row.ReleaseDate.Valid),
		},
		Aliases: row.Aliases,
	}
	for _, field := range []struct {
		name   string
		raw    []byte
		target any
	}{
		{"titles", row.Titles, &work.Titles},
		{"intros", row.Intros, &work.Intros},
		{"companies", row.Companies, &work.Companies},
		{"official_links", row.OfficialLinks, &work.OfficialLinks},
	} {
		if err := json.Unmarshal(field.raw, field.target); err != nil {
			return PublicWork{}, fmt.Errorf("decode public work %s: %w", field.name, err)
		}
	}
	return work, nil
}

func publicReleaseGroups(releases []store.ResourceRelease, mirrors []store.DownloadMirror) ([]PublicReleaseGroup, error) {
	byRelease := make(map[int64][]PublicMirror)
	for _, row := range mirrors {
		mirror := PublicMirror{
			ID: formatID(row.ID), Provider: row.Provider, IsRecommended: row.IsRecommended,
			URL:             optionalValue(row.Url.String, row.Url.Valid),
			ExtractCode:     optionalValue(row.ExtractCode.String, row.ExtractCode.Valid),
			ExtractPassword: optionalValue(row.ExtractPassword.String, row.ExtractPassword.Valid),
			Note:            optionalValue(row.Note.String, row.Note.Valid),
			FileSizeBytes:   optionalValue(row.FileSizeBytes.Int64, row.FileSizeBytes.Valid),
		}
		if err := json.Unmarshal(row.Files, &mirror.Files); err != nil {
			return nil, fmt.Errorf("decode public mirror files: %w", err)
		}
		byRelease[row.ReleaseID] = append(byRelease[row.ReleaseID], mirror)
	}
	byGroup := make(map[string][]PublicRelease)
	for _, row := range releases {
		visible := byRelease[row.ID]
		if len(visible) == 0 {
			continue
		}
		release := PublicRelease{
			ID: formatID(row.ID), Title: row.Title, ResourceRole: row.ResourceRole,
			LocalizationType: row.LocalizationType, Platform: row.Platform, Censorship: row.Censorship,
			Languages: row.Languages, LocalizationGroups: row.LocalizationGroups, EditionTags: row.EditionTags,
			GameVersion: optionalValue(row.GameVersion.String, row.GameVersion.Valid),
			Notes:       optionalValue(row.Notes.String, row.Notes.Valid), Mirrors: visible,
		}
		byGroup[row.DisplayGroup] = append(byGroup[row.DisplayGroup], release)
	}
	groups := []PublicReleaseGroup{}
	for _, group := range []string{"base", "patch_tool", "extra"} {
		if len(byGroup[group]) > 0 {
			groups = append(groups, PublicReleaseGroup{DisplayGroup: group, Releases: byGroup[group]})
		}
	}
	return groups, nil
}
