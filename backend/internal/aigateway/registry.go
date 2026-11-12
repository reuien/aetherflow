package aigateway

import (
	"fmt"
	"sort"
	"sync"
)

// ProviderRegistry owns provider lifecycle and lookup. Routing policy belongs
// to Gateway and is intentionally not part of this registry.
type ProviderRegistry interface {
	Register(Provider) error
	Get(string) (Provider, error)
	List() []string
}

type registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

func NewProviderRegistry() ProviderRegistry {
	return &registry{providers: make(map[string]Provider)}
}

func (registry *registry) Register(provider Provider) error {
	if provider == nil || provider.Name() == "" {
		return ErrProviderRequired
	}
	name := provider.Name()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.providers[name]; exists {
		return fmt.Errorf("%w: %s", ErrProviderExists, name)
	}
	registry.providers[name] = provider
	return nil
}

func (registry *registry) Get(name string) (Provider, error) {
	if name == "" {
		return nil, ErrProviderRequired
	}
	registry.mu.RLock()
	provider := registry.providers[name]
	registry.mu.RUnlock()
	if provider == nil {
		return nil, fmt.Errorf("%w: %s", ErrProviderNotFound, name)
	}
	return provider, nil
}

func (registry *registry) List() []string {
	registry.mu.RLock()
	names := make([]string, 0, len(registry.providers))
	for name := range registry.providers {
		names = append(names, name)
	}
	registry.mu.RUnlock()
	sort.Strings(names)
	return names
}
