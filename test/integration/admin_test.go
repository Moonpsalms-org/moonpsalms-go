//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func adminField[T any](v T) works.PatchField[T] {
	return works.PatchField[T]{Set: true, Valid: true, Value: v}
}
func adminClear[T any]() works.PatchField[T] { return works.PatchField[T]{Set: true} }
func adminDraft(t *testing.T, s *works.Service, title string) works.AdminWork {
	t.Helper()
	w, err := s.CreateWork(t.Context(), works.WorkInput{Title: title, Channel: "galgame", ContentRating: "sfw"})
	if err != nil {
		t.Fatal(err)
	}
	return w
}
func adminReleaseFixture(t *testing.T, s *works.Service, work string) works.AdminRelease {
	t.Helper()
	r, err := s.CreateRelease(t.Context(), work, works.ReleaseInput{DisplayGroup: "base", ResourceRole: "main", Title: "Main", LocalizationType: "raw", Platform: "pc", Censorship: "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func adminMirrorFixture(t *testing.T, s *works.Service, release string) works.AdminMirror {
	t.Helper()
	u := "https://download.example.test/game"
	r, err := s.CreateMirror(t.Context(), release, works.MirrorInput{Provider: "manual", URL: &u})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAdminWorkPatchMatrix(t *testing.T) {
	pool, s := integrationDB(t)
	for _, tt := range []struct {
		name    string
		p       works.WorkPatch
		changed bool
		lock    string
		wantErr error
		check   func(*testing.T, works.AdminWork)
	}{
		{name: "absent preserves", p: works.WorkPatch{}, check: func(t *testing.T, w works.AdminWork) {
			if w.ReleaseDate == nil || *w.ReleaseDate != "2025" || w.Title != "Original" {
				t.Fatalf("missing patch changed values: %+v", w)
			}
		}},
		{name: "nullable clears", p: works.WorkPatch{ReleaseDate: adminClear[string]()}, changed: true, lock: "release_date", check: func(t *testing.T, w works.AdminWork) {
			if w.ReleaseDate != nil {
				t.Fatal("nullable text did not clear")
			}
		}},
		{name: "blank optional clears", p: works.WorkPatch{ReleaseDate: adminField(" \t")}, changed: true, lock: "release_date"},
		{name: "nonnullable null", p: works.WorkPatch{Title: adminClear[string]()}, wantErr: works.ErrInvalidRequest},
		{name: "array null", p: works.WorkPatch{Aliases: adminClear[[]string]()}, wantErr: works.ErrInvalidRequest},
		{name: "empty array clears", p: works.WorkPatch{Aliases: adminField([]string{})}, changed: true, lock: "aliases", check: func(t *testing.T, w works.AdminWork) {
			if w.Aliases == nil || len(w.Aliases) != 0 {
				t.Fatal("empty array was not retained")
			}
		}},
		{name: "blank required", p: works.WorkPatch{Title: adminField(" \n")}, wantErr: works.ErrInvalidRequest},
		{name: "blank slug", p: works.WorkPatch{Slug: adminField(" \t")}, wantErr: works.ErrInvalidRequest},
		{name: "same normalized value", p: works.WorkPatch{Title: adminField(" Original "), ReleaseDate: adminField(" 2025 ")}},
		{name: "same JSONB", p: works.WorkPatch{Companies: adminField([]works.Company{{Name: "Studio", Role: "developer"}})}},
		{name: "blank company name", p: works.WorkPatch{Companies: adminField([]works.Company{{Name: " \t", Role: "developer"}})}, wantErr: works.ErrInvalidRequest},
		{name: "legacy company role", p: works.WorkPatch{Companies: adminField([]works.Company{{Name: "Studio", Role: "circle"}})}, wantErr: works.ErrInvalidRequest},
		{name: "unknown company role", p: works.WorkPatch{Companies: adminField([]works.Company{{Name: "Studio", Role: "random"}})}, wantErr: works.ErrInvalidRequest},
		{name: "valid publisher", p: works.WorkPatch{Companies: adminField([]works.Company{{Name: "Studio", Role: "publisher"}})}, changed: true, lock: "companies"},
		{name: "changed field locks", p: works.WorkPatch{Title: adminField("Edited")}, changed: true, lock: "title"},
		{name: "unlock actual", p: works.WorkPatch{UnlockFields: []string{"title"}}, changed: true, check: func(t *testing.T, w works.AdminWork) {
			if slices.Contains(w.LockedFields, "title") {
				t.Fatal("field not unlocked")
			}
		}},
		{name: "unlock absent", p: works.WorkPatch{UnlockFields: []string{"aliases"}}},
		{name: "unlock unknown", p: works.WorkPatch{UnlockFields: []string{"channel"}}, wantErr: works.ErrInvalidRequest},
		{name: "change unlock conflict", p: works.WorkPatch{Title: adminField("Edited"), UnlockFields: []string{"title"}}, wantErr: works.ErrInvalidRequest},
		{name: "same value unlock", p: works.WorkPatch{Title: adminField("Original"), UnlockFields: []string{"title"}}, changed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := adminDraft(t, s, tt.name)
			execSQL(t, pool, `UPDATE works SET title='Original',release_date='2025',aliases=ARRAY['Alias'],companies='[{"role":"developer","name":"Studio"}]',locked_fields=ARRAY['title'],updated_at='2020-01-01' WHERE id=$1`, w.ID)
			before := scalar[time.Time](t, pool, "SELECT updated_at FROM works WHERE id=$1", w.ID)
			got, err := s.UpdateWork(t.Context(), w.ID, tt.p)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("got %v, want %v", err, tt.wantErr)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if tt.check != nil {
					tt.check(t, got)
				}
				if tt.lock != "" && !slices.Contains(got.LockedFields, tt.lock) {
					t.Fatalf("got locks=%v, want %s", got.LockedFields, tt.lock)
				}
			}
			after := scalar[time.Time](t, pool, "SELECT updated_at FROM works WHERE id=$1", w.ID)
			if changed := !after.Equal(before); changed != tt.changed {
				t.Fatalf("timestamp changed=%t, want %t", changed, tt.changed)
			}
		})
	}
	// Clear-on-already-null is a no-op, including its field lock.
	w := adminDraft(t, s, "Null")
	got, err := s.UpdateWork(t.Context(), w.ID, works.WorkPatch{ReleaseDate: adminClear[string]()})
	if err != nil || !got.UpdatedAt.Equal(w.UpdatedAt) || len(got.LockedFields) != 0 {
		t.Fatalf("already null: got %+v %v", got, err)
	}
	if _, err = s.CreateWork(t.Context(), works.WorkInput{Slug: w.Slug, Title: "duplicate", Channel: "rpg", ContentRating: "nsfw"}); !errors.Is(err, works.ErrConflict) {
		t.Fatalf("slug conflict: got %v", err)
	}
}

func TestAdminChildrenPatchOrderingAndGuards(t *testing.T) {
	pool, s := integrationDB(t)
	w := adminDraft(t, s, "Children")
	resetParent := func() { execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", w.ID) }
	parentChanged := func(want bool, label string) {
		t.Helper()
		if got := scalar[bool](t, pool, "SELECT updated_at>'2020-01-01' FROM works WHERE id=$1", w.ID); got != want {
			t.Fatalf("%s parent updated_at: got changed=%t, want %t", label, got, want)
		}
	}
	resetParent()
	r := adminReleaseFixture(t, s, w.ID)
	parentChanged(true, "create release")
	r2 := adminReleaseFixture(t, s, w.ID)
	resetParent()
	m := adminMirrorFixture(t, s, r.ID)
	parentChanged(true, "create mirror")
	m2 := adminMirrorFixture(t, s, r.ID)
	resetParent()
	files := []works.ImportFile{{PartNo: 1, Name: "game.7z", URL: "https://download.example.test/file"}}
	changed, err := s.UpdateMirror(t.Context(), m.ID, works.MirrorPatch{URL: adminClear[string](), Files: adminField(files)})
	if err != nil || changed.URL != nil || len(changed.Files) != 1 || !slices.Contains(changed.LockedFields, "endpoints") {
		t.Fatalf("atomic endpoint switch: %+v %v", changed, err)
	}
	parentChanged(true, "mirror update")
	resetParent()
	noop, err := s.UpdateMirror(t.Context(), m.ID, works.MirrorPatch{URL: adminClear[string](), Files: adminField(files), IsRecommended: adminField(false), SortOrder: adminField(int32(0))})
	if err != nil || !noop.UpdatedAt.Equal(changed.UpdatedAt) {
		t.Fatalf("mirror no-op: %+v %v", noop, err)
	}
	parentChanged(false, "mirror no-op")
	for _, p := range []works.MirrorPatch{{URL: adminField("https://example.test")}, {Files: adminField([]works.ImportFile{})}, {URL: adminField("https://example.test"), Files: adminField([]works.ImportFile{}), UnlockFields: []string{"endpoints"}}, {IsRecommended: adminClear[bool]()}} {
		if _, err := s.UpdateMirror(t.Context(), m.ID, p); !errors.Is(err, works.ErrInvalidRequest) {
			t.Fatalf("bad mirror patch: got %v", err)
		}
	}
	changed, err = s.UpdateMirror(t.Context(), m.ID, works.MirrorPatch{URL: adminField("https://example.test/single"), Files: adminField([]works.ImportFile{}), IsRecommended: adminField(true), SortOrder: adminField(int32(5)), Note: adminField(" note ")})
	if err != nil || changed.URL == nil || len(changed.Files) != 0 {
		t.Fatalf("switch to URL: %+v %v", changed, err)
	}
	changed, err = s.UpdateMirror(t.Context(), m.ID, works.MirrorPatch{IsRecommended: adminField(false), SortOrder: adminField(int32(0)), Note: adminField("  "), UnlockFields: []string{"endpoints"}})
	if err != nil || changed.IsRecommended || changed.SortOrder != 0 || changed.Note != nil || len(changed.LockedFields) != 0 {
		t.Fatalf("mirror zero/clear/unlock: %+v %v", changed, err)
	}
	resetParent()
	updatedRelease, err := s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{Languages: adminField([]string{"ja"}), GameVersion: adminField(" 1.0 "), Notes: adminField("notes"), SortOrder: adminField(int32(5))})
	if err != nil || !slices.Contains(updatedRelease.LockedFields, "languages") {
		t.Fatalf("release patch: %+v %v", updatedRelease, err)
	}
	parentChanged(true, "release update")
	before := updatedRelease.UpdatedAt
	resetParent()
	updatedRelease, err = s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{GameVersion: adminField("1.0"), Languages: adminField([]string{"ja"})})
	if err != nil || !updatedRelease.UpdatedAt.Equal(before) {
		t.Fatal("release normalized no-op wrote timestamp")
	}
	parentChanged(false, "release no-op")
	updatedRelease, err = s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{Languages: adminField([]string{}), GameVersion: adminClear[string](), Notes: adminField(" "), SortOrder: adminField(int32(0))})
	if err != nil || len(updatedRelease.Languages) != 0 || updatedRelease.GameVersion != nil || updatedRelease.Notes != nil || updatedRelease.SortOrder != 0 {
		t.Fatalf("release clear: %+v %v", updatedRelease, err)
	}
	for _, p := range []works.ReleasePatch{{Title: adminClear[string]()}, {Languages: adminClear[[]string]()}, {Title: adminField("New"), UnlockFields: []string{"title"}}, {UnlockFields: []string{"notes"}}} {
		if _, err := s.UpdateRelease(t.Context(), r.ID, p); !errors.Is(err, works.ErrInvalidRequest) {
			t.Fatalf("bad release patch: %v", err)
		}
	}
	resetParent()
	if err = s.ReorderReleases(t.Context(), w.ID, []string{r2.ID, r.ID}); err != nil {
		t.Fatal(err)
	}
	parentChanged(true, "reorder releases")
	resetParent()
	if err = s.ReorderMirrors(t.Context(), r.ID, []string{m2.ID, m.ID}); err != nil {
		t.Fatal(err)
	}
	parentChanged(true, "reorder mirrors")
	view, err := s.GetAdminWork(t.Context(), w.ID)
	if err != nil || view.Releases[0].ID != r2.ID || view.Releases[1].Mirrors[0].ID != m2.ID {
		t.Fatalf("order view: %+v %v", view, err)
	}
	other := adminDraft(t, s, "Other")
	otherRelease := adminReleaseFixture(t, s, other.ID)
	otherMirror := adminMirrorFixture(t, s, otherRelease.ID)
	for _, tt := range []struct {
		name string
		ids  []string
	}{
		{"missing", []string{r.ID}},
		{"extra", []string{r.ID, r2.ID, otherRelease.ID}},
		{"duplicate", []string{r.ID, r.ID}},
		{"leading zero", []string{r.ID, "0" + r2.ID}},
		{"signed", []string{r.ID, "+" + r2.ID}},
		{"UUID", []string{r.ID, "00000000-0000-4000-8000-000000000001"}},
		{"overflow", []string{r.ID, "9223372036854775808"}},
		{"cross-work release", []string{r.ID, otherRelease.ID}},
		{"unknown release", []string{r.ID, "9223372036854775807"}},
	} {
		t.Run("bad_release_order/"+tt.name, func(t *testing.T) {
			if err = s.ReorderReleases(t.Context(), w.ID, tt.ids); !errors.Is(err, works.ErrInvalidRequest) {
				t.Fatalf("ReorderReleases(%v): got %v, want ErrInvalidRequest", tt.ids, err)
			}
		})
	}
	for _, tt := range []struct {
		name string
		ids  []string
	}{
		{"missing", []string{m.ID}},
		{"extra", []string{m.ID, m2.ID, otherMirror.ID}},
		{"duplicate", []string{m.ID, m.ID}},
		{"leading zero", []string{m.ID, "0" + m2.ID}},
		{"signed", []string{m.ID, "+" + m2.ID}},
		{"UUID", []string{m.ID, "00000000-0000-4000-8000-000000000001"}},
		{"overflow", []string{m.ID, "9223372036854775808"}},
		{"cross-work mirror", []string{m.ID, otherMirror.ID}},
	} {
		t.Run("bad_mirror_order/"+tt.name, func(t *testing.T) {
			if err = s.ReorderMirrors(t.Context(), r.ID, tt.ids); !errors.Is(err, works.ErrInvalidRequest) {
				t.Fatalf("ReorderMirrors(%v): got %v, want ErrInvalidRequest", tt.ids, err)
			}
		})
	}
	resetParent()
	if err = s.ReorderReleases(t.Context(), w.ID, []string{r2.ID, r.ID}); err != nil {
		t.Fatal(err)
	}
	if err = s.ReorderMirrors(t.Context(), r.ID, []string{m2.ID, m.ID}); err != nil {
		t.Fatal(err)
	}
	parentChanged(false, "no-op reorder")
	// A hidden release with an active mirror never satisfies public integrity.
	adminMirrorFixture(t, s, r2.ID)
	cover := publicMediaFixture(t, pool, w.ID, "cover", "guard.png", false, 0)
	foreign := publicMediaFixture(t, pool, other.ID, "cover", "foreign.png", false, 0)
	deleted := publicMediaFixture(t, pool, w.ID, "cover", "deleted-cover.png", true, 0)
	execSQL(t, pool, "UPDATE works SET publication_state='published',published_at=now(),cover_media_id=$2 WHERE id=$1", w.ID, cover)
	published, err := s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{PublicationState: adminField("published")})
	if err != nil || published.PublishedAt == nil {
		t.Fatalf("first publish release: %+v %v", published, err)
	}
	resetParent()
	if err = s.DeleteMirror(t.Context(), m2.ID); err != nil {
		t.Fatal(err)
	}
	parentChanged(true, "delete mirror")
	for _, tt := range []struct {
		name string
		run  func() error
	}{
		{"disable last mirror", func() error {
			_, err := s.UpdateMirror(t.Context(), m.ID, works.MirrorPatch{AvailabilityState: adminField("disabled")})
			return err
		}},
		{"delete last mirror", func() error { return s.DeleteMirror(t.Context(), m.ID) }},
		{"draft last release", func() error {
			_, err := s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{PublicationState: adminField("draft")})
			return err
		}},
		{"take down last release", func() error {
			_, err := s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{PublicationState: adminField("taken_down")})
			return err
		}},
		{"delete last release", func() error { return s.DeleteRelease(t.Context(), r.ID) }},
	} {
		t.Run("guard/"+tt.name, func(t *testing.T) {
			if err := tt.run(); !errors.Is(err, works.ErrLastActiveMirror) {
				t.Fatalf("last mirror guard: got %v, want ErrLastActiveMirror", err)
			}
		})
	}
	for _, p := range []works.WorkPatch{{CoverMediaID: adminClear[string]()}, {CoverMediaID: adminField(foreign)}, {CoverMediaID: adminField(deleted)}} {
		if _, err := s.UpdateWork(t.Context(), w.ID, p); !errors.Is(err, works.ErrPublishRequirementsNotMet) {
			t.Fatalf("cover integrity: got %v", err)
		}
	}
	if state := scalar[string](t, pool, "SELECT availability_state FROM download_mirrors WHERE id=$1", m.ID); state != "active" {
		t.Fatal("guard failed to roll back")
	}
	replacement := adminMirrorFixture(t, s, r.ID)
	// Concurrent requests serialize on the root: exactly one may remove a mirror.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, id := range []string{m.ID, replacement.ID} {
		wg.Go(func() {
			_, err := s.UpdateMirror(ctx, id, works.MirrorPatch{AvailabilityState: adminField("broken")})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	allowed, blocked := 0, 0
	for err := range errs {
		if err == nil {
			allowed++
		} else if errors.Is(err, works.ErrLastActiveMirror) {
			blocked++
		} else {
			t.Fatal(err)
		}
	}
	if allowed != 1 || blocked != 1 {
		t.Fatalf("concurrent guard: allowed=%d blocked=%d", allowed, blocked)
	}
}

type cleanupObjects struct {
	deleted []string
	check   func(context.Context, string) error
}

func (c *cleanupObjects) Delete(ctx context.Context, key string) error {
	c.deleted = append(c.deleted, key)
	return c.check(ctx, key)
}
func TestAdminDeletionPolicies(t *testing.T) {
	pool, _ := integrationDB(t)
	objects := &cleanupObjects{}
	var logBuf bytes.Buffer
	s := works.NewServiceWithObjectDeleter(pool, objects, slog.New(slog.NewJSONHandler(&logBuf, nil)))
	w := adminDraft(t, s, "Delete draft")
	r := adminReleaseFixture(t, s, w.ID)
	adminMirrorFixture(t, s, r.ID)
	cover := publicMediaFixture(t, pool, w.ID, "cover", "delete-cover.png", false, 0)
	publicMediaFixture(t, pool, w.ID, "screenshot", "delete-tombstone.png", true, 1)
	execSQL(t, pool, "UPDATE works SET cover_media_id=$2 WHERE id=$1", w.ID, cover)
	execSQL(t, pool, `INSERT INTO external_source_refs(entity_type,entity_id,source,external_entity_kind,external_id) VALUES('work',$1,'test','work','work'),('resource_release',$2,'test','release','release')`, w.ID, r.ID)
	objects.check = func(ctx context.Context, _ string) error {
		if ctx.Err() != nil {
			t.Error("cleanup inherited canceled context")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("cleanup has no timeout")
		}
		if scalar[int64](t, pool, "SELECT count(*) FROM works WHERE id=$1", w.ID) != 0 {
			t.Error("object deletion preceded commit")
		}
		return errors.New("object temporarily unavailable")
	}
	if err := s.DeleteWork(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
	slices.Sort(objects.deleted)
	if !slices.Equal(objects.deleted, []string{"delete-cover.png", "delete-tombstone.png"}) || scalar[int64](t, pool, "SELECT count(*) FROM external_source_refs") != 0 || scalar[int64](t, pool, "SELECT count(*) FROM resource_releases") != 0 {
		t.Fatalf("hard deletion left references or objects: %v", objects.deleted)
	}
	if logs := logBuf.String(); !strings.Contains(logs, "delete-cover.png") || !strings.Contains(logs, "delete-tombstone.png") || !strings.Contains(logs, `"level":"WARN"`) {
		t.Fatalf("object cleanup failure log: got %q, want WARN entries for both storage keys", logs)
	}
	for _, state := range []string{"published", "taken_down", "draft"} {
		w := adminDraft(t, s, "Once public "+state)
		publicMediaFixture(t, pool, w.ID, "cover", state+".png", false, 0)
		execSQL(t, pool, "UPDATE works SET publication_state=$2,published_at=now() WHERE id=$1", w.ID, state)
		if err := s.DeleteWork(t.Context(), w.ID); err != nil {
			t.Fatal(err)
		}
		if !scalar[bool](t, pool, "SELECT deleted_at IS NOT NULL FROM works WHERE id=$1", w.ID) {
			t.Fatal("once-public work hard deleted")
		}
	}
	if len(objects.deleted) != 2 {
		t.Fatal("soft delete removed object")
	}
	w = adminDraft(t, s, "Children delete")
	for _, tt := range []struct {
		name                      string
		imported, published, soft bool
	}{{"manual", false, false, false}, {"imported", true, false, true}, {"published", false, true, true}} {
		t.Run(tt.name, func(t *testing.T) {
			r := adminReleaseFixture(t, s, w.ID)
			if tt.imported {
				execSQL(t, pool, "UPDATE resource_releases SET release_key=$2 WHERE id=$1", r.ID, r.ID)
			}
			if tt.published {
				execSQL(t, pool, "UPDATE resource_releases SET published_at=now() WHERE id=$1", r.ID)
			}
			execSQL(t, pool, `INSERT INTO external_source_refs(entity_type,entity_id,source,external_entity_kind,external_id) VALUES('resource_release',$1,'test','release',$2)`, r.ID, r.ID)
			execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", w.ID)
			if err := s.DeleteRelease(t.Context(), r.ID); err != nil {
				t.Fatal(err)
			}
			if !scalar[bool](t, pool, "SELECT updated_at>'2020-01-01' FROM works WHERE id=$1", w.ID) {
				t.Fatal("delete release did not advance parent updated_at")
			}
			count := scalar[int64](t, pool, "SELECT count(*) FROM resource_releases WHERE id=$1 AND deleted_at IS NOT NULL", r.ID)
			refs := scalar[int64](t, pool, "SELECT count(*) FROM external_source_refs WHERE entity_id=$1", r.ID)
			if (count == 1) != tt.soft || (refs == 1) != tt.soft {
				t.Fatalf("release policy: tombstones=%d refs=%d soft=%t", count, refs, tt.soft)
			}
		})
	}
	r = adminReleaseFixture(t, s, w.ID)
	manual := adminMirrorFixture(t, s, r.ID)
	imported := publicMirrorFixture(t, pool, r.ID, "active", false, false, 0)
	for _, id := range []string{manual.ID, imported} {
		if err := s.DeleteMirror(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if scalar[int64](t, pool, "SELECT count(*) FROM download_mirrors WHERE id=$1", manual.ID) != 0 || !scalar[bool](t, pool, "SELECT deleted_at IS NOT NULL FROM download_mirrors WHERE id=$1", imported) {
		t.Fatal("mirror deletion policy failed")
	}
	if _, err := s.GetAdminWork(t.Context(), "not-a-uuid"); !errors.Is(err, works.ErrInvalidRequest) {
		t.Fatalf("invalid ID: %v", err)
	}
}

func TestAdminLocksProtectImportReruns(t *testing.T) {
	pool, s := integrationDB(t)
	a := fixtureAggregate(t, 0)
	created := upsert(t, s, a)
	view, err := s.GetAdminWork(t.Context(), created.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	r := view.Releases[0]
	m := r.Mirrors[0]
	if _, err = s.UpdateWork(t.Context(), view.ID, works.WorkPatch{Title: adminField("Manual title"), Aliases: adminField([]string{})}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{Title: adminField("Manual release"), Languages: adminField([]string{"fr"})}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateMirror(t.Context(), m.ID, works.MirrorPatch{URL: adminField("https://manual.example.test"), Files: adminField([]works.ImportFile{})}); err != nil {
		t.Fatal(err)
	}
	a.Title = "Importer title"
	a.Aliases = []string{"Import alias"}
	a.ContentHash = strings.Repeat("a", 64)
	upsert(t, s, a)
	view, err = s.GetAdminWork(t.Context(), view.ID)
	if err != nil {
		t.Fatal(err)
	}
	gotR := view.Releases[0]
	if view.Title != "Manual title" || len(view.Aliases) != 0 || gotR.Title != "Manual release" || !slices.Equal(gotR.Languages, []string{"fr"}) || gotR.Mirrors[0].URL == nil || *gotR.Mirrors[0].URL != "https://manual.example.test" {
		t.Fatalf("import overwrote locked fields: %+v", view)
	}
	if _, err = s.UpdateWork(t.Context(), view.ID, works.WorkPatch{UnlockFields: []string{"title"}}); err != nil {
		t.Fatal(err)
	}
	a.ContentHash = strings.Repeat("b", 64)
	upsert(t, s, a)
	if title := scalar[string](t, pool, "SELECT title FROM works WHERE id=$1", view.ID); title != "Importer title" {
		t.Fatalf("unlock did not restore import updates: %s", title)
	}
	if err = s.DeleteMirror(t.Context(), m.ID); err != nil {
		t.Fatal(err)
	}
	a.ContentHash = strings.Repeat("c", 64)
	upsert(t, s, a)
	if !scalar[bool](t, pool, "SELECT deleted_at IS NOT NULL FROM download_mirrors WHERE id=$1", m.ID) {
		t.Fatal("import revived mirror tombstone")
	}
}

func TestAdminMirrorProviderPreservesImportIdentity(t *testing.T) {
	pool, service := integrationDB(t)
	aggregate := fixtureAggregate(t, 0)
	created := upsert(t, service, aggregate)
	view, err := service.GetAdminWork(t.Context(), created.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	imported := view.Releases[0].Mirrors[0]
	const mirrorState = "SELECT to_jsonb(m)::text FROM download_mirrors m WHERE id=$1"
	before := scalar[string](t, pool, mirrorState, imported.ID)
	parentTime := scalar[time.Time](t, pool, "SELECT updated_at FROM works WHERE id=$1", created.WorkID)
	same, err := service.UpdateMirror(t.Context(), imported.ID, works.MirrorPatch{Provider: adminField("  " + imported.Provider + "  ")})
	if err != nil || !same.UpdatedAt.Equal(imported.UpdatedAt) || same.Provider != imported.Provider {
		t.Fatalf("same imported provider: got %+v err=%v, want unchanged mirror", same, err)
	}
	_, err = service.UpdateMirror(t.Context(), imported.ID, works.MirrorPatch{
		Provider: adminField("changed-provider"),
		Note:     adminField("must roll back"),
		URL:      adminField("https://manual.example.test"),
		Files:    adminField([]works.ImportFile{}),
	})
	var validation *works.ValidationError
	if !errors.Is(err, works.ErrInvalidRequest) || !errors.As(err, &validation) || validation.Field != "provider" {
		t.Fatalf("imported provider change: got %v, want provider ValidationError", err)
	}
	if after := scalar[string](t, pool, mirrorState, imported.ID); after != before {
		t.Fatalf("rejected update changed mirror: got %s, want %s", after, before)
	}
	if after := scalar[time.Time](t, pool, "SELECT updated_at FROM works WHERE id=$1", created.WorkID); !after.Equal(parentTime) {
		t.Fatal("same-value or rejected provider update advanced parent time")
	}
	count := scalar[int64](t, pool, "SELECT count(*) FROM download_mirrors")
	aggregate.ContentHash = strings.Repeat("d", 64)
	upsert(t, service, aggregate)
	if got := scalar[int64](t, pool, "SELECT count(*) FROM download_mirrors"); got != count {
		t.Fatalf("import rerun duplicated identity: got %d mirrors, want %d", got, count)
	}
	if err := service.DeleteMirror(t.Context(), imported.ID); err != nil {
		t.Fatal(err)
	}
	aggregate.ContentHash = strings.Repeat("e", 64)
	upsert(t, service, aggregate)
	if got := scalar[int64](t, pool, "SELECT count(*) FROM download_mirrors"); got != count || !scalar[bool](t, pool, "SELECT deleted_at IS NOT NULL FROM download_mirrors WHERE id=$1", imported.ID) {
		t.Fatal("import rerun duplicated or revived provider identity tombstone")
	}
	manual := adminMirrorFixture(t, service, view.Releases[0].ID)
	execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01' WHERE id=$1", created.WorkID)
	updated, err := service.UpdateMirror(t.Context(), manual.ID, works.MirrorPatch{Provider: adminField("  other-provider  ")})
	if err != nil || updated.Provider != "other-provider" || updated.Imported || len(updated.LockedFields) != 0 {
		t.Fatalf("manual provider change: got %+v err=%v", updated, err)
	}
	if !scalar[bool](t, pool, "SELECT source_key IS NULL FROM download_mirrors WHERE id=$1", manual.ID) || !scalar[bool](t, pool, "SELECT updated_at>'2020-01-01' FROM works WHERE id=$1", created.WorkID) {
		t.Fatal("manual provider change lost manual identity or failed to touch parent")
	}
}

func TestAdminCRUDHTTPContracts(t *testing.T) {
	pool, s := integrationDB(t)
	sessions := auth.NewService(pool)
	if err := sessions.UpsertAdmin(t.Context(), "admin", "integration-test-password"); err != nil {
		t.Fatal(err)
	}
	session, err := sessions.Login(t.Context(), "admin", "integration-test-password")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: httpapi.SessionCookieName, Value: session.Token}
	router, err := httpapi.NewRouter(pool, s, sessions, nil, s, httpapi.RouterOptions{AllowedOrigins: []string{"https://admin.example.test"}, SessionCookieSecure: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string, status int) []byte {
		t.Helper()
		response := mediaHTTPRequest(t, router, cookie, method, path, strings.NewReader(body), "application/json", status)
		return response.Body.Bytes()
	}
	var w httpapi.AdminWork
	if err = json.Unmarshal(request("POST", "/api/admin/works", `{"title":"HTTP work","channel":"galgame","content_rating":"sfw"}`, 201), &w); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"titles", "aliases", "intros", "companies", "official_links", "media", "releases", "external_refs", "locked_fields"} {
		if !strings.Contains(string(request("GET", "/api/admin/works/"+w.Id, "", 200)), `"`+field+`":[]`) {
			t.Fatalf("%s did not serialize as []", field)
		}
	}
	request("GET", "/api/admin/works?publication_state=draft&page_size=1", "", 200)
	request("GET", "/api/admin/works?publication_state=invalid", "", 400)
	request("GET", "/api/admin/works?page=0", "", 400)
	request("PATCH", "/api/admin/works/"+w.Id, `{"title":"Edited","release_date":null}`, 200)
	var r httpapi.AdminRelease
	if err = json.Unmarshal(request("POST", "/api/admin/works/"+w.Id+"/releases", `{"display_group":"base","resource_role":"main","title":"Main","localization_type":"raw","platform":"pc","censorship":"unknown"}`, 201), &r); err != nil {
		t.Fatal(err)
	}
	request("POST", "/api/admin/releases/"+r.Id+"/mirrors", `{"provider":"manual","url":"https://example.test/game","availability_state":""}`, 400)
	var m httpapi.AdminMirror
	if err = json.Unmarshal(request("POST", "/api/admin/releases/"+r.Id+"/mirrors", `{"provider":"manual","url":"https://example.test/game"}`, 201), &m); err != nil {
		t.Fatal(err)
	}
	request("PATCH", "/api/admin/mirrors/"+m.Id, `{"provider":"other-manual-provider"}`, 200)
	importedID := publicMirrorFixture(t, pool, r.Id, "disabled", false, false, 1)
	providerFailure := request("PATCH", "/api/admin/mirrors/"+importedID, `{"provider":"changed"}`, 400)
	var providerError httpapi.ErrorResponse
	if err := json.Unmarshal(providerFailure, &providerError); err != nil {
		t.Fatal(err)
	}
	if providerError.Fields == nil || (*providerError.Fields)["provider"] == "" {
		t.Fatalf("missing provider field explanation: %s", providerFailure)
	}
	request("PATCH", "/api/admin/mirrors/"+importedID, `{"provider":" openlist "}`, 200)
	request("DELETE", "/api/admin/mirrors/"+importedID, "", 204)
	request("PATCH", "/api/admin/mirrors/"+m.Id, `{"url":null,"files":[{"part_no":1,"name":"game.7z","url":"https://example.test/file"}],"is_recommended":false}`, 200)
	request("PATCH", "/api/admin/releases/"+r.Id, `{"publication_state":"published","notes":null}`, 200)
	for _, tt := range []struct{ path, body string }{{"/works/" + w.Id, `{"title":null}`}, {"/works/" + w.Id, `{"title":" "}`}, {"/works/" + w.Id, `{"title":"Conflict","unlock_fields":["title"]}`}, {"/releases/" + r.Id, `{"languages":null}`}, {"/mirrors/" + m.Id, `{"is_recommended":null}`}, {"/mirrors/" + m.Id, `{"files":null}`}} {
		request("PATCH", "/api/admin"+tt.path, tt.body, 400)
	}
	request("PUT", "/api/admin/works/"+w.Id+"/releases/order", `{"ids":["`+r.Id+`"]}`, 204)
	request("PUT", "/api/admin/releases/"+r.Id+"/mirrors/order", `{"ids":["`+m.Id+`"]}`, 204)
	request("PUT", "/api/admin/releases/"+r.Id+"/mirrors/order", `{"ids":[]}`, 400)
	cover := publicMediaFixture(t, pool, w.Id, "cover", "http-cover.png", false, 0)
	execSQL(t, pool, "UPDATE works SET publication_state='published',published_at=now(),cover_media_id=$2 WHERE id=$1", w.Id, cover)
	for _, tt := range []struct{ method, path, body string }{{"DELETE", "/mirrors/" + m.Id, ""}, {"PATCH", "/mirrors/" + m.Id, `{"availability_state":"disabled"}`}, {"DELETE", "/releases/" + r.Id, ""}, {"PATCH", "/releases/" + r.Id, `{"publication_state":"draft"}`}} {
		body := request(tt.method, "/api/admin"+tt.path, tt.body, 409)
		if !strings.Contains(string(body), `"code":"last_active_mirror"`) {
			t.Fatalf("wrong guard error: %s", body)
		}
	}
	body := request("PATCH", "/api/admin/works/"+w.Id, `{"cover_media_id":null}`, 422)
	if !strings.Contains(string(body), `"missing":["cover"]`) {
		t.Fatalf("cover missing error: %s", body)
	}
	execSQL(t, pool, "UPDATE works SET publication_state='taken_down' WHERE id=$1", w.Id)
	request("DELETE", "/api/admin/mirrors/"+m.Id, "", 204)
	request("DELETE", "/api/admin/releases/"+r.Id, "", 204)
	request("DELETE", "/api/admin/works/"+w.Id, "", 204)
	request("GET", "/api/admin/works/"+w.Id, "", 404)
	mediaHTTPRequest(t, router, nil, "GET", "/api/admin/works", nil, "", 401)
}

func TestAdminListFiltersAndHiddenAggregate(t *testing.T) {
	pool, s := integrationDB(t)
	ids := []string{}
	for i, tt := range []struct{ title, channel, rating, state string }{{"Base", "galgame", "sfw", "draft"}, {"100%", "galgame", "nsfw", "published"}, {"Under_score", "rpg", "sfw", "taken_down"}, {`Back\slash`, "rpg", "nsfw", "draft"}} {
		w, err := s.CreateWork(t.Context(), works.WorkInput{Title: tt.title, Channel: tt.channel, ContentRating: tt.rating})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, w.ID)
		execSQL(t, pool, "UPDATE works SET publication_state=$2,updated_at='2020-01-01',aliases=ARRAY[$3] WHERE id=$1", w.ID, tt.state, "alias-"+tt.title)
		if i == 0 {
			r := adminReleaseFixture(t, s, w.ID)
			m := adminMirrorFixture(t, s, r.ID)
			execSQL(t, pool, "UPDATE download_mirrors SET availability_state='disabled' WHERE id=$1", m.ID)
			publicMediaFixture(t, pool, w.ID, "body", "body-admin.png", false, 0)
			publicMediaFixture(t, pool, w.ID, "screenshot", "deleted-admin.png", true, 0)
		}
	}
	removed := adminDraft(t, s, "Deleted")
	execSQL(t, pool, "UPDATE works SET deleted_at=now() WHERE id=$1", removed.ID)
	execSQL(t, pool, "UPDATE works SET updated_at='2020-01-01'")
	for _, tt := range []struct {
		name  string
		f     works.AdminWorkFilter
		total int64
	}{
		{"all", works.AdminWorkFilter{}, 4}, {"state", works.AdminWorkFilter{PublicationState: "draft"}, 2}, {"combined", works.AdminWorkFilter{PublicationState: "taken_down", PublicWorkFilter: works.PublicWorkFilter{Channel: "rpg", ContentRating: "sfw"}}, 1},
		{"percent", works.AdminWorkFilter{PublicWorkFilter: works.PublicWorkFilter{Q: "%"}}, 1}, {"underscore", works.AdminWorkFilter{PublicWorkFilter: works.PublicWorkFilter{Q: "_"}}, 1}, {"slash", works.AdminWorkFilter{PublicWorkFilter: works.PublicWorkFilter{Q: `\`}}, 1}, {"alias case", works.AdminWorkFilter{PublicWorkFilter: works.PublicWorkFilter{Q: "ALIAS-base"}}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := s.ListAdminWorks(t.Context(), tt.f)
			if err != nil || result.Total != tt.total || len(result.Items) != int(tt.total) {
				t.Fatalf("got %+v %v, want total=%d", result, err, tt.total)
			}
		})
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	gotIDs := []string{}
	for page := int64(1); page <= 2; page++ {
		result, err := s.ListAdminWorks(t.Context(), works.AdminWorkFilter{PublicWorkFilter: works.PublicWorkFilter{Page: page, PageSize: 2}})
		if err != nil || result.Total != 4 {
			t.Fatalf("page: %+v %v", result, err)
		}
		for _, w := range result.Items {
			gotIDs = append(gotIDs, w.ID)
		}
	}
	if !slices.Equal(ids, gotIDs) {
		t.Fatalf("stable pages: got %v, want %v", gotIDs, ids)
	}
	// Admin snapshots include draft releases, disabled mirrors and body media.
	first := scalar[string](t, pool, "SELECT id::text FROM works WHERE title='Base'")
	view, err := s.GetAdminWork(t.Context(), first)
	if err != nil || len(view.Releases) != 1 || view.Releases[0].PublicationState != "draft" || view.Releases[0].Mirrors[0].AvailabilityState != "disabled" || len(view.Media) != 1 || view.Media[0].Role != "body" {
		t.Fatalf("admin visibility: %+v %v", view, err)
	}
	if _, err = s.GetAdminWork(t.Context(), removed.ID); !errors.Is(err, works.ErrNotFound) {
		t.Fatalf("deleted admin work: %v", err)
	}
}
