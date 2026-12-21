package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Format identifies a supported workflow serialization format.
type Format string

const (
	FormatJSON Format = "json"
	FormatYAML Format = "yaml"
)

// FormatFromExtension maps a file extension to a workflow format.
func FormatFromExtension(extension string) Format {
	switch strings.ToLower(filepath.Ext(extension)) {
	case ".json":
		return FormatJSON
	case ".yaml", ".yml":
		return FormatYAML
	default:
		return Format("")
	}
}

// Parse decodes one strict JSON or YAML workflow document.
func Parse(data []byte, format Format) (Definition, error) {
	var document definitionDocument
	var err error

	switch format {
	case FormatJSON:
		err = decodeJSON(data, &document)
	case FormatYAML:
		err = decodeYAML(data, &document)
	default:
		return Definition{}, fmt.Errorf("workflow: unsupported format %q", format)
	}
	if err != nil {
		return Definition{}, fmt.Errorf("workflow: decode %s: %w", format, err)
	}

	definition, err := document.definition()
	if err != nil {
		return Definition{}, fmt.Errorf("workflow: decode %s: %w", format, err)
	}
	return definition, nil
}

type definitionDocument struct {
	Name  string            `json:"name" yaml:"name"`
	Input map[string]string `json:"input" yaml:"input"`
	Nodes []nodeDocument    `json:"nodes" yaml:"nodes"`
}

type nodeDocument struct {
	When *Condition `json:"when,omitempty" yaml:"when,omitempty"`
	Join string     `json:"join,omitempty" yaml:"join,omitempty"`
	// Legacy editor annotation. Executable data-node configuration lives in body.
	DesignParameter   string                          `json:"design_parameter,omitempty" yaml:"design_parameter,omitempty"`
	ID                string                          `json:"id" yaml:"id"`
	Type              NodeType                        `json:"type" yaml:"type"`
	DependsOn         []string                        `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
	Inputs            map[string]inputBindingDocument `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	Tool              string                          `json:"tool,omitempty" yaml:"tool,omitempty"`
	Model             string                          `json:"model,omitempty" yaml:"model,omitempty"`
	Method            string                          `json:"method,omitempty" yaml:"method,omitempty"`
	URL               string                          `json:"url,omitempty" yaml:"url,omitempty"`
	Headers           map[string]string               `json:"headers,omitempty" yaml:"headers,omitempty"`
	Body              map[string]any                  `json:"body,omitempty" yaml:"body,omitempty"`
	SystemPrompt      string                          `json:"system_prompt,omitempty" yaml:"system_prompt,omitempty"`
	Prompt            string                          `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Timeout           string                          `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Retry             retryDocument                   `json:"retry,omitempty" yaml:"retry,omitempty"`
	ExecutionPolicy   ExecutionPolicy                 `json:"execution_policy,omitempty" yaml:"execution_policy,omitempty"`
	CredentialID      string                          `json:"credential_id,omitempty" yaml:"credential_id,omitempty"`
	OptionalSource    bool                            `json:"optional_source,omitempty" yaml:"optional_source,omitempty"`
	IdempotencyHeader string                          `json:"idempotency_header,omitempty" yaml:"idempotency_header,omitempty"`
}

type inputBindingDocument struct {
	From string `json:"from" yaml:"from"`
	Type string `json:"type,omitempty" yaml:"type,omitempty"`
}

type retryDocument struct {
	MaxAttempts *int   `json:"max_attempts,omitempty" yaml:"max_attempts,omitempty"`
	Backoff     string `json:"backoff,omitempty" yaml:"backoff,omitempty"`
}

func (document definitionDocument) definition() (Definition, error) {
	definition := Definition{
		Name:  document.Name,
		Input: document.Input,
		Nodes: make([]Node, 0, len(document.Nodes)),
	}

	for _, rawNode := range document.Nodes {
		timeout, err := parseDuration("timeout", rawNode.Timeout)
		if err != nil {
			return Definition{}, fmt.Errorf("node %q: %w", rawNode.ID, err)
		}
		backoff, err := parseDuration("retry.backoff", rawNode.Retry.Backoff)
		if err != nil {
			return Definition{}, fmt.Errorf("node %q: %w", rawNode.ID, err)
		}

		bindings := make(map[string]InputBinding, len(rawNode.Inputs))
		for name, binding := range rawNode.Inputs {
			bindings[name] = InputBinding{From: binding.From, Type: binding.Type}
		}
		definition.Nodes = append(definition.Nodes, Node{
			ID: rawNode.ID, When: rawNode.When, Join: rawNode.Join,
			Type:         rawNode.Type,
			DependsOn:    rawNode.DependsOn,
			Inputs:       bindings,
			Tool:         rawNode.Tool,
			Model:        rawNode.Model,
			Method:       rawNode.Method,
			URL:          rawNode.URL,
			Headers:      rawNode.Headers,
			Body:         rawNode.Body,
			SystemPrompt: rawNode.SystemPrompt,
			Prompt:       rawNode.Prompt,
			Timeout:      timeout,
			Retry: RetryPolicy{
				MaxAttempts: rawNode.Retry.attempts(rawNode.Type),
				Backoff:     backoff,
			},
			ExecutionPolicy:   rawNode.ExecutionPolicy,
			IdempotencyHeader: rawNode.IdempotencyHeader,
			CredentialID:      rawNode.CredentialID,
			OptionalSource:    rawNode.OptionalSource,
		})
	}
	return definition, nil
}

func parseDuration(field, value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", field, value, err)
	}
	return duration, nil
}

func decodeJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple documents are not allowed")
		}
		return err
	}
	return nil
}

func decodeYAML(data []byte, target any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple documents are not allowed")
		}
		return err
	}
	return nil
}

// Zero in the compiled policy means unspecified. Preserve the historical
// single attempt for an explicit max_attempts: 0.
func (r retryDocument) attempts(kind NodeType) int {
	if r.MaxAttempts == nil {
		return 0
	}
	if kind == NodeTypeHTTP && *r.MaxAttempts == 0 {
		return 1
	}
	return *r.MaxAttempts
}
