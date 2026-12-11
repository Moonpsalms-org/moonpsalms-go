package works

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	base36Space  = uint64(2_821_109_907_456)
	slugLimit    = (math.MaxUint64 / base36Space) * base36Space
	slugAttempts = 8
)

// sampleSlug rejects the incomplete tail of the uint64 space to avoid modulo bias.
func sampleSlug(v uint64) (string, bool) {
	if v >= slugLimit {
		return "", false
	}
	value := strconv.FormatUint(v%base36Space, 36)
	return strings.Repeat("0", 8-len(value)) + value, true
}

func randomSlug() (string, error) { return readSlug(rand.Reader) }

func readSlug(source io.Reader) (string, error) {
	var bytes [8]byte
	for {
		if _, err := io.ReadFull(source, bytes[:]); err != nil {
			return "", err
		}
		if slug, ok := sampleSlug(binary.BigEndian.Uint64(bytes[:])); ok {
			return slug, nil
		}
	}
}

// importSlug derives a title-independent candidate from the stable UUID identity.
// attempt selects a new candidate after an INSERT collision; sub resamples the tail.
func importSlug(workKey [16]byte, attempt uint32) string {
	const domain = "moonpsalms:work-slug:v1\x00"
	var input [len(domain) + 16 + 8]byte
	copy(input[:], domain)
	copy(input[len(domain):], workKey[:])
	binary.BigEndian.PutUint32(input[len(domain)+16:], attempt)
	for sub := uint32(0); ; sub++ {
		binary.BigEndian.PutUint32(input[len(domain)+20:], sub)
		hash := sha256.Sum256(input[:])
		if slug, ok := sampleSlug(binary.BigEndian.Uint64(hash[:8])); ok {
			return slug
		}
	}
}

// Only an initial work INSERT may mark a collision for transaction-level retry.
type slugCollisionError struct{ error }

func (e *slugCollisionError) Unwrap() error { return e.error }

func markSlugCollision(err error) error {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) && postgres.Code == "23505" && postgres.ConstraintName == "works_slug_key" {
		return &slugCollisionError{err}
	}
	return err
}
