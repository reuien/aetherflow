package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PoolConfig struct {
	URL            string
	MaxConnections int32
	AcquireTimeout time.Duration
	QueryTimeout   time.Duration
}

// Open creates a bounded PostgreSQL pool and verifies the database is reachable.
func Open(ctx context.Context, config PoolConfig) (*pgxpool.Pool, error) {
	if ctx == nil {
		return nil, errors.New("postgres: context is required")
	}
	if config.URL == "" || config.MaxConnections <= 0 || config.AcquireTimeout <= 0 || config.QueryTimeout <= 0 {
		return nil, errors.New("postgres: URL, connection limit, and timeouts are required")
	}
	poolConfig, err := pgxpool.ParseConfig(config.URL)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse connection URL: %w", err)
	}
	poolConfig.MaxConns = config.MaxConnections
	poolConfig.MinConns = 0
	poolConfig.MaxConnIdleTime = 5 * time.Minute
	poolConfig.MaxConnLifetime = 30 * time.Minute
	poolConfig.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(config.QueryTimeout.Milliseconds(), 10)
	poolConfig.ConnConfig.RuntimeParams["lock_timeout"] = strconv.FormatInt(config.QueryTimeout.Milliseconds(), 10)

	connectContext, cancel := context.WithTimeout(ctx, config.AcquireTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(connectContext, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("postgres: create pool: %w", err)
	}
	if err := pool.Ping(connectContext); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	return pool, nil
}
