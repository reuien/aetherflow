alter table workflow_run_nodes
    add column quota_not_before timestamptz,
    add column quota_deadline timestamptz,
    add constraint workflow_run_nodes_quota_window_check check (
        (quota_not_before is null and quota_deadline is null) or
        (quota_not_before is not null and quota_deadline is not null and quota_not_before <= quota_deadline
         and status in ('READY', 'RETRYING', 'RUNNING'))
    );
