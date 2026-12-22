package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/reuien/aetherflow/internal/workflowcatalog"
)

var _ workflowcatalog.VersionRepository = (*DraftRepository)(nil)

const releaseColumns = `workspace_id, workflow_id, version, draft_version, name, description, notes, definition, published_at, status, publication_key`

func scanRelease(row pgx.Row) (workflowcatalog.Release, error) {
	var r workflowcatalog.Release
	err := row.Scan(&r.WorkspaceID, &r.WorkflowID, &r.Version, &r.DraftVersion, &r.Name, &r.Description, &r.Notes, &r.Definition, &r.PublishedAt, &r.Status, &r.PublicationKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return workflowcatalog.Release{}, workflowcatalog.ErrNotFound
	}
	return r, err
}

func (repository *DraftRepository) Publish(ctx context.Context, release workflowcatalog.Release) (workflowcatalog.Release, bool, error) {
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return workflowcatalog.Release{}, false, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	// Lock the draft to serialize publications with other publications, edits and deletion.
	var revision int64
	err = tx.QueryRow(ctx, `select version from workflow_drafts where id=$1 and exists(select 1 from aetherflow_workspace where workspace_id=$2) for update`, release.WorkflowID, release.WorkspaceID).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return workflowcatalog.Release{}, false, workflowcatalog.ErrNotFound
	}
	if err != nil {
		return workflowcatalog.Release{}, false, err
	}
	old, err := scanRelease(tx.QueryRow(ctx, `select `+releaseColumns+` from workflow_versions where workspace_id=$1 and workflow_id=$2 and publication_key=$3`, release.WorkspaceID, release.WorkflowID, release.PublicationKey))
	if err == nil {
		if old.DraftVersion != release.DraftVersion || old.Notes != release.Notes {
			return workflowcatalog.Release{}, false, workflowcatalog.ErrIdempotencyConflict
		}
		return old, false, nil
	}
	if !errors.Is(err, workflowcatalog.ErrNotFound) {
		return workflowcatalog.Release{}, false, err
	}
	if revision != release.DraftVersion {
		return workflowcatalog.Release{}, false, workflowcatalog.ErrConflict
	}
	stored, err := scanRelease(tx.QueryRow(ctx, `insert into workflow_versions (`+releaseColumns+`)
 select $1,d.id,(select coalesce(max(version),0)+1 from workflow_versions where workspace_id=$1 and workflow_id=$2),d.version,d.name,d.description,$3,d.definition,$4,'published',$5
 from workflow_drafts d where d.id=$2 returning `+releaseColumns, release.WorkspaceID, release.WorkflowID, release.Notes, release.PublishedAt, release.PublicationKey))
	if err != nil {
		return workflowcatalog.Release{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return workflowcatalog.Release{}, false, err
	}
	return stored, true, nil
}

func (repository *DraftRepository) GetRelease(ctx context.Context, workspace, id string, version int64) (workflowcatalog.Release, error) {
	return scanRelease(repository.pool.QueryRow(ctx, `select `+releaseColumns+` from workflow_versions where workspace_id=$1 and workflow_id=$2 and version=$3 and exists(select 1 from aetherflow_workspace where workspace_id=$1)`, workspace, id, version))
}
func (repository *DraftRepository) ListReleases(ctx context.Context, workspace, id string, before int64, limit int) ([]workflowcatalog.Release, error) {
	if limit < 1 || limit > 101 || before < 0 {
		return nil, workflowcatalog.ErrInvalid
	}
	var exists bool
	if err := repository.pool.QueryRow(ctx, `select exists(select 1 from aetherflow_workspace where workspace_id=$1) and (exists(select 1 from workflow_drafts where id=$2) or exists(select 1 from workflow_versions where workspace_id=$1 and workflow_id=$2))`, workspace, id).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, workflowcatalog.ErrNotFound
	}
	// Do not load potentially large definitions for a summary page.
	rows, err := repository.pool.Query(ctx, `select workspace_id,workflow_id,version,draft_version,name,description,notes,null::jsonb,published_at,status,publication_key from workflow_versions where workspace_id=$1 and workflow_id=$2 and ($3::bigint=0 or version<$3) order by version desc limit $4`, workspace, id, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]workflowcatalog.Release, 0)
	for rows.Next() {
		item, err := scanRelease(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
