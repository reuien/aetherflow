package executor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/reuien/aetherflow/internal/workflow"
)

func TestHTTPExecutorBuildsRequestAndReturnsResponse(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.Header.Get("X-Source") != "aetherflow" || request.Header.Get("Idempotency-Key") != "stable-key" {
			t.Errorf("request method=%s headers=%v", request.Method, request.Header)
		}
		body, _ := io.ReadAll(request.Body)
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil || payload["query"] != "workflow" {
			t.Errorf("request body = %s, error = %v", body, err)
		}
		writer.Header().Set("X-Result", "ok")
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"id":"result"}`))
	}))
	defer server.Close()

	httpExecutor := mustHTTPExecutor(t, HTTPConfig{Client: server.Client(), MaxResponseBytes: 1024})
	result, err := httpExecutor.Execute(context.Background(), Request{Node: workflow.Node{
		ID: "request", Type: workflow.NodeTypeHTTP, Method: http.MethodPost, URL: server.URL,
		Headers: map[string]string{"X-Source": "aetherflow"}, Body: map[string]any{"query": "workflow"}, IdempotencyHeader: "Idempotency-Key",
	}, IdempotencyKey: "stable-key"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	response := result.Output.(HTTPResponse)
	if response.StatusCode != http.StatusCreated || response.Header.Get("X-Result") != "ok" || response.Body != `{"id":"result"}` {
		t.Fatalf("response = %+v", response)
	}
}

func TestHTTPExecutorBuildsDynamicBodyWhenNodeBodyIsEmpty(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			WorkflowInput     map[string]any `json:"workflow_input"`
			DependencyOutputs map[string]any `json:"dependency_outputs"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.WorkflowInput["query"] != "aetherflow" || payload.DependencyOutputs["search"] != "evidence" {
			t.Errorf("payload = %+v", payload)
		}
		_, _ = writer.Write([]byte(`{}`))
	}))
	defer server.Close()

	httpExecutor := mustHTTPExecutor(t, HTTPConfig{Client: server.Client(), MaxResponseBytes: 1024})
	_, err := httpExecutor.Execute(context.Background(), Request{
		Node:              workflow.Node{ID: "request", Type: workflow.NodeTypeHTTP, Method: http.MethodPost, URL: server.URL},
		WorkflowInput:     map[string]any{"query": "aetherflow"},
		DependencyOutputs: map[string]any{"search": "evidence"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestHTTPExecutorUsesExplicitInputsAsDynamicBody(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(payload) != 1 || payload["query"] != "bound" {
			t.Errorf("payload = %#v", payload)
		}
		_, _ = writer.Write([]byte(`{}`))
	}))
	defer server.Close()
	httpExecutor := mustHTTPExecutor(t, HTTPConfig{Client: server.Client(), MaxResponseBytes: 1024})
	_, err := httpExecutor.Execute(context.Background(), Request{
		Node: workflow.Node{ID: "request", Type: workflow.NodeTypeHTTP, Method: http.MethodPost, URL: server.URL,
			Inputs: map[string]workflow.InputBinding{"query": {From: "workflow.query"}}},
		Inputs: map[string]any{"query": "bound"}, WorkflowInput: map[string]any{"query": "unbound", "secret": "hidden"},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHTTPExecutorClassifiesStatusErrors(t *testing.T) {
	t.Parallel()

	for _, statusCode := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		statusCode := statusCode
		t.Run(http.StatusText(statusCode), func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(statusCode)
				_, _ = writer.Write([]byte("failure"))
			}))
			defer server.Close()

			httpExecutor := mustHTTPExecutor(t, HTTPConfig{Client: server.Client(), MaxResponseBytes: 1024})
			_, err := httpExecutor.Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeHTTP, URL: server.URL}})
			var statusError HTTPStatusError
			if !errors.As(err, &statusError) || statusError.StatusCode != statusCode {
				t.Fatalf("Execute() error = %v, want HTTPStatusError(%d)", err, statusCode)
			}
			wantRetryable := statusCode == http.StatusTooManyRequests || statusCode >= 500
			if IsRetryable(err) != wantRetryable {
				t.Fatalf("IsRetryable(%d) = %v, want %v", statusCode, IsRetryable(err), wantRetryable)
			}
		})
	}
}

func TestHTTPExecutorLimitsResponseSize(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("too large"))
	}))
	defer server.Close()
	httpExecutor := mustHTTPExecutor(t, HTTPConfig{Client: server.Client(), MaxResponseBytes: 3})

	_, err := httpExecutor.Execute(context.Background(), Request{Node: workflow.Node{Type: workflow.NodeTypeHTTP, URL: server.URL}})
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("Execute() error = %v, want ErrResponseTooLarge", err)
	}
}

func TestHTTPExecutorHonorsCancellation(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		<-request.Context().Done()
	}))
	defer server.Close()
	httpExecutor := mustHTTPExecutor(t, HTTPConfig{Client: server.Client(), MaxResponseBytes: 1024})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	_, err := httpExecutor.Execute(ctx, Request{Node: workflow.Node{Type: workflow.NodeTypeHTTP, URL: server.URL}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Execute() error = %v, want deadline exceeded", err)
	}
}

func mustHTTPExecutor(t *testing.T, config HTTPConfig) *HTTPExecutor {
	t.Helper()
	httpExecutor, err := NewHTTPExecutor(config)
	if err != nil {
		t.Fatalf("NewHTTPExecutor() error = %v", err)
	}
	return httpExecutor
}
