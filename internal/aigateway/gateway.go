// Package aigateway defines provider-neutral contracts for model generation.
// It deliberately does not depend on workflow, transport, persistence, or a
// vendor SDK.
package aigateway

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrProviderNotFound = errors.New("ai gateway provider not found")
	ErrProviderExists   = errors.New("ai gateway provider already registered")
	ErrProviderRequired = errors.New("ai gateway provider is required")
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Usage struct {
	InputTokens       int64 `json:"input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
	CachedInputTokens int64 `json:"cached_input_tokens"`
	ReasoningTokens   int64 `json:"reasoning_tokens"`
}

type GenerateRequest struct {
	Model          string
	Messages       []Message
	Temperature    *float64
	MaxTokens      int64
	IdempotencyKey string
}

type GenerateResponse struct {
	Provider string
	Model    string
	Content  string
	Usage    Usage
}

// Provider is a single model vendor or deployment adapter.
type Provider interface {
	Name() string
	Generate(context.Context, GenerateRequest) (GenerateResponse, error)
}

// Gateway selects a provider while keeping callers independent of vendor APIs.
type Gateway struct {
	mu              sync.RWMutex
	providers       map[string]Provider
	defaultProvider string
}

func New(defaultProvider string) (*Gateway, error) {
	if defaultProvider == "" {
		return nil, ErrProviderRequired
	}
	return &Gateway{providers: make(map[string]Provider), defaultProvider: defaultProvider}, nil
}

func (gateway *Gateway) Register(provider Provider) error {
	if provider == nil || provider.Name() == "" {
		return ErrProviderRequired
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if _, exists := gateway.providers[provider.Name()]; exists {
		return fmt.Errorf("%w: %s", ErrProviderExists, provider.Name())
	}
	gateway.providers[provider.Name()] = provider
	return nil
}

func (gateway *Gateway) Generate(ctx context.Context, request GenerateRequest) (GenerateResponse, error) {
	if gateway == nil {
		return GenerateResponse{}, ErrProviderRequired
	}
	providerName := gateway.defaultProvider
	gateway.mu.RLock()
	provider := gateway.providers[providerName]
	gateway.mu.RUnlock()
	if provider == nil {
		return GenerateResponse{}, fmt.Errorf("%w: %s", ErrProviderNotFound, providerName)
	}
	return provider.Generate(ctx, request)
}
