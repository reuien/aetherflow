package workflow

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseJSONAndYAMLProduceEquivalentDefinitions(t *testing.T) {
	t.Parallel()

	jsonDefinition := parseFixture(t, "valid.json")
	yamlDefinition := parseFixture(t, "valid.yaml")

	assertDefinition(t, jsonDefinition)
	assertDefinition(t, yamlDefinition)

	if jsonDefinition.Name != yamlDefinition.Name || len(jsonDefinition.Nodes) != len(yamlDefinition.Nodes) {
		t.Fatalf("JSON and YAML definitions differ: JSON=%+v YAML=%+v", jsonDefinition, yamlDefinition)
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	t.Parallel()

	_, err := Parse([]byte(`{"name":"invalid","unknown":true,"nodes":[]}`), FormatJSON)
	if err == nil {
		t.Fatal("Parse() error = nil, want unknown field error")
	}
}

func TestParseRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		format Format
		data   string
	}{
		{name: "json", format: FormatJSON, data: `{"name":`},
		{name: "yaml", format: FormatYAML, data: "name: ["},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Parse([]byte(test.data), test.format); err == nil {
				t.Fatal("Parse() error = nil, want malformed input error")
			}
		})
	}
}

func TestParseRejectsUnsupportedFormat(t *testing.T) {
	t.Parallel()

	if _, err := Parse([]byte(`{}`), Format("toml")); err == nil {
		t.Fatal("Parse() error = nil, want unsupported format error")
	}
}

func parseFixture(t *testing.T, name string) Definition {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	definition, err := Parse(data, FormatFromExtension(filepath.Ext(name)))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return definition
}

func assertDefinition(t *testing.T, definition Definition) {
	t.Helper()

	if definition.Name != "research-workflow" {
		t.Errorf("Name = %q, want research-workflow", definition.Name)
	}
	if definition.Input["query"] != "string" {
		t.Errorf("Input[query] = %q, want string", definition.Input["query"])
	}
	if len(definition.Nodes) != 2 {
		t.Fatalf("len(Nodes) = %d, want 2", len(definition.Nodes))
	}
	if definition.Nodes[1].Timeout != 30*time.Second {
		t.Errorf("Timeout = %v, want 30s", definition.Nodes[1].Timeout)
	}
	if definition.Nodes[1].Retry.MaxAttempts != 3 {
		t.Errorf("Retry.MaxAttempts = %d, want 3", definition.Nodes[1].Retry.MaxAttempts)
	}
}
