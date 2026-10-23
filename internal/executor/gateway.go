package executor

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	generation := aigateway.GenerateRequest{
		Model: request.Node.Model, Messages: messages, IdempotencyKey: request.IdempotencyKey,
	}
	var response aigateway.GenerateResponse
	if request.OnDelta != nil {
		response, err = executor.generateStream(ctx, generation, request.OnDelta)
	} else {
		response, err = executor.gateway.Generate(ctx, generation)
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Output: response.Content, Usage: Usage{
		InputTokens: response.Usage.InputTokens, OutputTokens: response.Usage.OutputTokens,
		CachedInputTokens: response.Usage.CachedInputTokens, ReasoningTokens: response.Usage.ReasoningTokens,
	}}, nil
}

func (executor *GatewayExecutor) generateStream(ctx context.Context, request aigateway.GenerateRequest, emit func(string)) (aigateway.GenerateResponse, error) {
	stream, err := executor.gateway.Stream(ctx, request)
	if errors.Is(err, aigateway.ErrStreamingUnsupported) {
		return executor.gateway.Generate(ctx, request)
	}
	if err != nil {
		return aigateway.GenerateResponse{}, err
	}
	defer stream.Close()
	var output strings.Builder
	var response aigateway.GenerateResponse
	for {
		if err := ctx.Err(); err != nil {
			return aigateway.GenerateResponse{}, err
		}
		chunk, err := stream.Recv(ctx)
		if err != nil {
			return aigateway.GenerateResponse{}, err
		}
		if output.Len()+len(chunk.Delta) > 4*1024*1024 {
			return aigateway.GenerateResponse{}, errors.New("executor: stream output exceeds limit")
		}
		output.WriteString(chunk.Delta)
		for delta := chunk.Delta; len(delta) > 0; {
			n := min(len(delta), 16*1024)
			for n < len(delta) && n > 0 && delta[n]&0xc0 == 0x80 {
				n--
			}
			if n == 0 {
				n = min(len(delta), 16*1024)
			}
			emit(delta[:n])
			delta = delta[n:]
		}
		if chunk.Usage != (aigateway.Usage{}) {
			response.Usage = chunk.Usage
		}
		if chunk.Done {
			response.Content = output.String()
			return response, nil
		}
	}
}
