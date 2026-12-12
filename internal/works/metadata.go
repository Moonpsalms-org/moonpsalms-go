package works

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

// MetadataSuggestion is a transport-independent review value. ContentRating is
// advisory; blank-field enrichment never writes the non-nullable rating column.
type MetadataSuggestion struct {
	Title, ReleaseDate, ContentRating string
	Titles, Intros                    []LocalizedText
	Aliases                           []string
	Companies                         []Company
	OfficialLinks                     []ImportLink
}
type MetadataFillInput struct {
	Source     string
	Apply      bool
	Suggestion MetadataSuggestion
}
type MetadataFieldSkip struct{ Field, Reason string }

// MetadataFillResult distinguishes preview candidates from actual writes.
// Applied is true only if at least one field was persisted. CandidateFields
// describes the same fixed-order plan in both modes; FilledFields is empty for
// preview and no-op requests. LockedFields are never added or removed.
type MetadataFillResult struct {
	Applied                       bool
	FilledFields, CandidateFields []string
	SkippedFields                 []MetadataFieldSkip
	Suggestion                    MetadataSuggestion
	Work                          AdminWork
}

func cleanMetadataText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", ""))
}

func normalizeFillSuggestion(in MetadataSuggestion, source string) MetadataSuggestion {
	out := MetadataSuggestion{Title: cleanMetadataText(in.Title), ReleaseDate: cleanMetadataText(in.ReleaseDate), ContentRating: in.ContentRating, Titles: []LocalizedText{}, Intros: []LocalizedText{}, Aliases: []string{}, Companies: []Company{}, OfficialLinks: []ImportLink{}}
	for _, field := range []struct {
		input  []LocalizedText
		target *[]LocalizedText
	}{{in.Titles, &out.Titles}, {in.Intros, &out.Intros}} {
		for _, value := range field.input {
			value.Lang = cleanMetadataText(value.Lang)
			value.Value = cleanMetadataText(value.Value)
			value.Source = source
			if value.Lang != "" && value.Value != "" {
				*field.target = append(*field.target, value)
			}
		}
	}
	for _, value := range in.Aliases {
		if value = cleanMetadataText(value); value != "" && !slices.Contains(out.Aliases, value) {
			out.Aliases = append(out.Aliases, value)
		}
	}
	for _, value := range in.Companies {
		value.Name = cleanMetadataText(value.Name)
		value.Role = cleanMetadataText(value.Role)
		if value.Role != "publisher" {
			value.Role = "developer"
		}
		if value.Name != "" {
			out.Companies = append(out.Companies, value)
		}
	}
	out.Companies = NormalizeImportCompanies(out.Companies)
	seenLinks := map[string]bool{}
	for _, value := range in.OfficialLinks {
		value.URL = strings.TrimSpace(value.URL)
		value.Source = source
		if value.Label != nil {
			cleaned := cleanMetadataText(*value.Label)
			if cleaned == "" {
				value.Label = nil
			} else {
				value.Label = &cleaned
			}
		}
		key := officialLinkKey(value.URL)
		if utf8.ValidString(value.URL) && safeAdminURL(value.URL) && !seenLinks[key] {
			seenLinks[key] = true
			out.OfficialLinks = append(out.OfficialLinks, value)
		}
	}
	return out
}

