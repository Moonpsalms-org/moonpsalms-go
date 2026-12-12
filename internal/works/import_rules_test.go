package works

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
		{"steam", "pc", []string{"Steam 版"}}, {"dl", "pc", []string{"Steam 版", "DL 版"}}, {"dvd_bd", "pc", []string{"Steam 版", "DVD/BD 版"}}, {"emulator", "other", []string{"Steam 版"}}, {"android", "android", []string{"Steam 版"}},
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

}

func TestReleaseSourceLocks(t *testing.T) {
	for _, tt := range []struct {
		name                     string
		prior                    store.ResourceRelease
		group, title, censorship string
	}{
		{"role", store.ResourceRelease{ResourceRole: "ost", LockedFields: []string{ReleaseFieldResourceRole}}, "extra", "原声带 · PC · 原版生肉", "na"},
		{"languages", store.ResourceRelease{Languages: []string{"zh-Hant"}, LockedFields: []string{ReleaseFieldLanguages}}, "base", "本体 · PC · 官方中文", "uncensored"},
		{"source fields", store.ResourceRelease{Platform: "linux", LocalizationType: "fan_zh", GameVersion: pgtype.Text{String: "v2", Valid: true}, LockedFields: []string{ReleaseFieldPlatform, ReleaseFieldLocalizationType, ReleaseFieldGameVersion}}, "base", "本体 · Linux · 民间汉化 · v2", "uncensored"},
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

func TestReleaseTitleAndEditionQuality(t *testing.T) {
	version := "ver2.1"
	input := ImportRelease{
		ResourceRole: "main", PlatformOrSource: "steam", LocalizationType: "fan_zh",
		EditionTags:        []string{"18禁ゲーム", "一般ゲーム", "同人ゲーム", " steam ", "STEAM 版", "DL", "dl 版", "dvd_bd", "DVD/BD  版", "FHD Re Eternity", "Ultra Edition", "重制版", "完全版"},
		LocalizationGroups: []string{"绿茶汉化组", "REN'PY REWRITE", "协力组", "renpy rewrite"}, GameVersion: &version,
	}
	for _, tt := range []struct {
		name   string
		prior  store.ResourceRelease
		title  string
		tags   []string
		groups []string
	}{
		{"unlocked", store.ResourceRelease{}, "本体 · PC · 民间汉化（绿茶汉化组 / 协力组） · FHD Re Eternity · Ultra Edition · 重制版 · 完全版 · Ren'Py rewrite · ver2.1", []string{"Steam 版", "DL 版", "DVD/BD 版", "FHD Re Eternity", "Ultra Edition", "重制版", "完全版", "Ren'Py rewrite"}, []string{"绿茶汉化组", "协力组"}},
		{"locked edition and groups", store.ResourceRelease{EditionTags: []string{"完全版", "steam"}, LocalizationGroups: []string{"人工组"}, LockedFields: []string{ReleaseFieldEditionTags, ReleaseFieldLocalizationGroups}}, "本体 · PC · 民间汉化（人工组） · 完全版 · ver2.1", []string{"完全版", "steam"}, []string{"人工组"}},
		{"locked title", store.ResourceRelease{Title: "人工标题", LockedFields: []string{ReleaseFieldTitle}}, "人工标题", []string{"Steam 版", "DL 版", "DVD/BD 版", "FHD Re Eternity", "Ultra Edition", "重制版", "完全版", "Ren'Py rewrite"}, []string{"绿茶汉化组", "协力组"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeRelease(input, "sfw", tt.prior)
			if got.Title != tt.title || !slices.Equal(got.EditionTags, tt.tags) || !slices.Equal(got.LocalizationGroups, tt.groups) || got.Censorship != "na" {
				t.Fatalf("release: got %+v, want title=%q tags=%v groups=%v censorship=na", got, tt.title, tt.tags, tt.groups)
			}
			if input.EditionTags[0] != "18禁ゲーム" || input.LocalizationGroups[1] != "REN'PY REWRITE" {
				t.Fatal("normalization mutated borrowed input")
			}
		})
	}
	for platform, label := range map[string]string{"pc": "PC", "krkr": "Kirikiri", "tyranor": "Tyranor", "ons": "ONScripter", "android": "Android", "psp": "PSP", "switch": "Switch", "macos": "macOS", "linux": "Linux", "other": "其他平台", "none": "无平台"} {
		for localization, languageLabel := range map[string]string{"official_zh": "官方中文", "fan_zh": "民间汉化", "raw": "原版生肉", "ai_or_mtl": "机翻/AI汉化", "none": "无语言依赖", "unknown": "语言未知"} {
			t.Run(platform+"/"+localization, func(t *testing.T) {
				got := normalizeRelease(ImportRelease{ResourceRole: "main", PlatformOrSource: platform, LocalizationType: localization}, "sfw", store.ResourceRelease{})
				want := "本体 · " + label + " · " + languageLabel
				if got.Title != want {
					t.Fatalf("title: got %q, want %q", got.Title, want)
				}
			})
		}
	}
}
