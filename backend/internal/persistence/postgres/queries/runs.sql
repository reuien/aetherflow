-- name: CreateRun :one
insert into workflow_runs (
    id, workflow_name, idempotency_key, request_fingerprint,
    definition, input, status, state, outputs, usage, node_usage,
    error, version, created_at, started_at, completed_at, workflow_source
) values (
    sqlc.arg(id), sqlc.arg(workflow_name), sqlc.arg(idempotency_key), sqlc.arg(request_fingerprint),
    sqlc.arg(definition), sqlc.arg(input), sqlc.arg(status), sqlc.arg(state), sqlc.arg(outputs),
    sqlc.arg(usage), sqlc.arg(node_usage), sqlc.arg(error), 0, sqlc.arg(created_at),
    sqlc.narg(started_at), sqlc.narg(completed_at), sqlc.arg(workflow_source)
)
on conflict (idempotency_key) do nothing
returning *;

-- name: GetRun :one
select * from workflow_runs where id = sqlc.arg(id);

-- name: GetRunByIdempotencyKey :one
select * from workflow_runs where idempotency_key = sqlc.arg(idempotency_key);

-- name: UpdateRunState :one
update workflow_runs
set status = sqlc.arg(new_status),
    state = sqlc.arg(state),
    outputs = sqlc.arg(outputs),
    usage = sqlc.arg(usage),
    node_usage = sqlc.arg(node_usage),
    error = sqlc.arg(error),
    started_at = sqlc.narg(started_at),
    completed_at = sqlc.narg(completed_at),
    version = version + 1,
    updated_at = now()
where id = sqlc.arg(id)
  and version = sqlc.arg(expected_version)
  and (
    (status = 'PENDING' and sqlc.arg(new_status)::text in ('RUNNING', 'CANCELLED')) or
    (status = 'RUNNING' and sqlc.arg(new_status)::text in ('WAITING', 'SUCCESS', 'FAILED', 'CANCELLED')) or
    (status = 'WAITING' and sqlc.arg(new_status)::text in ('RUNNING', 'FAILED', 'CANCELLED'))
	or (status = 'FAILED' and sqlc.arg(new_status)::text in ('RUNNING', 'CANCELLED'))
  )
returning *;

-- name: ListRecoverableRuns :many
select *
from workflow_runs
where status in ('PENDING', 'RUNNING', 'WAITING')
order by created_at, id
limit sqlc.arg(result_limit);
