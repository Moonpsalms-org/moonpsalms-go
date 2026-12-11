package works

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestSlugSampling(t *testing.T) {
	for _, tt := range []struct {
		name     string
		value    uint64
		want     string
		accepted bool
	}{
		{"zero", 0, "00000000", true},
		{"padding", 35, "0000000z", true},
		{"rollover", 36, "00000010", true},
		{"last code", base36Space - 1, "zzzzzzzz", true},
		{"next cycle", base36Space, "00000000", true},
		{"last accepted", slugLimit - 1, "zzzzzzzz", true},
		{"tail boundary", slugLimit, "", false},
		{"maximum", math.MaxUint64, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := sampleSlug(tt.value); got != tt.want || ok != tt.accepted {
				t.Fatalf("sample: got %q accepted=%t, want %q accepted=%t", got, ok, tt.want, tt.accepted)
			}
		})
	}
	var input [16]byte
	binary.BigEndian.PutUint64(input[:8], slugLimit)
	binary.BigEndian.PutUint64(input[8:], 36)
	if got, err := readSlug(bytes.NewReader(input[:])); err != nil || got != "00000010" {
		t.Fatalf("resample: got %q err=%v, want 00000010", got, err)
	}
	if _, err := readSlug(bytes.NewReader(input[:8])); !errors.Is(err, io.EOF) {
		t.Fatalf("exhausted reader: got %v, want EOF", err)
	}
	pattern := regexp.MustCompile(`^[0-9a-z]{8}$`)
	for range 32 {
		if got, err := randomSlug(); err != nil || !pattern.MatchString(got) {
			t.Fatalf("random slug: got %q err=%v", got, err)
		}
	}
}

func TestImportSlugStableCandidates(t *testing.T) {
	var key pgtype.UUID
	if err := key.Scan("4f7514f1-b850-45b6-a76c-0ed3e4bd8084"); err != nil {
		t.Fatal(err)
	}
	for attempt, want := range []string{"tqqhqwp8", "a8h6mj9l", "gp5bl4h3"} {
		for range 2 {
			if got := importSlug(key.Bytes, uint32(attempt)); got != want {
				t.Fatalf("attempt %d: got %q, want %q", attempt, got, want)
			}
		}
	}
}

func TestSlugCollisionClassification(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"slug", &pgconn.PgError{Code: "23505", ConstraintName: "works_slug_key"}, true},
		{"wrapped", fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505", ConstraintName: "works_slug_key"}), true},
		{"other identity", &pgconn.PgError{Code: "23505", ConstraintName: "external_source_refs_work_identity_uq"}, false},
		{"other code", &pgconn.PgError{Code: "23503", ConstraintName: "works_slug_key"}, false},
		{"canceled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, false},
		{"connection", io.ErrUnexpectedEOF, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := markSlugCollision(tt.err)
			var collision *slugCollisionError
			if got := errors.As(err, &collision); got != tt.want || !errors.Is(err, tt.err) {
				t.Fatalf("classification: got retry=%t err=%v, want retry=%t and original cause", got, err, tt.want)
			}
		})
	}
}
