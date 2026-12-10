package works

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
)

// ObjectDeleter removes objects after a confirmed hard-delete commit.
// Implementations must support concurrent calls and honor context deadlines.
type ObjectDeleter interface {
	Delete(context.Context, string) error
}

// Service reads public works and applies import aggregates using a caller-owned
// pool and transaction-scoped queries. It supports concurrent calls.
type Service struct {
	pool    *pgxpool.Pool
	objects ObjectDeleter
	logger  *slog.Logger
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, logger: slog.Default()}
}

// NewServiceWithObjectDeleter enables best-effort object cleanup after hard deletes.
// A nil deleter retains objects and logs their keys for manual cleanup.
func NewServiceWithObjectDeleter(pool *pgxpool.Pool, objects ObjectDeleter, logger *slog.Logger) *Service {
	return &Service{pool: pool, objects: objects, logger: logger}
}
