//go:build integration

package integration_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

type publicationRaceKey struct{}
type publicationRaceTracer struct {
	reached chan *pgx.Conn
	resume  chan struct{}
}

func (tr *publicationRaceTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if ctx.Value(publicationRaceKey{}) == true && strings.Contains(data.SQL, "-- name: LockMediaWork") {
		select {
		case tr.reached <- conn:
		case <-ctx.Done():
			return ctx
		}
		select {
		case <-tr.resume:
		case <-ctx.Done():
		}
	}
	return ctx
}
func (*publicationRaceTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestPublishedMirrorGuardAcrossIndependentConnections(t *testing.T) {
	type raceFixture struct {
		w      works.AdminWork
		r1, r2 works.AdminRelease
		m1, m2 works.AdminMirror
	}
	for _, tt := range []struct {
		name        string
		twoReleases bool
		ops         func(*works.Service, raceFixture) [2]func(context.Context) error
	}{
		{
			name: "disable versus broken",
			ops: func(s *works.Service, f raceFixture) [2]func(context.Context) error {
				return [2]func(context.Context) error{
					func(ctx context.Context) error {
						_, err := s.UpdateMirror(ctx, f.m1.ID, works.MirrorPatch{AvailabilityState: adminField("disabled")})
						return err
					},
					func(ctx context.Context) error {
						_, err := s.UpdateMirror(ctx, f.m2.ID, works.MirrorPatch{AvailabilityState: adminField("broken")})
						return err
					},
				}
			},
		},
		{
			name: "delete versus disable",
			ops: func(s *works.Service, f raceFixture) [2]func(context.Context) error {
				return [2]func(context.Context) error{
					func(ctx context.Context) error { return s.DeleteMirror(ctx, f.m1.ID) },
					func(ctx context.Context) error {
						_, err := s.UpdateMirror(ctx, f.m2.ID, works.MirrorPatch{AvailabilityState: adminField("disabled")})
						return err
					},
				}
			},
		},
		{
			name: "delete versus delete",
			ops: func(s *works.Service, f raceFixture) [2]func(context.Context) error {
				return [2]func(context.Context) error{
					func(ctx context.Context) error { return s.DeleteMirror(ctx, f.m1.ID) },
					func(ctx context.Context) error { return s.DeleteMirror(ctx, f.m2.ID) },
				}
			},
		},
		{
			name:        "delete mirrors across distinct published releases",
			twoReleases: true,
			ops: func(s *works.Service, f raceFixture) [2]func(context.Context) error {
				return [2]func(context.Context) error{
					func(ctx context.Context) error { return s.DeleteMirror(ctx, f.m1.ID) },
					func(ctx context.Context) error { return s.DeleteMirror(ctx, f.m2.ID) },
				}
			},
		},
		{
			name:        "takedown versus delete distinct published releases",
			twoReleases: true,
			ops: func(s *works.Service, f raceFixture) [2]func(context.Context) error {
				return [2]func(context.Context) error{
					func(ctx context.Context) error {
						_, err := s.UpdateRelease(ctx, f.r1.ID, works.ReleasePatch{PublicationState: adminField("taken_down")})
						return err
					},
					func(ctx context.Context) error { return s.DeleteRelease(ctx, f.r2.ID) },
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pool, setup := integrationDB(t)
			w, r1, m1 := publicationDraft(t, pool, setup)
			if _, err := setup.UpdateRelease(t.Context(), r1.ID, works.ReleasePatch{PublicationState: adminField("published")}); err != nil {
				t.Fatal(err)
			}
			var r2 works.AdminRelease
			var m2 works.AdminMirror
			if tt.twoReleases {
				r2 = adminReleaseFixture(t, setup, w.ID)
				m2 = adminMirrorFixture(t, setup, r2.ID)
				if _, err := setup.UpdateRelease(t.Context(), r2.ID, works.ReleasePatch{PublicationState: adminField("published")}); err != nil {
					t.Fatal(err)
				}
			} else {
				m2 = adminMirrorFixture(t, setup, r1.ID)
			}
			if _, err := setup.PublishWork(t.Context(), w.ID); err != nil {
				t.Fatal(err)
			}
			tracer := &publicationRaceTracer{reached: make(chan *pgx.Conn, 2), resume: make(chan struct{})}
			cfg := pool.Config()
			cfg.MaxConns = 2
			cfg.MinConns = 0
			cfg.ConnConfig.Tracer = tracer
			racing, err := pgxpool.NewWithConfig(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(racing.Close)
			service := works.NewService(racing)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			ctx = context.WithValue(ctx, publicationRaceKey{}, true)
			start := make(chan struct{})
			ready := make(chan struct{}, 2)
			results := make(chan error, 2)
			var wg sync.WaitGroup
			t.Cleanup(func() { cancel(); wg.Wait() })
			ops := tt.ops(service, raceFixture{w: w, r1: r1, r2: r2, m1: m1, m2: m2})
			for _, op := range ops {
				wg.Go(func() {
					ready <- struct{}{}
					select {
					case <-start:
					case <-ctx.Done():
						results <- ctx.Err()
						return
					}
					results <- op(ctx)
				})
			}
			for range 2 {
				select {
				case <-ready:
				case <-ctx.Done():
					t.Fatal("writers did not reach start barrier")
				}
			}
			close(start)
			connections := make([]*pgx.Conn, 0, 2)
			for range 2 {
				select {
				case conn := <-tracer.reached:
					connections = append(connections, conn)
				case <-ctx.Done():
					t.Fatal("two transactions did not reach parent lock barrier")
				}
			}
			if connections[0] == connections[1] {
				t.Fatal("writers used the same connection")
			}
			close(tracer.resume)
			wg.Wait()
			close(results)
			succeeded, rejected := 0, 0
			for err := range results {
				switch {
				case err == nil:
					succeeded++
				case errors.Is(err, works.ErrLastActiveMirror):
					rejected++
				default:
					t.Fatalf("unexpected race result: %v", err)
				}
			}
			if succeeded != 1 || rejected != 1 {
				t.Fatalf("got successes=%d guard rejections=%d, want exactly 1 each", succeeded, rejected)
			}
			active := scalar[int64](t, pool, `SELECT count(*) FROM download_mirrors m JOIN resource_releases r ON r.id=m.release_id WHERE r.work_id=$1 AND r.publication_state='published' AND r.deleted_at IS NULL AND m.availability_state='active' AND m.deleted_at IS NULL`, w.ID)
			if active != 1 || !scalar[bool](t, pool, "SELECT publication_state='published' FROM works WHERE id=$1", w.ID) {
				t.Fatalf("got active mirrors=%d, want 1 under a still-published work", active)
			}
		})
	}
}

func TestPublishVersusCoverDeleteAcrossIndependentConnections(t *testing.T) {
	pool, setup := integrationDB(t)
	w, r, _ := publicationDraft(t, pool, setup)
	if _, err := setup.UpdateRelease(t.Context(), r.ID, works.ReleasePatch{PublicationState: adminField("published")}); err != nil {
		t.Fatal(err)
	}
	coverID := scalar[string](t, pool, "SELECT cover_media_id::text FROM works WHERE id=$1", w.ID)
	tracer := &publicationRaceTracer{reached: make(chan *pgx.Conn, 2), resume: make(chan struct{})}
	cfg := pool.Config()
	cfg.MaxConns = 2
	cfg.MinConns = 0
	cfg.ConnConfig.Tracer = tracer
	racing, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(racing.Close)
	service := works.NewService(racing)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	ctx = context.WithValue(ctx, publicationRaceKey{}, true)
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	type outcome struct {
		op  string
		err error
	}
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait() })
	for _, item := range []struct {
		op string
		fn func(context.Context) error
	}{
		{"publish", func(ctx context.Context) error { _, err := service.PublishWork(ctx, w.ID); return err }},
		{"delete_cover", func(ctx context.Context) error { return service.DeleteMedia(ctx, coverID) }},
	} {
		wg.Go(func() {
			ready <- struct{}{}
			select {
			case <-start:
			case <-ctx.Done():
				results <- outcome{item.op, ctx.Err()}
				return
			}
			results <- outcome{item.op, item.fn(ctx)}
		})
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("writers did not reach start barrier")
		}
	}
	close(start)
	connections := make([]*pgx.Conn, 0, 2)
	for range 2 {
		select {
		case conn := <-tracer.reached:
			connections = append(connections, conn)
		case <-ctx.Done():
			t.Fatal("two transactions did not reach parent lock barrier")
		}
	}
	if connections[0] == connections[1] {
		t.Fatal("writers used the same connection")
	}
	close(tracer.resume)
	wg.Wait()
	close(results)
	var publishErr, deleteErr error
	for res := range results {
		if res.op == "publish" {
			publishErr = res.err
		} else {
			deleteErr = res.err
		}
	}
	switch {
	case publishErr == nil:
		var missing *works.PublishRequirementsError
		if !errors.Is(deleteErr, works.ErrPublishRequirementsNotMet) || !errors.As(deleteErr, &missing) || !slices.Equal(missing.Missing, []string{"cover"}) {
			t.Fatalf("publish won, but delete_cover returned %v (want PublishRequirementsError cover)", deleteErr)
		}
		if !scalar[bool](t, pool, "SELECT publication_state='published' AND cover_media_id=$2::bigint FROM works WHERE id=$1", w.ID, coverID) ||
			!scalar[bool](t, pool, "SELECT deleted_at IS NULL FROM media_assets WHERE id=$1", coverID) {
			t.Fatal("published work lost its active cover after race")
		}
	case deleteErr == nil:
		var missing *works.PublishRequirementsError
		if !errors.Is(publishErr, works.ErrPublishRequirementsNotMet) || !errors.As(publishErr, &missing) || !slices.Equal(missing.Missing, []string{"cover"}) {
			t.Fatalf("delete_cover won, but publish returned %v (want PublishRequirementsError cover)", publishErr)
		}
		if !scalar[bool](t, pool, "SELECT publication_state='draft' AND cover_media_id IS NULL FROM works WHERE id=$1", w.ID) ||
			!scalar[bool](t, pool, "SELECT deleted_at IS NOT NULL FROM media_assets WHERE id=$1", coverID) {
			t.Fatal("draft work or deleted cover state inconsistent after race")
		}
	default:
		t.Fatalf("neither operation succeeded: publish=%v delete_cover=%v", publishErr, deleteErr)
	}
}
