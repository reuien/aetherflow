package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
)

// BindWorkspace runs before any repository is made available, including recovery.
func BindWorkspace(ctx context.Context, pool *pgxpool.Pool, id string) error {
	if _, err := pool.Exec(ctx, `insert into aetherflow_workspace(workspace_id) values($1) on conflict(singleton) do nothing`, id); err != nil {
		return errors.New("cannot initialize database workspace")
	}
	var current string
	if err := pool.QueryRow(ctx, `select workspace_id from aetherflow_workspace where singleton`).Scan(&current); err != nil || current != id {
		return errors.New("database workspace mismatch")
	}
	return nil
}
