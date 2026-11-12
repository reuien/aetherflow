-- name: SaveResumeAttempt :one
update workflow_run_nodes
set attempts = sqlc.arg(attempts),
    started_at = sqlc.narg(started_at),
    version = version + 1,
    updated_at = now()
where run_id = sqlc.arg(run_id)
  and node_id = sqlc.arg(node_id)
  and version = sqlc.arg(expected_version)
  and status = 'RUNNING'
  and claim_owner = sqlc.arg(owner)
returning run_id, node_id, status, attempts, output, usage, error, version,
          created_at, started_at, completed_at, updated_at,
          logical_execution_generation, execution_key, claim_owner, claim_lease_until;
