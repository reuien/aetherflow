package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/workflow"
)

const DefaultDeepSeekEndpoint = "https://api.deepseek.com/chat/completions"

var ErrInvalidDeepSeekResponse = errors.New("invalid DeepSeek response")

type DeepSeekConfig struct {
	Credentials      CredentialResolver
	AllowLocalHTTP   bool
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
	Model         string            `json:"model"`
	Messages      []deepSeekMessage `json:"messages"`
	MaxTokens     int64             `json:"max_tokens,omitempty"`
	Stream        bool              `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
}

type deepSeekUsage struct {
	PromptTokens            int64 `json:"prompt_tokens"`
	CompletionTokens        int64 `json:"completion_tokens"`
	PromptCacheHitTokens    int64 `json:"prompt_cache_hit_tokens"`
	CompletionTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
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
	Usage deepSeekUsage `json:"usage"`
}

func NewDeepSeekExecutor(config DeepSeekConfig) (*DeepSeekExecutor, error) {
	if config.Client == nil {
		return nil, errors.New("executor: DeepSeek HTTP client is required")
	}
	if config.Endpoint == "" {
		config.Endpoint = DefaultDeepSeekEndpoint
	}
	if err := ValidateModelEndpoint(config.Endpoint, config.AllowLocalHTTP); err != nil {
		return nil, err
	}
	client := *config.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	config.Client = &client
	if config.APIKey == "" && config.Credentials == nil {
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
	response, err := deepSeekExecutor.Generate(ctx, aigateway.GenerateRequest{CredentialID: request.Node.CredentialID, Model: model, Messages: messages, IdempotencyKey: request.IdempotencyKey})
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
	payload, err := json.Marshal(deepSeekChatRequest{Model: model, Messages: messages, MaxTokens: request.MaxTokens, Stream: false})
	if err != nil {
		return aigateway.GenerateResponse{}, fmt.Errorf("executor: encode DeepSeek request: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, deepSeekExecutor.config.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return aigateway.GenerateResponse{}, transportFailure{err}
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	var secret string
	if request.CredentialID != "" {
		secret, err = inject(httpRequest, deepSeekExecutor.config.Credentials, request.CredentialID, true)
		if err != nil {
			return aigateway.GenerateResponse{}, err
		}
	} else {
		if deepSeekExecutor.config.APIKey == "" {
			return aigateway.GenerateResponse{}, errCredential
		}
		httpRequest.Header.Set("Authorization", "Bearer "+deepSeekExecutor.config.APIKey)
	}
	response, err := deepSeekExecutor.config.Client.Do(httpRequest)
	if err != nil {
		if secret != "" {
			return aigateway.GenerateResponse{}, protectedError(ctx, err)
		}
		return aigateway.GenerateResponse{}, transportFailure{err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		statusError := HTTPStatusError{StatusCode: response.StatusCode}
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return aigateway.GenerateResponse{}, Retryable(statusError)
		}
		return aigateway.GenerateResponse{}, statusError
	}

	responseBody, err := readLimited(response.Body, deepSeekExecutor.config.MaxResponseBytes)
	if err != nil {
		if secret != "" {
			return aigateway.GenerateResponse{}, protectedError(ctx, err)
		}
		return aigateway.GenerateResponse{}, err
	}
	var completion deepSeekChatResponse
	if err := json.Unmarshal(responseBody, &completion); err != nil {
		if secret != "" {
			return aigateway.GenerateResponse{}, ErrInvalidDeepSeekResponse
		}
		return aigateway.GenerateResponse{}, fmt.Errorf("%w: %v", ErrInvalidDeepSeekResponse, err)
	}
	if len(completion.Choices) == 0 {
		return aigateway.GenerateResponse{}, fmt.Errorf("%w: response has no choices", ErrInvalidDeepSeekResponse)
	}
	if secret != "" && strings.Contains(completion.Choices[0].Message.Content, secret) {
		return aigateway.GenerateResponse{}, errReflection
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

type deepSeekStream struct {
	reader    *bufio.Reader
	closer    func() error
	provider  string
	model     string
	done      bool
	closeOnce sync.Once
	closeErr  error
}

type deepSeekStreamResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Usage deepSeekUsage `json:"usage"`
}

func (deepSeekExecutor *DeepSeekExecutor) Stream(ctx context.Context, request aigateway.GenerateRequest) (aigateway.Stream, error) {
	if request.CredentialID != "" {
		return nil, aigateway.ErrStreamingUnsupported
	}
	if deepSeekExecutor.config.APIKey == "" {
		return nil, errCredential
	}
	model := request.Model
	if model == "" {
		model = deepSeekExecutor.config.DefaultModel
	}
	if len(request.Messages) == 0 {
		return nil, errors.New("executor: DeepSeek messages are required")
	}
	messages := make([]deepSeekMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		messages = append(messages, deepSeekMessage{Role: message.Role, Content: message.Content})
	}
	payload, err := json.Marshal(deepSeekChatRequest{Model: model, Messages: messages, MaxTokens: request.MaxTokens, Stream: true, StreamOptions: &struct {
		IncludeUsage bool `json:"include_usage"`
	}{true}})
	if err != nil {
		return nil, fmt.Errorf("executor: encode DeepSeek stream request: %w", err)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, deepSeekExecutor.config.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, transportFailure{err}
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Authorization", "Bearer "+deepSeekExecutor.config.APIKey)
	response, err := deepSeekExecutor.config.Client.Do(httpRequest)
	if err != nil {
		return nil, transportFailure{err}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		statusError := HTTPStatusError{StatusCode: response.StatusCode}
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return nil, Retryable(statusError)
		}
		return nil, statusError
	}
	return &deepSeekStream{reader: bufio.NewReader(io.LimitReader(response.Body, deepSeekExecutor.config.MaxResponseBytes+1)), closer: response.Body.Close, provider: deepSeekExecutor.Name(), model: model}, nil
}

func (stream *deepSeekStream) Recv(ctx context.Context) (aigateway.StreamChunk, error) {
	if stream.done {
		return aigateway.StreamChunk{}, io.EOF
	}
	for {
		lineCh := make(chan []byte, 1)
		errCh := make(chan error, 1)
		go func() {
			line, err := stream.reader.ReadBytes('\n')
			if err != nil {
				errCh <- err
				return
			}
			lineCh <- line
		}()
		select {
		case <-ctx.Done():
			_ = stream.Close()
			return aigateway.StreamChunk{}, ctx.Err()
		case err := <-errCh:
			if errors.Is(err, io.EOF) {
				stream.done = true
				return aigateway.StreamChunk{}, io.ErrUnexpectedEOF
			}
			return aigateway.StreamChunk{}, err
		case line := <-lineCh:
			line = bytes.TrimSpace(line)
			if len(line) == 0 || !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			data := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if bytes.Equal(data, []byte("[DONE]")) {
				stream.done = true
				return aigateway.StreamChunk{Provider: stream.provider, Model: stream.model, Done: true}, nil
			}
			var chunk deepSeekStreamResponse
			if err := json.Unmarshal(data, &chunk); err != nil {
				return aigateway.StreamChunk{}, fmt.Errorf("invalid DeepSeek stream response: %w", err)
			}
			result := aigateway.StreamChunk{Provider: stream.provider, Model: stream.model}
			if chunk.Model != "" {
				result.Model = chunk.Model
			}
			if len(chunk.Choices) > 0 {
				result.Delta = chunk.Choices[0].Delta.Content
			}
			result.Usage = aigateway.Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens, CachedInputTokens: chunk.Usage.PromptCacheHitTokens, ReasoningTokens: chunk.Usage.CompletionTokensDetails.ReasoningTokens}
			return result, nil
		}
	}
}

func (stream *deepSeekStream) Close() error {
	stream.done = true
	stream.closeOnce.Do(func() { stream.closeErr = stream.closer() })
	return stream.closeErr
}

func buildPrompt(request Request) (string, error) {
	prompt := request.Node.Prompt
	if prompt == "" {
		if value, ok := request.Inputs["prompt"].(string); ok {
			prompt = value
		} else if len(request.Node.Inputs) > 0 {
			return "", errors.New("executor: bound LLM input prompt is required and must be a string")
		} else if value, ok := request.WorkflowInput["prompt"].(string); ok {
			prompt = value
		} else if value, ok := request.WorkflowInput["query"].(string); ok {
			prompt = value
		}
	}
	if prompt == "" {
		return "", errors.New("executor: LLM prompt is required")
	}
	contextValues := request.DependencyOutputs
	contextLabel := "Dependency outputs"
	if len(request.Node.Inputs) > 0 {
		contextValues = make(map[string]any, len(request.Inputs))
		for name, value := range request.Inputs {
			if name != "prompt" {
				contextValues[name] = value
			}
		}
		contextLabel = "Inputs"
	}
	if len(contextValues) == 0 {
		return prompt, nil
	}
	contextJSON, err := json.Marshal(contextValues)
	if err != nil {
		return "", fmt.Errorf("executor: encode LLM context: %w", err)
	}
	return strings.TrimSpace(prompt) + "\n\n" + contextLabel + ":\n" + string(contextJSON), nil
}

func ValidateModelEndpoint(raw string, allowLocal bool) error {
	if raw == "" {
		return nil
	}
	u, err := url.ParseRequestURI(raw)
	if err == nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" {
		if u.Scheme == "https" {
			return nil
		}
		ip, e := netip.ParseAddr(u.Hostname())
		if allowLocal && u.Scheme == "http" && e == nil && ip.IsLoopback() {
			return nil
		}
	}
	return errors.New("model endpoint requires HTTPS or explicitly permitted loopback HTTP")
}
