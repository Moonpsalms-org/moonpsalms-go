package works

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestContentIDs(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want int64
	}{
		{"1", 1}, {"9007199254740993", 9007199254740993}, {"9223372036854775807", 9223372036854775807},
		{"", 0}, {"0", 0}, {"-1", 0}, {"+1", 0}, {"01", 0}, {"00", 0}, {" 1", 0}, {"1 ", 0},
		{"1\n", 0}, {"1.0", 0}, {"1e2", 0}, {"１２", 0}, {"abc", 0}, {"9223372036854775808", 0},
		{"00000000-0000-4000-8000-000000000001", 0},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			id, err := mediaID(tt.raw)
			admin, adminErr := adminID(tt.raw)
			if tt.want > 0 {
				if err != nil || adminErr != nil || id != tt.want || admin != tt.want || formatID(id) != tt.raw {
					t.Fatalf("got media=%d/%v admin=%d/%v, want %d", id, err, admin, adminErr, tt.want)
				}
				return
			}
			var validation *ValidationError
			if !errors.Is(err, ErrInvalidMedia) || !errors.As(adminErr, &validation) || validation.Field != "id" || validation.Message != "must be a positive integer" {
				t.Fatalf("got media error=%v admin error=%v, want invalid ID semantics", err, adminErr)
			}
		})
	}
	if got := optionalID(pgtype.Int8{Int64: 42}); got != nil {
		t.Fatalf("invalid nullable ID: got %v, want nil", got)
	}
	if got := optionalID(pgtype.Int8{Int64: 9007199254740993, Valid: true}); got == nil || *got != "9007199254740993" {
		t.Fatalf("valid nullable ID: got %v", got)
	}
}
