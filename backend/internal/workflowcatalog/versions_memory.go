package workflowcatalog

import "context"

func (repository *MemoryRepository) Publish(ctx context.Context, release Release) (Release, bool, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Release{}, false, err
	}
	if release.WorkspaceID != repository.workspace {
		return Release{}, false, ErrNotFound
	}
	key := release.WorkspaceID + ":" + release.WorkflowID
	for _, old := range repository.releases[key] {
		if old.PublicationKey == release.PublicationKey {
			if old.DraftVersion != release.DraftVersion || old.Notes != release.Notes {
				return Release{}, false, ErrIdempotencyConflict
			}
			return cloneRelease(old), false, nil
		}
	}
	draft, ok := repository.drafts[release.WorkflowID]
	if !ok {
		return Release{}, false, ErrNotFound
	}
	if draft.Version != release.DraftVersion {
		return Release{}, false, ErrConflict
	}
	count := 0
	for _, items := range repository.releases {
		count += len(items)
	}
	if count >= repository.limit {
		return Release{}, false, ErrCapacity
	}
	release.Version = int64(len(repository.releases[key])) + 1
	release.Name = draft.Name
	release.Description = draft.Description
	release.Definition = append([]byte(nil), draft.Definition...)
	repository.releases[key] = append(repository.releases[key], cloneRelease(release))
	return cloneRelease(release), true, nil
}
func (repository *MemoryRepository) GetRelease(ctx context.Context, workspace, id string, version int64) (Release, error) {
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return Release{}, err
	}
	if workspace != repository.workspace {
		return Release{}, ErrNotFound
	}
	for _, release := range repository.releases[workspace+":"+id] {
		if release.Version == version {
			return cloneRelease(release), nil
		}
	}
	return Release{}, ErrNotFound
}
func (repository *MemoryRepository) ListReleases(ctx context.Context, workspace, id string, before int64, limit int) ([]Release, error) {
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if workspace != repository.workspace {
		return nil, ErrNotFound
	}
	if limit < 1 || limit > 101 || before < 0 {
		return nil, ErrInvalid
	}
	releases := repository.releases[workspace+":"+id]
	if _, ok := repository.drafts[id]; !ok && len(releases) == 0 {
		return nil, ErrNotFound
	}
	items := make([]Release, 0)
	for i := len(releases) - 1; i >= 0 && len(items) < limit; i-- {
		if before == 0 || releases[i].Version < before {
			item := cloneRelease(releases[i])
			item.Definition = nil
			items = append(items, item)
		}
	}
	return items, nil
}
func cloneRelease(release Release) Release {
	release.Definition = append([]byte(nil), release.Definition...)
	return release
}
