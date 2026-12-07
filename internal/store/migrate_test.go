package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
)

type failingConnector struct{ err error }

func (c failingConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.err }
func (c failingConnector) Driver() driver.Driver                        { return c }
func (c failingConnector) Open(string) (driver.Conn, error)             { return nil, c.err }

func TestApplyMigrationsPreservesError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	db := sql.OpenDB(failingConnector{err: wantErr})
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: got %v, want nil", err)
		}
	})
	err := applyMigrations(context.Background(), db)
	if !errors.Is(err, wantErr) {
		t.Fatalf("apply migrations error: got %v, want wrapped %v", err, wantErr)
	}
}
