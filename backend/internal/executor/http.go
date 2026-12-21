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
	"strconv"
	"strings"
	"time"

	"github.com/reuien/aetherflow/internal/workflow"
)

var ErrResponseTooLarge = errors.New("executor response exceeds size limit")

type HTTPConfig struct {
	Credentials      CredentialResolver
	Client           *http.Client
	MaxResponseBytes int64
}

type HTTPExecutor struct {
	credentials      CredentialResolver
	client           *http.Client
	maxResponseBytes int64
}

type HTTPResponse struct {
	Unavailable string      `json:"unavailable,omitempty"`
	StatusCode  int         `json:"status_code"`
	Header      http.Header `json:"header"`
	Body        string      `json:"body"`
}

type HTTPStatusError struct {
	RetryAfter time.Duration
	StatusCode int
	Body       string
}

func (statusError HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP request failed with status %d", statusError.StatusCode)
}

func NewHTTPExecutor(config HTTPConfig) (*HTTPExecutor, error) {
	if config.Client == nil {
		return nil, errors.New("executor: HTTP client is required")
	}
	if config.MaxResponseBytes <= 0 {
		return nil, errors.New("executor: maximum response bytes must be positive")
	}
	return &HTTPExecutor{credentials: config.Credentials, client: config.Client, maxResponseBytes: config.MaxResponseBytes}, nil
}

func (httpExecutor *HTTPExecutor) Execute(ctx context.Context, request Request) (Result, error) {
	if request.Node.Type != workflow.NodeTypeHTTP {
		return Result{}, fmt.Errorf("executor: HTTP executor cannot execute node type %q", request.Node.Type)
	}
	parsedURL, err := url.ParseRequestURI(request.Node.URL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return Result{}, errors.New("executor: invalid HTTP URL")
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
		return Result{}, transportFailure{err}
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

	client := httpExecutor.client
	var secret string
	if id := request.Node.CredentialID; id != "" {
		secret, err = inject(httpRequest, httpExecutor.credentials, id, false)
		if err != nil {
			return Result{}, err
		}
		restricted := *client
		restricted.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &restricted
	}
	response, err := client.Do(httpRequest)
	if err != nil {
		if secret != "" {
			return Result{}, protectedError(ctx, err)
		}
		return Result{}, transportFailure{err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		statusError := HTTPStatusError{StatusCode: response.StatusCode}
		if response.StatusCode == http.StatusServiceUnavailable {
			if values := response.Header.Values("Retry-After"); len(values) == 1 {
				statusError.RetryAfter = parseRetryAfter(values[0], time.Now())
			}
		}
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return Result{}, Retryable(statusError)
		}
		return Result{}, statusError
	}

	responseBody, err := readLimited(response.Body, httpExecutor.maxResponseBytes)
	if err != nil {
		if secret != "" {
			return Result{}, protectedError(ctx, err)
		}
		return Result{}, readFailure{err}
	}
	if request.Node.OptionalSource && len(bytes.TrimSpace(responseBody)) == 0 {
		return Result{Output: HTTPResponse{StatusCode: response.StatusCode, Unavailable: "empty"}}, nil
	}
	safe, err := cleanBody(responseBody, httpExecutor.maxResponseBytes)
	if err != nil {
		return Result{}, readFailure{err}
	}
	headers := safeHeaders(response.Header)
	if secret != "" {
		if reflected(safe, secret) {
			return Result{}, errReflection
		}
		// Response headers may reflect arbitrary request values.
		headers = nil
	}
	return Result{Output: HTTPResponse{
		StatusCode: response.StatusCode,
		Header:     headers,
		Body:       safe,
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

type readFailure struct{ error }

func (e readFailure) Unwrap() error { return e.error }

// SourceFallback handles only fetch errors after the retry budget is exhausted.
// Never expose an upstream error body, request URL or credentials to the model.
func SourceFallback(node workflow.Node, err error) (Result, bool) {
	if !node.OptionalSource || node.Type != workflow.NodeTypeHTTP || errors.Is(err, context.Canceled) {
		return Result{}, false
	}
	var status HTTPStatusError
	var transport *url.Error
	var read readFailure
	out := HTTPResponse{}
	switch {
	case errors.As(err, &status):
		out.StatusCode = status.StatusCode
		out.Unavailable = fmt.Sprintf("HTTP %d", status.StatusCode)
	case errors.Is(err, context.DeadlineExceeded):
		out.Unavailable = "timeout"
	case errors.Is(err, ErrResponseTooLarge):
		out.Unavailable = "too_large"
	case errors.As(err, &transport):
		out.Unavailable = "network"
		for _, code := range networkDiagnostics {
			if strings.Contains(transport.Err.Error(), code+":") {
				out.Unavailable = code
				break
			}
		}
	case errors.As(err, &read):
		out.Unavailable = "read_error"
	default:
		return Result{}, false
	}
	return Result{Output: out}, true
}

// Retain only a normalized delay, never raw response headers.
func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw != "" && strings.Trim(raw, "0123456789") == "" {
		seconds, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || seconds > uint64((1<<63-1)/time.Second) {
			return time.Duration(1<<63 - 1)
		}
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(raw); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}
