package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sayafx/moonpsalms-go/internal/store"
)

var (
	// ErrUnauthenticated covers invalid credentials and absent, expired or disabled sessions.
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrForbidden indicates a verified identity without the administrator role.
	ErrForbidden = errors.New("forbidden")
)

// User is the current authenticated identity, without credential material.
type User struct{ ID, Username, Role string }

// Session carries a one-time raw token for the transport adapter. Token must not
// be logged or serialized into a JSON response; it belongs in an HttpOnly Cookie.
type Session struct {
	User      User
	Token     string
	ExpiresAt time.Time
}

// Service owns its Argon2id concurrency limit and borrows a caller-owned pool.
// Construct one shared instance per process so all login computations share the limit.
type Service struct {
	pool      *pgxpool.Pool
	hashSlots chan struct{}
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, hashSlots: make(chan struct{}, 4)}
}

// UpsertAdmin creates or resets the named administrator and invalidates all of
// that user's sessions in the same transaction. Hashing happens before locking.
func (s *Service) UpsertAdmin(ctx context.Context, username, password string) error {
	username, err := ValidateAdminCredentials(username, password)
	if err != nil {
		return err
	}
	hash, err := s.hashPassword(ctx, password)
	if err != nil {
		return err
	}
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		id, err := q.UpsertAdmin(ctx, store.UpsertAdminParams{Username: username, PasswordHash: hash})
		if err != nil {
			return err
		}
		return q.DeleteUserSessions(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("upsert administrator: %w", err)
	}
	return nil
}

// Login verifies a password and creates a seven-day session for an active admin.
// Unknown names and incorrect passwords perform the same Argon2id computation.
func (s *Service) Login(ctx context.Context, username, password string) (Session, error) {
	if len(password) > 128 {
		return Session{}, ErrUnauthenticated
	}
	q := store.New(s.pool)
	user, err := q.GetLoginUser(ctx, strings.TrimSpace(username))
	missing := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !missing {
		return Session{}, fmt.Errorf("read login user: %w", err)
	}
	hash := user.PasswordHash
	if missing {
		hash = dummyPasswordHash
	}
	valid, err := s.verifyPassword(ctx, password, hash)
	if err != nil {
		return Session{}, err
	}
	if missing || !valid || !user.IsActive {
		return Session{}, ErrUnauthenticated
	}
	if user.Role != "admin" {
		return Session{}, ErrForbidden
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return Session{}, fmt.Errorf("generate session token: %w", err)
	}
	digest := sha256.Sum256(token[:])
	var result Session
	err = store.WithTx(ctx, s.pool, func(q *store.Queries) error {
		current, err := q.LockLoginUser(ctx, user.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		if current.PasswordHash != hash || !current.IsActive {
			return ErrUnauthenticated
		}
		if current.Role != "admin" {
			return ErrForbidden
		}
		if err := q.DeleteExpiredUserSessions(ctx, user.ID); err != nil {
			return err
		}
		expires, err := q.CreateSession(ctx, store.CreateSessionParams{UserID: user.ID, TokenHash: digest[:]})
		if err != nil {
			return err
		}
		result = Session{
			User:  User{ID: current.ID.String(), Username: current.Username, Role: current.Role},
			Token: base64.RawURLEncoding.EncodeToString(token[:]), ExpiresAt: expires.Time,
		}
		return nil
	})
	if err != nil {
		return Session{}, fmt.Errorf("create session: %w", err)
	}
	return result, nil
}

// Authenticate checks session expiry and the live account on every call.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (User, error) {
	digest, err := tokenHash(rawToken)
	if err != nil {
		return User{}, err
	}
	q := store.New(s.pool)
	user, err := q.GetAuthenticatedUser(ctx, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthenticated
	}
	if err != nil {
		return User{}, fmt.Errorf("authenticate session: %w", err)
	}
	if user.Role != "admin" {
		return User{}, ErrForbidden
	}
	if user.NeedsTouch {
		if err := q.TouchSession(ctx, digest); err != nil {
			return User{}, fmt.Errorf("refresh session: %w", err)
		}
	}
	return User{ID: user.ID.String(), Username: user.Username, Role: user.Role}, nil
}

// Logout removes the session identified by a canonical raw token.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	digest, err := tokenHash(rawToken)
	if err != nil {
		return err
	}
	if err := store.New(s.pool).DeleteSession(ctx, digest); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func tokenHash(raw string) ([]byte, error) {
	if len(raw) != 43 {
		return nil, ErrUnauthenticated
	}
	token, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(token) != 32 || base64.RawURLEncoding.EncodeToString(token) != raw {
		return nil, ErrUnauthenticated
	}
	digest := sha256.Sum256(token)
	return digest[:], nil
}
