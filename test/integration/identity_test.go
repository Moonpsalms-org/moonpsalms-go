//go:build integration

package integration_test

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func TestAutomaticSlugRetriesAndExplicitConflicts(t *testing.T) {
	for _, mode := range []string{"import", "manual"} {
		for _, collisions := range []int{2, 8} {
			t.Run(mode+"/"+strconv.Itoa(collisions), func(t *testing.T) {
				pool, service := integrationDB(t)
				execSQL(t, pool, `CREATE SEQUENCE slug_insert_attempts;
CREATE FUNCTION collide_slug() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF nextval('slug_insert_attempts') <= `+strconv.Itoa(collisions)+` THEN
    RAISE EXCEPTION 'injected slug collision' USING ERRCODE='23505', CONSTRAINT='works_slug_key';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER collide_slug BEFORE INSERT ON works FOR EACH ROW EXECUTE FUNCTION collide_slug()`)
				var slug string
				var err error
				if mode == "import" {
					a := fixtureAggregate(t, 0)
					a.WorkKey = "4f7514f1-b850-45b6-a76c-0ed3e4bd8084"
					var result works.ImportResult
					result, err = service.UpsertFromImport(t.Context(), a)
					if err == nil {
						slug = scalar[string](t, pool, "SELECT slug FROM works WHERE id=$1", result.WorkID)
						if slug != "gp5bl4h3" {
							t.Fatalf("retried import candidate: got %q, want gp5bl4h3", slug)
						}
					}
				} else {
					var work works.AdminWork
					work, err = service.CreateWork(t.Context(), works.WorkInput{Title: "Manual", Channel: "galgame", ContentRating: "sfw", Slug: " \t"})
					slug = work.Slug
				}
				if collisions == 8 {
					if !errors.Is(err, works.ErrConflict) || scalar[int64](t, pool, "SELECT last_value FROM slug_insert_attempts") != 8 || scalar[int64](t, pool, "SELECT count(*) FROM works") != 0 {
						t.Fatalf("exhaustion: got err=%v, want conflict after eight rolled-back attempts", err)
					}
					return
				}
				if err != nil || !regexp.MustCompile(`^[0-9a-z]{8}$`).MatchString(slug) || scalar[int64](t, pool, "SELECT last_value FROM slug_insert_attempts") != 3 {
					t.Fatalf("retry: got slug=%q err=%v, want success on third insert", slug, err)
				}
				_, err = service.CreateWork(t.Context(), works.WorkInput{Title: "Explicit", Channel: "galgame", ContentRating: "sfw", Slug: slug})
				if !errors.Is(err, works.ErrConflict) || scalar[int64](t, pool, "SELECT last_value FROM slug_insert_attempts") != 4 {
					t.Fatalf("explicit conflict: got %v, want one INSERT and ErrConflict", err)
				}
			})
		}
	}
}

func TestImportedSlugStabilityAndTombstoneReservation(t *testing.T) {
	pool, service := integrationDB(t)
	a := fixtureAggregate(t, 0)
	a.WorkKey = "4f7514f1-b850-45b6-a76c-0ed3e4bd8084"
	first := upsert(t, service, a)
	if got := scalar[string](t, pool, "SELECT slug FROM works WHERE id=$1", first.WorkID); got != "tqqhqwp8" {
		t.Fatalf("first candidate: got %q, want tqqhqwp8", got)
	}
	for _, title := range []string{a.Title, "A different title"} {
		a.Title = title
		result := upsert(t, service, a)
		if result.WorkID != first.WorkID || scalar[string](t, pool, "SELECT slug FROM works WHERE id=$1", first.WorkID) != "tqqhqwp8" {
			t.Fatal("reimport changed identity or slug")
		}
	}
	execSQL(t, pool, "UPDATE works SET deleted_at=now() WHERE id=$1", first.WorkID)
	if result := upsert(t, service, a); result.Status != "skipped_tombstone" || result.WorkID != first.WorkID {
		t.Fatalf("tombstone: got %+v", result)
	}
	_, err := service.CreateWork(t.Context(), works.WorkInput{Title: "Reserved", Channel: "galgame", ContentRating: "sfw", Slug: "tqqhqwp8"})
	if !errors.Is(err, works.ErrConflict) {
		t.Fatalf("reserved slug: got %v, want ErrConflict", err)
	}
}

type importInsertGate struct {
	arrived chan struct{}
	resume  chan struct{}
}

