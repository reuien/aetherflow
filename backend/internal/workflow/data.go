package workflow

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	NodeTypeExtract   NodeType = "extract"
	NodeTypeTransform NodeType = "transform"
	NodeTypeFilter    NodeType = "filter"
	NodeTypeMerge     NodeType = "merge"
)

func IsDataNode(t NodeType) bool {
	switch t {
	case NodeTypeIf, NodeTypeExtract, NodeTypeTransform, NodeTypeFilter, NodeTypeMerge:
		return true
	}
	return false
}

// ValidateDataNode validates configuration independently of runtime output values.
func ValidateDataNode(n Node) []ValidationError {
	var issues []ValidationError
	invalid := func(field, detail string) {
		issues = append(issues, ValidationError{Code: CodeInvalid, NodeID: n.ID, Field: field, Value: detail})
	}
	if len(n.DependsOn) == 0 || (n.Type != NodeTypeMerge && len(n.DependsOn) != 1) {
		invalid("depends_on", "extract/filter/if require exactly one dependency; merge requires at least one")
	}
	if len(n.Inputs) != 0 {
		invalid("inputs", "data nodes read direct dependency outputs")
	}
	optional := func(key string) {
		if value, ok := n.Body[key]; ok {
			if _, valid := value.(bool); !valid {
				invalid("body."+key, "expected boolean")
			}
		}
	}
	if n.Type == NodeTypeMerge {
		strategy, _ := n.Body["strategy"].(string)
		switch strategy {
		case "object", "concat", "summary":
		default:
			invalid("body.strategy", "expected object, concat or summary")
		}
		optional("skip_missing")
		if raw, configured := n.Body["paths"]; configured {
			paths, ok := raw.(map[string]any)
			if !ok {
				invalid("body.paths", "expected a map of dependency IDs to JSON Pointers")
			}
			keys := make([]string, 0, len(paths))
			for id := range paths {
				keys = append(keys, id)
			}
			sort.Strings(keys)
			for _, id := range keys {
				if !slices.Contains(n.DependsOn, id) {
					invalid("body.paths."+id, "expected a direct dependency")
				} else if !validPointer(paths[id]) {
					invalid("body.paths."+id, "expected a JSON Pointer")
				}
			}
		}
		return issues
	}
	if !validPointer(n.Body["path"]) {
		invalid("body.path", "expected a JSON Pointer (empty string selects the root)")
	}
	if n.Type != NodeTypeFilter && n.Type != NodeTypeIf {
		optional("allow_missing")
		return issues
	}
	operator, _ := n.Body["operator"].(string)
	if n.Type == NodeTypeIf {
		switch operator {
		case "empty":
			return issues
		case "gt", "lt", "gte", "lte":
			v := n.Body["value"]
			if v == nil || !isNumber(v) {
				invalid("body.value", "expected a number")
			}
			return issues
		case "neq":
			operator = "eq"
		}
	}
	switch operator {
	case "exists", "is_null", "truthy":
	case "eq":
		if _, ok := n.Body["value"]; !ok {
			invalid("body.value", "required for eq")
		}
	case "contains", "regex":
		value, ok := n.Body["value"].(string)
		if !ok || len(value) > 1024 {
			invalid("body.value", "expected a string of at most 1024 bytes")
			break
		}
		if operator == "regex" {
			if _, err := regexp.Compile(value); err != nil {
				invalid("body.value", fmt.Sprintf("invalid regex: %v", err))
			}
		}
	default:
		invalid("body.operator", "expected exists, is_null, truthy, eq, contains or regex")
	}
	return issues
}

var badPointerEscape = regexp.MustCompile(`~(?:[^01]|$)`)

func validPointer(raw any) bool {
	path, ok := raw.(string)
	return ok && len(path) <= 1024 && (path == "" || strings.HasPrefix(path, "/")) && !badPointerEscape.MatchString(path)
}

func numericOperator(value any) bool {
	op, _ := value.(string)
	return slices.Contains([]string{"gt", "lt", "gte", "lte"}, op)
}
