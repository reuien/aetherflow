package workflowcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/workflow"
)

// Release is an immutable publication, independent of the draft revision counter.
type Release struct {
	WorkspaceID    string          `json:"workspace_id"`
	WorkflowID     string          `json:"workflow_id"`
	Version        int64           `json:"version"`
	DraftVersion   int64           `json:"draft_version"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Notes          string          `json:"notes"`
	Definition     json.RawMessage `json:"definition,omitempty"`
	PublishedAt    time.Time       `json:"published_at"`
	Status         string          `json:"status"`
	PublicationKey string          `json:"-"`
}

type VersionRepository interface {
	Publish(context.Context, Release) (Release, bool, error)
	GetRelease(context.Context, string, string, int64) (Release, error)
	ListReleases(context.Context, string, string, int64, int) ([]Release, error)
}

type ReleasePage struct {
	Items      []Release `json:"items"`
	NextBefore int64     `json:"next_before,omitempty"`
}

func (service *Service) Workspace() string { return service.workspace }

func (service *Service) versions() (VersionRepository, error) {
	repository, ok := service.repository.(VersionRepository)
	if !ok {
		return nil, ErrPersistence
	}
	return repository, nil
}

func (service *Service) Publish(ctx context.Context, id string, revision int64, notes, key string) (Release, bool, error) {
	if revision < 1 || len(notes) > 4000 || !utf8.ValidString(notes) || strings.TrimSpace(key) == "" || len(key) > 256 || !utf8.ValidString(key) {
		return Release{}, false, ErrInvalid
	}
	repository, err := service.versions()
	if err != nil {
		return Release{}, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	// Repositories resolve the idempotency key before checking the current revision.
	// Validation still uses the requested draft revision for new publications.
	draft, err := service.repository.Get(ctx, id)
	if err != nil {
		return Release{}, false, storageError(err)
	}
	if draft.Version == revision {
		definition, err := workflow.Parse(draft.Definition, workflow.FormatJSON)
		if err != nil {
			return Release{}, false, errors.Join(ErrInvalid, err)
		}
		if _, err := dag.Compile(definition); err != nil {
			return Release{}, false, errors.Join(ErrInvalid, err)
		}
		if !referenceOnlyCredentials(definition) {
			return Release{}, false, ErrInvalid
		}
	}
	release := Release{WorkspaceID: service.workspace, WorkflowID: id, DraftVersion: revision, Name: draft.Name, Description: draft.Description, Notes: notes, Definition: draft.Definition, PublishedAt: time.Now().UTC().Truncate(time.Microsecond), Status: "published", PublicationKey: key}
	stored, created, err := repository.Publish(ctx, release)
	return stored, created, storageError(err)
}

func (service *Service) GetRelease(ctx context.Context, id string, version int64) (Release, error) {
	if version < 1 {
		return Release{}, ErrInvalid
	}
	repository, err := service.versions()
	if err != nil {
		return Release{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	result, err := repository.GetRelease(ctx, service.workspace, id, version)
	return result, storageError(err)
}

func (service *Service) ListReleases(ctx context.Context, id string, before int64, limit int) (ReleasePage, error) {
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 100 || before < 0 {
		return ReleasePage{}, ErrInvalid
	}
	repository, err := service.versions()
	if err != nil {
		return ReleasePage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, service.timeout)
	defer cancel()
	items, err := repository.ListReleases(ctx, service.workspace, id, before, limit+1)
	if err != nil {
		return ReleasePage{}, storageError(err)
	}
	page := ReleasePage{Items: items}
	if page.Items == nil {
		page.Items = []Release{}
	}
	if len(items) > limit {
		page.Items = items[:limit]
		page.NextBefore = page.Items[limit-1].Version
	}
	return page, nil
}

func (service *Service) Restore(ctx context.Context, id string, version, revision int64) (Draft, error) {
	release, err := service.GetRelease(ctx, id, version)
	if err != nil {
		return Draft{}, err
	}
	return service.Update(ctx, id, Input{Name: release.Name, Description: release.Description, Definition: release.Definition}, revision)
}

// Do not copy inline authentication material into a permanent publication.
// Literal authentication fields must be migrated to credential_id by the caller.
var credentialFieldNormalizer = strings.NewReplacer("-", "", "_", "", " ", "")
var runtimeCredentialReference = regexp.MustCompile(`^\{\{\s*(input|workflow|dependencies)\.[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*\s*\}\}$`)

func credentialField(key string) bool {
	switch strings.ToLower(credentialFieldNormalizer.Replace(key)) {
	case "authorization", "proxyauthorization", "apikey", "xapikey", "token", "accesstoken", "refreshtoken", "secret", "clientsecret", "password", "cookie", "setcookie":
		return true
	}
	return false
}

func referenceOnlyCredentials(definition workflow.Definition) bool {
	var safe func(any) bool
	safe = func(value any) bool {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if credentialField(key) {
					text, ok := child.(string)
					if !ok || !runtimeCredentialReference.MatchString(text) {
						return false
					}
				}
				if !safe(child) {
					return false
				}
			}
		case []any:
			for _, child := range value {
				if !safe(child) {
					return false
				}
			}
		}
		return true
	}
	for _, node := range definition.Nodes {
		for key, value := range node.Headers {
			if credentialField(key) && !runtimeCredentialReference.MatchString(value) {
				return false
			}
		}
		if !safe(node.Body) {
			return false
		}
		if node.URL != "" {
			parsed, err := url.Parse(node.URL)
			if err != nil || parsed.User != nil {
				return false
			}
			query, err := url.ParseQuery(parsed.RawQuery)
			if err != nil {
				return false
			}
			for key, values := range query {
				if credentialField(key) {
					for _, value := range values {
						if !runtimeCredentialReference.MatchString(value) {
							return false
						}
					}
				}
			}
		}
	}
	return true
}
