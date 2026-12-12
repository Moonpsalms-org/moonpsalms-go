package works

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/store"
)

func TestMetadataFillPlanProtectsBlanksLocksAndRating(t *testing.T) {
	suggestion := MetadataSuggestion{Title: " New ", Titles: []LocalizedText{{Lang: "ja", Value: " New ", Source: "untrusted"}}, Aliases: []string{"alias"}, Intros: []LocalizedText{{Lang: "en", Value: "intro"}}, ReleaseDate: "2025", Companies: []Company{{Name: "Studio", Role: "developer"}}, OfficialLinks: []ImportLink{{URL: "https://example.test"}, {URL: "https://bad.test?token=secret"}, {URL: "https://user:pass@bad.test"}}, ContentRating: "nsfw"}
	fields := []string{"title", "titles", "aliases", "intros", "release_date", "companies", "official_links"}
	for _, tt := range []struct {
		name                          string
		apply, locked, present, empty bool
	}{
		{name: "preview"}, {name: "apply", apply: true}, {name: "locked blank", apply: true, locked: true}, {name: "present", apply: true, present: true}, {name: "empty suggestion", apply: true, empty: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			row := store.Work{Title: " ", Titles: []byte(`[]`), Aliases: []string{}, Intros: []byte(`[]`), Companies: []byte(`[]`), OfficialLinks: []byte(`[]`), FieldProvenance: []byte(`{"keep":"manual"}`), LockedFields: []string{}, ContentRating: "sfw"}
			if tt.locked {
				row.LockedFields = slices.Clone(fields)
			}
			if tt.present {
				row.Title = "Existing"
				row.Titles = []byte(`[{"lang":"en","value":"Existing"}]`)
				row.Aliases = []string{"Existing"}
				row.Intros = []byte(`[{"lang":"en","value":"Existing"}]`)
				row.ReleaseDate = text("2020")
				row.Companies = []byte(`[{"name":"Existing"}]`)
				row.OfficialLinks = []byte(`[{"url":"https://existing.test"}]`)
			}
			before, marshalErr := json.Marshal(row)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			in := MetadataFillInput{Source: "vndb", Apply: tt.apply, Suggestion: suggestion}
			if tt.empty {
				in.Suggestion = MetadataSuggestion{}
			}
			result, err := planMetadataFill(&row, in)
			if err != nil {
				t.Fatal(err)
			}
			if !tt.locked && !tt.present && !tt.empty {
				if !slices.Equal(result.CandidateFields, fields) {
					t.Fatalf("got candidates=%v, want %v", result.CandidateFields, fields)
				}
				if tt.apply {
					if !slices.Equal(result.FilledFields, fields) || row.Title != "New" || row.ContentRating != "sfw" || len(row.LockedFields) != 0 {
						t.Fatalf("unexpected fill: row=%+v result=%+v", row, result)
					}
					var links []OfficialLink
					if err := json.Unmarshal(row.OfficialLinks, &links); err != nil || len(links) != 1 || links[0].Origin != "import" {
						t.Fatalf("unsafe links or wrong origin: %+v %v", links, err)
					}
					var provenance map[string]string
					if err := json.Unmarshal(row.FieldProvenance, &provenance); err != nil || provenance["keep"] != "manual" {
						t.Fatalf("provenance: %v %v", provenance, err)
					}
					for _, field := range fields {
						if provenance[field] != "vndb" {
							t.Fatalf("missing provenance for %s", field)
						}
					}
				}
			}
			if !tt.apply || tt.locked || tt.present || tt.empty {
				after, marshalErr := json.Marshal(row)
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				if !bytes.Equal(before, after) || len(result.FilledFields) != 0 {
					t.Fatal("preview or skipped field changed row")
				}
			}
			if tt.locked || tt.present || tt.empty {
				wantReason := "locked"
				if tt.present {
					wantReason = "present"
				}
				if tt.empty {
					wantReason = "empty_suggestion"
				}
				if len(result.CandidateFields) != 0 || len(result.SkippedFields) != 7 {
					t.Fatalf("unexpected skip plan: %+v", result)
				}
				for i, skip := range result.SkippedFields {
					if skip.Field != fields[i] || skip.Reason != wantReason {
						t.Fatalf("skip[%d]=%+v, want %s/%s", i, skip, fields[i], wantReason)
					}
				}
			}
		})
	}

	t.Run("mixed skip priority and NUL/UTF-8 sanitization", func(t *testing.T) {
		label := "  Site\x00\xff "
		row := store.Work{
			Title:           "Existing",
			Titles:          []byte(`[]`),
			Aliases:         []string{"ExistingAlias"},
			Intros:          []byte(`[]`),
			Companies:       []byte(`[]`),
			OfficialLinks:   []byte(`[]`),
			FieldProvenance: []byte(`{"title":"manual"}`),
			LockedFields:    []string{"title", "titles"},
			ContentRating:   "sfw",
		}
		mixedSuggestion := MetadataSuggestion{
			Title:         "Ignored",
			ReleaseDate:   "2025\x00-04\xff",
			Companies:     []Company{{Name: "Stu\x00dio\xff", Role: "dev\x00eloper"}},
			OfficialLinks: []ImportLink{{URL: "https://example.test", Label: &label}, {URL: "https://bad\x00.example.test"}},
			ContentRating: "nsfw",
		}
		result, err := planMetadataFill(&row, MetadataFillInput{Source: "nextmoe", Apply: true, Suggestion: mixedSuggestion})
		if err != nil {
			t.Fatalf("planMetadataFill: got err=%v, want nil", err)
		}
		wantCandidates := []string{"release_date", "companies", "official_links"}
		wantSkips := []MetadataFieldSkip{
			{Field: "title", Reason: "locked"},
			{Field: "titles", Reason: "locked"},
			{Field: "aliases", Reason: "present"},
			{Field: "intros", Reason: "empty_suggestion"},
		}
		if !slices.Equal(result.CandidateFields, wantCandidates) || !slices.Equal(result.FilledFields, wantCandidates) || !slices.Equal(result.SkippedFields, wantSkips) {
			t.Fatalf("mixed plan: got candidates=%v filled=%v skipped=%+v", result.CandidateFields, result.FilledFields, result.SkippedFields)
		}
		if row.ContentRating != "sfw" || !slices.Equal(row.LockedFields, []string{"title", "titles"}) || row.ReleaseDate.String != "2025-04" {
			t.Fatalf("mixed row state: rating=%q locks=%v date=%q", row.ContentRating, row.LockedFields, row.ReleaseDate.String)
		}
		if strings.Contains(string(row.Companies), `\u0000`) || strings.Contains(string(row.OfficialLinks), `\u0000`) {
			t.Fatalf("NUL leaked into JSONB: companies=%s links=%s", row.Companies, row.OfficialLinks)
		}
		var links []OfficialLink
		if err := json.Unmarshal(row.OfficialLinks, &links); err != nil || len(links) != 1 || links[0].Label == nil || *links[0].Label != "Site" {
			t.Fatalf("sanitized links: got %+v err=%v", links, err)
		}
		var provenance map[string]string
		if err := json.Unmarshal(row.FieldProvenance, &provenance); err != nil || provenance["title"] != "manual" || provenance["release_date"] != "nextmoe" || provenance["companies"] != "nextmoe" || provenance["official_links"] != "nextmoe" {
			t.Fatalf("provenance: got %v err=%v", provenance, err)
		}
	})

	service := NewService(nil)
	for _, apply := range []bool{false, true} {
		if _, err := service.FillWorkMetadata(t.Context(), "invalid", MetadataFillInput{Source: "vndb", Apply: apply}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("invalid work ID: %v", err)
		}
		if _, err := service.FillWorkMetadata(t.Context(), "9007199254740991", MetadataFillInput{Source: "other", Apply: apply}); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("invalid source: %v", err)
		}
	}
}

func TestMetadataSuggestionDeduplicatesLinksAndCompanyRoles(t *testing.T) {
	label := "官方网站"
	in := MetadataSuggestion{
		Companies: []Company{{Name: "Studio", Role: "brand"}, {Name: "Studio", Role: "developer"}, {Name: "Studio", Role: "publisher"}},
		OfficialLinks: []ImportLink{
			{URL: "https://www.example.test/game/index.html?b=2&a=1", Label: &label},
			{URL: "http://EXAMPLE.test/game/?a=1&b=2"},
			{URL: "https://example.test/game?a=2&b=2"},
		},
	}
	got := normalizeFillSuggestion(in, "nextmoe")
	want := []Company{{Name: "Studio", Role: "developer"}, {Name: "Studio", Role: "publisher"}}
	if !slices.Equal(got.Companies, want) || len(got.OfficialLinks) != 2 || got.OfficialLinks[0].Label == nil || *got.OfficialLinks[0].Label != label || got.OfficialLinks[0].Source != "nextmoe" {
		t.Fatalf("normalized suggestion: got %+v, want companies=%v and two unique links with first label", got, want)
	}
}
