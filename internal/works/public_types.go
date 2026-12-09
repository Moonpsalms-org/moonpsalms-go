package works

import "time"

// PublicWorkFilter selects visible works using literal, case-insensitive title
// and alias substrings. Zero pagination values default to page 1 and size 20.
// Callers must provide valid channel/rating values and positive bounded pagination.
type PublicWorkFilter struct {
	Channel, ContentRating, Q string
	Page, PageSize            int64
}

type PublicWorkList struct {
	Items                 []PublicWorkSummary
	Page, PageSize, Total int64
}

type PublicWorkSummary struct {
	ID, Slug, Channel, Title, ContentRating string
	ReleaseDate                             *string
	Cover                                   *PublicMedia
	UpdatedAt                               time.Time
}

// PublicWork contains only visible domain data from one database snapshot.
// Media storage keys remain internal to the transport adapter; URL formatting
// belongs to the caller. Returned slices are owned by the caller.
type PublicWork struct {
	PublicWorkSummary
	Titles, Intros []LocalizedText
	Aliases        []string
	Companies      []Company
	OfficialLinks  []ImportLink
	Banner         *PublicMedia
	Screenshots    []PublicMedia
	ReleaseGroups  []PublicReleaseGroup
}

// PublicMedia carries the storage identity, never an HTTP origin or signed URL.
type PublicMedia struct {
	ID, StorageKey, ContentType, SafetyLevel string
	Width, Height                            *int32
}

type PublicReleaseGroup struct {
	DisplayGroup string
	Releases     []PublicRelease
}

type PublicRelease struct {
	ID, Title, ResourceRole, LocalizationType, Platform, Censorship string
	Languages, LocalizationGroups, EditionTags                      []string
	GameVersion, Notes                                              *string
	Mirrors                                                         []PublicMirror
}

type PublicMirror struct {
	ID, Provider                            string
	URL, ExtractCode, ExtractPassword, Note *string
	FileSizeBytes                           *int64
	IsRecommended                           bool
	Files                                   []ImportFile
}
