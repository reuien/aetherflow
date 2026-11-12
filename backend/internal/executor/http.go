package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/reuien/aetherflow/internal/workflow"
)

var ErrResponseTooLarge = errors.New("executor response exceeds size limit")

type HTTPConfig struct {
	Client           *http.Client
	MaxResponseBytes int64
}

type HTTPExecutor struct {
	client           *http.Client
	maxResponseBytes int64
}

type HTTPResponse struct {
	StatusCode int         `json:"status_code"`
	Header     http.Header `json:"header"`
	Body       string      `json:"body"`
}

type HTTPStatusError struct {
	StatusCode int
	Body       string
}

func (statusError HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP request failed with status %d: %s", statusError.StatusCode, statusError.Body)
}

func NewHTTPExecutor(config HTTPConfig) (*HTTPExecutor, error) {
	if config.Client == nil {
		return nil, errors.New("executor: HTTP client is required")
	}
	if config.MaxResponseBytes <= 0 {
		return nil, errors.New("executor: maximum response bytes must be positive")
	}
	return &HTTPExecutor{client: config.Client, maxResponseBytes: config.MaxResponseBytes}, nil
}

func (httpExecutor *HTTPExecutor) Execute(ctx context.Context, request Request) (Result, error) {
	if request.Node.Type != workflow.NodeTypeHTTP {
		return Result{}, fmt.Errorf("executor: HTTP executor cannot execute node type %q", request.Node.Type)
	}
	parsedURL, err := url.ParseRequestURI(request.Node.URL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return Result{}, fmt.Errorf("executor: invalid HTTP URL %q", request.Node.URL)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return Result{}, fmt.Errorf("executor: unsupported HTTP URL scheme %q", parsedURL.Scheme)
	}

	method := strings.ToUpper(request.Node.Method)
	if method == "" {
		method = http.MethodGet
	}
	body, err := httpRequestBody(method, request)
	if err != nil {
		return Result{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, request.Node.URL, body)
	if err != nil {
		return Result{}, fmt.Errorf("executor: create HTTP request: %w", err)
	}
	for key, value := range request.Node.Headers {
		httpRequest.Header.Set(key, value)
	}
	if request.IdempotencyKey != "" && request.Node.IdempotencyHeader != "" {
		httpRequest.Header.Set(request.Node.IdempotencyHeader, request.IdempotencyKey)
	}
	if body != nil && httpRequest.Header.Get("Content-Type") == "" {
		httpRequest.Header.Set("Content-Type", "application/json")
	}

	response, err := httpExecutor.client.Do(httpRequest)
	if err != nil {
		return Result{}, fmt.Errorf("executor: perform HTTP request: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := readLimited(response.Body, httpExecutor.maxResponseBytes)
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

	return Result{Output: HTTPResponse{
		StatusCode: response.StatusCode,
		Header:     response.Header.Clone(),
		Body:       string(responseBody),
	}}, nil
}

func httpRequestBody(method string, request Request) (io.Reader, error) {
	if method == http.MethodGet || method == http.MethodHead {
		return nil, nil
	}
	var payload any
	if request.Node.Body != nil {
		payload = request.Node.Body
	} else if len(request.Node.Inputs) > 0 {
		payload = request.Inputs
	} else {
		payload = struct {
			WorkflowInput     map[string]any `json:"workflow_input"`
			DependencyOutputs map[string]any `json:"dependency_outputs"`
		}{WorkflowInput: request.WorkflowInput, DependencyOutputs: request.DependencyOutputs}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("executor: encode HTTP request body: %w", err)
	}
	return bytes.NewReader(encoded), nil
}

func readLimited(reader io.Reader, maximum int64) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(reader, maximum+1))
	if err != nil {
		return nil, fmt.Errorf("executor: read response: %w", err)
	}
	if int64(len(content)) > maximum {
		return nil, ErrResponseTooLarge
	}
	return content, nil
}
