package importer

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

func readJSONLLines(t *testing.T, path string) [][]byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open fixture: got err=%v, want nil", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 65536), 16*1024*1024)
	var lines [][]byte
	for scanner.Scan() {
		lines = append(lines, bytes.Clone(scanner.Bytes()))
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan fixture: got err=%v, want nil", err)
	}
	return lines
}

func goldenLines(t *testing.T) [][]byte {
	t.Helper()
	lines := readJSONLLines(t, filepath.Join("testdata", "golden_v1.jsonl"))
	if len(lines) != 3 {
		t.Fatalf("golden lines: got %d, want 3", len(lines))
	}
	return lines
}

func TestGoldenContentHashes(t *testing.T) {
	for i, line := range goldenLines(t) {
		row, err := Parse(line)
		if err != nil {
			t.Fatalf("golden %d Parse error: got %v, want nil", i+1, err)
		}
		hash, err := ContentHash(line)
		if err != nil || hash != row.ContentHash {
			t.Fatalf("golden %d hash: got %q (err=%v), want %q (err=nil)", i+1, hash, err, row.ContentHash)
		}
	}
}

func TestCanonicalJavaScript(t *testing.T) {
	// Expected bytes are JSON.stringify primitives plus recursively sorted object keys.
	input := []byte(`{"z":-0,"a":"<>&\u2028\u2029","literal":"\\u2028","numbers":[0.000001,0.0000001,1e21,1e20],"😀":1,"\ue000":2}`)
	var value any
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode canonical input: got err=%v, want nil", err)
	}
	var got bytes.Buffer
	if err := canonical(&got, value); err != nil {
		t.Fatalf("canonical error: got %v, want nil", err)
	}
	want := "{\"a\":\"<>&\u2028\u2029\",\"literal\":\"\\\\u2028\",\"numbers\":[0.000001,1e-7,1e+21,100000000000000000000],\"z\":0,\"😀\":1,\"\ue000\":2}"
	if got.String() != want {
		t.Fatalf("canonical bytes differ:\ngot  %s\nwant %s", got.String(), want)
	}
	if bytes.HasSuffix(got.Bytes(), []byte("\n")) {
		t.Fatalf("canonical trailing newline: got %q, want no trailing newline", got.String())
	}
}

