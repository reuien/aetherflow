package executor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/workflow"
)

func TestDeepSeekExecutorSendsDeepSeekChatRequest(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("Authorization = %q", request.Header.Get("Authorization"))
		}
		var payload deepSeekChatRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.Model != "deepseek-v4-pro" || len(payload.Messages) != 2 || payload.Messages[0].Role != "system" || payload.Stream {
			t.Errorf("payload = %+v", payload)
		}
		_, _ = writer.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"final answer","reasoning_content":"internal"}}],"usage":{"prompt_tokens":12,"completion_tokens":3,"prompt_cache_hit_tokens":5,"completion_tokens_details":{"reasoning_tokens":2}}}`))
	}))
	defer server.Close()

	deepSeekExecutor := mustDeepSeekExecutor(t, DeepSeekConfig{Client: server.Client(), Endpoint: server.URL, APIKey: "secret", DefaultModel: "deepseek-flash", MaxResponseBytes: 4096})
	result, err := deepSeekExecutor.Execute(context.Background(), Request{
		Node:              workflow.Node{ID: "answer", Type: workflow.NodeTypeLLM, Model: "deepseek-v4-pro", SystemPrompt: "Be concise.", Prompt: "Answer."},
		DependencyOutputs: map[string]any{"search": "evidence"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.Output != "final answer" || result.Usage.InputTokens != 12 || result.Usage.OutputTokens != 3 || result.Usage.CachedInputTokens != 5 || result.Usage.ReasoningTokens != 2 {
		t.Fatalf("result = %+v", result)
	}
}

func TestDeepSeekProviderGeneratesGatewayResponse(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"model":"deepseek-chat","choices":[{"message":{"role":"assistant","content":"gateway answer"}}],"usage":{"prompt_tokens":4,"completion_tokens":3}}`))
	}))
	defer server.Close()
	provider := mustDeepSeekExecutor(t, DeepSeekConfig{Client: server.Client(), Endpoint: server.URL, APIKey: "test", DefaultModel: "deepseek-chat", MaxResponseBytes: 1024})
	response, err := provider.Generate(context.Background(), aigateway.GenerateRequest{Messages: []aigateway.Message{{Role: "user", Content: "hello"}}})
	if err != nil || response.Provider != "deepseek" || response.Model != "deepseek-chat" || response.Content != "gateway answer" || response.Usage.InputTokens != 4 {
		t.Fatalf("Generate() = (%+v, %v)", response, err)
	}
}

func TestDeepSeekProviderStreamsSSEChunks(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: {\"model\":\"deepseek-chat\",\"choices\":[{\"delta\":{\"content\":\"hello \"}}]}\n\n")
		_, _ = io.WriteString(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"world\"}}]}\n\n")
		_, _ = io.WriteString(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	provider := mustDeepSeekExecutor(t, DeepSeekConfig{Client: server.Client(), Endpoint: server.URL, APIKey: "test", DefaultModel: "deepseek-chat", MaxResponseBytes: 1024})
	stream, err := provider.Stream(context.Background(), aigateway.GenerateRequest{Messages: []aigateway.Message{{Role: "user", Content: "hello"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var content string
	for {
		chunk, recvErr := stream.Recv(context.Background())
		if recvErr != nil {
			t.Fatal(recvErr)
		}
		content += chunk.Delta
		if chunk.Done {
			break
		}
	}
	if content != "hello world" {
		t.Fatalf("stream content = %q", content)
	}
}

func TestDeepSeekExecutorUsesWorkflowPromptAndDefaultModel(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload deepSeekChatRequest
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if payload.Model != "deepseek-flash" || payload.Messages[0].Content != "hello" {
			t.Errorf("payload = %+v", payload)
		}
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	deepSeekExecutor := mustDeepSeekExecutor(t, DeepSeekConfig{Client: server.Client(), Endpoint: server.URL, APIKey: "test", DefaultModel: "deepseek-flash", MaxResponseBytes: 1024})
	_, err := deepSeekExecutor.Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeLLM}, WorkflowInput: map[string]any{"prompt": "hello"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestDeepSeekExecutorRejectsEmptyChoices(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()
	deepSeekExecutor := mustDeepSeekExecutor(t, DeepSeekConfig{Client: server.Client(), Endpoint: server.URL, APIKey: "test", DefaultModel: "deepseek-flash", MaxResponseBytes: 1024})
	_, err := deepSeekExecutor.Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeLLM}, WorkflowInput: map[string]any{"prompt": "hello"}})
	if !errors.Is(err, ErrInvalidDeepSeekResponse) {
		t.Fatalf("Execute() error = %v, want ErrInvalidDeepSeekResponse", err)
	}
}

func mustDeepSeekExecutor(t *testing.T, config DeepSeekConfig) *DeepSeekExecutor {
	t.Helper()
	deepSeekExecutor, err := NewDeepSeekExecutor(config)
	if err != nil {
		t.Fatalf("NewDeepSeekExecutor() error = %v", err)
	}
	return deepSeekExecutor
}
