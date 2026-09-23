-- name: ListRunNodes :many
select *
from workflow_run_nodes
where run_id = sqlc.arg(run_id)
order by node_id;

-- name: GetRunNode :one
select *
from workflow_run_nodes
where run_id = sqlc.arg(run_id) and node_id = sqlc.arg(node_id);

-- name: SaveNodeCheckpoint :one
insert into workflow_run_nodes (
    run_id, node_id, status, attempts, output, usage, error,
    version, started_at, completed_at
) select
    sqlc.arg(run_id), sqlc.arg(node_id), sqlc.arg(status), sqlc.arg(attempts),
    sqlc.narg(output), sqlc.arg(usage), sqlc.arg(error), 1,
    sqlc.narg(started_at), sqlc.narg(completed_at)
where (sqlc.arg(expected_version)::bigint = 0 and sqlc.arg(status)::text in ('RUNNING', 'CANCELLED'))
   or exists (
       select 1 from workflow_run_nodes
       where run_id = sqlc.arg(run_id) and node_id = sqlc.arg(node_id)
   )
on conflict (run_id, node_id) do update
set status = excluded.status,
    attempts = excluded.attempts,
    output = excluded.output,
    usage = excluded.usage,
    error = excluded.error,
    started_at = coalesce(excluded.started_at, workflow_run_nodes.started_at),
    completed_at = excluded.completed_at,
    version = workflow_run_nodes.version + 1,
    updated_at = now()
where workflow_run_nodes.version = sqlc.arg(expected_version)
  and (
    (workflow_run_nodes.status = 'PENDING' and excluded.status in ('RUNNING', 'CANCELLED')) or
    (workflow_run_nodes.status = 'RUNNING' and excluded.status in ('RETRYING', 'SUCCESS', 'FAILED', 'CANCELLED')) or
    (workflow_run_nodes.status = 'RETRYING' and excluded.status in ('RUNNING', 'FAILED', 'CANCELLED'))
  )
returning *;
