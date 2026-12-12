package metadata_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/metadata"
)

func fetchSuggestion(t *testing.T, source string, payload any) metadata.Suggestion {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(encoded) }))
	t.Cleanup(server.Close)
	id := "1"
	if source == "vndb" {
		id = "v1"
	}
	got, err := metadata.NewClient(metadata.Options{VNDBBaseURL: server.URL, BangumiBaseURL: server.URL, NextMoeBaseURL: server.URL}).Fetch(t.Context(), source, id)
	if err != nil {
		t.Fatalf("Fetch: got %v, want nil", err)
	}
	return got
}

func TestNextMoeTitleAndAliasQuality(t *testing.T) {
	for _, tt := range []struct {
		name, body, title string
		aliases           []string
	}{
		{"split Chinese titles and recover unlabeled aliases", `{"localized":{"zh-Hans":{"value":"月之门Ⅲ | 月之扉"}},"titles":[{"lang":"ja","value":"月の扉Ⅲ"},{"lang":"","value":"Moon Door"},{"lang":"","value":"月之门III"},{"lang":"","value":"Machine","is_machine":true},{"lang":"","value":"Moon OST"},{"lang":"","value":"Moon Soundtrack"},{"lang":"","value":"Moon Artbook"},{"lang":"","value":"Moon Drama CD"}]}`, "月之门Ⅲ", []string{"Moon Door", "月の扉III", "月の扉Ⅲ", "月之扉", "月之门III"}},
		{"quote and wave equivalence", `{"titles":[{"lang":"zh-Hans","value":"Hero's ~ Tale"},{"lang":"","value":"Hero’s ～ Tale"},{"lang":"","value":"Other’s〜Story"},{"lang":"","value":"Other's~Story"}]}`, "Hero's ~ Tale", []string{"Other’s〜Story"}},
		{"split display name fallback", `{"display_name":"月之门 | 月之扉"}`, "月之门", []string{"月之扉"}},
		{"exclude ancillary aliases", `{"display_name":"Moon","titles":[{"lang":"","value":"Moon Original Soundtrack"},{"lang":"","value":"Moon Fanbook"},{"lang":"","value":"Moon Vocal Collection"},{"lang":"","value":"Moon Vocal Album"},{"lang":"","value":"Moon OST"},{"lang":"","value":"Moon Artbook"},{"lang":"","value":"Moon DramaCD"},{"lang":"","value":"Moon Fanbooklet"}]}`, "Moon", []string{"Moon Fanbooklet"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			if err := json.Unmarshal([]byte(tt.body), &body); err != nil {
				t.Fatal(err)
			}
			got := fetchSuggestion(t, "nextmoe", body)
			if got.Title != tt.title || !slices.Equal(got.Aliases, tt.aliases) || slices.ContainsFunc(got.Titles, func(t metadata.Text) bool { return strings.Contains(t.Value, " | ") }) {
				t.Fatalf("titles and aliases: got %+v, want title=%q aliases=%v", got, tt.title, tt.aliases)
			}
		})
	}
	for _, tt := range []struct{ roman, ascii string }{{"Ⅰ", "I"}, {"Ⅱ", "II"}, {"Ⅲ", "III"}, {"Ⅳ", "IV"}, {"Ⅴ", "V"}, {"Ⅵ", "VI"}, {"Ⅶ", "VII"}, {"Ⅷ", "VIII"}, {"Ⅸ", "IX"}, {"Ⅹ", "X"}, {"Ⅺ", "XI"}, {"Ⅻ", "XII"}} {
		t.Run("Roman/"+tt.roman, func(t *testing.T) {
			got := fetchSuggestion(t, "nextmoe", map[string]any{"display_name": "Story " + tt.roman})
			if !slices.Equal(got.Aliases, []string{"Story " + tt.ascii}) {
				t.Fatalf("Roman aliases: got %v, want Story %s", got.Aliases, tt.ascii)
			}
		})
	}
}

