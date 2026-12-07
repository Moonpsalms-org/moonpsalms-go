package works

import (
	"github.com/jackc/pgx/v5/pgtype"
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/store"
)

func TestImportRules(t *testing.T) {
	for _, tt := range []struct {
		name      string
		languages []string
		want      string
	}{
		{"simplified", []string{"en", "zh-Hans"}, "official_zh"},
		{"traditional", []string{"zh-Hant"}, "official_zh"},
		{"without chinese", []string{"en", "ja"}, "raw"},
	} {
		t.Run("multi/"+tt.name, func(t *testing.T) {
			v := normalizeRelease(ImportRelease{ResourceRole: "main", LocalizationType: "multi", Languages: tt.languages, PlatformOrSource: "pc"}, "nsfw", store.ResourceRelease{})
			if v.LocalizationType != tt.want {
				t.Fatalf("localization type: got %q, want %q", v.LocalizationType, tt.want)
			}
		})
	}
	for _, tt := range []struct {
		input, platform string
		tags            []string
	}{
		{"steam", "pc", []string{"steam"}}, {"dl", "pc", []string{"steam", "dl"}}, {"dvd_bd", "pc", []string{"steam", "dvd_bd"}}, {"emulator", "other", []string{"steam"}}, {"android", "android", []string{"steam"}},
	} {
		t.Run("platform/"+tt.input, func(t *testing.T) {
			v := normalizeRelease(ImportRelease{ResourceRole: "main", PlatformOrSource: tt.input, EditionTags: []string{"steam"}}, "nsfw", store.ResourceRelease{})
			if v.Platform != tt.platform || !slices.Equal(v.EditionTags, tt.tags) {
				t.Fatalf("platform and tags: got platform=%q tags=%v, want platform=%q tags=%v", v.Platform, v.EditionTags, tt.platform, tt.tags)
			}
		})
	}
	for _, tt := range []struct{ tag, rating, role, want string }{
		{"無修正", "nsfw", "main", "uncensored"}, {"无修", "nsfw", "main", "uncensored"}, {"無碼", "nsfw", "main", "uncensored"},
		{"无码", "nsfw", "main", "uncensored"}, {"有码", "nsfw", "main", "censored"}, {"有碼", "nsfw", "main", "censored"},
		{"uncensored", "nsfw", "main", "uncensored"}, {"", "nsfw", "main", "unknown"}, {"無修正", "sfw", "main", "na"},
		{"無修正", "nsfw", "ost", "na"}, {"", "nsfw", "tool", "na"},
	} {
		t.Run("censorship/"+tt.tag+"/"+tt.rating+"/"+tt.role, func(t *testing.T) {
			v := normalizeRelease(ImportRelease{ResourceRole: tt.role, CensorshipTags: []string{tt.tag}}, tt.rating, store.ResourceRelease{})
			if v.Censorship != tt.want {
				t.Fatalf("censorship: got %q, want %q", v.Censorship, tt.want)
			}
		})
	}
	for _, tt := range []struct{ role, group string }{
		{"main", "base"}, {"dlc", "base"}, {"patch", "patch_tool"}, {"save", "patch_tool"}, {"mod", "patch_tool"}, {"tool", "patch_tool"}, {"ost", "extra"}, {"artbook_extra", "extra"}, {"doc", "extra"}, {"other", "extra"},
	} {
		t.Run("group/"+tt.role, func(t *testing.T) {
			v := normalizeRelease(ImportRelease{ResourceRole: tt.role, PlatformOrSource: "pc", LocalizationType: "raw"}, "nsfw", store.ResourceRelease{})
			if v.DisplayGroup != tt.group || v.Title == "" {
				t.Fatalf("group and title: got group=%q title=%q, want group=%q and nonempty title", v.DisplayGroup, v.Title, tt.group)
			}
		})
	}
	for _, tt := range []struct{ title, want string }{
		{"Hello--- World!", "hello-world-key"},
		{"...", "work-key"},
		{"你好—世界", "你好-世界-key"},
		{"A " + strings.Repeat("b", 90), "a-" + strings.Repeat("b", 78) + "-key"},
	} {
		t.Run("slug/"+tt.title, func(t *testing.T) {
			if got := importSlug(tt.title, "key"); got != tt.want {
				t.Fatalf("slug: got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReleaseSourceLocks(t *testing.T) {
	for _, tt := range []struct {
		name                     string
		prior                    store.ResourceRelease
		group, title, censorship string
	}{
		{"role", store.ResourceRelease{ResourceRole: "ost", LockedFields: []string{ReleaseFieldResourceRole}}, "extra", "原声带 · pc · raw", "na"},
		{"languages", store.ResourceRelease{Languages: []string{"zh-Hant"}, LockedFields: []string{ReleaseFieldLanguages}}, "base", "本体 · pc · official_zh", "uncensored"},
		{"source fields", store.ResourceRelease{Platform: "linux", LocalizationType: "fan_zh", GameVersion: pgtype.Text{String: "v2", Valid: true}, LockedFields: []string{ReleaseFieldPlatform, ReleaseFieldLocalizationType, ReleaseFieldGameVersion}}, "base", "本体 · linux · fan_zh · v2", "uncensored"},
		{"derived fields", store.ResourceRelease{DisplayGroup: "extra", Title: "manual", Censorship: "censored", LockedFields: []string{ReleaseFieldDisplayGroup, ReleaseFieldTitle, ReleaseFieldCensorship}}, "extra", "manual", "censored"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := ImportRelease{ResourceRole: "main", LocalizationType: "multi", Languages: []string{"ja"}, PlatformOrSource: "steam", CensorshipTags: []string{"uncensored"}}
			got := normalizeRelease(input, "nsfw", tt.prior)
			if got.DisplayGroup != tt.group || got.Title != tt.title || got.Censorship != tt.censorship {
				t.Fatalf("derived fields: got %+v, want group=%q title=%q censorship=%q", got, tt.group, tt.title, tt.censorship)
			}
		})
	}
	prior := store.ResourceRelease{EditionTags: []string{"manual"}, LockedFields: []string{ReleaseFieldEditionTags}}
	got := normalizeRelease(ImportRelease{PlatformOrSource: "steam", EditionTags: []string{"source"}}, "sfw", prior)
	if !slices.Equal(got.EditionTags, prior.EditionTags) {
		t.Fatalf("locked edition tags: got %v, want %v", got.EditionTags, prior.EditionTags)
	}
}
