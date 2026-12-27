package verification

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
	"github.com/reuien/aetherflow/internal/transform"
)

// Evidence keeps the review decision separate from artifact freshness.
type Evidence struct {
	Link   t.Link   `json:"link"`
	Origin t.Origin `json:"origin,omitempty"`
	State  string   `json:"state"`
}

// Position describes the expected projection. Only current positions support reverse lookup.
type Position struct {
	t.Mapping
	EndLine int    `json:"end_line"`
	Symbol  string `json:"symbol,omitempty"`
	State   string `json:"state"`
}

type Lineage struct {
	root        t.Ref
	order       []t.Ref
	constraints map[t.Ref][]string
	neighbors   map[t.Ref][]t.Ref
	evidence    []Evidence
	positions   []Position
	results     []Result
	viewDrifts  []Result
}

func (x *Lineage) add(ref t.Ref, rules []m.Constraint) {
	x.order = append(x.order, ref)
	x.constraints[ref] = nil
	for _, rule := range rules {
		x.constraints[ref] = append(x.constraints[ref], rule.ID)
	}
}

// BuildLineage snapshots one scenario. Omitted artifacts have only expected locations.
// Compiler errors prevent ambiguous or dangling references from entering the index.
func BuildLineage(b compiler.Bundle, reviews []t.Review, actual *codegen.Artifact, views map[transform.View]transform.Artifact, facts map[string]string) (*Lineage, compiler.Diagnostics) {
	report := CheckScenario(b, reviews, actual, facts)
	if report.Diagnostics.HasErrors() {
		return nil, report.Diagnostics
	}
	g := b.Design
	x := &Lineage{root: t.Ref{Kind: t.Design, ID: g.ID}, constraints: make(map[t.Ref][]string), neighbors: make(map[t.Ref][]t.Ref), results: report.Results}
	x.add(x.root, nil)
	versions := map[string]int{}
	for _, r := range b.Requirements {
		ref := t.Ref{Kind: t.Requirement, ID: r.ID}
		x.add(ref, nil)
		for _, id := range r.Related {
			parent := t.Ref{Kind: t.Requirement, ID: id}
			x.neighbors[parent] = append(x.neighbors[parent], ref)
		}
		versions[r.ID] = r.Version
	}
	for _, s := range g.Schemas {
		ref := t.Ref{Kind: t.Schema, ID: s.Name}
		x.add(ref, nil)
		for _, field := range s.Fields {
			typ := &field.Type
			for typ.Kind == m.List {
				typ = typ.Items
			}
			if typ.Kind == m.Reference {
				dependency := t.Ref{Kind: t.Schema, ID: typ.Ref}
				x.neighbors[dependency] = append(x.neighbors[dependency], ref)
			}
		}
	}
	for _, c := range g.Contracts {
		ref := t.Ref{Kind: t.Contract, ID: c.ID}
		x.add(ref, nil)
		schema := t.Ref{Kind: t.Schema, ID: c.Type}
		if _, ok := x.constraints[schema]; ok {
			x.neighbors[schema] = append(x.neighbors[schema], ref)
		}
	}
	for _, op := range g.Operations {
		ref := t.Ref{Kind: t.Operation, ID: op.Name}
		x.add(ref, nil)
		for _, id := range []string{op.Input, op.Output} {
			contract := t.Ref{Kind: t.Contract, ID: id}
			x.neighbors[contract] = append(x.neighbors[contract], ref)
			x.neighbors[ref] = append(x.neighbors[ref], contract)
		}
	}
	if g.Behavior != nil {
		x.indexBehavior(g.Behavior)
	}
	contracts := map[m.Endpoint]t.Ref{}
	for _, n := range g.Nodes {
		ref := t.Ref{Kind: t.Node, ID: n.ID}
		x.add(ref, n.Constraints)
		for _, p := range n.Ports {
			if p.Contract == "" {
				continue
			}
			c := t.Ref{Kind: t.Contract, ID: p.Contract}
			contracts[m.Endpoint{Node: n.ID, Port: p.ID}] = c
			x.neighbors[c] = append(x.neighbors[c], ref)
		}
	}
	for _, e := range g.Edges {
		ref := t.Ref{Kind: t.Edge, ID: e.ID}
		x.add(ref, e.Constraints)
		for _, end := range []m.Endpoint{e.From, e.To} {
			n := t.Ref{Kind: t.Node, ID: end.Node}
			x.neighbors[n] = append(x.neighbors[n], ref)
			x.neighbors[ref] = append(x.neighbors[ref], n)
		}
		if c, ok := contracts[e.From]; ok {
			x.neighbors[c] = append(x.neighbors[c], ref)
		}
	}
	// A design-wide change can affect every generated declaration.
	x.neighbors[x.root] = slices.Clone(x.order[1:])
	x.indexReviews(b.TraceLinks(), reviews, versions, g.Version)
	return x.indexArtifacts(b, actual, views, report)
}