func TestIntroductionCleanupAcrossSources(t *testing.T) {
	raw := "[b]A&#x20;&amp;&#32;B&nbsp;&quot;C&quot;[/b]\r\n\\[choice\\] \\~\\\r\nLine\u00a0two\\\r\n[b][From [url=https://example.test]official site[/url]][/b]"
	want := "A & B \"C\"\n[choice] ~\nLine two"
	for _, source := range []string{"vndb", "bangumi", "nextmoe"} {
		t.Run(source, func(t *testing.T) {
			payload := map[string]any{}
			switch source {
			case "vndb":
				payload["results"] = []map[string]any{{"description": raw}}
			case "bangumi":
				payload["summary"] = raw
			case "nextmoe":
				payload["intros"] = []map[string]any{{"lang": "en", "value": raw}}
			}
			got := fetchSuggestion(t, source, payload)
			if len(got.Intros) != 1 || got.Intros[0].Value != want {
				t.Fatalf("intro cleanup: got %+v, want %q", got.Intros, want)
			}
		})
	}
}

func TestNextMoeJapaneseIntroRelocatesChinese(t *testing.T) {
	for _, tt := range []struct {
		name, chinese, want string
		machine             bool
	}{
		{"missing Chinese", "", "这是一个游戏简介。\n我们发现新的故事。", false},
		{"replace machine Chinese", "机翻", "这是一个游戏简介。\n我们发现新的故事。", true},
		{"keep native Chinese", "人工中文简介", "人工中文简介", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			japanese := "原画／声\n独占・残響・湿地・危惧・装甲・蛮族・随想・断章・楼閣・蓬莱\nこれは日本語です。"
			intros := []map[string]any{{"lang": "ja", "value": japanese + "\n\n这是一个游戏简介。\n我们发现新的故事。"}}
			if tt.chinese != "" {
				intros = append(intros, map[string]any{"lang": "zh-Hans", "value": tt.chinese, "is_machine": tt.machine})
			}
			got := fetchSuggestion(t, "nextmoe", map[string]any{"intros": intros})
			if len(got.Intros) != 2 || got.Intros[0].Lang != "ja" || got.Intros[0].Value != japanese || got.Intros[1].Value != tt.want || got.Intros[1].IsMachine {
				t.Fatalf("mixed intro: got %+v, want preserved Japanese and native Chinese=%q", got.Intros, tt.want)
			}
		})
	}
}

func TestNextMoeJapaneseIntroParagraphClassification(t *testing.T) {
	for _, tt := range []struct{ name, intro, japanese, chinese string }{
		{
			name:     "multiline Chinese paragraph keeps every sentence together",
			intro:    "これは日本語の紹介です。\n\n山里的少女在山中生活了多年，她的故事在这里展开。\n　来到城市的少年，与生活在现代社会的两位魔女萍水相逢。\n　古老山川的少女往事如月下流水静静展開。\n \t\n\n世界観",
			japanese: "これは日本語の紹介です。\n\n世界観",
			chinese:  "山里的少女在山中生活了多年，她的故事在这里展开。\n　来到城市的少年，与生活在现代社会的两位魔女萍水相逢。\n　古老山川的少女往事如月下流水静静展開。",
		},
		{
			name:     "Chinese particles classify paragraphs without simplified forms",
			intro:    "世界観\n\n山里的少女在山中生活了多年。\n她的故事在山中一天天地延伸。\n\n東西南北上下左右春夏秋冬山川草木",
			japanese: "世界観\n\n東西南北上下左右春夏秋冬山川草木",
			chinese:  "山里的少女在山中生活了多年。\n她的故事在山中一天天地延伸。",
		},
		{
			name:     "kana protects the entire paragraph",
			intro:    "これは日本語です。\n这是一个游戏简介，我们发现新的故事。",
			japanese: "これは日本語です。\n这是一个游戏简介，我们发现新的故事。",
		},
		{
			name:     "fourteen Han characters remain Japanese",
			intro:    "这这天地玄黄宇宙洪荒日月盈昃",
			japanese: "这这天地玄黄宇宙洪荒日月盈昃",
		},
		{
			name:    "fifteen Han characters can be relocated",
			intro:   "这这天地玄黄宇宙洪荒日月盈昃辰",
			chinese: "这这天地玄黄宇宙洪荒日月盈昃辰",
		},
		{
			name:    "two added simplified indicators suffice",
			intro:   "与两天地玄黄宇宙洪荒日月盈昃辰",
			chinese: "与两天地玄黄宇宙洪荒日月盈昃辰",
		},
		{
			name:     "one simplified indicator does not suffice",
			intro:    "这天地玄黄宇宙洪荒日月盈昃辰宿",
			japanese: "这天地玄黄宇宙洪荒日月盈昃辰宿",
		},
		{
			name:     "two Chinese particles do not suffice",
			intro:    "的的天地玄黄宇宙洪荒日月盈昃辰",
			japanese: "的的天地玄黄宇宙洪荒日月盈昃辰",
		},
		{
			name:    "three Chinese particles suffice",
			intro:   "的了是天地玄黄宇宙洪荒日月盈昃",
			chinese: "的了是天地玄黄宇宙洪荒日月盈昃",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := fetchSuggestion(t, "nextmoe", map[string]any{"intros": []map[string]any{{"lang": "ja", "value": tt.intro}}})
			var japanese, chinese string
			for _, intro := range got.Intros {
				switch intro.Lang {
				case "ja":
					japanese = intro.Value
				case "zh-Hans":
					chinese = intro.Value
				}
			}
			if japanese != tt.japanese || chinese != tt.chinese {
				t.Fatalf("paragraph classification: got ja=%q zh-Hans=%q, want ja=%q zh-Hans=%q", japanese, chinese, tt.japanese, tt.chinese)
			}
		})
	}
}

