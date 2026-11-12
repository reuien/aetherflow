create table if not exists workflow_drafts (
    id text primary key,
    name text not null check (char_length(name) between 1 and 200),
    description text not null default '' check (char_length(description) <= 4000),
    definition jsonb not null check (jsonb_typeof(definition) = 'object'),
    version bigint not null default 1 check (version > 0),
    creation_key text not null unique,
    creation_fingerprint bytea not null check (octet_length(creation_fingerprint) = 32),
    created_at timestamptz not null,
    updated_at timestamptz not null
);

create index if not exists workflow_drafts_created_id_idx
    on workflow_drafts (created_at desc, id desc);
create index if not exists workflow_runs_created_id_idx
    on workflow_runs (created_at desc, id desc);
create index if not exists workflow_runs_name_created_id_idx
    on workflow_runs (workflow_name, created_at desc, id desc);
