create table if not exists workflow_versions (
    workspace_id text not null,
    workflow_id text not null,
    version bigint not null check (version > 0),
    draft_version bigint not null check (draft_version > 0),
    name text not null,
    description text not null default '',
    notes text not null default '' check (char_length(notes) <= 4000),
    definition jsonb not null check (jsonb_typeof(definition) = 'object'),
    published_at timestamptz not null,
    status text not null check (status = 'published'),
    publication_key text not null,
    primary key (workspace_id, workflow_id, version),
    unique (workspace_id, workflow_id, publication_key)
);

create or replace function reject_workflow_version_mutation() returns trigger language plpgsql as $$
begin
    raise exception 'published workflow versions are immutable' using errcode = '23514';
end;
$$;
drop trigger if exists workflow_versions_immutable on workflow_versions;
create trigger workflow_versions_immutable before update or delete on workflow_versions
    for each row execute function reject_workflow_version_mutation();

alter table workflow_runs add column workflow_source jsonb not null default '{"mode":"draft"}'::jsonb
    check (jsonb_typeof(workflow_source) = 'object' and workflow_source->>'mode' is not null and workflow_source->>'mode' in ('draft', 'published'));
