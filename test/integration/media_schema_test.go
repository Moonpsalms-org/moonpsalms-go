//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMediaOwnershipAndTombstones(t *testing.T) {
	pool, service := integrationDB(t)
	work := upsert(t, service, fixtureAggregate(t, 0))
	other := upsert(t, service, fixtureAggregate(t, 1))
	mediaID := scalar[string](t, pool, `INSERT INTO media_assets (work_id, role, storage_key, content_type, size_bytes, source_url)
VALUES ($1, 'cover', 'example/cover.png', 'image/png', 123, 'https://example.invalid/cover.png') RETURNING id::text`, work.WorkID)
	execSQL(t, pool, `UPDATE works SET cover_media_id = $2 WHERE id = $1`, work.WorkID, mediaID)
	for _, tt := range []struct {
		name, query, code string
		args              []any
	}{
		{"owner required", `UPDATE media_assets SET work_id = NULL WHERE id = $1`, "23502", []any{mediaID}},
		{"cover owner", `UPDATE works SET cover_media_id = $2 WHERE id = $1`, "23503", []any{other.WorkID, mediaID}},
		{"referenced cover cannot be deleted", `DELETE FROM media_assets WHERE id = $1`, "23001", []any{mediaID}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(context.Background(), tt.query, tt.args...)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code {
				t.Fatalf("constraint error: got %v, want SQLSTATE %s", err, tt.code)
			}
		})
	}
	execSQL(t, pool, `UPDATE works SET cover_media_id = NULL WHERE id = $1`, work.WorkID)
	execSQL(t, pool, `UPDATE media_assets SET deleted_at = now() WHERE id = $1`, mediaID)
	_, err := pool.Exec(context.Background(), `INSERT INTO media_assets (work_id, role, storage_key, content_type, size_bytes, source_url)
VALUES ($1, 'cover', 'example/repeated.png', 'image/png', 123, 'https://example.invalid/cover.png')`, work.WorkID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "media_assets_work_source_url_uq" {
		t.Fatalf("tombstone identity: got %v, want source URL uniqueness violation", err)
	}
}

func TestDraftDeletionCascadesMedia(t *testing.T) {
	pool, service := integrationDB(t)
	work := upsert(t, service, fixtureAggregate(t, 0))
	mediaID := scalar[string](t, pool, `INSERT INTO media_assets (work_id, role, storage_key, content_type, size_bytes)
VALUES ($1, 'cover', 'example/cover.png', 'image/png', 123) RETURNING id::text`, work.WorkID)
	execSQL(t, pool, `UPDATE works SET cover_media_id = $2 WHERE id = $1`, work.WorkID, mediaID)
	err := pgx.BeginFunc(context.Background(), pool, func(tx pgx.Tx) error {
		for _, query := range []string{
			`SELECT id FROM works WHERE id = $1 AND published_at IS NULL FOR UPDATE`,
			`UPDATE works SET cover_media_id = NULL WHERE id = $1`,
			`DELETE FROM external_source_refs WHERE entity_type = 'work' AND entity_id = $1`,
			`DELETE FROM works WHERE id = $1`,
		} {
			if _, err := tx.Exec(context.Background(), query, work.WorkID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"works", "resource_releases", "download_mirrors", "media_assets", "external_source_refs"} {
		if got := scalar[int](t, pool, "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()); got != 0 {
			t.Fatalf("%s rows after draft deletion: got %d, want 0", table, got)
		}
	}
}