func TestNextMoeCompaniesConvergeRolesAndRemoveStores(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       []metadata.Company
	}{
		{"role precedence and stable dedup", `[{"display_name":" A ","attribution_role":"circle","company_kind":"publisher"},{"display_name":"A","attribution_role":"brand"},{"display_name":"A","attribution_role":"developer"},{"display_name":"A","attribution_role":"publisher"},{"display_name":"B","company_kind":"publisher"},{"display_name":"C","attribution_role":"other"},{"display_name":" ","attribution_role":"publisher"}]`, []metadata.Company{{Name: "A", Role: "developer"}, {Name: "A", Role: "publisher"}, {Name: "B", Role: "publisher"}, {Name: "C", Role: "developer"}}},
		{"only stores remain", `[{"display_name":"DLsite","attribution_role":"publisher"},{"display_name":"Steam","company_kind":"publisher"},{"display_name":"Steam","company_kind":"publisher"}]`, []metadata.Company{{Name: "DLsite", Role: "publisher"}, {Name: "Steam", Role: "publisher"}}},
		{"remove publisher stores only", `[{"display_name":"dlSITE","attribution_role":"publisher"},{"display_name":"FANZA","attribution_role":"publisher"},{"display_name":"FANZA GAMES","attribution_role":"publisher"},{"display_name":"DMM","attribution_role":"publisher"},{"display_name":"DMM.com","attribution_role":"publisher"},{"display_name":"Steam","attribution_role":"publisher"},{"display_name":"Steam","attribution_role":"developer"},{"display_name":"Studio","attribution_role":"brand"}]`, []metadata.Company{{Name: "Steam", Role: "developer"}, {Name: "Studio", Role: "developer"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var companies []map[string]any
			if err := json.Unmarshal([]byte(tt.body), &companies); err != nil {
				t.Fatal(err)
			}
			got := fetchSuggestion(t, "nextmoe", map[string]any{"companies": companies})
			if !slices.Equal(got.Companies, tt.want) {
				t.Fatalf("companies: got %v, want %v", got.Companies, tt.want)
			}
		})
	}
}

