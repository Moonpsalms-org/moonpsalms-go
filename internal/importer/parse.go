package importer

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// Validation enums are private and read-only after package initialization.
var (
	validContentRatings      = []string{"sfw", "nsfw"}
	validMediaKinds          = []string{"cover", "cover_sfw", "banner", "screenshot"}
	validExternalEntityKinds = []string{"work", "release"}
	validResourceRoles       = []string{"main", "dlc", "patch", "ost", "artbook_extra", "save", "doc", "mod", "tool", "other"}
	validLocalizationTypes   = []string{"raw", "fan_zh", "official_zh", "ai_or_mtl", "none", "unknown", "multi"}
	validPlatformsOrSources  = []string{"pc", "krkr", "tyranor", "ons", "android", "psp", "switch", "macos", "linux", "other", "none", "steam", "dl", "dvd_bd", "emulator"}
)

// Parse validates one JSONL v1.0 record and verifies its canonical content hash.
// Failures wrap ErrUnsupportedSchema, ErrInvalidRecord, or ErrContentHashMismatch.
func Parse(line []byte) (Row, error) {
	var row Row
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&row); err != nil {
		return Row{}, fmt.Errorf("%w: invalid JSONL v1.0 fields or types", ErrInvalidRecord)
	}
	if err := row.Validate(); err != nil {
		return Row{}, err
	}
	actual, err := ContentHash(line)
	if err != nil {
		return Row{}, err
	}
	if actual != row.ContentHash {
		return Row{}, fmt.Errorf("verify record: %w", ErrContentHashMismatch)
	}
	return row, nil
}

// Validate checks required fields and identities without recomputing the content hash.
func (r Row) Validate() error {
	if r.SchemaVersion != "1.0" {
		return fmt.Errorf("%w: schema_version must be 1.0", ErrUnsupportedSchema)
	}
	var id pgtype.UUID
	if err := id.Scan(r.WorkKey); err != nil || !id.Valid {
		return fmt.Errorf("%w: work_key must be a UUID", ErrInvalidRecord)
	}
	if strings.TrimSpace(r.TitlePrimary) == "" || r.SnapshotID == "" || r.RuleVersion == "" {
		return fmt.Errorf("%w: title_primary, snapshot_id, and rule_version are required", ErrInvalidRecord)
	}
	hash, err := hex.DecodeString(r.ContentHash)
	if err != nil || len(hash) != 32 || strings.ToLower(r.ContentHash) != r.ContentHash {
		return fmt.Errorf("%w: content_hash must be lowercase SHA-256", ErrInvalidRecord)
	}
	if !slices.Contains(validContentRatings, r.ContentRating) {
		return fmt.Errorf("%w: invalid content_rating", ErrInvalidRecord)
	}
	if r.Titles == nil || r.Aliases == nil || r.Intros == nil || r.Companies == nil || r.OfficialLinks == nil || r.MediaCandidates == nil || r.FieldProvenance == nil || r.ExternalRefs == nil || len(r.Releases) == 0 || len(r.ReviewBasis) == 0 {
		return fmt.Errorf("%w: v1.0 arrays and field_provenance are required; releases and review_basis must be nonempty", ErrInvalidRecord)
	}
	for _, texts := range [][]LocalizedText{r.Titles, r.Intros} {
		for _, t := range texts {
			if t.Lang == "" || t.Value == "" || t.Source == "" {
				return fmt.Errorf("%w: invalid localized text", ErrInvalidRecord)
			}
		}
	}
	for _, c := range r.Companies {
		if c.Name == "" || c.Role == "" {
			return fmt.Errorf("%w: invalid company", ErrInvalidRecord)
		}
	}
	for _, link := range r.OfficialLinks {
		if !safeURL(link.URL) || link.Source == "" {
			return fmt.Errorf("%w: invalid official link", ErrInvalidRecord)
		}
	}
	for _, media := range r.MediaCandidates {
		if !safeURL(media.URL) || media.Source == "" || !slices.Contains(validMediaKinds, media.Kind) {
			return fmt.Errorf("%w: invalid media candidate", ErrInvalidRecord)
		}
	}
	seenRefs := map[string]bool{}
	for _, ref := range r.ExternalRefs {
		key := ref.Source + "\x00" + ref.EntityKind + "\x00" + ref.ExternalID
		if strings.TrimSpace(ref.Source) == "" || strings.TrimSpace(ref.ExternalID) == "" || !slices.Contains(validExternalEntityKinds, ref.EntityKind) || seenRefs[key] {
			return fmt.Errorf("%w: invalid or duplicate external_ref", ErrInvalidRecord)
		}
		seenRefs[key] = true
	}
	seenReleases, seenMirrors := map[string]bool{}, map[string]bool{}
	for _, release := range r.Releases {
		if release.ReleaseKey == "" || seenReleases[release.ReleaseKey] {
			return fmt.Errorf("%w: missing or duplicate release_key", ErrInvalidRecord)
		}
		seenReleases[release.ReleaseKey] = true
		if !slices.Contains(validResourceRoles, release.ResourceRole) {
			return fmt.Errorf("%w: invalid resource_role", ErrInvalidRecord)
		}
		if !slices.Contains(validLocalizationTypes, release.LocalizationType) {
			return fmt.Errorf("%w: invalid localization_type", ErrInvalidRecord)
		}
		if !slices.Contains(validPlatformsOrSources, release.PlatformOrSource) {
			return fmt.Errorf("%w: invalid platform_or_source", ErrInvalidRecord)
		}
		if release.Languages == nil || release.LocalizationGroups == nil || release.EditionTags == nil || release.CensorshipTags == nil || len(release.Mirrors) == 0 {
			return fmt.Errorf("%w: release arrays and mirrors are required", ErrInvalidRecord)
		}
		for _, mirror := range release.Mirrors {
			key := mirror.Provider + "\x00" + mirror.SourceKey
			if strings.TrimSpace(mirror.Provider) == "" || strings.TrimSpace(mirror.SourceKey) == "" || len(mirror.Files) == 0 || seenMirrors[key] {
				return fmt.Errorf("%w: invalid or duplicate mirror identity", ErrInvalidRecord)
			}
			seenMirrors[key] = true
			parts := make([]bool, len(mirror.Files))
			for _, file := range mirror.Files {
				if file.PartNo <= 0 || file.PartNo > len(parts) || parts[file.PartNo-1] || strings.TrimSpace(file.Name) == "" || !safeURL(file.PageURL) {
					return fmt.Errorf("%w: files must have unique continuous positive part_no and nonempty name/page_url", ErrInvalidRecord)
				}
				parts[file.PartNo-1] = true
			}
		}
	}
	return nil
}

func safeURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	for key := range u.Query() {
		for _, secret := range []string{"token", "secret", "api_key", "apikey", "api-key", "authorization", "password"} {
			if strings.Contains(strings.ToLower(key), secret) {
				return false
			}
		}
	}
	return true
}

func (r Row) Aggregate(channel string) (works.ImportAggregate, error) {
	titles, err := json.Marshal(r.Titles)
	if err != nil {
		return works.ImportAggregate{}, fmt.Errorf("marshal titles: %w", err)
	}
	intros, err := json.Marshal(r.Intros)
	if err != nil {
		return works.ImportAggregate{}, fmt.Errorf("marshal intros: %w", err)
	}
	companies, err := json.Marshal(r.Companies)
	if err != nil {
		return works.ImportAggregate{}, fmt.Errorf("marshal companies: %w", err)
	}

	a := works.ImportAggregate{
		WorkKey:         r.WorkKey,
		Channel:         channel,
		Title:           r.TitlePrimary,
		Titles:          titles,
		Aliases:         r.Aliases,
		Intros:          intros,
		ReleaseDate:     r.ReleaseDate,
		Companies:       companies,
		ContentRating:   r.ContentRating,
		FieldProvenance: r.FieldProvenance,
		ContentHash:     r.ContentHash,
		OfficialLinks:   make([]works.ImportLink, 0, len(r.OfficialLinks)),
		ExternalRefs:    make([]works.ImportRef, 0, len(r.ExternalRefs)),
		Releases:        make([]works.ImportRelease, 0, len(r.Releases)),
	}
	for _, link := range r.OfficialLinks {
		a.OfficialLinks = append(a.OfficialLinks, works.ImportLink{
			URL:    link.URL,
			Source: link.Source,
			Label:  link.Label,
			Origin: "import",
		})
	}
	for _, ref := range r.ExternalRefs {
		a.ExternalRefs = append(a.ExternalRefs, works.ImportRef{
			Source:     ref.Source,
			EntityKind: ref.EntityKind,
			ExternalID: ref.ExternalID,
		})
	}
	for _, release := range r.Releases {
		next := works.ImportRelease{
			ReleaseKey:         release.ReleaseKey,
			ResourceRole:       release.ResourceRole,
			LocalizationType:   release.LocalizationType,
			Languages:          release.Languages,
			PlatformOrSource:   release.PlatformOrSource,
			GameVersion:        release.GameVersion,
			LocalizationGroups: release.LocalizationGroups,
			EditionTags:        release.EditionTags,
			CensorshipTags:     release.CensorshipTags,
			Mirrors:            make([]works.ImportMirror, 0, len(release.Mirrors)),
		}
		for _, mirror := range release.Mirrors {
			nextMirror := works.ImportMirror{
				Provider:  mirror.Provider,
				SourceKey: mirror.SourceKey,
				Files:     make([]works.ImportFile, 0, len(mirror.Files)),
			}
			for _, file := range mirror.Files {
				nextMirror.Files = append(nextMirror.Files, works.ImportFile{
					PartNo: file.PartNo,
					Name:   file.Name,
					URL:    file.PageURL,
				})
			}
			slices.SortFunc(nextMirror.Files, func(a, b works.ImportFile) int {
				return a.PartNo - b.PartNo
			})
			next.Mirrors = append(next.Mirrors, nextMirror)
		}
		a.Releases = append(a.Releases, next)
	}
	return a, nil
}
