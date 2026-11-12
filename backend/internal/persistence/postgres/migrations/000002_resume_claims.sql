alter table workflow_runs
    add column if not exists resume_generation bigint not null default 0,
    add column if not exists resume_owner text,
    add column if not exists resume_lease_until timestamptz;

alter table workflow_run_nodes
    add column if not exists logical_execution_generation bigint not null default 0,
    add column if not exists execution_key text,
    add column if not exists claim_owner text,
    add column if not exists claim_lease_until timestamptz;

create index if not exists workflow_runs_resume_lease_idx on workflow_runs (resume_lease_until) where resume_owner is not null;
create index if not exists workflow_run_nodes_claim_lease_idx on workflow_run_nodes (claim_lease_until) where claim_owner is not null;
