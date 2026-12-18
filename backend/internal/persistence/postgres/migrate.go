package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const migrationLockID int64 = 0x414554484552464c

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate applies embedded SQL migrations exactly once under a database advisory lock.
func Migrate(ctx context.Context, pool *pgxpool.Pool) (result error) {
	if pool == nil {
		return fmt.Errorf("postgres: pool is required")
	}
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("postgres: acquire migration connection: %w", err)
	}
	// A timeout can leave lock acquisition ambiguous. Only reuse the session
	// after PostgreSQL explicitly confirms release.
	acquired := false
	defer func() {
		if acquired {
			if err := unlockMigration(ctx, connection); err == nil {
				connection.Release()
				return
			} else {
				result = errors.Join(result, err)
			}
		}
		raw := connection.Hijack()
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		result = errors.Join(result, raw.Close(closeCtx))
	}()
	if _, err := connection.Exec(ctx, "select pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("postgres: acquire migration lock: %w", err)
	}
	acquired = true

	if _, err := connection.Exec(ctx, `create table if not exists schema_migrations (
version text primary key, applied_at timestamptz not null default now())`); err != nil {
		return fmt.Errorf("postgres: initialize migration table: %w", err)
	}
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("postgres: read embedded migrations: %w", err)
	}
	sort.Slice(entries, func(left, right int) bool { return entries[left].Name() < entries[right].Name() })
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		applied, err := migrationApplied(ctx, connection, entry.Name())
		if err != nil {
			return err
		}
		if applied {
			continue
		}
		contents, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return fmt.Errorf("postgres: read migration %q: %w", entry.Name(), err)
		}
		transaction, err := connection.Begin(ctx)
		if err != nil {
			return fmt.Errorf("postgres: begin migration %q: %w", entry.Name(), err)
		}
		if err := applyMigration(ctx, transaction, entry.Name(), string(contents)); err != nil {
			return err
		}
	}
	return nil
}

func migrationApplied(ctx context.Context, connection *pgxpool.Conn, version string) (bool, error) {
	var applied bool
	if err := connection.QueryRow(ctx, "select exists(select 1 from schema_migrations where version = $1)", version).Scan(&applied); err != nil {
		return false, fmt.Errorf("postgres: inspect migration %q: %w", version, err)
	}
	return applied, nil
}

const cleanupTimeout = 2 * time.Second

func unlockMigration(parent context.Context, conn interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), cleanupTimeout)
	defer cancel()
	var released bool
	if err := conn.QueryRow(ctx, "select pg_advisory_unlock($1)", migrationLockID).Scan(&released); err != nil {
		return fmt.Errorf("postgres: unlock migration: %w", err)
	}
	if !released {
		return errors.New("postgres: migration lock was not held")
	}
	return nil
}

func applyMigration(ctx context.Context, tx pgx.Tx, version, sql string) (result error) {
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if err := tx.Rollback(cleanup); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			result = errors.Join(result, fmt.Errorf("postgres: rollback migration %q: %w", version, err))
		}
	}()
	if _, err := tx.Exec(ctx, sql); err != nil {
		return fmt.Errorf("postgres: apply migration %q: %w", version, err)
	}
	if _, err := tx.Exec(ctx, "insert into schema_migrations (version) values ($1)", version); err != nil {
		return fmt.Errorf("postgres: record migration %q: %w", version, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit migration %q: %w", version, err)
	}
	return nil
}
