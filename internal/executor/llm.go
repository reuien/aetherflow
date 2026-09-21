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

	"github.com/reuien/aetherflow/internal/workflow"
)

var ErrInvalidLLMResponse = errors.New("invalid LLM response")

type LLMConfig struct {
	Client           *http.Client
	Endpoint         string
	APIKey           string
	DefaultModel     string
	MaxResponseBytes int64
}

type LLMExecutor struct {
	config LLMConfig
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

func NewLLMExecutor(config LLMConfig) (*LLMExecutor, error) {
	if config.Client == nil {
		return nil, errors.New("executor: LLM HTTP client is required")
	}
	endpoint, err := url.ParseRequestURI(config.Endpoint)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return nil, errors.New("executor: valid LLM endpoint is required")
	}
	if endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return nil, fmt.Errorf("executor: unsupported LLM endpoint scheme %q", endpoint.Scheme)
	}
	if config.DefaultModel == "" {
		return nil, errors.New("executor: default LLM model is required")
	}
	if config.MaxResponseBytes <= 0 {
		return nil, errors.New("executor: maximum LLM response bytes must be positive")
	}
	return &LLMExecutor{config: config}, nil
}

func (llmExecutor *LLMExecutor) Execute(ctx context.Context, request Request) (Result, error) {
	if request.Node.Type != workflow.NodeTypeLLM {
		return Result{}, fmt.Errorf("executor: LLM executor cannot execute node type %q", request.Node.Type)
	}
	model := request.Node.Model
	if model == "" {
		model = llmExecutor.config.DefaultModel
	}
	userPrompt, err := buildPrompt(request)
	if err != nil {
		return Result{}, err
	}
	messages := make([]chatMessage, 0, 2)
	if request.Node.SystemPrompt != "" {
		messages = append(messages, chatMessage{Role: "system", Content: request.Node.SystemPrompt})
	}
	messages = append(messages, chatMessage{Role: "user", Content: userPrompt})
	payload, err := json.Marshal(chatCompletionRequest{Model: model, Messages: messages, Stream: false})
	if err != nil {
		return Result{}, fmt.Errorf("executor: encode LLM request: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, llmExecutor.config.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return Result{}, fmt.Errorf("executor: create LLM request: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	if llmExecutor.config.APIKey != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+llmExecutor.config.APIKey)
	}
	response, err := llmExecutor.config.Client.Do(httpRequest)
	if err != nil {
		return Result{}, fmt.Errorf("executor: perform LLM request: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := readLimited(response.Body, llmExecutor.config.MaxResponseBytes)
	if err != nil {
		return Result{}, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		statusError := HTTPStatusError{StatusCode: response.StatusCode, Body: string(responseBody)}
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return Result{}, Retryable(statusError)
		}
		return Result{}, statusError
	}

	var completion chatCompletionResponse
	if err := json.Unmarshal(responseBody, &completion); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidLLMResponse, err)
	}
	if len(completion.Choices) == 0 {
		return Result{}, fmt.Errorf("%w: response has no choices", ErrInvalidLLMResponse)
	}
	return Result{
		Output: completion.Choices[0].Message.Content,
		Usage:  Usage{InputTokens: completion.Usage.PromptTokens, OutputTokens: completion.Usage.CompletionTokens},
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
