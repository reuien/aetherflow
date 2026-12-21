package executor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/workflow"
)

// GatewayExecutor adapts the provider-neutral AI Gateway to the workflow
// Executor contract used by the Scheduler.
type GatewayExecutor struct {
	gateway   *aigateway.Gateway
	quota     *aigateway.Quota
	model     string
	maxTokens int64
}

func NewGatewayExecutor(gateway *aigateway.Gateway) (*GatewayExecutor, error) {
	if gateway == nil {
		return nil, errors.New("executor: AI Gateway is required")
	}
	return &GatewayExecutor{gateway: gateway}, nil
}

func (executor *GatewayExecutor) Execute(ctx context.Context, request Request) (Result, error) {
	generation, err := modelRequest(request)
	if err != nil {
		return Result{}, err
	}
	if executor.quota != nil {
		return Result{}, errors.New("executor: model call requires quota reservation")
	}
	return executor.generate(ctx, generation, request.OnDelta)
}

// NewQuotaGatewayExecutor restricts model calls to the configured quota scope.
func NewQuotaGatewayExecutor(gateway *aigateway.Gateway, quota *aigateway.Quota, model string, maxTokens int64) (*GatewayExecutor, error) {
	if gateway == nil || quota == nil || model == "" || maxTokens <= 0 {
		return nil, errors.New("executor: gateway, quota, model and output limit are required")
	}
	return &GatewayExecutor{gateway: gateway, quota: quota, model: model, maxTokens: maxTokens}, nil
}

func (executor *GatewayExecutor) requiresAdmission() bool { return executor.quota != nil }

func (executor *GatewayExecutor) prepare(request Request) (*PreparedAttempt, time.Time, error) {
	generation, err := modelRequest(request)
	if err != nil {
		return nil, time.Time{}, err
	}
	if generation.Model != "" && generation.Model != executor.model {
		return nil, time.Time{}, errors.New("executor: model outside configured quota scope")
	}
	generation.Model = executor.model
	generation.MaxTokens = executor.maxTokens
	// Bytes plus per-message framing conservatively approximate input tokens.
	estimated := int64(16)
	for _, message := range generation.Messages {
		estimated += int64(len(message.Content) + len(message.Role) + 16)
	}
	if estimated > math.MaxInt64-generation.MaxTokens {
		return nil, time.Time{}, aigateway.ErrQuotaCost
	}
	reservation, next, err := executor.quota.Reserve(estimated + generation.MaxTokens)
	if reservation == nil {
		return nil, next, err
	}
	return &PreparedAttempt{
		Execute: func(ctx context.Context, onDelta func(string)) (Result, error) {
			defer reservation.Finish(0)
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
			if !reservation.Start() {
				return Result{}, errors.New("executor: model reservation no longer available")
			}
			result, err := executor.generate(ctx, generation, onDelta)
			if err == nil && result.Usage.InputTokens > 0 && result.Usage.OutputTokens >= 0 &&
				result.Usage.OutputTokens <= math.MaxInt64-result.Usage.InputTokens {
				reservation.Finish(result.Usage.InputTokens + result.Usage.OutputTokens)
			}
			return result, err
		},
		Release: func() { reservation.Finish(0) },
	}, time.Time{}, nil
}

func modelRequest(request Request) (aigateway.GenerateRequest, error) {
	if request.Node.Type != workflow.NodeTypeLLM {
		return aigateway.GenerateRequest{}, fmt.Errorf("executor: AI Gateway cannot execute node type %q", request.Node.Type)
	}
	prompt, err := buildPrompt(request)
	if err != nil {
		return aigateway.GenerateRequest{}, err
	}
	messages := make([]aigateway.Message, 0, 2)
	if request.Node.SystemPrompt != "" {
		messages = append(messages, aigateway.Message{Role: "system", Content: request.Node.SystemPrompt})
	}
	messages = append(messages, aigateway.Message{Role: "user", Content: prompt})
	return aigateway.GenerateRequest{
		CredentialID: request.Node.CredentialID, Model: request.Node.Model, Messages: messages, IdempotencyKey: request.IdempotencyKey,
	}, nil
}

func (executor *GatewayExecutor) generate(ctx context.Context, generation aigateway.GenerateRequest, onDelta func(string)) (Result, error) {
	var err error
	var response aigateway.GenerateResponse
	// A reflected secret can span multiple chunks. Check the complete reply first.
	if onDelta != nil && generation.CredentialID == "" {
		response, err = executor.generateStream(ctx, generation, onDelta)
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
