package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/reuien/aetherflow/internal/workflow"
)

func RegisterDataNodes(r *Registry) error {
	for _, t := range []workflow.NodeType{workflow.NodeTypeStart, workflow.NodeTypeTemplate, workflow.NodeTypeOutput, workflow.NodeTypeExtract, workflow.NodeTypeTransform, workflow.NodeTypeFilter, workflow.NodeTypeMerge} {
		if err := r.Register(t, ExecutorFunc(executeData)); err != nil {
			return err
		}
	}
	return nil
}

func executeData(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	n := req.Node
	switch n.Type {
	case workflow.NodeTypeStart:
		return Result{Output: req.WorkflowInput}, nil
	case workflow.NodeTypeTemplate:
		return Result{Output: n.Body["text"]}, nil
	case workflow.NodeTypeOutput:
		return Result{Output: n.Body["fields"]}, nil
	}
	if issues := workflow.ValidateDataNode(n); len(issues) > 0 {
		return Result{}, issues[0]
	}
	if n.Type == workflow.NodeTypeMerge {
		return mergeData(ctx, req)
	}
	value, present := req.DependencyOutputs[n.DependsOn[0]]
	path := n.Body["path"].(string)
	if present && path != "" {
		var err error
		value, present, err = selectData(ctx, value, path)
		if err != nil {
			return Result{}, err
		}
	}
	if n.Type != workflow.NodeTypeFilter {
		allow, _ := n.Body["allow_missing"].(bool)
		if !present && !allow {
			return Result{}, fmt.Errorf("node %q: path %q not found", n.ID, path)
		}
		return Result{Output: map[string]any{"found": present, "value": value}}, nil
	}
	op := n.Body["operator"].(string)
	matched := false
	if present {
		switch op {
		case "exists":
			matched = true
		case "is_null":
			matched = value == nil
		case "truthy":
			matched, _ = value.(bool)
		case "eq":
			left, err := json.Marshal(value)
			if err != nil {
				return Result{}, err
			}
			right, err := json.Marshal(n.Body["value"])
			if err != nil {
				return Result{}, err
			}
			matched = bytes.Equal(left, right)
		case "contains", "regex":
			input, ok := value.(string)
			if !ok {
				return Result{}, fmt.Errorf("node %q: %s requires a string at %q", n.ID, op, path)
			}
			pattern := n.Body["value"].(string)
			if op == "contains" {
				matched = strings.Contains(input, pattern)
			} else {
				matched = regexp.MustCompile(pattern).MatchString(input)
			}
		}
	}
	reason := "no_match"
	if !present {
		reason = "missing"
	} else if matched {
		reason = "matched"
	}
	if !matched {
		value = nil
	}
	return Result{Output: map[string]any{"matched": matched, "reason": reason, "value": value}}, nil
}

func selectData(ctx context.Context, value any, path string) (any, bool, error) {
	// Normalize typed HTTP responses and persisted JSON to the same shape.
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, false, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, false, err
	}
	for _, token := range strings.Split(path[1:], "/") {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if raw, ok := value.(string); ok && json.Valid([]byte(raw)) {
			d := json.NewDecoder(strings.NewReader(raw))
			d.UseNumber()
			if err := d.Decode(&value); err != nil {
				return nil, false, err
			}
		}
		key := strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
		switch object := value.(type) {
		case map[string]any:
			next, ok := object[key]
			if !ok {
				return nil, false, nil
			}
			value = next
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(object) || strconv.Itoa(i) != key {
				return nil, false, nil
			}
			value = object[i]
		default:
			return nil, false, nil
		}
	}
	return value, true, nil
}

func mergeData(ctx context.Context, req Request) (Result, error) {
	strategy := req.Node.Body["strategy"].(string)
	skip, _ := req.Node.Body["skip_missing"].(bool)
	paths, _ := req.Node.Body["paths"].(map[string]any)
	result := map[string]any{}
	items := []any{}
	for _, id := range req.Node.DependsOn {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		value, ok := req.DependencyOutputs[id]
		path, _ := paths[id].(string)
		if ok && path != "" {
			var err error
			value, ok, err = selectData(ctx, value, path)
			if err != nil {
				return Result{}, fmt.Errorf("node %q: dependency %q path %q: %w", req.Node.ID, id, path, err)
			}
		}
		if !ok || value == nil {
			if skip {
				continue
			}
			if path != "" {
				return Result{}, fmt.Errorf("node %q: dependency %q path %q is missing or null", req.Node.ID, id, path)
			}
			return Result{}, fmt.Errorf("node %q: dependency %q has no output", req.Node.ID, id)
		}
		switch strategy {
		case "summary":
			result[id] = value
		case "object", "concat":
			encoded, err := json.Marshal(value)
			if err != nil {
				return Result{}, err
			}
			// HTTP body is a string even when the selected content is JSON.
			if raw, isText := value.(string); path != "" && isText && json.Valid([]byte(raw)) {
				encoded = []byte(raw)
			}
			decoder := json.NewDecoder(bytes.NewReader(encoded))
			decoder.UseNumber()
			if strategy == "object" {
				var fields map[string]any
				if err := decoder.Decode(&fields); err != nil || fields == nil {
					return Result{}, fmt.Errorf("node %q: dependency %q must output an object at %q", req.Node.ID, id, path)
				}
				for key, v := range fields {
					result[key] = v
				}
			} else {
				var list []any
				if err := decoder.Decode(&list); err != nil || list == nil {
					return Result{}, fmt.Errorf("node %q: dependency %q must output a list at %q", req.Node.ID, id, path)
				}
				items = append(items, list...)
			}
		}
	}
	if strategy == "concat" {
		return Result{Output: items}, nil
	}
	return Result{Output: result}, nil
}
