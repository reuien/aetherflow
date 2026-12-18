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
where (sqlc.arg(resume_owner)::text = '' or exists (
    select 1 from workflow_runs where id = sqlc.arg(run_id)
      and resume_owner = sqlc.arg(resume_owner) and resume_lease_until > now()
)) and ((sqlc.arg(expected_version)::bigint = 0 and sqlc.arg(status)::text in ('RUNNING', 'CANCELLED', 'SKIPPED'))
   or exists (
       select 1 from workflow_run_nodes
       where run_id = sqlc.arg(run_id) and node_id = sqlc.arg(node_id)
   ))
on conflict (run_id, node_id) do update
set status = excluded.status,
    attempts = excluded.attempts,
    output = excluded.output,
    usage = excluded.usage,
    error = excluded.error,
    started_at = coalesce(excluded.started_at, workflow_run_nodes.started_at),
    completed_at = excluded.completed_at,
    quota_not_before = null,
    quota_deadline = null,
    version = workflow_run_nodes.version + 1,
    updated_at = now()
where workflow_run_nodes.version = sqlc.arg(expected_version)
  and (
    (workflow_run_nodes.status in ('PENDING', 'READY') and excluded.status in ('RUNNING', 'CANCELLED', 'SKIPPED'))
    or (workflow_run_nodes.quota_deadline is not null and excluded.status = 'FAILED') or
    (workflow_run_nodes.status = 'RUNNING' and excluded.status in ('RETRYING', 'SUCCESS', 'FAILED', 'CANCELLED')) or
    (workflow_run_nodes.status = 'RETRYING' and excluded.status in ('RUNNING', 'FAILED', 'CANCELLED'))
  )
returning *;

-- name: SaveQuotaDeferral :one
insert into workflow_run_nodes (
    run_id, node_id, status, version, quota_not_before, quota_deadline
)
select sqlc.arg(run_id), sqlc.arg(node_id), 'READY', 1, sqlc.arg(quota_not_before), sqlc.arg(quota_deadline)
where exists (
    select 1 from workflow_runs
    where id = sqlc.arg(run_id) and status = 'RUNNING'
      and (sqlc.arg(resume_owner)::text = '' or
        (resume_owner = sqlc.arg(resume_owner) and resume_lease_until > now()))
) and (sqlc.arg(expected_version)::bigint = 0 or exists (
    select 1 from workflow_run_nodes
    where run_id = sqlc.arg(run_id) and node_id = sqlc.arg(node_id)
))
on conflict (run_id, node_id) do update
set quota_not_before = excluded.quota_not_before,
    quota_deadline = excluded.quota_deadline,
    version = workflow_run_nodes.version + 1,
    updated_at = now()
where workflow_run_nodes.version = sqlc.arg(expected_version)
  and (workflow_run_nodes.status in ('READY', 'RETRYING')
    or (workflow_run_nodes.status = 'RUNNING' and sqlc.arg(resume_owner) <> ''))
  and (workflow_run_nodes.quota_deadline is null
    or workflow_run_nodes.quota_deadline = excluded.quota_deadline)
returning *;
