package workflow

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// BindingError identifies a runtime failure while resolving one node input.
type BindingError struct {
	NodeID   string
	Input    string
	Source   string
	Expected string
	Missing  bool
}

func (bindingError BindingError) Error() string {
	prefix := fmt.Sprintf("node %q input %q: source %q", bindingError.NodeID, bindingError.Input, bindingError.Source)
	if bindingError.Missing {
		return prefix + " not found"
	}
	return fmt.Sprintf("%s type mismatch (expected %s)", prefix, bindingError.Expected)
}

// ResolveNodeInputs deterministically resolves a node's explicit bindings.
func ResolveNodeInputs(node Node, workflowInput, dependencyOutputs map[string]any) (map[string]any, error) {
	if len(node.Inputs) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(node.Inputs))
	for name := range node.Inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	var resolver fieldResolver
	resolved := make(map[string]any, len(names))
	for _, name := range names {
		binding := node.Inputs[name]
		parts := strings.Split(binding.From, ".")
		var current any
		var path []string
		if parts[0] == "workflow" || parts[0] == "input" {
			current, path = workflowInput, parts[1:]
		} else {
			current, path = dependencyOutputs, parts[1:]
		}
		value, ok := resolver.resolve(current, path)
		if !ok || value == nil {
			return nil, BindingError{NodeID: node.ID, Input: name, Source: binding.From, Missing: true}
		}
		if binding.Type != "" && !matchesInputType(value, binding.Type) {
			return nil, BindingError{NodeID: node.ID, Input: name, Source: binding.From, Expected: binding.Type}
		}
		resolved[name] = value
	}
	return resolved, nil
}

// HTTP body remains a string when bound as a whole. Decode it only when
// descending into JSON, once per binding pass, without changing stored output.
type fieldResolver struct {
	bodies       map[string]any
	decodedBytes int
}

func (r *fieldResolver) body(raw string) (any, bool) {
	if cached, ok := r.bodies[raw]; ok {
		return cached, true
	}
	if len(raw) > (8<<20)-r.decodedBytes {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if decoder.Decode(&decoded) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, false
	}
	if r.bodies == nil {
		r.bodies = make(map[string]any)
	}
	r.decodedBytes += len(raw)
	r.bodies[raw] = decoded
	return decoded, true
}

func (r *fieldResolver) resolve(value any, path []string) (any, bool) {
	current := reflect.ValueOf(value)
	for index, field := range path {
		current = bindingTarget(current)
		if !current.IsValid() {
			return nil, false
		}
		if current.Kind() == reflect.String && index > 0 && path[index-1] == "body" {
			decoded, ok := r.body(current.String())
			if !ok {
				return nil, false
			}
			current = reflect.ValueOf(decoded)
		}
		switch current.Kind() {
		case reflect.Slice, reflect.Array:
			i, err := strconv.Atoi(field)
			if err != nil || i < 0 || i >= current.Len() {
				return nil, false
			}
			current = current.Index(i)
		case reflect.Map:
			if current.Type().Key().Kind() != reflect.String {
				return nil, false
			}
			current = current.MapIndex(reflect.ValueOf(field).Convert(current.Type().Key()))
		case reflect.Struct:
			var found reflect.Value
			for index := 0; index < current.NumField(); index++ {
				structField := current.Type().Field(index)
				jsonName, _, _ := strings.Cut(structField.Tag.Get("json"), ",")
				if !structField.IsExported() || jsonName == "-" {
					continue
				}
				if structField.Name == field || jsonName == field {
					found = current.Field(index)
					break
				}
			}
			current = found
		default:
			return nil, false
		}
	}
	if !current.IsValid() || !current.CanInterface() {
		return nil, false
	}
	// Check terminal indirection without changing the value delivered to executors.
	if !bindingTarget(current).IsValid() {
		return nil, false
	}
	return current.Interface(), true
}

func bindingTarget(value reflect.Value) reflect.Value {
	var seen map[reflect.Value]struct{}
	for value.Kind() == reflect.Interface || value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return reflect.Value{}
		}
		if value.Kind() == reflect.Pointer {
			if _, exists := seen[value]; exists {
				return reflect.Value{}
			}
			if seen == nil {
				seen = make(map[reflect.Value]struct{})
			}
			seen[value] = struct{}{}
		}
		value = value.Elem()
	}
	return value
}
