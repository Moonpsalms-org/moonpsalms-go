package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory  = 64 * 1024
	argonTime    = 3
	argonThreads = 1
	argonKeyLen  = 32
	argonPrefix  = "$argon2id$v=19$m=65536,t=3,p=1$"
	// This nonsecret PHC hash is precomputed from fixed dummy credentials.
	dummyPasswordHash = "$argon2id$v=19$m=65536,t=3,p=1$bW9vbnBzYWxtcy1kdW1teQ$cqxLTkOFf0xIewbscawOfD80FWWE2cGTh/RBF/Kgkn4"
)

// ValidationError describes invalid administrator initialization input without
// retaining the supplied username or password.
type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// ValidateAdminCredentials validates initialization input and returns a trimmed
// username. Passwords are measured in bytes and are never trimmed.
func ValidateAdminCredentials(username, password string) (string, error) {
	username = strings.TrimSpace(username)
	if !utf8.ValidString(username) || utf8.RuneCountInString(username) < 1 || utf8.RuneCountInString(username) > 64 {
		return "", &ValidationError{Field: "username", Message: "must contain 1 to 64 characters"}
	}
	for _, ch := range username {
		if unicode.IsSpace(ch) || unicode.IsControl(ch) {
			return "", &ValidationError{Field: "username", Message: "must not contain whitespace or control characters"}
		}
	}
	if len(password) < 12 || len(password) > 128 {
		return "", &ValidationError{Field: "password", Message: "must contain 12 to 128 bytes"}
	}
	return username, nil
}

func (s *Service) derive(ctx context.Context, password string, salt []byte) ([]byte, error) {
	select {
	case s.hashSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-s.hashSlots }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Service) hashPassword(ctx context.Context, password string) (string, error) {
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key, err := s.derive(ctx, password, salt[:])
	if err != nil {
		return "", err
	}
	return argonPrefix + base64.RawStdEncoding.EncodeToString(salt[:]) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

func (s *Service) verifyPassword(ctx context.Context, password, encoded string) (bool, error) {
	// Only the bounded parameters emitted by this service are accepted. This also
	// prevents corrupt stored parameters from requesting unbounded memory or work.
	if !strings.HasPrefix(encoded, argonPrefix) {
		return false, errors.New("unsupported password hash parameters")
	}
	parts := strings.Split(strings.TrimPrefix(encoded, argonPrefix), "$")
	if len(parts) != 2 {
		return false, errors.New("invalid password hash encoding")
	}
	salt, saltErr := base64.RawStdEncoding.Strict().DecodeString(parts[0])
	want, hashErr := base64.RawStdEncoding.Strict().DecodeString(parts[1])
	if saltErr != nil || hashErr != nil || len(salt) != 16 || len(want) != argonKeyLen {
		return false, errors.New("invalid password hash encoding")
	}
	key, err := s.derive(ctx, password, salt)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(key, want) == 1, nil
}
