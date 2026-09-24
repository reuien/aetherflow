package executor

import (
	"context"
	"errors"
	"fmt"

	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/workflow"
)

// GatewayExecutor adapts the provider-neutral AI Gateway to the workflow
// Executor contract used by the Scheduler.
type GatewayExecutor struct {
	gateway *aigateway.Gateway
}

func NewGatewayExecutor(gateway *aigateway.Gateway) (*GatewayExecutor, error) {
	if gateway == nil {
		return nil, errors.New("executor: AI Gateway is required")
	}
	return &GatewayExecutor{gateway: gateway}, nil
}

func (executor *GatewayExecutor) Execute(ctx context.Context, request Request) (Result, error) {
	if request.Node.Type != workflow.NodeTypeLLM {
		return Result{}, fmt.Errorf("executor: AI Gateway cannot execute node type %q", request.Node.Type)
	}
	prompt, err := buildPrompt(request)
	if err != nil {
		return Result{}, err
	}
	messages := make([]aigateway.Message, 0, 2)
	if request.Node.SystemPrompt != "" {
		messages = append(messages, aigateway.Message{Role: "system", Content: request.Node.SystemPrompt})
	}
	messages = append(messages, aigateway.Message{Role: "user", Content: prompt})
	response, err := executor.gateway.Generate(ctx, aigateway.GenerateRequest{
		Model: request.Node.Model, Messages: messages, IdempotencyKey: request.IdempotencyKey,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Output: response.Content, Usage: Usage{
		InputTokens: response.Usage.InputTokens, OutputTokens: response.Usage.OutputTokens,
		CachedInputTokens: response.Usage.CachedInputTokens, ReasoningTokens: response.Usage.ReasoningTokens,
	}}, nil
}
