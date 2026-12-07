package importer

import (
	"encoding/json"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// Row is the independent, versioned export format, including explicitly nullable fields.
type Row struct {
	SchemaVersion   string                     `json:"schema_version"`
	SnapshotID      string                     `json:"snapshot_id"`
	RuleVersion     string                     `json:"rule_version"`
	WorkKey         string                     `json:"work_key"`
	TitlePrimary    string                     `json:"title_primary"`
	Titles          []works.LocalizedText      `json:"titles"`
	Aliases         []string                   `json:"aliases"`
	ReleaseDate     *string                    `json:"release_date"`
	Companies       []works.Company            `json:"companies"`
	ContentRating   string                     `json:"content_rating"`
	Intros          []works.LocalizedText      `json:"intros"`
	OfficialLinks   []works.ImportLink         `json:"official_links"`
	MediaCandidates []MediaCandidate           `json:"media_candidates"`
	FieldProvenance map[string]json.RawMessage `json:"field_provenance"`
	ExternalRefs    []works.ImportRef          `json:"external_refs"`
	Releases        []Release                  `json:"releases"`
	ReviewBasis     []ReviewBasis              `json:"review_basis"`
	ContentHash     string                     `json:"content_hash"`
}

type MediaCandidate struct {
	Kind     string          `json:"kind"`
	URL      string          `json:"url"`
	Width    *int            `json:"width"`
	Height   *int            `json:"height"`
	Sexual   json.RawMessage `json:"sexual"`
	Violence json.RawMessage `json:"violence"`
	Source   string          `json:"source"`
}

type Release struct {
	ReleaseKey         string   `json:"release_key"`
	ResourceRole       string   `json:"resource_role"`
	Languages          []string `json:"languages"`
	GameVersion        *string  `json:"game_version"`
	LocalizationType   string   `json:"localization_type"`
	LocalizationGroups []string `json:"localization_groups"`
	PlatformOrSource   string   `json:"platform_or_source"`
	EditionTags        []string `json:"edition_tags"`
	CensorshipTags     []string `json:"censorship_tags"`
	Mirrors            []Mirror `json:"mirrors"`
}

type Mirror struct {
	Provider  string  `json:"provider"`
	Namespace string  `json:"namespace"`
	SourceKey string  `json:"source_key"`
	Dir       string  `json:"dir"`
	Path      *string `json:"path"`
	Files     []File  `json:"files"`
}

type File struct {
	PartNo  int    `json:"part_no"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	PageURL string `json:"page_url"`
}

type ReviewBasis struct {
	UnitKey        string     `json:"unit_key"`
	SourceKey      string     `json:"source_key"`
	ReviewStatus   string     `json:"review_status"`
	DecisionSource string     `json:"decision_source"`
	RuleVersion    string     `json:"rule_version"`
	InputHash      string     `json:"input_hash"`
	CacheRefs      []CacheRef `json:"cache_refs"`
}

type CacheRef struct {
	CacheID      int64  `json:"cache_id"`
	ResponseHash string `json:"response_hash"`
}
