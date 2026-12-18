package workflow

import (
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Variables are data, never expressions. Render exactly once, before dispatch.
var reference = regexp.MustCompile(`^(input|workflow|dependencies)\.[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*$`)
var variableStart = regexp.MustCompile(`\{\{\s*(input|workflow|dependencies)\.`)

type renderer struct {
	resolver        fieldResolver
	node            Node
	schema          map[string]string // non-nil for static validation
	input, upstream map[string]any
	remaining       int
}

func (r *renderer) problem(field, why string) error {
	return ValidationErrors{{NodeID: r.node.ID, Code: CodeInvalid, Field: field, Value: why}}
}
func (r *renderer) lookup(field, key string) (any, error) {
	if len(key) > 256 || !reference.MatchString(key) {
		return nil, r.problem(field, "invalid variable path")
	}
	parts := strings.Split(key, ".")
	var source any = r.input
	if parts[0] == "dependencies" {
		if !slices.Contains(r.node.DependsOn, parts[1]) {
			return nil, r.problem(field, "not a direct dependency: "+parts[1])
		}
		source = r.upstream
	} else if r.schema != nil {
		if _, ok := r.schema[parts[1]]; !ok {
			return nil, r.problem(field, "unknown input: "+parts[1])
		}
	}
	if r.schema != nil {
		if r.node.Type == NodeTypeIf && field == "body.value" && numericOperator(r.node.Body["operator"]) {
			return 0, nil
		}
		return "", nil
	}
	v, ok := r.resolver.resolve(source, parts[1:])
	if !ok || v == nil {
		return nil, r.problem(field, "missing variable: "+key)
	}
	return v, nil
}

func (r *renderer) expand(field, s string, typed bool) (any, error) {
	if !strings.Contains(s, "{{") || (r.node.Type != NodeTypeTemplate && r.node.Type != NodeTypeOutput && !variableStart.MatchString(s)) {
		return s, nil
	}
	if field == "url" {
		prefix, _, _ := strings.Cut(s, "{{")
		u, err := url.Parse(prefix)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || (u.Path == "" && !strings.Contains(prefix, "?")) || strings.Contains(s, "#") {
			return nil, r.problem(field, "variables require a fixed HTTP(S) host and a path or query")
		}
	}
	var out strings.Builder
	query := false
	for {
		before, tail, found := strings.Cut(s, "{{")
		out.WriteString(before)
		if !found {
			break
		}
		query = query || strings.Contains(before, "?")
		key, rest, closed := strings.Cut(tail, "}}")
		if !closed {
			return nil, r.problem(field, "unclosed variable")
		}
		v, err := r.lookup(field, strings.TrimSpace(key))
		if err != nil {
			return nil, err
		}
		text, scalar := v.(string)
		if !scalar {
			b, err := json.Marshal(v)
			if err != nil {
				return nil, r.problem(field, "invalid variable value")
			}
			text = string(b)
		}
		if field == "url" {
			if query {
				text = url.QueryEscape(text)
			} else {
				if text == "." || text == ".." {
					return nil, r.problem(field, "invalid path segment")
				}
				text = url.PathEscape(text)
			}
		}
		r.remaining -= len(text) + 1
		if r.remaining < 0 {
			return nil, r.problem(field, "variable expansion exceeds 4 MiB")
		}
		if typed && out.Len() == 0 && rest == "" {
			return v, nil
		}
		out.WriteString(text)
		s = rest
	}
	return out.String(), nil
}
func (r *renderer) walk(field string, value any, depth int) (any, error) {
	if depth > 64 {
		return nil, r.problem(field, "maximum nesting depth exceeded")
	}
	switch x := value.(type) {
	case string:
		return r.expand(field, x, field != "body.text" || r.node.Type != NodeTypeTemplate)
	case map[string]any:
		out := make(map[string]any, len(x))
		for _, key := range slices.Sorted(maps.Keys(x)) {
			v, err := r.walk(field+"."+key, x[key], depth+1)
			if err != nil {
				return nil, err
			}
			out[key] = v
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			v, err := r.walk(field, item, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	return value, nil
}

func (r *renderer) render() (Node, error) {
	n := r.node
	r.remaining = 4 << 20
	if n.Type == NodeTypeStart {
		return n, nil
	}
	if n.Type == NodeTypeHTTP {
		v, err := r.expand("url", n.URL, false)
		if err != nil {
			return n, err
		}
		n.URL = v.(string)
		n.Headers = maps.Clone(n.Headers)
		for _, key := range slices.Sorted(maps.Keys(n.Headers)) {
			v, err := r.expand("headers."+key, n.Headers[key], false)
			if err != nil {
				return n, err
			}
			if strings.ContainsAny(v.(string), "\r\n\x00") {
				return n, r.problem("headers."+key, "invalid header value")
			}
			n.Headers[key] = v.(string)
		}
	}
	if n.Type == NodeTypeLLM {
		v, err := r.expand("prompt", n.Prompt, false)
		if err != nil {
			return n, err
		}
		n.Prompt = v.(string)
	}
	if n.Body != nil && (IsDataNode(n.Type) || n.Type == NodeTypeHTTP || n.Type == NodeTypeTemplate || n.Type == NodeTypeOutput) {
		v, err := r.walk("body", n.Body, 0)
		if err != nil {
			return n, err
		}
		n.Body = v.(map[string]any)
	}
	return n, nil
}

func ResolveVariables(n Node, input, upstream map[string]any) (Node, error) {
	return (&renderer{node: n, input: input, upstream: upstream}).render()
}
