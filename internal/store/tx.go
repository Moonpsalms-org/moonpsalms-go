package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WithTx commits fn's queries atomically on success and rolls back on error or panic.
// The callback must not retain the transaction-bound Queries after it returns.
func WithTx(ctx context.Context, pool *pgxpool.Pool, fn func(*Queries) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return fn(New(pool).WithTx(tx)) })
}
