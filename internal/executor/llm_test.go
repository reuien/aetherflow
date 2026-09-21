package executor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/reuien/aetherflow/internal/workflow"
)

func TestLLMExecutorSendsOpenAICompatibleRequest(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("Authorization = %q", request.Header.Get("Authorization"))
		}
		var payload chatCompletionRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.Model != "strong" || len(payload.Messages) != 2 || payload.Messages[0].Role != "system" {
			t.Errorf("payload = %+v", payload)
		}
		if payload.Messages[1].Content == "" {
			t.Error("user message is empty")
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"final answer"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`))
	}))
	defer server.Close()

	llmExecutor := mustLLMExecutor(t, LLMConfig{
		Client: server.Client(), Endpoint: server.URL, APIKey: "secret", DefaultModel: "default", MaxResponseBytes: 4096,
	})
	result, err := llmExecutor.Execute(context.Background(), Request{
		Node:              workflow.Node{ID: "answer", Type: workflow.NodeTypeLLM, Model: "strong", SystemPrompt: "Be concise.", Prompt: "Answer the question."},
		WorkflowInput:     map[string]any{"query": "What is AetherFlow?"},
		DependencyOutputs: map[string]any{"search": "evidence"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.Output != "final answer" || result.Usage.InputTokens != 12 || result.Usage.OutputTokens != 3 {
		t.Fatalf("result = %+v", result)
	}
}

func TestLLMExecutorUsesWorkflowPromptAndDefaultModel(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload chatCompletionRequest
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if payload.Model != "fallback" || payload.Messages[0].Content != "hello" {
			t.Errorf("payload = %+v", payload)
		}
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	llmExecutor := mustLLMExecutor(t, LLMConfig{Client: server.Client(), Endpoint: server.URL, DefaultModel: "fallback", MaxResponseBytes: 1024})

	_, err := llmExecutor.Execute(context.Background(), Request{
		Node:          workflow.Node{Type: workflow.NodeTypeLLM},
		WorkflowInput: map[string]any{"prompt": "hello"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestLLMExecutorRejectsEmptyChoices(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()
	llmExecutor := mustLLMExecutor(t, LLMConfig{Client: server.Client(), Endpoint: server.URL, DefaultModel: "model", MaxResponseBytes: 1024})

	_, err := llmExecutor.Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeLLM}, WorkflowInput: map[string]any{"prompt": "hello"}})
	if !errors.Is(err, ErrInvalidLLMResponse) {
		t.Fatalf("Execute() error = %v, want ErrInvalidLLMResponse", err)
	}
}

func mustLLMExecutor(t *testing.T, config LLMConfig) *LLMExecutor {
	t.Helper()
	llmExecutor, err := NewLLMExecutor(config)
	if err != nil {
		t.Fatalf("NewLLMExecutor() error = %v", err)
	}
	return llmExecutor
}
