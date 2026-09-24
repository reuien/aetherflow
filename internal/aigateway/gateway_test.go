package aigateway

import (
	"context"
	"errors"
	"testing"
)

type testProvider struct{ name string }

func (provider testProvider) Name() string { return provider.name }
func (provider testProvider) Generate(context.Context, GenerateRequest) (GenerateResponse, error) {
	return GenerateResponse{Provider: provider.name, Content: "ok"}, nil
}

func TestGatewaySelectsDefaultProvider(t *testing.T) {
	gateway, err := New("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.Register(testProvider{name: "deepseek"}); err != nil {
		t.Fatal(err)
	}
	response, err := gateway.Generate(context.Background(), GenerateRequest{Model: "deepseek-chat"})
	if err != nil || response.Provider != "deepseek" || response.Content != "ok" {
		t.Fatalf("Generate() = (%+v, %v)", response, err)
	}
}

func TestGatewayRejectsMissingProvider(t *testing.T) {
	gateway, err := New("missing")
	if err != nil {
		t.Fatal(err)
	}
	_, err = gateway.Generate(context.Background(), GenerateRequest{})
	if !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("Generate() error = %v", err)
	}
}

func TestGatewayRejectsDuplicateProvider(t *testing.T) {
	gateway, err := New("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	provider := testProvider{name: "deepseek"}
	if err := gateway.Register(provider); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(gateway.Register(provider), ErrProviderExists) {
		t.Fatalf("duplicate Register() error = %v", gateway.Register(provider))
	}
}

func TestProviderRegistryListsProvidersDeterministically(t *testing.T) {
	registry := NewProviderRegistry()
	for _, name := range []string{"openai", "deepseek", "anthropic"} {
		if err := registry.Register(testProvider{name: name}); err != nil {
			t.Fatal(err)
		}
	}
	got := registry.List()
	want := []string{"anthropic", "deepseek", "openai"}
	if len(got) != len(want) {
		t.Fatalf("List() = %#v", got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("List() = %#v, want %#v", got, want)
		}
	}
	provider, err := registry.Get("deepseek")
	if err != nil || provider.Name() != "deepseek" {
		t.Fatalf("Get() = (%v, %v)", provider, err)
	}
}
