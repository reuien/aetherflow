create table if not exists aetherflow_workspace (
 singleton boolean primary key default true check (singleton),
 workspace_id text not null
);
