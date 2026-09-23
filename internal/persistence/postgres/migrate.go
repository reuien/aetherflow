package postgres

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
)

const migrationLockID int64 = 0x414554484552464c

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate applies embedded SQL migrations exactly once under a database advisory lock.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("postgres: pool is required")
	}
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("postgres: acquire migration connection: %w", err)
	}
	defer connection.Release()
	if _, err := connection.Exec(ctx, "select pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("postgres: acquire migration lock: %w", err)
	}
	defer func() { _, _ = connection.Exec(context.Background(), "select pg_advisory_unlock($1)", migrationLockID) }()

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
		if _, err := transaction.Exec(ctx, string(contents)); err != nil {
			_ = transaction.Rollback(ctx)
			return fmt.Errorf("postgres: apply migration %q: %w", entry.Name(), err)
		}
		if _, err := transaction.Exec(ctx, "insert into schema_migrations (version) values ($1)", entry.Name()); err != nil {
			_ = transaction.Rollback(ctx)
			return fmt.Errorf("postgres: record migration %q: %w", entry.Name(), err)
		}
		if err := transaction.Commit(ctx); err != nil {
			return fmt.Errorf("postgres: commit migration %q: %w", entry.Name(), err)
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
