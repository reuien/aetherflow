package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
)

const (
	NodeTypeStart    NodeType = "start"
	NodeTypeTemplate NodeType = "template"
	NodeTypeOutput   NodeType = "output"
)

type StartField struct {
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Default  any      `json:"default"`
	Options  []string `json:"options"`
}

var fieldName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_-]{0,63}$")

func (f StartField) accepts(v any) bool {
	if v == nil {
		return false
	}
	if f.Type == "select" {
		s, ok := v.(string)
		return ok && slices.Contains(f.Options, s)
	}
	return matchesInputType(v, f.Type)
}

func startFields(n Node) (map[string]StartField, error) {
	var fields map[string]StartField
	raw, err := json.Marshal(n.Body["fields"])
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&fields) != nil || fields == nil {
		return nil, fmt.Errorf("expected field definitions")
	}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		f := fields[k]
		if !fieldName.MatchString(k) || k == "__proto__" || k == "constructor" || k == "prototype" {
			return nil, fmt.Errorf("invalid field name")
		}
		if f.Type == "select" {
			seen := map[string]bool{}
			if len(f.Options) == 0 {
				return nil, fmt.Errorf("%s requires options", k)
			}
			for _, v := range f.Options {
				if v == "" || seen[v] {
					return nil, fmt.Errorf("%s invalid options", k)
				}
				seen[v] = true
			}
		} else if !slices.Contains([]string{"string", "number", "boolean"}, f.Type) || len(f.Options) > 0 {
			return nil, fmt.Errorf("%s invalid field type or options", k)
		}
		if f.Default != nil && !f.accepts(f.Default) {
			return nil, fmt.Errorf("%s invalid default", k)
		}
	}
	return fields, nil
}

func (d Definition) OutputID() string {
	for _, n := range d.Nodes {
		if n.Type == NodeTypeOutput {
			return n.ID
		}
	}
	return ""
}

// PrepareInput never mutates caller input. Legacy fields remain required.
func PrepareInput(d Definition, input map[string]any) (map[string]any, error) {
	for _, n := range d.Nodes {
		if n.Type != NodeTypeStart {
			continue
		}
		fields, err := startFields(n)
		if err != nil {
			return nil, ValidationErrors{{Code: CodeInvalid, NodeID: n.ID, Field: "body.fields", Value: err.Error()}}
		}
		out, err := applyFields(fields, input)
		if err != nil {
			return nil, err
		}
		legacy := maps.Clone(d.Input)
		if legacy == nil {
			legacy = map[string]string{}
		}
		for _, k := range slices.Sorted(maps.Keys(fields)) {
			f := fields[k]
			if _, ok := out[k]; !ok {
				continue
			}
			legacy[k] = f.Type
			if f.Type == "select" {
				legacy[k] = "string"
			}
		}
		return out, validateInput(Definition{Input: legacy}, out)
	}
	return input, validateInput(d, input)
}

func ValidateInput(d Definition, input map[string]any) error {
	_, err := PrepareInput(d, input)
	return err
}

func validateBasics(d Definition) (map[string]string, ValidationErrors) {
	schema := map[string]string{}
	maps.Copy(schema, d.Input)
	var issues ValidationErrors
	seen := map[NodeType]bool{}
	output := d.OutputID()
	for _, n := range d.Nodes {
		invalid := func(field, msg string) {
			issues = append(issues, ValidationError{Code: CodeInvalid, NodeID: n.ID, Field: field, Value: msg})
		}
		if output != "" && slices.Contains(n.DependsOn, output) {
			invalid("depends_on", "output must be terminal")
		}
		if n.Type == NodeTypeStart || n.Type == NodeTypeOutput {
			if seen[n.Type] {
				invalid("type", "only one "+string(n.Type)+" allowed")
			}
			seen[n.Type] = true
		}
		switch n.Type {
		case NodeTypeStart:
			if len(n.DependsOn)+len(n.Inputs) > 0 {
				invalid("depends_on", "start cannot receive input edges or bindings")
			}
			fields, err := startFields(n)
			if err != nil {
				invalid("body.fields", err.Error())
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(fields)) {
				if _, ok := d.Input[k]; ok {
					invalid("body.fields."+k, "already declared in input")
				}
				schema[k] = fields[k].Type
			}
		case NodeTypeTemplate:
			if t, _ := n.Body["text"].(string); t == "" {
				invalid("body.text", "template text required")
			}
		case NodeTypeOutput:
			if fields, _ := n.Body["fields"].(map[string]any); len(fields) == 0 {
				invalid("body.fields", "expected a non-empty object")
			}
		}
	}
	return schema, issues
}

// ApplyDefaults also supports direct scheduler callers without a run service.
func ApplyDefaults(n Node, input map[string]any) (map[string]any, error) {
	fields, err := startFields(n)
	if err != nil {
		return nil, err
	}
	return applyFields(fields, input)
}
func applyFields(fields map[string]StartField, input map[string]any) (map[string]any, error) {
	out := map[string]any{}
	maps.Copy(out, input)
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		f := fields[k]
		v, ok := out[k]
		if !ok && f.Default != nil {
			v, ok = f.Default, true
			out[k] = v
		}
		if f.Required && (!ok || v == "") {
			return nil, InputValidationErrors{{Code: InputCodeRequired, Field: k}}
		}
		if ok && !f.accepts(v) {
			return nil, InputValidationErrors{{Code: InputCodeType, Field: k, Expected: f.Type}}
		}
	}
	return out, nil
}
