package works

import "github.com/jackc/pgx/v5/pgxpool"

// Service applies import aggregates using a caller-owned pool and transaction-scoped queries.
type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}
