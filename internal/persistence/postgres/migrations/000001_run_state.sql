create table if not exists schema_migrations (
    version text primary key,
    applied_at timestamptz not null default now()
);

create table workflow_runs (
    id text primary key,
    workflow_name text not null,
    idempotency_key text not null unique,
    request_fingerprint bytea not null,
    definition jsonb not null,
    input jsonb not null default '{}'::jsonb,
    status text not null check (status in ('PENDING', 'RUNNING', 'WAITING', 'SUCCESS', 'FAILED', 'CANCELLED')),
    state jsonb not null default '{}'::jsonb,
    outputs jsonb not null default '{}'::jsonb,
    usage jsonb not null default '{}'::jsonb,
    node_usage jsonb not null default '{}'::jsonb,
    error text not null default '',
    version bigint not null default 0 check (version >= 0),
    created_at timestamptz not null,
    started_at timestamptz,
    completed_at timestamptz,
    updated_at timestamptz not null default now(),
    check (completed_at is null or started_at is not null),
    check (status not in ('SUCCESS', 'FAILED', 'CANCELLED') or completed_at is not null)
);

create index workflow_runs_status_created_at_idx on workflow_runs (status, created_at);
create index workflow_runs_nonterminal_idx on workflow_runs (updated_at)
where status in ('PENDING', 'RUNNING', 'WAITING');

create table workflow_run_nodes (
    run_id text not null references workflow_runs(id) on delete cascade,
    node_id text not null,
    status text not null check (status in ('PENDING', 'READY', 'RUNNING', 'SUCCESS', 'FAILED', 'SKIPPED', 'RETRYING', 'CANCELLED')),
    attempts jsonb not null default '[]'::jsonb,
    output jsonb,
    usage jsonb not null default '{}'::jsonb,
    error text not null default '',
    version bigint not null default 0 check (version >= 0),
    created_at timestamptz not null default now(),
    started_at timestamptz,
    completed_at timestamptz,
    updated_at timestamptz not null default now(),
    primary key (run_id, node_id)
);

create index workflow_run_nodes_status_idx on workflow_run_nodes (status, updated_at);
