//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/sayafx/moonpsalms-go/internal/importer"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestImporterIdempotencyAndUpdatedAtPreserved(t *testing.T) {
	lines := goldenLines(t)

	pool, service := integrationDB(t)
	input := bytes.Join(lines, []byte("\n"))

	first, err := importer.Run(context.Background(), bytes.NewReader(input), service, "galgame", importer.RunOptions{})
	if err != nil || first.Total != len(lines) || first.Created != len(lines) || first.Failed != 0 {
		t.Fatalf("first import: total=%d created=%d failed=%d err=%v", first.Total, first.Created, first.Failed, err)
	}

	// Compare full rows INCLUDING updated_at to prove unchanged reruns do not refresh timestamps.
	snapshotSQL := `SELECT jsonb_build_object(
  'works', (SELECT jsonb_agg(to_jsonb(w) ORDER BY id) FROM works w),
  'releases', (SELECT jsonb_agg(to_jsonb(r) ORDER BY id) FROM resource_releases r),
  'mirrors', (SELECT jsonb_agg(to_jsonb(m) ORDER BY id) FROM download_mirrors m),
  'refs', (SELECT jsonb_agg(to_jsonb(e) ORDER BY id) FROM external_source_refs e)
)::text`
	before := scalar[string](t, pool, snapshotSQL)

	time.Sleep(15 * time.Millisecond)

	second, err := importer.Run(context.Background(), bytes.NewReader(input), service, "rpg", importer.RunOptions{})
	if err != nil || second.Unchanged != len(lines) || second.Updated != 0 || second.Created != 0 || second.Failed != 0 {
		t.Fatalf("second import: unchanged=%d updated=%d created=%d failed=%d err=%v", second.Unchanged, second.Updated, second.Created, second.Failed, err)
	}

	after := scalar[string](t, pool, snapshotSQL)
	if before != after {
		t.Fatal("second import modified rows or refreshed updated_at despite identical input")
	}

	for _, tt := range []struct {
		table string
		want  int
	}{
		{"works", 3}, {"resource_releases", 3}, {"download_mirrors", 3}, {"external_source_refs", 73},
	} {
		if got := scalar[int](t, pool, "SELECT count(*) FROM "+pgx.Identifier{tt.table}.Sanitize()); got != tt.want {
			t.Fatalf("%s count: got %d, want %d", tt.table, got, tt.want)
		}
	}
	if got := scalar[int](t, pool, "SELECT count(*) FROM download_mirrors WHERE jsonb_array_length(files)>1"); got != 1 {
		t.Fatalf("multipart mirrors: got %d, want 1", got)
	}

	if got := scalar[int](t, pool, `SELECT count(*) FROM download_mirrors m, jsonb_array_elements(m.files) f
WHERE m.url IS NOT NULL OR NOT (f ?& ARRAY['part_no','name','url']) OR (SELECT count(*) FROM jsonb_object_keys(f)) <> 3`); got != 0 {
		t.Fatal("stored endpoints include internal paths or invalid file shape")
	}
	if got := scalar[int](t, pool, `SELECT count(*) FROM works WHERE publication_state <> 'draft' OR channel <> 'galgame' OR cover_media_id IS NOT NULL`); got != 0 {
		t.Fatal("initial-only fields or media boundary violated")
	}
	if got := scalar[int](t, pool, `SELECT count(*) FROM works w, jsonb_array_elements(w.companies) c WHERE c->>'role' NOT IN ('developer','publisher')`); got != 0 {
		t.Fatalf("legacy company roles in persistence: got %d, want 0", got)
	}
}

