//go:build integration

package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/db/migrations"
	"github.com/sayafx/moonpsalms-go/internal/importer"
	"github.com/sayafx/moonpsalms-go/internal/store"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// Each test owns a temporary schema in moon so public sample data is never modified.
func integrationDB(t *testing.T) (*pgxpool.Pool, *works.Service) {
	t.Helper()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("DATABASE_URL is required for integration tests (run via `just test-integration` or `python3 scripts/dev-postgres.py go test -tags=integration ./test/integration/...`)")
	}

	ctx := context.Background()
	admin, err := store.NewPool(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}

	var database string
	if err := admin.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil {
		admin.Close()
		t.Fatal("cannot determine database")
	}
	if database != "moon" {
		admin.Close()
		t.Fatal("integration tests require the moon development database")
	}

	schema := fmt.Sprintf("import_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		admin.Close()
		t.Fatal("cannot create isolated test schema")
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error("cannot clean isolated test schema")
		}
		admin.Close()
	})

	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot create isolated pool")
	}
	t.Cleanup(pool.Close)

	migration, err := migrations.FS.ReadFile("00001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.Split(string(migration), "-- +goose Down")[0]
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("test migration failed: %v", err)
	}
	return pool, works.NewService(pool)
}

func readJSONLFile(t *testing.T, path string) [][]byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 65536), 16*1024*1024)
	var lines [][]byte
	for scanner.Scan() {
		lines = append(lines, bytes.Clone(scanner.Bytes()))
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func goldenLines(t *testing.T) [][]byte {
	t.Helper()
	lines := readJSONLFile(t, filepath.Join("..", "..", "internal", "importer", "testdata", "golden_v1.jsonl"))
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 golden lines, got %d", len(lines))
	}
	return lines
}

func fixtureAggregate(t *testing.T, index int) works.ImportAggregate {
	t.Helper()
	row, err := importer.Parse(goldenLines(t)[index])
	if err != nil {
		t.Fatal(err)
	}
	agg, err := row.Aggregate("galgame")
	if err != nil {
		t.Fatal(err)
	}
	return agg
}

func upsert(t *testing.T, service *works.Service, a works.ImportAggregate) works.ImportResult {
	t.Helper()
	result, err := service.UpsertFromImport(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("test SQL failed: %v", err)
	}
}

func scalar[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	var result T
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&result); err != nil {
		t.Fatalf("test query failed: %v", err)
	}
	return result
}