func TestNextMoeOfficialLinksCleanAndLabel(t *testing.T) {
	for _, tt := range []struct{ url, normalized, label string }{
		{"https://store.steampowered.com/app/1/", "https://store.steampowered.com/app/1", "Steam"},
		{"https://www.dlsite.com/work/1", "https://www.dlsite.com/work/1", "DLsite"},
		{"https://ci-en.dlsite.com/creator/1", "https://ci-en.dlsite.com/creator/1", "Ci-en"},
		{"https://vndb.org/v1", "https://vndb.org/v1", "VNDB"},
		{"https://bgm.tv/subject/1", "https://bgm.tv/subject/1", "Bangumi"},
		{"https://x.com/studio", "https://x.com/studio", "官方 X"},
		{"https://youtu.be/video", "https://youtu.be/video", "YouTube"},
		{"https://www.bilibili.com/video/1", "https://www.bilibili.com/video/1", "Bilibili"},
		{"https://weibo.com/studio", "https://weibo.com/studio", "官方微博"},
		{"https://studio.booth.pm/items/1", "https://studio.booth.pm/items/1", "BOOTH"},
		{"https://studio.itch.io/game", "https://studio.itch.io/game", "itch.io"},
		{"https://www.dmm.co.jp/game/1", "https://www.dmm.co.jp/game/1", "FANZA"},
		{"https://jastusa.com/game/1", "https://jastusa.com/game/1", "JAST USA"},
		{"https://jast.games/game/1", "https://jast.games/game/1", "JAST USA"},
		{"https://www.mangagamer.com/game/1", "https://www.mangagamer.com/game/1", "MangaGamer"},
		{"https://www.mangagamer.org/game/1", "https://www.mangagamer.org/game/1", "MangaGamer"},
		{"https://store.hikarifield.co.jp/shop/1", "https://store.hikarifield.co.jp/shop/1", "HIKARI FIELD 商城"},
		{"https://hikarifield.co.jp/game/1", "https://hikarifield.co.jp/game/1", "中文官网"},
		{"https://www.facebook.com/studio", "https://www.facebook.com/studio", "Facebook"},
		{"https://www.instagram.com/studio", "https://www.instagram.com/studio", "Instagram"},
		{"https://store.onstove.com/game/1", "https://store.onstove.com/game/1", "STOVE"},
		{"https://ooparts.cloud/game/1", "https://ooparts.cloud/game/1", "OOParts"},
		{"https://oo.parts/game/1", "https://oo.parts/game/1", "OOParts"},
		{"https://patch.moe/game/1/", "https://patch.moe/game/1", "体验版 / 补丁"},
		{"HTTPS://WWW.Example.test/game/INDEX.HTML?", "https://www.example.test/game", "官方网站"},
		{"https://example.test/game/index.htm?z=2&a=1", "https://example.test/game?a=1&z=2", "官方网站"},
		{"https://example.test/game%2Fone/index.html", "https://example.test/game%2Fone", "官方网站"},
		{"https://example.test/game/trial.html", "https://example.test/game/trial.html", "体验版 / 补丁"},
		{"https://example.test/game/DOWNLOAD/", "https://example.test/game/DOWNLOAD", "体验版 / 补丁"},
		{"https://example.test/game/dl_jp.exe", "https://example.test/game/dl_jp.exe", "体验版 / 补丁"},
		{"https://example.test/game/patch-v1.zip", "https://example.test/game/patch-v1.zip", "体验版 / 补丁"},
		{"https://example.test/game/patch/index.html?", "https://example.test/game/patch", "体验版 / 补丁"},
		{"https://example.test/game/downloadable", "https://example.test/game/downloadable", "官方网站"},
		{"https://example.test/game/not-trial", "https://example.test/game/not-trial", "官方网站"},
		{"https://example.test/game/#trial", "https://example.test/game", "体验版 / 补丁"},
		{"https://example.test/game/index.html#TRIAL-section", "https://example.test/game", "体验版 / 补丁"},
		{"https://example.test/game/#trialdemo", "", ""},
		{"https://example.test/game/#section", "", ""},
		{"https://store.steampowered.com/app/1#trial", "https://store.steampowered.com/app/1", "Steam"},
		{"https://erogamescape.dyndns.org/game/1", "", ""},
		{"https://howlongtobeat.com/game/1", "", ""},
		{"https://www.wikidata.org/wiki/1", "", ""},
		{"https://ja.wikipedia.org/wiki/1", "", ""},
		{"https://www.kungal.com/game/1", "", ""},
		{"https://old.hp.infoseek.co.jp/game/", "", ""},
		{"https://patch.moe/", "", ""},
		{"https://www.patch.moe/index.html?", "", ""},
	} {
		t.Run(tt.url, func(t *testing.T) {
			got := fetchSuggestion(t, "nextmoe", map[string]any{"links": []string{tt.url}})
			if tt.normalized == "" {
				if len(got.OfficialLinks) != 0 {
					t.Fatalf("filtered link: got %+v, want empty", got.OfficialLinks)
				}
				return
			}
			want := []metadata.Link{{URL: tt.normalized, Source: "nextmoe", Label: tt.label}}
			if !slices.Equal(got.OfficialLinks, want) {
				t.Fatalf("normalized link: got %+v, want %+v", got.OfficialLinks, want)
			}
		})
	}
	t.Run("equivalent landing pages", func(t *testing.T) {
		got := fetchSuggestion(t, "nextmoe", map[string]any{"links": []string{
			"https://www.example.test/game/index.html?a=1&b=2", "https://example.test/game/?b=2&a=1", "https://example.test/game?a=2&b=2",
			"http://example.test/game/?b=2&a=1", "https://www.example.test/index.htm", "http://example.test/",
		}})
		if len(got.OfficialLinks) != 3 {
			t.Fatalf("deduplicated links: got %+v, want three distinct pages", got.OfficialLinks)
		}
	})
}