func TestImporterLockedFieldsAndUnlockRefresh(t *testing.T) {
	pool, service := integrationDB(t)
	a := fixtureAggregate(t, 0)
	result := upsert(t, service, a)

	execSQL(t, pool, `UPDATE works SET
  title = 'manual title',
  titles = '[]',
  content_rating = 'sfw',
  locked_fields = ARRAY['title', 'titles', 'content_rating'],
  field_provenance = field_provenance || '{"title":"manual","titles":"manual","content_rating":"manual","media_candidates":"keep"}'::jsonb,
  official_links = '[{"url":"https://example.invalid/manual","source":"local","origin":"manual","label":"keep"}]'::jsonb || official_links,
  slug = 'manual-slug',
  channel = 'rpg',
  publication_state = 'taken_down'
WHERE id = $1`, result.WorkID)
	execSQL(t, pool, `UPDATE resource_releases SET
  display_group = 'extra',
  resource_role = 'other',
  title = 'manual release',
  localization_type = 'none',
  languages = ARRAY['ja'],
  platform = 'other',
  game_version = 'manual',
  localization_groups = ARRAY['manual'],
  edition_tags = ARRAY['manual'],
  censorship = 'na',
  notes = 'manual notes',
  sort_order = 42,
  publication_state = 'taken_down',
  locked_fields = ARRAY['display_group','resource_role','title','localization_type','languages','platform','game_version','localization_groups','edition_tags','censorship']`)
	execSQL(t, pool, `UPDATE download_mirrors SET
  url = 'https://example.invalid/manual-download',
  files = '[]',
  availability_state = 'disabled',
  sort_order = 43,
  is_recommended = true,
  extract_code = 'example-code',
  extract_password = 'example-only',
  file_size_bytes = 1024,
  note = 'manual note',
  locked_fields = ARRAY['endpoints']`)

	releaseBefore := scalar[string](t, pool, `SELECT to_jsonb(r)::text FROM resource_releases r`)
	mirrorBefore := scalar[string](t, pool, `SELECT to_jsonb(m)::text FROM download_mirrors m`)

	// New hash changing only a locked field updates last_import_hash without touching updated_at.
	workUpdatedBefore := scalar[time.Time](t, pool, `SELECT updated_at FROM works`)
	onlyLockedChanged := a
	onlyLockedChanged.Title = "locked title change"
	onlyLockedChanged.ContentHash = strings.Repeat("b", 64)
	time.Sleep(15 * time.Millisecond)
	if got := upsert(t, service, onlyLockedChanged).Status; got != "unchanged" {
		t.Fatalf("locked-only import status: got %q, want unchanged", got)
	}
	if got := scalar[time.Time](t, pool, `SELECT updated_at FROM works`); !got.Equal(workUpdatedBefore) {
		t.Fatal("updated_at changed even though only a locked field changed")
	}
	if got := scalar[string](t, pool, `SELECT last_import_hash FROM works`); got != onlyLockedChanged.ContentHash {
		t.Fatal("last_import_hash was not refreshed")
	}

	// Updating an unlocked field refreshes aliases and updated_at while preserving locks & manual links.
	a.Title = "new imported title"
	a.Aliases = []string{"refreshed alias"}
	a.ContentHash = strings.Repeat("a", 64)
	a.Releases[0].GameVersion = nil
	time.Sleep(15 * time.Millisecond)
	upsert(t, service, a)

	if got := scalar[string](t, pool, `SELECT to_jsonb(r)::text FROM resource_releases r`); got != releaseBefore {
		t.Fatal("locked or administrator-owned release fields or updated_at changed")
	}
	if got := scalar[string](t, pool, `SELECT to_jsonb(m)::text FROM download_mirrors m`); got != mirrorBefore {
		t.Fatal("locked endpoints or administrator-owned mirror fields or updated_at changed")
	}
	if !scalar[bool](t, pool, `SELECT title = 'manual title'
  AND titles = '[]'
  AND content_rating = 'sfw'
  AND slug = 'manual-slug'
  AND channel = 'rpg'
  AND publication_state = 'taken_down'
  AND aliases = ARRAY['refreshed alias']
  AND last_import_hash = $1
  AND field_provenance->>'title' = 'manual'
  AND field_provenance->>'titles' = 'manual'
  AND field_provenance->>'content_rating' = 'manual'
  AND field_provenance->>'aliases' = 'import'
  AND field_provenance->>'media_candidates' = 'keep'
  AND EXISTS(SELECT 1 FROM jsonb_array_elements(official_links) l WHERE l->>'origin' = 'manual' AND l->>'label' = 'keep')
FROM works`, a.ContentHash) {
		t.Fatal("work field locks, manual links, provenance or initial-only values were overwritten")
	}

	// Unlocking title and re-running the SAME content_hash must still restore title and bump updated_at.
	execSQL(t, pool, `UPDATE works SET locked_fields = array_remove(locked_fields, 'title')`)
	beforeUnlock := scalar[time.Time](t, pool, `SELECT updated_at FROM works`)
	time.Sleep(15 * time.Millisecond)
	res := upsert(t, service, a)
	if res.Status != "updated" {
		t.Fatalf("expected status=updated after unlock, got %s", res.Status)
	}
	if got := scalar[string](t, pool, `SELECT title FROM works`); got != a.Title {
		t.Fatalf("unlocked title not restored: got %q want %q", got, a.Title)
	}
	if got := scalar[time.Time](t, pool, `SELECT updated_at FROM works`); !got.After(beforeUnlock) {
		t.Fatal("updated_at did not advance after restoring unlocked title")
	}

	// Locking official_links blocks link refresh; unlocking endpoints restores files while preserving admin mirror columns.
	execSQL(t, pool, `UPDATE works SET locked_fields = locked_fields || 'official_links'::text`)
	linksBefore := scalar[string](t, pool, `SELECT official_links::text FROM works`)
	a.OfficialLinks = nil
	upsert(t, service, a)
	if got := scalar[string](t, pool, `SELECT official_links::text FROM works`); got != linksBefore {
		t.Fatal("locked official_links changed")
	}

	execSQL(t, pool, `UPDATE download_mirrors SET locked_fields = '{}'`)
	upsert(t, service, a)
	if !scalar[bool](t, pool, `SELECT url IS NULL
  AND jsonb_array_length(files) = 1
  AND availability_state = 'disabled'
  AND sort_order = 43
  AND is_recommended
  AND extract_code = 'example-code'
  AND extract_password = 'example-only'
  AND file_size_bytes = 1024
  AND note = 'manual note'
FROM download_mirrors`) {
		t.Fatal("endpoint refresh changed administrative mirror fields")
	}
}

