package works

import "slices"

// Field names protected from import updates.
const (
	WorkFieldTitle         = "title"
	WorkFieldTitles        = "titles"
	WorkFieldAliases       = "aliases"
	WorkFieldIntros        = "intros"
	WorkFieldReleaseDate   = "release_date"
	WorkFieldCompanies     = "companies"
	WorkFieldOfficialLinks = "official_links"
	WorkFieldContentRating = "content_rating"
	WorkFieldCoverMediaID  = "cover_media_id"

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
	MirrorFieldEndpoints           = "endpoints"
)

// WorkLockKeys returns the import-overwritable work columns accepted for unlocking.
func WorkLockKeys() []string {
	return []string{WorkFieldTitle, WorkFieldTitles, WorkFieldAliases, WorkFieldIntros, WorkFieldReleaseDate, WorkFieldCompanies, WorkFieldOfficialLinks, WorkFieldContentRating, WorkFieldCoverMediaID}
}

// ReleaseLockKeys returns the import-overwritable release columns.
func ReleaseLockKeys() []string {
	return []string{ReleaseFieldDisplayGroup, ReleaseFieldResourceRole, ReleaseFieldTitle, ReleaseFieldLocalizationType, ReleaseFieldLanguages, ReleaseFieldPlatform, ReleaseFieldGameVersion, ReleaseFieldLocalizationGroups, ReleaseFieldEditionTags, ReleaseFieldCensorship}
}

// MirrorLockKeys returns the grouped import-overwritable mirror endpoints.
func MirrorLockKeys() []string { return []string{MirrorFieldEndpoints} }

// IsLocked reports whether a field is protected from import updates.
func IsLocked(fields []string, field string) bool { return slices.Contains(fields, field) }