func (x *Lineage) indexReviews(links t.Links, reviews []t.Review, versions map[string]int, version int) {
	byLink := map[t.Link][]t.Review{}
	for _, v := range reviews {
		byLink[v.Link] = append(byLink[v.Link], v)
	}
	for _, l := range links {
		ev := Evidence{Link: l, State: "unreviewed"}
		records := byLink[l]
		if len(records) > 1 {
			ev.State = "conflict"
		} else if len(records) == 1 {
			v := records[0]
			ev.Origin = v.Origin
			switch {
			case !v.Valid():
				ev.State = "invalid"
			case v.DesignID != x.root.ID || v.DesignVersion != version || v.RequirementVersion != versions[l.RequirementID]:
				ev.State = "stale"
			case v.Status == t.Pending && v.Origin == t.Inferred:
				ev.State = "candidate"
			default:
				ev.State = string(v.Status)
			}
		}
		x.evidence = append(x.evidence, ev)
	}
}

func (x *Lineage) indexArtifacts(b compiler.Bundle, actual *codegen.Artifact, views map[transform.View]transform.Artifact, report Report) (*Lineage, compiler.Diagnostics) {
	for _, view := range []transform.View{transform.Architecture, transform.DataFlow} {
		expected, ds := transform.Mermaid(b, view)
		if ds.HasErrors() {
			return nil, ds
		}
		got, ok := views[view]
		state := "missing"
		if ok {
			state = "stale"
			if got.Mermaid == expected.Mermaid && slices.Equal(got.Mappings, expected.Mappings) {
				state = "current"
			} else {
				x.viewDrifts = append(x.viewDrifts, viewDrift(x.root, view, expected, got))
			}
		}
		for _, loc := range expected.Mappings {
			x.positions = append(x.positions, Position{Mapping: loc, EndLine: loc.Line, State: state})
		}
	}
	expected, ds := codegen.Generate(b)
	if ds.HasErrors() {
		return nil, ds
	}
	state := "missing"
	if actual != nil {
		state = "stale"
		for _, v := range report.Results {
			if v.Check == "artifact" && v.Status == Passed {
				state = "current"
			}
		}
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, expected.Path, expected.Source, parser.SkipObjectResolution)
	if err != nil {
		return nil, compiler.Diagnostics{{Level: compiler.Error, Code: "source_index", Element: x.root, Message: err.Error(), Suggestion: "检查 Go 生成产物"}}
	}
	for i, d := range file.Decls {
		// Generated types and enum constants each occupy one declaration.
		decl, ok := d.(*ast.GenDecl)
		if !ok || (decl.Tok != token.TYPE && decl.Tok != token.CONST) || len(decl.Specs) != 1 {
			return nil, compiler.Diagnostics{{Level: compiler.Error, Code: "source_index", Element: x.root, Message: "不能定位生成的声明", Suggestion: "检查声明与映射的一致性"}}
		}
		var name string
		switch spec := decl.Specs[0].(type) {
		case *ast.TypeSpec:
			name = spec.Name.Name
		case *ast.ValueSpec:
			name = spec.Names[0].Name
		}
		x.positions = append(x.positions, Position{Mapping: expected.Mappings[i], EndLine: fs.Position(d.End()).Line, Symbol: name, State: state})
	}
	return x, report.Diagnostics
}

func (x *Lineage) indexBehavior(b *m.Behavior) {
	schema := t.Ref{Kind: t.Schema, ID: b.Schema}
	for _, s := range b.States {
		ref := t.Ref{Kind: t.State, ID: s.ID}
		x.add(ref, nil)
		x.neighbors[schema] = append(x.neighbors[schema], ref)
	}
	for _, tr := range b.Transitions {
		ref := t.Ref{Kind: t.Transition, ID: tr.ID}
		x.add(ref, tr.Rules())
		for _, id := range []string{tr.From, tr.To} {
			state := t.Ref{Kind: t.State, ID: id}
			x.neighbors[state] = append(x.neighbors[state], ref)
			x.neighbors[ref] = append(x.neighbors[ref], state)
		}
		if tr.Operation != "" {
			op := t.Ref{Kind: t.Operation, ID: tr.Operation}
			x.neighbors[op] = append(x.neighbors[op], ref)
			x.neighbors[ref] = append(x.neighbors[ref], op)
		}
	}
	for _, inv := range b.Invariants {
		ref := t.Ref{Kind: t.Invariant, ID: inv.ID}
		x.add(ref, []m.Constraint{inv.Constraint})
		for _, s := range b.States {
			if inv.State == "" || inv.State == s.ID {
				state := t.Ref{Kind: t.State, ID: s.ID}
				x.neighbors[state] = append(x.neighbors[state], ref)
				x.neighbors[ref] = append(x.neighbors[ref], state)
			}
		}
	}
}
