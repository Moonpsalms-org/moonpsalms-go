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
)

// IsLocked reports whether a field is protected from import updates.
func IsLocked(fields []string, field string) bool { return slices.Contains(fields, field) }
