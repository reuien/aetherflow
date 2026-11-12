package postgres

import (
	"context"
	"testing"
	"time"
)

func TestOpenRejectsIncompleteConfig(t *testing.T) {
	t.Parallel()
	_, err := Open(context.Background(), PoolConfig{URL: "postgres://localhost/database"})
	if err == nil {
		t.Fatal("Open() error = nil")
	}
}

func TestOpenRejectsNilContext(t *testing.T) {
	t.Parallel()
	_, err := Open(nil, PoolConfig{
		URL: "postgres://localhost/database", MaxConnections: 1,
		AcquireTimeout: time.Second, QueryTimeout: time.Second,
	})
	if err == nil {
		t.Fatal("Open() error = nil")
	}
}
