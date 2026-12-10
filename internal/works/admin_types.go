package works

import (
	"encoding/json"
	"time"
)

// PatchField is a transport-independent three-state update: Set=false preserves
// the current value, Set && !Valid explicitly clears a nullable field, and
// Set && Valid supplies Value. Non-nullable fields reject explicit clearing.
type PatchField[T any] struct {
	Set, Valid bool
	Value      T
}

// OfficialLink preserves ownership metadata for manual/import link merging.
type OfficialLink struct {
	ImportLink
	Origin string `json:"origin"`
}

// WorkInput creates a draft; empty Slug requests a generated identifier.
// Input slices are borrowed read-only for the duration of the call.
type WorkInput struct {
	Slug, Channel, Title, ContentRating string
	Titles, Intros                      []LocalizedText
	Aliases                             []string
	ReleaseDate                         *string
	Companies                           []Company
	OfficialLinks                       []OfficialLink
}

// WorkPatch changes only specified fields. UnlockFields accepts WorkLockKeys;
// changing and unlocking the same field in one request is rejected.
type WorkPatch struct {
	Slug, Channel, Title, ContentRating, CoverMediaID, ReleaseDate PatchField[string]
	Titles, Intros                                                 PatchField[[]LocalizedText]
	Aliases                                                        PatchField[[]string]
	Companies                                                      PatchField[[]Company]
	OfficialLinks                                                  PatchField[[]OfficialLink]
	UnlockFields                                                   []string
}

// ReleaseInput describes a new manual draft beneath an existing work.
type ReleaseInput struct {
	DisplayGroup, ResourceRole, Title, LocalizationType, Platform, Censorship string
	Languages, LocalizationGroups, EditionTags                                []string
	GameVersion, Notes                                                        *string
	SortOrder                                                                 int32
}

// ReleasePatch uses normalized actual changes and ReleaseLockKeys.
type ReleasePatch struct {
	DisplayGroup, ResourceRole, Title, LocalizationType, Platform, Censorship, GameVersion, Notes, PublicationState PatchField[string]
	Languages, LocalizationGroups, EditionTags                                                                      PatchField[[]string]
	SortOrder                                                                                                       PatchField[int32]
	UnlockFields                                                                                                    []string
}

// MirrorInput requires exactly one URL or nonempty consecutive file list.
type MirrorInput struct {
	Provider, AvailabilityState             string
	URL, ExtractCode, ExtractPassword, Note *string
	Files                                   []ImportFile
	FileSizeBytes                           *int64
	IsRecommended                           bool
	SortOrder                               int32
}

// MirrorPatch merges URL and Files as one endpoints value before validation.
type MirrorPatch struct {
	Provider, AvailabilityState, URL, ExtractCode, ExtractPassword, Note PatchField[string]
	Files                                                                PatchField[[]ImportFile]
	FileSizeBytes                                                        PatchField[int64]
	IsRecommended                                                        PatchField[bool]
	SortOrder                                                            PatchField[int32]
	UnlockFields                                                         []string
}
type AdminWorkFilter struct {
	PublicWorkFilter
	PublicationState string
}
type AdminWorkSummary struct {
	PublicWorkSummary
	CoverMediaID     *string
	PublicationState string
	PublishedAt      *time.Time
}
type AdminWorkList struct {
	Items                 []AdminWorkSummary
	Page, PageSize, Total int64
}

// AdminWork is a caller-owned management view of the non-deleted aggregate.
// It includes all child publication/availability states and external references.
type AdminWork struct {
	AdminWorkSummary
	Titles, Intros  []LocalizedText
	Aliases         []string
	Companies       []Company
	OfficialLinks   []OfficialLink
	LockedFields    []string
	FieldProvenance map[string]json.RawMessage
	Media           []ManagedMedia
	Releases        []AdminRelease
	ExternalRefs    []AdminExternalRef
	CreatedAt       time.Time
}
type AdminRelease struct {
	ID, Title, ResourceRole, LocalizationType, Platform, Censorship string
	Languages, LocalizationGroups, EditionTags                      []string
	GameVersion, Notes                                              *string
	WorkID, DisplayGroup, PublicationState                          string
	PublishedAt                                                     *time.Time
	LockedFields                                                    []string
	Imported                                                        bool
	SortOrder                                                       int32
	Mirrors                                                         []AdminMirror
	CreatedAt, UpdatedAt                                            time.Time
}
type AdminMirror struct {
	PublicMirror
	ReleaseID, AvailabilityState string
	LockedFields                 []string
	Imported                     bool
	SortOrder                    int32
	CreatedAt, UpdatedAt         time.Time
}
type AdminExternalRef struct {
	ID, EntityType, EntityID, Source, ExternalEntityKind, ExternalID, Origin string
	CreatedAt, UpdatedAt                                                     time.Time
}
