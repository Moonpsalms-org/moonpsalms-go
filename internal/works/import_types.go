package works

import "encoding/json"

type ImportAggregate struct {
	WorkKey         string
	Channel         string
	Title           string
	Titles          json.RawMessage
	Aliases         []string
	Intros          json.RawMessage
	ReleaseDate     *string
	Companies       json.RawMessage
	OfficialLinks   []ImportLink
	ContentRating   string
	FieldProvenance map[string]json.RawMessage
	ContentHash     string
	ExternalRefs    []ImportRef
	Releases        []ImportRelease
}

type ImportLink struct {
	URL    string  `json:"url"`
	Source string  `json:"source"`
	Label  *string `json:"label,omitempty"`
	Origin string  `json:"origin"`
}

type ImportRef struct {
	Source     string `json:"source"`
	EntityKind string `json:"entity_kind"`
	ExternalID string `json:"external_id"`
}

type ImportRelease struct {
	ReleaseKey         string
	ResourceRole       string
	LocalizationType   string
	Languages          []string
	PlatformOrSource   string
	GameVersion        *string
	LocalizationGroups []string
	EditionTags        []string
	CensorshipTags     []string
	Mirrors            []ImportMirror
}

type ImportMirror struct {
	Provider  string
	SourceKey string
	Files     []ImportFile
}

type ImportFile struct {
	PartNo int    `json:"part_no"`
	Name   string `json:"name"`
	URL    string `json:"url"`
}

type ImportSkip struct {
	Entity string `json:"entity"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

type ImportResult struct {
	Status  string       `json:"status"`
	WorkID  string       `json:"work_id,omitempty"`
	Skipped []ImportSkip `json:"skipped,omitempty"`
}