func TestImporterDerivesFromLockedReleaseSources(t *testing.T) {
	for _, tt := range []struct {
		name, update, group, title, censorship string
	}{
		{"role", `resource_role = 'ost', locked_fields = ARRAY['resource_role']`, "extra", "原声带 · PC · 原版生肉", "na"},
		{"platform localization version", `platform = 'linux', localization_type = 'fan_zh', game_version = 'manual', locked_fields = ARRAY['platform','localization_type','game_version']`, "base", "本体 · Linux · 民间汉化 · manual", "uncensored"},
		{"languages", `languages = ARRAY['zh-Hans'], locked_fields = ARRAY['languages']`, "base", "本体 · PC · 官方中文", "uncensored"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pool, service := integrationDB(t)
			a := fixtureAggregate(t, 0)
			a.ContentRating = "nsfw"
			a.Releases[0].ResourceRole = "main"
			a.Releases[0].PlatformOrSource = "pc"
			a.Releases[0].LocalizationType = "multi"
			a.Releases[0].Languages = []string{"ja"}
			a.Releases[0].GameVersion = nil
			a.Releases[0].CensorshipTags = []string{"uncensored"}
			upsert(t, service, a)
			execSQL(t, pool, "UPDATE resource_releases SET "+tt.update)
			if got := upsert(t, service, a).Status; got != "updated" {
				t.Fatalf("derived refresh status: got %q, want updated", got)
			}
			if !scalar[bool](t, pool, `SELECT display_group = $1 AND title = $2 AND censorship = $3 FROM resource_releases`, tt.group, tt.title, tt.censorship) {
				t.Fatalf("derived fields: got %s, want group=%q title=%q censorship=%q", scalar[string](t, pool, `SELECT to_jsonb(r)::text FROM resource_releases r`), tt.group, tt.title, tt.censorship)
			}
			if got := upsert(t, service, a).Status; got != "unchanged" {
				t.Fatalf("repeat status: got %q, want unchanged", got)
			}
		})
	}
}

