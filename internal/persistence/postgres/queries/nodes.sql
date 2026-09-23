-- name: UpsertNodeSnapshot :one
insert into workflow_run_nodes (
    run_id, node_id, status, attempts, output, usage, error,
    version, started_at, completed_at
) values (
    sqlc.arg(run_id), sqlc.arg(node_id), sqlc.arg(status), sqlc.arg(attempts),
    sqlc.narg(output), sqlc.arg(usage), sqlc.arg(error), 0,
    sqlc.narg(started_at), sqlc.narg(completed_at)
)
on conflict (run_id, node_id) do update
set status = excluded.status,
    attempts = excluded.attempts,
    output = excluded.output,
    usage = excluded.usage,
    error = excluded.error,
    started_at = excluded.started_at,
    completed_at = excluded.completed_at,
    version = workflow_run_nodes.version + 1,
    updated_at = now()
where workflow_run_nodes.version = sqlc.arg(expected_version)
returning *;

-- name: ListRunNodes :many
select *
from workflow_run_nodes
where run_id = sqlc.arg(run_id)
order by node_id;
