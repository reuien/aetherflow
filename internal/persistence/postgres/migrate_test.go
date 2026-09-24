package postgres

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestMigrateRequiresPool(t *testing.T) {
	t.Parallel()
	if err := Migrate(context.Background(), nil); err == nil {
		t.Fatal("Migrate() error = nil")
	}
}

func TestMigrateCreatesRunSchema(t *testing.T) {
	databaseURL := os.Getenv("AETHERFLOW_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("AETHERFLOW_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{
		URL: databaseURL, MaxConnections: 2,
		AcquireTimeout: 5 * time.Second, QueryTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "drop table if exists workflow_run_nodes, workflow_runs, schema_migrations cascade"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, "select count(*) from schema_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("migration count = %d, want 2", count)
	}
}