func (gate *importInsertGate) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "-- name: CreateImportedWork") {
		select {
		case gate.arrived <- struct{}{}:
		case <-ctx.Done():
			return ctx
		}
		select {
		case <-gate.resume:
		case <-ctx.Done():
		}
	}
	return ctx
}
func (*importInsertGate) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestConcurrentInitialImportConverges(t *testing.T) {
	pool, service := integrationDB(t)
	gate := &importInsertGate{arrived: make(chan struct{}, 2), resume: make(chan struct{})}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = gate
	concurrent, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal("cannot open concurrent import pool")
	}
	defer concurrent.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var resume sync.Once
	defer resume.Do(func() { close(gate.resume) })
	a := fixtureAggregate(t, 0)
	a.WorkKey = "4f7514f1-b850-45b6-a76c-0ed3e4bd8084"
	type outcome struct {
		result works.ImportResult
		err    error
	}
	results := make(chan outcome, 2)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		resume.Do(func() { close(gate.resume) })
		workers.Wait()
	}()
	for range 2 {
		workers.Go(func() {
			result, err := works.NewService(concurrent).UpsertFromImport(ctx, a)
			results <- outcome{result, err}
		})
	}
	for range 2 {
		select {
		case <-gate.arrived:
		case <-ctx.Done():
			t.Fatal("both transactions did not reach initial INSERT")
		}
	}
	resume.Do(func() { close(gate.resume) })
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.result.WorkID != second.result.WorkID {
		t.Fatalf("concurrent imports: got %+v and %+v", first, second)
	}
	work, err := service.GetAdminWork(t.Context(), first.result.WorkID)
	if err != nil || work.Slug != "tqqhqwp8" || scalar[int64](t, pool, "SELECT count(*) FROM works") != 1 {
		t.Fatalf("converged work: got slug=%q err=%v, want one work with tqqhqwp8", work.Slug, err)
	}
}

func TestBigintContentIDsPreservePrecision(t *testing.T) {
	pool, service := integrationDB(t)
	for _, table := range []string{"works", "resource_releases", "download_mirrors", "media_assets", "external_source_refs"} {
		if got := scalar[string](t, pool, "SELECT data_type FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='id'", table); got != "bigint" {
			t.Fatalf("%s ID: got %q, want bigint", table, got)
		}
		execSQL(t, pool, "ALTER SEQUENCE "+table+"_id_seq RESTART WITH 9007199254740993")
	}
	result := upsert(t, service, fixtureAggregate(t, 0))
	work, err := service.GetAdminWork(t.Context(), result.WorkID)
	if err != nil || work.ID != "9007199254740993" || work.CoverMediaID != nil || work.Cover != nil {
		t.Fatalf("bigint work: got id=%q cover_id=%v cover=%v err=%v", work.ID, work.CoverMediaID, work.Cover, err)
	}
	var releaseIDs, mirrorIDs, refIDs []int64
	for _, release := range work.Releases {
		id, err := strconv.ParseInt(release.ID, 10, 64)
		if err != nil || id < 9007199254740993 || release.WorkID != work.ID {
			t.Fatalf("bigint release: got id=%q work_id=%q err=%v", release.ID, release.WorkID, err)
		}
		releaseIDs = append(releaseIDs, id)
		for _, mirror := range release.Mirrors {
			id, err := strconv.ParseInt(mirror.ID, 10, 64)
			if err != nil || id < 9007199254740993 || mirror.ReleaseID != release.ID {
				t.Fatalf("bigint mirror: got id=%q release_id=%q err=%v", mirror.ID, mirror.ReleaseID, err)
			}
			mirrorIDs = append(mirrorIDs, id)
		}
	}
	for _, ref := range work.ExternalRefs {
		id, err := strconv.ParseInt(ref.ID, 10, 64)
		if err != nil || id < 9007199254740993 || ref.EntityID != work.ID {
			t.Fatalf("bigint reference: got id=%q entity_id=%q err=%v", ref.ID, ref.EntityID, err)
		}
		refIDs = append(refIDs, id)
	}
	for _, ids := range [][]int64{releaseIDs, mirrorIDs, refIDs} {
		if len(ids) == 0 || slices.Min(ids) != 9007199254740993 {
			t.Fatalf("child IDs: got %v, want minimum 9007199254740993", ids)
		}
	}
	asset := scalar[string](t, pool, `INSERT INTO media_assets(work_id,role,storage_key,content_type,size_bytes) VALUES ($1,'cover','works/9007199254740993/random.png','image/png',1) RETURNING id::text`, work.ID)
	bound, err := service.UpdateWork(t.Context(), work.ID, works.WorkPatch{CoverMediaID: adminField(asset)})
	if err != nil || bound.CoverMediaID == nil || *bound.CoverMediaID != "9007199254740993" || bound.Cover == nil || bound.Cover.ID != asset {
		t.Fatalf("bigint cover: got %+v err=%v", bound, err)
	}
	cleared, err := service.UpdateWork(t.Context(), work.ID, works.WorkPatch{CoverMediaID: adminClear[string]()})
	if err != nil || cleared.CoverMediaID != nil || cleared.Cover != nil {
		t.Fatalf("clear cover: got %+v err=%v", cleared, err)
	}
	for _, raw := range []string{"0", "-1", "+1", "01", " 1", "1 ", "9223372036854775808", "abc", "00000000-0000-4000-8000-000000000001"} {
		_, err := service.UpdateWork(t.Context(), work.ID, works.WorkPatch{CoverMediaID: adminField(raw)})
		var validation *works.ValidationError
		if !errors.As(err, &validation) || validation.Field != "cover_media_id" || validation.Message != "must be a positive integer" {
			t.Fatalf("cover ID %q: got %v, want cover_media_id validation error", raw, err)
		}
	}
}