// planMetadataFill mutates only the caller-owned row value, never persistence.
// Locked fields take precedence over present values and empty suggestions.
func planMetadataFill(row *store.Work, in MetadataFillInput) (MetadataFillResult, error) {
	suggestion := normalizeFillSuggestion(in.Suggestion, in.Source)
	result := MetadataFillResult{FilledFields: []string{}, CandidateFields: []string{}, SkippedFields: []MetadataFieldSkip{}, Suggestion: suggestion}
	current, err := adminWork(*row)
	if err != nil {
		return result, err
	}
	fields := []struct {
		name             string
		blank, available bool
		apply            func() error
	}{
		{"title", strings.TrimSpace(row.Title) == "", suggestion.Title != "", func() error { row.Title = suggestion.Title; return nil }},
		{"titles", len(current.Titles) == 0, len(suggestion.Titles) > 0, func() error { var err error; row.Titles, err = json.Marshal(suggestion.Titles); return err }},
		{"aliases", len(row.Aliases) == 0, len(suggestion.Aliases) > 0, func() error { row.Aliases = slices.Clone(suggestion.Aliases); return nil }},
		{"intros", len(current.Intros) == 0, len(suggestion.Intros) > 0, func() error { var err error; row.Intros, err = json.Marshal(suggestion.Intros); return err }},
		{"release_date", !row.ReleaseDate.Valid || strings.TrimSpace(row.ReleaseDate.String) == "", suggestion.ReleaseDate != "", func() error { row.ReleaseDate = text(suggestion.ReleaseDate); return nil }},
		{"companies", len(current.Companies) == 0, len(suggestion.Companies) > 0, func() error { var err error; row.Companies, err = json.Marshal(suggestion.Companies); return err }},
		{"official_links", len(current.OfficialLinks) == 0, len(suggestion.OfficialLinks) > 0, func() error {
			links := make([]OfficialLink, 0, len(suggestion.OfficialLinks))
			for _, link := range suggestion.OfficialLinks {
				links = append(links, OfficialLink{ImportLink: link, Origin: "import"})
			}
			var err error
			row.OfficialLinks, err = json.Marshal(links)
			return err
		}},
	}
	provenance := current.FieldProvenance
	if provenance == nil {
		provenance = map[string]json.RawMessage{}
	}
	for _, field := range fields {
		reason := ""
		switch {
		case IsLocked(row.LockedFields, field.name):
			reason = "locked"
		case !field.blank:
			reason = "present"
		case !field.available:
			reason = "empty_suggestion"
		}
		if reason != "" {
			result.SkippedFields = append(result.SkippedFields, MetadataFieldSkip{Field: field.name, Reason: reason})
			continue
		}
		result.CandidateFields = append(result.CandidateFields, field.name)
		if in.Apply {
			if err := field.apply(); err != nil {
				return result, err
			}
			encoded, err := json.Marshal(in.Source)
			if err != nil {
				return result, err
			}
			provenance[field.name] = encoded
			result.FilledFields = append(result.FilledFields, field.name)
		}
	}
	if len(result.FilledFields) > 0 {
		row.FieldProvenance, err = json.Marshal(provenance)
	}
	return result, err
}

// FillWorkMetadata plans or fills only blank, unlocked work fields. Preview uses
// a read-only snapshot; apply locks the root in one transaction and re-evaluates
// every field against the latest values. Network I/O must finish before calling.
// Invalid IDs, missing works and work tombstones all return ErrNotFound.
func (s *Service) FillWorkMetadata(ctx context.Context, raw string, in MetadataFillInput) (MetadataFillResult, error) {
	id, err := mediaID(raw)
	if err != nil {
		return MetadataFillResult{}, ErrNotFound
	}
	in.Source = strings.ToLower(strings.TrimSpace(in.Source))
	if !slices.Contains([]string{"vndb", "bangumi", "nextmoe"}, in.Source) {
		return MetadataFillResult{}, invalid("source", "must be vndb, bangumi or nextmoe")
	}
	var result MetadataFillResult
	fill := func(q *store.Queries, row store.Work) error {
		var err error
		result, err = planMetadataFill(&row, in)
		if err != nil {
			return err
		}
		if len(result.FilledFields) > 0 {
			row, err = q.UpdateAdminWork(ctx, store.UpdateAdminWorkParams{ID: row.ID, Slug: row.Slug, Channel: row.Channel, Title: row.Title, Titles: row.Titles, Aliases: row.Aliases, Intros: row.Intros, ReleaseDate: row.ReleaseDate, Companies: row.Companies, OfficialLinks: row.OfficialLinks, ContentRating: row.ContentRating, CoverMediaID: row.CoverMediaID, LockedFields: row.LockedFields, FieldProvenance: row.FieldProvenance})
			if err != nil {
				return err
			}
			result.Applied = true
		}
		result.Work, err = loadAdminWork(ctx, q, row)
		return err
	}
	if in.Apply {
		err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
			row, err := q.LockMediaWork(ctx, id)
			if err != nil {
				return err
			}
			return fill(q, row)
		})
	} else {
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
			q := store.New(tx)
			row, err := q.GetAdminWork(ctx, id)
			if err != nil {
				return err
			}
			return fill(q, row)
		})
	}
	if err != nil {
		return MetadataFillResult{}, adminError(err)
	}
	return result, nil
}
