package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool returns a connected pool whose initial liveness check is bounded by five seconds.
// The caller owns the pool and must close it; connection errors omit credentials.
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	return newPool(ctx, databaseURL, 5*time.Second)
}

func newPool(ctx context.Context, databaseURL string, pingTimeout time.Duration) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL")
	}
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, poolFailure("initialize database pool", err, cfg.ConnConfig.Password)
	}
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err = pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, poolFailure("connect database", err, cfg.ConnConfig.Password)
	}
	return pool, nil
}

// poolError keeps connection causes inspectable without printing credentials.
type poolError struct {
	message string
	cause   error
}

func (e *poolError) Error() string { return e.message }
func (e *poolError) Unwrap() error { return e.cause }

func poolFailure(operation string, err error, password string) error {
	var connection *pgconn.ConnectError
	if errors.As(err, &connection) {
		err = connection.Unwrap()
	}
	message := operation + ": " + err.Error()
	if password != "" {
		message = strings.ReplaceAll(message, password, "[redacted]")
	}
	return &poolError{message: message, cause: err}
}
