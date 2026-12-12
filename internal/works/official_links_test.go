package works

import (
	"encoding/json"
	"testing"
)

func TestOfficialLinkEquivalence(t *testing.T) {
	for _, tt := range []struct {
		name, a, b string
		equal      bool
	}{
		{"case www and index", "HTTPS://WWW.Example.test/game/INDEX.HTML?b=2&a=1", "https://example.test/game/?a=1&b=2", true},
		{"htm and root", "https://www.example.test/index.htm?", "https://example.test/", true},
		{"trailing slash after index", "https://www.example.test/game/index.html/", "https://example.test/game", true},
		{"bare host and root", "https://example.test", "https://example.test/", true},
		{"query encoding", "https://example.test/game?q=two%20words", "https://example.test/game/?q=two+words", true},
		{"different query", "https://example.test/game?id=1", "https://example.test/game?id=2", false},
		{"different scheme", "http://example.test/game", "https://example.test/game", true},
		{"case sensitive path", "https://example.test/Game", "https://example.test/game", false},
		{"encoded separator", "https://example.test/game%2Fone", "https://example.test/game/one", false},
		{"different port", "https://www.example.test:8443/game", "https://example.test/game", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := officialLinkKey(tt.a) == officialLinkKey(tt.b)
			if got != tt.equal {
				t.Fatalf("link equivalence: got %v, want %v; keys=%q/%q", got, tt.equal, officialLinkKey(tt.a), officialLinkKey(tt.b))
			}
		})
	}
}

func TestMergeLinksPreservesManualPrecedenceAndImportLabels(t *testing.T) {
	existing := []byte(`[{"url":"http://www.example.test/game/","source":"local","origin":"manual","label":"人工官网","note":"keep"},{"url":"http://example.test/game/index.htm","source":"local","origin":"manual","label":"人工备用"},{"url":"https://stale.test/","source":"old","origin":"import"}]`)
	label, blank := " Steam ", " \t"
	incoming := []ImportLink{
		{URL: "https://example.test/game/index.html", Source: "nextmoe"},
		{URL: "https://store.steampowered.com/app/1/", Source: "nextmoe", Label: &label},
		{URL: "https://www.store.steampowered.com/app/1/index.htm", Source: "vndb"},
		{URL: "https://example.test/other", Source: "nextmoe", Label: &blank},
	}
	encoded, err := mergeLinks(existing, incoming)
	if err != nil {
		t.Fatal(err)
	}
	var links []OfficialLink
	if err := json.Unmarshal(encoded, &links); err != nil {
		t.Fatal(err)
	}
	if len(links) != 4 || links[0].Origin != "manual" || links[1].Origin != "manual" || links[2].Origin != "import" || links[2].Label == nil || *links[2].Label != "Steam" || links[3].Label != nil {
		t.Fatalf("merged links: got %s, want two manual links and two unique labeled imports", encoded)
	}
	var raw []map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil || raw[0]["note"] != "keep" {
		t.Fatalf("manual metadata: got %s err=%v", encoded, err)
	}
	if *incoming[1].Label != " Steam " {
		t.Fatal("merge mutated caller label")
	}
}
