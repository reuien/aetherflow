-- name: CreateDraft :one
insert into workflow_drafts (
    id, name, description, definition, version, creation_key, creation_fingerprint, created_at, updated_at
) values (
    sqlc.arg(id), sqlc.arg(name), sqlc.arg(description), sqlc.arg(definition),
    1, sqlc.arg(creation_key), sqlc.arg(creation_fingerprint), sqlc.arg(created_at), sqlc.arg(updated_at)
)
on conflict (creation_key) do nothing
returning *;

-- name: GetDraft :one
select * from workflow_drafts where id = sqlc.arg(id);

-- name: GetDraftByKey :one
select * from workflow_drafts where creation_key = sqlc.arg(creation_key);

-- name: UpdateDraft :one
update workflow_drafts
set name = sqlc.arg(name),
    description = sqlc.arg(description),
    definition = sqlc.arg(definition),
    version = version + 1,
    updated_at = sqlc.arg(updated_at)
where id = sqlc.arg(id) and version = sqlc.arg(expected_version)
returning *;

-- name: DeleteDraft :one
delete from workflow_drafts
where id = sqlc.arg(id) and version = sqlc.arg(expected_version)
returning id;

-- name: ListDrafts :many
select id, name, description, version, created_at, updated_at
from workflow_drafts
where sqlc.narg(before_time)::timestamptz is null
   or (created_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.arg(before_id)::text)
order by created_at desc, id desc
limit sqlc.arg(page_limit)::int;

-- name: ListRunHistory :many
select id, workflow_name, status, usage, created_at, started_at, completed_at, workflow_source
from workflow_runs
where (sqlc.arg(status_filter)::text = '' or status = sqlc.arg(status_filter))
  and (sqlc.arg(workflow_filter)::text = '' or workflow_name = sqlc.arg(workflow_filter))
  and (sqlc.narg(before_time)::timestamptz is null
    or (created_at, id) < (sqlc.narg(before_time)::timestamptz, sqlc.arg(before_id)::text))
order by created_at desc, id desc
limit sqlc.arg(page_limit)::int;
