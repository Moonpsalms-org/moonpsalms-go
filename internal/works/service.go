package works

import "github.com/jackc/pgx/v5/pgxpool"

// Service reads public works and applies import aggregates using a caller-owned
// pool and transaction-scoped queries. It supports concurrent calls.
type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}