func TestImporterCompanyAndLinkQuality(t *testing.T) {
	pool, service := integrationDB(t)
	var row importer.Row
	if err := json.Unmarshal(goldenLines(t)[0], &row); err != nil {
		t.Fatal(err)
	}
	row.Companies = []works.Company{{Name: "Studio", Role: "circle"}, {Name: "Studio", Role: "brand"}, {Name: "Studio", Role: "publisher"}}
	label := "官方网站"
	row.OfficialLinks = []works.ImportLink{
		{URL: "https://www.example.test/game/index.html?a=1&b=2", Source: "nextmoe", Label: &label},
		{URL: "https://example.test/game/?b=2&a=1", Source: "nextmoe"},
	}
	a := row.Aggregate("galgame")
	id := upsert(t, service, a).WorkID
	view, err := service.GetAdminWork(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	wantCompanies := []works.Company{{Name: "Studio", Role: "developer"}, {Name: "Studio", Role: "publisher"}}
	if !slices.Equal(view.Companies, wantCompanies) || len(view.OfficialLinks) != 1 || view.OfficialLinks[0].Label == nil || *view.OfficialLinks[0].Label != label {
		t.Fatalf("imported quality: got companies=%v links=%v, want companies=%v and one labeled link", view.Companies, view.OfficialLinks, wantCompanies)
	}
	// Direct domain callers receive the same legacy-role protection as JSONL callers.
	a.Companies = row.Companies
	if got := upsert(t, service, a).Status; got != "unchanged" {
		t.Fatalf("defensive import normalization: got %q, want unchanged", got)
	}
	execSQL(t, pool, `UPDATE works SET official_links='[{"url":"http://example.test/game?a=1&b=2","source":"local","origin":"manual","label":"人工官网"}]' WHERE id=$1`, id)
	upsert(t, service, a)
	view, err = service.GetAdminWork(t.Context(), id)
	if err != nil || len(view.OfficialLinks) != 1 || view.OfficialLinks[0].Origin != "manual" || view.OfficialLinks[0].Label == nil || *view.OfficialLinks[0].Label != "人工官网" {
		t.Fatalf("manual link precedence: got %+v err=%v", view.OfficialLinks, err)
	}
}

func TestImporterTombstones(t *testing.T) {
	for _, table := range []string{"works", "resource_releases", "download_mirrors"} {
		t.Run(table, func(t *testing.T) {
			pool, service := integrationDB(t)
			a := fixtureAggregate(t, 0)
			upsert(t, service, a)
			execSQL(t, pool, "UPDATE "+pgx.Identifier{table}.Sanitize()+" SET deleted_at = now()")
			before := scalar[string](t, pool, "SELECT to_jsonb(t)::text FROM "+pgx.Identifier{table}.Sanitize()+" t")

			a.Title = "changed input"
			a.Releases[0].Mirrors[0].Files[0].URL = "https://example.invalid/new"
			result := upsert(t, service, a)
			if len(result.Skipped) != 1 || result.Skipped[0].Reason != "soft_deleted" {
				t.Fatalf("missing tombstone report: %+v", result)
			}
			if table == "works" && result.Status != "skipped_tombstone" {
				t.Fatalf("expected skipped_tombstone, got %s", result.Status)
			}
			if got := scalar[string](t, pool, "SELECT to_jsonb(t)::text FROM "+pgx.Identifier{table}.Sanitize()+" t"); got != before {
				t.Fatal("tombstone was modified or revived")
			}
			if table == "works" || table == "resource_releases" {
				if got := scalar[string](t, pool, `SELECT files->0->>'url' FROM download_mirrors`); got == "https://example.invalid/new" {
					t.Fatal("tombstone descendants were refreshed")
				}
			}
		})
	}
}

func TestImporterIdentityConflictsRollback(t *testing.T) {
	for _, kind := range []string{"release", "external_work", "mirror", "deleted_release", "deleted_mirror"} {
		t.Run(kind, func(t *testing.T) {
			pool, service := integrationDB(t)
			a, b := fixtureAggregate(t, 0), fixtureAggregate(t, 1)
			upsert(t, service, a)

			switch kind {
			case "release", "deleted_release":
				b.Releases[0].ReleaseKey = a.Releases[0].ReleaseKey
				if kind == "deleted_release" {
					execSQL(t, pool, "UPDATE resource_releases SET deleted_at = now()")
				}
			case "external_work":
				for _, ref := range a.ExternalRefs {
					if ref.EntityKind == "work" {
						b.ExternalRefs = append(b.ExternalRefs, ref)
						break
					}
				}
			case "mirror", "deleted_mirror":
				b.Releases[0].Mirrors[0].Provider = a.Releases[0].Mirrors[0].Provider
				b.Releases[0].Mirrors[0].SourceKey = a.Releases[0].Mirrors[0].SourceKey
				if kind == "deleted_mirror" {
					execSQL(t, pool, "UPDATE download_mirrors SET deleted_at = now()")
				}
			}

			_, err := service.UpsertFromImport(context.Background(), b)
			if !errors.Is(err, works.ErrConflict) {
				t.Fatalf("expected ErrConflict, got %v", err)
			}
			if got := scalar[int](t, pool, "SELECT count(*) FROM works"); got != 1 {
				t.Fatal("conflicting row was partially committed")
			}
			if got := scalar[int](t, pool, "SELECT count(*) FROM resource_releases"); got != 1 {
				t.Fatal("release transaction did not roll back")
			}
			if got := scalar[int](t, pool, "SELECT count(*) FROM external_source_refs"); got != len(a.ExternalRefs) {
				t.Fatal("external refs partially committed")
			}
		})
	}
}

func TestImporterManualExternalRefs(t *testing.T) {
	pool, service := integrationDB(t)
	a := fixtureAggregate(t, 0)
	result := upsert(t, service, a)

	kept := a.ExternalRefs[0]
	execSQL(t, pool, `UPDATE external_source_refs SET origin = 'manual' WHERE source = $1 AND external_id = $2`, kept.Source, kept.ExternalID)
	execSQL(t, pool, `INSERT INTO external_source_refs (entity_type, entity_id, source, external_entity_kind, external_id, origin)
VALUES ('work', $1, 'local', 'work', 'manual-identity', 'manual')`, result.WorkID)
	before := scalar[string](t, pool, `SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM external_source_refs r WHERE origin = 'manual'`)

	upsert(t, service, a)
	if got := scalar[string](t, pool, `SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM external_source_refs r WHERE origin = 'manual'`); got != before {
		t.Fatal("manual ref matching import was overwritten")
	}

	a.ExternalRefs = nil
	upsert(t, service, a)
	if got := scalar[string](t, pool, `SELECT jsonb_agg(to_jsonb(r) ORDER BY id)::text FROM external_source_refs r WHERE origin = 'manual'`); got != before {
		t.Fatal("missing manual refs were removed")
	}
	if got := scalar[int](t, pool, "SELECT count(*) FROM external_source_refs"); got != 2 {
		t.Fatalf("stale imported refs remain: %d", got)
	}
}

func TestImporterReportContinuesAfterFailure(t *testing.T) {
	_, service := integrationDB(t)
	lines := goldenLines(t)
	input := bytes.Join([][]byte{lines[0], []byte(`{"schema_version":"2.0"}`), lines[1]}, []byte("\n"))

	report, err := importer.Run(context.Background(), bytes.NewReader(input), service, "galgame", importer.RunOptions{})
	if err != nil || report.Total != 3 || report.Created != 2 || report.Failed != 1 || len(report.Details) != 3 || report.Details[1].Line != 2 {
		t.Fatalf("unexpected report counters: total=%d created=%d failed=%d err=%v", report.Total, report.Created, report.Failed, err)
	}
	if len(report.Details[0].ReviewBasis) == 0 {
		t.Fatal("review_basis missing from report")
	}
	var output bytes.Buffer
	if err := importer.WriteReport(&output, report); err != nil || !json.Valid(output.Bytes()) {
		t.Fatal("invalid structured report")
	}
}