func TestStrictValidation(t *testing.T) {
	line := goldenLines(t)[0]
	var original Row
	if err := json.Unmarshal(line, &original); err != nil {
		t.Fatalf("decode golden record: got err=%v, want nil", err)
	}
	cases := []struct {
		name    string
		mutate  func(*Row)
		wantErr error
	}{
		{"schema", func(r *Row) { r.SchemaVersion = "2.0" }, ErrUnsupportedSchema},
		{"uuid", func(r *Row) { r.WorkKey = "invalid" }, ErrInvalidRecord},
		{"missing title", func(r *Row) { r.TitlePrimary = " " }, ErrInvalidRecord},
		{"missing arrays", func(r *Row) { r.Aliases = nil }, ErrInvalidRecord},
		{"zero part", func(r *Row) { r.Releases[0].Mirrors[0].Files[0].PartNo = 0 }, ErrInvalidRecord},
		{"noncontinuous parts", func(r *Row) { r.Releases[0].Mirrors[0].Files[0].PartNo = 2 }, ErrInvalidRecord},
		{"duplicate part", func(r *Row) { m := &r.Releases[0].Mirrors[0]; m.Files = append(m.Files, m.Files[0]) }, ErrInvalidRecord},
		{"empty name", func(r *Row) { r.Releases[0].Mirrors[0].Files[0].Name = " " }, ErrInvalidRecord},
		{"empty url", func(r *Row) { r.Releases[0].Mirrors[0].Files[0].PageURL = "" }, ErrInvalidRecord},
		{"unsafe url", func(r *Row) { r.Releases[0].Mirrors[0].Files[0].PageURL = "file:///example" }, ErrInvalidRecord},
		{"invalid enum", func(r *Row) { r.Releases[0].PlatformOrSource = "invalid" }, ErrInvalidRecord},
		{"unknown company role", func(r *Row) { r.Companies = []works.Company{{Name: "Studio", Role: "random"}} }, ErrInvalidRecord},
		{"blank company name", func(r *Row) { r.Companies = []works.Company{{Name: " ", Role: "developer"}} }, ErrInvalidRecord},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var row Row
			if err := json.Unmarshal(line, &row); err != nil {
				t.Fatalf("decode validation input: got err=%v, want nil", err)
			}
			tt.mutate(&row)
			if err := row.Validate(); !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate error: got %v, want %v", err, tt.wantErr)
			}
		})
	}
	tampered := strings.Replace(string(line), original.TitlePrimary, "changed", 1)
	unknown := append([]byte(`{"unknown":true,`), line[1:]...)
	for _, tt := range []struct {
		name    string
		input   []byte
		wantErr error
	}{
		{"tampered hash", []byte(tampered), ErrContentHashMismatch},
		{"unknown field", unknown, ErrInvalidRecord},
		{"link origin is not a wire field", []byte(`{"official_links":[{"url":"https://example.invalid","source":"example","origin":"manual"}]}`), ErrInvalidRecord},
		{"trailing JSON", append(bytes.Clone(line), []byte(" {}")...), ErrInvalidRecord},
		{"unsupported schema", []byte(`{"schema_version":"2.0"}`), ErrUnsupportedSchema},
		{"malformed JSON", []byte(`{`), ErrInvalidRecord},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(tt.input); !errors.Is(err, tt.wantErr) {
				t.Fatalf("Parse error: got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestAggregateNormalizesLegacyCompaniesAndKeepsLinkLabels(t *testing.T) {
	var row Row
	if err := json.Unmarshal(goldenLines(t)[0], &row); err != nil {
		t.Fatal(err)
	}
	row.Companies = []works.Company{{Name: "Studio", Role: "circle"}, {Name: "Studio", Role: "brand"}, {Name: "Studio", Role: "developer"}, {Name: "Studio", Role: "publisher"}, {Name: "Other", Role: "brand"}}
	label := "官方网站"
	row.OfficialLinks = []works.ImportLink{{URL: "https://example.test/game", Source: "nextmoe", Label: &label}}
	line, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	row.ContentHash, err = ContentHash(line)
	if err != nil {
		t.Fatal(err)
	}
	line, err = json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(line)
	if err != nil {
		t.Fatalf("legacy parse: got %v, want nil", err)
	}
	aggregate := parsed.Aggregate("rpg")
	want := []works.Company{{Name: "Studio", Role: "developer"}, {Name: "Studio", Role: "publisher"}, {Name: "Other", Role: "developer"}}
	if !slices.Equal(aggregate.Companies, want) || parsed.Companies[0].Role != "circle" {
		t.Fatalf("companies: got %v, want %v; original role=%q", aggregate.Companies, want, parsed.Companies[0].Role)
	}
	if len(aggregate.OfficialLinks) != 1 || aggregate.OfficialLinks[0].Label == nil || *aggregate.OfficialLinks[0].Label != label {
		t.Fatalf("link label lost: got %+v", aggregate.OfficialLinks)
	}
}

func TestContentHashInvalidRecord(t *testing.T) {
	for _, tt := range []struct{ name, input string }{
		{"malformed JSON", `{`},
		{"array root", `[]`},
		{"null root", `null`},
		{"trailing JSON", `{} {}`},
		{"number out of range", `{"number":1e400}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ContentHash([]byte(tt.input)); !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("ContentHash error: got %v, want %v", err, ErrInvalidRecord)
			}
		})
	}
}

func TestParsePreservesDecodeError(t *testing.T) {
	_, err := Parse([]byte(`{"schema_version":123}`))
	var typed *json.UnmarshalTypeError
	if !errors.Is(err, ErrInvalidRecord) || !errors.As(err, &typed) {
		t.Fatalf("decode error: got %v, want ErrInvalidRecord and UnmarshalTypeError", err)
	}
}

func TestGoldenFeatures(t *testing.T) {
	features := map[string]bool{}
	for _, line := range goldenLines(t) {
		row, err := Parse(line)
		if err != nil {
			t.Fatalf("Parse golden: got err=%v, want nil", err)
		}
		if bytes.Contains(line, []byte("<>&")) {
			features["literal HTML characters"] = true
		}
		vndbReleaseRefs := 0
		for _, ref := range row.ExternalRefs {
			if ref.Source == "vndb" && ref.EntityKind == "release" {
				vndbReleaseRefs++
			}
		}
		if vndbReleaseRefs > 1 {
			features["multiple VNDB release refs"] = true
		}
		for _, release := range row.Releases {
			if release.LocalizationType == "multi" {
				features["multi"] = true
			}
			if release.PlatformOrSource == "steam" {
				features["steam"] = true
			}
			if release.PlatformOrSource == "dl" {
				features["dl"] = true
			}
			for _, tag := range release.CensorshipTags {
				if tag == "無修正" {
					features[tag] = true
				}
			}
			for _, mirror := range release.Mirrors {
				if len(mirror.Files) == 1 && mirror.Path != nil {
					features["single file"] = true
				}
				if len(mirror.Files) > 1 && mirror.Path == nil {
					features["multipart null path"] = true
				}
			}
		}
	}
	for _, feature := range []string{"single file", "multipart null path", "literal HTML characters", "multi", "steam", "dl", "無修正", "multiple VNDB release refs"} {
		if !features[feature] {
			t.Errorf("golden feature %q: got false, want true", feature)
		}
	}
}
