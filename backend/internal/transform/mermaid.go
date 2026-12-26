// Package transform projects validated design models into derived views.
package transform

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	"github.com/reuien/aetherflow/internal/traceability"
)

type View string

const (
	Architecture View = "architecture"
	DataFlow     View = "data_flow"
)

type Artifact struct {
	Mermaid  string                 `json:"mermaid" yaml:"mermaid"`
	Mappings []traceability.Mapping `json:"mappings" yaml:"mappings"`
}

// Mermaid returns no partial artifact when the input has errors.
func Mermaid(b compiler.Bundle, view View) (Artifact, compiler.Diagnostics) {
	ds := compiler.Compile(b)
	if view != Architecture && view != DataFlow {
		ds = append(ds, compiler.Diagnostic{Level: compiler.Error, Code: "invalid_view", Element: traceability.Ref{Kind: traceability.Design, ID: b.Design.ID}, Message: "未知视图", Suggestion: "请选择 architecture 或 data_flow"})
	}
	if ds.HasErrors() {
		return Artifact{}, ds
	}
	var out Artifact
	var text strings.Builder
	text.WriteString("flowchart LR\n")
	emit := func(kind traceability.Kind, id, line string) {
		text.WriteString("  " + line + "\n")
		out.Mappings = append(out.Mappings, traceability.Mapping{Artifact: string(view), Line: len(out.Mappings) + 2, Element: traceability.Ref{Kind: kind, ID: id}})
	}
	used := make(map[string]bool)
	var edges []m.Edge
	for _, e := range b.Design.Edges {
		if (view == DataFlow) != (e.Kind == m.DataFlow) {
			continue
		}
		edges = append(edges, e)
		used[e.From.Node], used[e.To.Node] = true, true
	}
	ids := make(map[string]string)
	for i, n := range b.Design.Nodes {
		if view == DataFlow && !used[n.ID] {
			continue
		}
		id := fmt.Sprintf("n%d", i)
		ids[n.ID] = id
		shape := "[\"%s\"]"
		switch n.Kind {
		case m.Decision:
			shape = "{\"%s\"}"
		case m.DataStore:
			shape = "[(\"%s\")]"
		case m.Process:
			shape = "(\"%s\")"
		case m.ExternalEntity:
			shape = "([\"%s\"])"
		case m.Interface:
			shape = "[[\"%s\"]]"
		}
		emit(traceability.Node, n.ID, id+fmt.Sprintf(shape, label(n.Name)))
	}
	for _, e := range edges {
		arrow := "-->"
		if e.Kind == m.Dependency {
			arrow = "-.->"
		} else if e.Kind == m.Composition {
			arrow = "==>"
		}
		name := string(e.Kind)
		if e.Label != "" {
			name += ": " + e.Label
		}
		emit(traceability.Edge, e.ID, fmt.Sprintf("%s %s|\"%s\"| %s", ids[e.From.Node], arrow, label(name), ids[e.To.Node]))
	}
	out.Mermaid = text.String()
	return out, ds
}

// Keep untrusted labels on a single line. Mermaid uses decimal #NN; entities.
func label(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r):
			b.WriteByte(' ')
		case strings.ContainsRune("\"#&<>|%\u0060\\", r):
			fmt.Fprintf(&b, "#%d;", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
