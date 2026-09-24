package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/workflow"
)

const DefaultDeepSeekEndpoint = "https://api.deepseek.com/chat/completions"

var ErrInvalidDeepSeekResponse = errors.New("invalid DeepSeek response")

type DeepSeekConfig struct {
	Client           *http.Client
	Endpoint         string
	APIKey           string
	DefaultModel     string
	MaxResponseBytes int64
}

type DeepSeekExecutor struct {
	config DeepSeekConfig
}

// Name identifies this implementation to the AI Gateway.
func (deepSeekExecutor *DeepSeekExecutor) Name() string { return "deepseek" }

type deepSeekMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type deepSeekChatRequest struct {
	Model    string            `json:"model"`
	Messages []deepSeekMessage `json:"messages"`
	Stream   bool              `json:"stream"`
}

type deepSeekChatResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens            int64 `json:"prompt_tokens"`
		CompletionTokens        int64 `json:"completion_tokens"`
		PromptCacheHitTokens    int64 `json:"prompt_cache_hit_tokens"`
		CompletionTokensDetails struct {
			ReasoningTokens int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
}

func NewDeepSeekExecutor(config DeepSeekConfig) (*DeepSeekExecutor, error) {
	if config.Client == nil {
		return nil, errors.New("executor: DeepSeek HTTP client is required")
	}
	if config.Endpoint == "" {
		config.Endpoint = DefaultDeepSeekEndpoint
	}
	endpoint, err := url.ParseRequestURI(config.Endpoint)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return nil, errors.New("executor: valid DeepSeek endpoint is required")
	}
	if endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return nil, fmt.Errorf("executor: unsupported DeepSeek endpoint scheme %q", endpoint.Scheme)
	}
	if config.APIKey == "" {
		return nil, errors.New("executor: DeepSeek API key is required")
	}
	if config.DefaultModel == "" {
		return nil, errors.New("executor: default DeepSeek model is required")
	}
	if config.MaxResponseBytes <= 0 {
		return nil, errors.New("executor: maximum DeepSeek response bytes must be positive")
	}
	return &DeepSeekExecutor{config: config}, nil
}

func (deepSeekExecutor *DeepSeekExecutor) Execute(ctx context.Context, request Request) (Result, error) {
	if request.Node.Type != workflow.NodeTypeLLM {
		return Result{}, fmt.Errorf("executor: DeepSeek executor cannot execute node type %q", request.Node.Type)
	}
	model := request.Node.Model
	if model == "" {
		model = deepSeekExecutor.config.DefaultModel
	}
	userPrompt, err := buildPrompt(request)
	if err != nil {
		return Result{}, err
	}
	messages := make([]aigateway.Message, 0, 2)
	if request.Node.SystemPrompt != "" {
		messages = append(messages, aigateway.Message{Role: "system", Content: request.Node.SystemPrompt})
	}
	messages = append(messages, aigateway.Message{Role: "user", Content: userPrompt})
	response, err := deepSeekExecutor.Generate(ctx, aigateway.GenerateRequest{Model: model, Messages: messages, IdempotencyKey: request.IdempotencyKey})
	if err != nil {
		return Result{}, err
	}
	return Result{Output: response.Content, Usage: Usage{
		InputTokens: response.Usage.InputTokens, OutputTokens: response.Usage.OutputTokens,
		CachedInputTokens: response.Usage.CachedInputTokens, ReasoningTokens: response.Usage.ReasoningTokens,
	}}, nil
}

func (deepSeekExecutor *DeepSeekExecutor) Generate(ctx context.Context, request aigateway.GenerateRequest) (aigateway.GenerateResponse, error) {
	model := request.Model
	if model == "" {
		model = deepSeekExecutor.config.DefaultModel
	}
	if len(request.Messages) == 0 {
		return aigateway.GenerateResponse{}, errors.New("executor: DeepSeek messages are required")
	}
	messages := make([]deepSeekMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		messages = append(messages, deepSeekMessage{Role: message.Role, Content: message.Content})
	}
	payload, err := json.Marshal(deepSeekChatRequest{Model: model, Messages: messages, Stream: false})
	if err != nil {
		return aigateway.GenerateResponse{}, fmt.Errorf("executor: encode DeepSeek request: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, deepSeekExecutor.config.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return aigateway.GenerateResponse{}, fmt.Errorf("executor: create DeepSeek request: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Authorization", "Bearer "+deepSeekExecutor.config.APIKey)
	response, err := deepSeekExecutor.config.Client.Do(httpRequest)
	if err != nil {
		return aigateway.GenerateResponse{}, fmt.Errorf("executor: perform DeepSeek request: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := readLimited(response.Body, deepSeekExecutor.config.MaxResponseBytes)
	if err != nil {
		return aigateway.GenerateResponse{}, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		statusError := HTTPStatusError{StatusCode: response.StatusCode, Body: string(responseBody)}
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return aigateway.GenerateResponse{}, Retryable(statusError)
		}
		return aigateway.GenerateResponse{}, statusError
	}

	var completion deepSeekChatResponse
	if err := json.Unmarshal(responseBody, &completion); err != nil {
		return aigateway.GenerateResponse{}, fmt.Errorf("%w: %v", ErrInvalidDeepSeekResponse, err)
	}
	if len(completion.Choices) == 0 {
		return aigateway.GenerateResponse{}, fmt.Errorf("%w: response has no choices", ErrInvalidDeepSeekResponse)
	}
	return aigateway.GenerateResponse{
		Provider: deepSeekExecutor.Name(), Model: model, Content: completion.Choices[0].Message.Content,
		Usage: aigateway.Usage{
			InputTokens:       completion.Usage.PromptTokens,
			OutputTokens:      completion.Usage.CompletionTokens,
			CachedInputTokens: completion.Usage.PromptCacheHitTokens,
			ReasoningTokens:   completion.Usage.CompletionTokensDetails.ReasoningTokens,
		},
	}, nil
}

func buildPrompt(request Request) (string, error) {
	prompt := request.Node.Prompt
	if prompt == "" {
		if value, ok := request.WorkflowInput["prompt"].(string); ok {
			prompt = value
		} else if value, ok := request.WorkflowInput["query"].(string); ok {
			prompt = value
		}
	}
	if prompt == "" {
		return "", errors.New("executor: LLM prompt is required")
	}
	if len(request.DependencyOutputs) == 0 {
		return prompt, nil
	}
	contextJSON, err := json.Marshal(request.DependencyOutputs)
	if err != nil {
		return "", fmt.Errorf("executor: encode dependency outputs: %w", err)
	}
	return strings.TrimSpace(prompt) + "\n\nDependency outputs:\n" + string(contextJSON), nil
}
