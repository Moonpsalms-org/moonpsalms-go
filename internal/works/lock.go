package works

import (
	"fmt"
	"slices"
	"strings"
)

// Protected field names stored in locked_fields text[] columns.
const (
	WorkFieldSlug             = "slug"
	WorkFieldChannel          = "channel"
	WorkFieldTitle            = "title"
	WorkFieldTitles           = "titles"
	WorkFieldAliases          = "aliases"
	WorkFieldIntros           = "intros"
	WorkFieldReleaseDate      = "release_date"
	WorkFieldCompanies        = "companies"
	WorkFieldOfficialLinks    = "official_links"
	WorkFieldCoverMediaID     = "cover_media_id"
	WorkFieldContentRating    = "content_rating"
	WorkFieldPublicationState = "publication_state"

	ReleaseFieldDisplayGroup       = "display_group"
	ReleaseFieldResourceRole       = "resource_role"
	ReleaseFieldTitle              = "title"
	ReleaseFieldLocalizationType   = "localization_type"
	ReleaseFieldLanguages          = "languages"
	ReleaseFieldPlatform           = "platform"
	ReleaseFieldGameVersion        = "game_version"
	ReleaseFieldLocalizationGroups = "localization_groups"
	ReleaseFieldEditionTags        = "edition_tags"
	ReleaseFieldCensorship         = "censorship"
	ReleaseFieldNotes              = "notes"
	ReleaseFieldSortOrder          = "sort_order"
	ReleaseFieldPublicationState   = "publication_state"

	MirrorFieldEndpoints         = "endpoints"
	MirrorFieldExtractCode       = "extract_code"
	MirrorFieldExtractPassword   = "extract_password"
	MirrorFieldFileSizeBytes     = "file_size_bytes"
	MirrorFieldNote              = "note"
	MirrorFieldIsRecommended     = "is_recommended"
	MirrorFieldSortOrder         = "sort_order"
	MirrorFieldAvailabilityState = "availability_state"
)

// FieldWhitelist is an immutable, comma-delimited set of protected field names.
// Predefined values cannot expose or share a mutable backing slice.
type FieldWhitelist string

const (
	// WorkProtectedFields defines the immutable lock whitelist for its entity.
	WorkProtectedFields FieldWhitelist = WorkFieldSlug + "," +
		WorkFieldChannel + "," +
		WorkFieldTitle + "," +
		WorkFieldTitles + "," +
		WorkFieldAliases + "," +
		WorkFieldIntros + "," +
		WorkFieldReleaseDate + "," +
		WorkFieldCompanies + "," +
		WorkFieldOfficialLinks + "," +
		WorkFieldCoverMediaID + "," +
		WorkFieldContentRating + "," +
		WorkFieldPublicationState

	// ReleaseProtectedFields defines the immutable lock whitelist for its entity.
	ReleaseProtectedFields FieldWhitelist = ReleaseFieldDisplayGroup + "," +
		ReleaseFieldResourceRole + "," +
		ReleaseFieldTitle + "," +
		ReleaseFieldLocalizationType + "," +
		ReleaseFieldLanguages + "," +
		ReleaseFieldPlatform + "," +
		ReleaseFieldGameVersion + "," +
		ReleaseFieldLocalizationGroups + "," +
		ReleaseFieldEditionTags + "," +
		ReleaseFieldCensorship + "," +
		ReleaseFieldNotes + "," +
		ReleaseFieldSortOrder + "," +
		ReleaseFieldPublicationState

	// MirrorProtectedFields defines the immutable lock whitelist for its entity.
	MirrorProtectedFields FieldWhitelist = MirrorFieldEndpoints + "," +
		MirrorFieldExtractCode + "," +
		MirrorFieldExtractPassword + "," +
		MirrorFieldFileSizeBytes + "," +
		MirrorFieldNote + "," +
		MirrorFieldIsRecommended + "," +
		MirrorFieldSortOrder + "," +
		MirrorFieldAvailabilityState
)

// IsLocked reports whether a field is protected from import updates.
func IsLocked(fields []string, field string) bool {
	return slices.Contains(fields, field)
}

// MergeLocks validates new locks against the entity's whitelist and preserves existing locks.
func MergeLocks(existing, changed []string, whitelist FieldWhitelist) ([]string, error) {
	result := append([]string{}, existing...)
	allowed := strings.Split(string(whitelist), ",")
	for _, field := range changed {
		if whitelist == "" || !slices.Contains(allowed, field) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidProtectedField, field)
		}
		if !IsLocked(result, field) {
			result = append(result, field)
		}
	}
	slices.Sort(result)
	return slices.Compact(result), nil
}

// UnlockFields returns a sorted, deduplicated copy with the requested locks removed.
func UnlockFields(existing []string, fields ...string) []string {
	result := make([]string, 0, len(existing))
	for _, field := range existing {
		if !slices.Contains(fields, field) {
			result = append(result, field)
		}
	}
	slices.Sort(result)
	return slices.Compact(result)
}
