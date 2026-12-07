package works

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestImportError(t *testing.T) {
	constraint := &pgconn.PgError{Code: "23514", ConstraintName: "valid_rating"}
	network := errors.New("network unavailable")
	for _, tt := range []struct {
		name        string
		input, want error
	}{
		{"unique", &pgconn.PgError{Code: "23505", ConstraintName: "work_identity"}, ErrConflict},
		{"check constraint", constraint, constraint},
		{"network", network, network},
		{"cancellation", context.Canceled, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := importError(tt.input); !errors.Is(got, tt.want) {
				t.Fatalf("import error: got %v, want %v", got, tt.want)
			}
		})
	}
	var typed *pgconn.PgError
	if err := importError(constraint); !errors.As(err, &typed) || typed != constraint {
		t.Fatalf("database error: got %v, want original PgError", err)
	}
}
