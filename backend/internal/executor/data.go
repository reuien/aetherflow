package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/reuien/aetherflow/internal/workflow"
)

func RegisterDataNodes(r *Registry) error {
	for _, t := range []workflow.NodeType{workflow.NodeTypeIf, workflow.NodeTypeStart, workflow.NodeTypeTemplate, workflow.NodeTypeOutput, workflow.NodeTypeExtract, workflow.NodeTypeTransform, workflow.NodeTypeFilter, workflow.NodeTypeMerge} {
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
	if n.Type != workflow.NodeTypeFilter && n.Type != workflow.NodeTypeIf {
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
		case "empty":
			switch x := value.(type) {
			case nil:
				matched = true
			case string:
				matched = x == ""
			case []any:
				matched = len(x) == 0
			case map[string]any:
				matched = len(x) == 0
			}
		case "gt", "gte", "lt", "lte":
			a, ok := decimal(value)
			b, valid := decimal(n.Body["value"])
			if !ok || !valid {
				return Result{}, fmt.Errorf("node %q: numeric comparison requires numbers", n.ID)
			}
			cmp := a.Cmp(b)
			matched = op == "gt" && cmp > 0 || op == "gte" && cmp >= 0 || op == "lt" && cmp < 0 || op == "lte" && cmp <= 0
		case "eq", "neq":
			left, err := json.Marshal(value)
			if err != nil {
				return Result{}, err
			}
			right, err := json.Marshal(n.Body["value"])
			if err != nil {
				return Result{}, err
			}
			matched = bytes.Equal(left, right)
			if n.Type == workflow.NodeTypeIf {
				if a, ok := decimal(value); ok {
					if b, valid := decimal(n.Body["value"]); valid {
						matched = a.Cmp(b) == 0
					}
				}
				if op == "neq" {
					matched = !matched
				}
			}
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
	if n.Type == workflow.NodeTypeIf {
		return Result{Output: map[string]any{"branch": strconv.FormatBool(matched), "matched": matched, "reason": reason, "value": value}}, nil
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
		if !ok && req.Node.Join == workflow.SelectedSuccess {
			continue
		}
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

// Bound precision and exponent before comparing JSON numbers, including int64 IDs.
func decimal(value any) (*big.Rat, bool) {
	switch value.(type) {
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
	default:
		return nil, false
	}
	raw := fmt.Sprint(value)
	if len(raw) > 1024 {
		return nil, false
	}
	if i := strings.IndexAny(raw, "eE"); i >= 0 {
		exp, e := strconv.Atoi(raw[i+1:])
		if e != nil || exp > 1024 || exp < -1024 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(raw)
}
