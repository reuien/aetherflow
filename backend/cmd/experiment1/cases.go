package main

import (
	"fmt"
	"io/fs"
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
	"github.com/reuien/aetherflow/internal/transform"
	"gopkg.in/yaml.v3"
)

type fixture struct {
	bundle  compiler.Bundle
	reviews []t.Review
	facts   map[string]string
	goFile  codegen.Artifact
	views   map[transform.View]transform.Artifact
}

type inputs struct{ design, reviews, scenarios []byte }

func load(dir fs.FS) (inputs, error) {
	var in inputs
	for _, file := range []struct {
		name string
		dst  *[]byte
	}{
		{"purchase.yaml", &in.design}, {"purchase.reviews.yaml", &in.reviews}, {"purchase.scenarios.yaml", &in.scenarios},
	} {
		data, err := fs.ReadFile(dir, file.name)
		if err != nil {
			return inputs{}, err
		}
		*file.dst = data
	}
	return in, nil
}

// Decode independently so a mutated port, mapping or fact cannot leak between trials.
func (in inputs) baseline() (*fixture, error) {
	f := &fixture{views: make(map[transform.View]transform.Artifact)}
	var cases map[string]map[string]string
	if err := yaml.Unmarshal(in.design, &f.bundle); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(in.reviews, &f.reviews); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(in.scenarios, &cases); err != nil {
		return nil, err
	}
	f.facts = cases["valid"]
	if f.facts["reviewer.id"] == "" || f.facts["request.applicant_id"] == "" || f.facts["authorization.result"] != "allowed" || f.facts["reviewer.id"] == f.facts["request.applicant_id"] {
		return nil, fmt.Errorf("invalid purchase control facts")
	}
	a, d := codegen.Generate(f.bundle)
	if d.HasErrors() {
		return nil, fmt.Errorf("invalid baseline: %v", d)
	}
	f.goFile = a
	for _, v := range []transform.View{transform.Architecture, transform.DataFlow} {
		view, d := transform.Mermaid(f.bundle, v)
		if d.HasErrors() {
			return nil, fmt.Errorf("generate %s: %v", v, d)
		}
		f.views[v] = view
	}
	return f, nil
}

type expectation struct {
	Code        string `json:"code"`
	Element     t.Ref  `json:"element"`
	Requirement string `json:"requirement"`
	Constraint  string `json:"constraint,omitempty"`
	Artifact    string `json:"artifact,omitempty"`
	Line        int    `json:"line,omitempty"`
}

type trial struct {
	name string
	want expectation
}

func trials() []trial {
	node := func(id string) t.Ref { return t.Ref{Kind: t.Node, ID: id} }
	edge := func(id string) t.Ref { return t.Ref{Kind: t.Edge, ID: id} }
	return []trial{
		{"control", expectation{}},
		{"direction", expectation{Code: "port_direction", Element: edge("application"), Requirement: "REQ-01"}},
		{"contract", expectation{Code: "contract_mismatch", Element: edge("application"), Requirement: "REQ-01"}},
		{"self", expectation{Code: "constraint_violation", Element: node("authorize"), Requirement: "REQ-02", Constraint: "no_self_approval"}},
		{"denied", expectation{Code: "constraint_violation", Element: edge("update"), Requirement: "REQ-02", Constraint: "authorized"}},
		{"invalidated", expectation{Code: "review_invalidated", Element: node("register"), Requirement: "REQ-01"}},
		{"expired", expectation{Code: "review_stale", Element: node("authorize"), Requirement: "REQ-02"}},
		{"source", expectation{Code: "go_artifact_drift", Element: node("api"), Requirement: "REQ-02"}},
		{"go-map", expectation{Code: "go_artifact_drift", Element: edge("update"), Requirement: "REQ-02"}},
		{"view", expectation{Code: "view_text_drift", Element: node("register"), Requirement: "REQ-01"}},
		{"view-map", expectation{Code: "view_mapping_drift", Element: edge("update"), Requirement: "REQ-02"}},
	}
}

// Determine the expected location before mutation, independently of the diagnostic.
func (tc *trial) inject(f *fixture) error {
	w := &tc.want
	switch tc.name {
	case "control":
		return nil
	case "direction", "contract":
		for _, n := range f.bundle.Design.Nodes {
			if n.ID != "employee" {
				continue
			}
			for i := range n.Ports {
				p := &n.Ports[i]
				if p.ID != "submit" || p.Direction != m.Output || p.Contract != "request.v1" {
					continue
				}
				if tc.name == "direction" {
					p.Direction = m.Input
				} else {
					p.Contract = ""
				}
				return nil
			}
		}
	case "self":
		f.facts["reviewer.id"] = f.facts["request.applicant_id"]
		return nil
	case "denied":
		f.facts["authorization.result"] = "denied"
		return nil
	case "expired", "invalidated":
		for i := range f.reviews {
			r := &f.reviews[i]
			if r.Link.Element != w.Element || r.Link.RequirementID != w.Requirement {
				continue
			}
			if tc.name == "expired" {
				r.RequirementVersion++
			} else if r.Status != t.Invalidated {
				r.Status = t.Invalidated
			} else {
				break
			}
			return nil
		}
	case "source", "view":
		view := f.views[transform.Architecture]
		text, token := f.goFile.Source, "Handle("
		w.Artifact = f.goFile.Path
		if tc.name == "view" {
			text, token = view.Mermaid, "登记申请"
			w.Artifact = string(transform.Architecture)
		}
		if strings.Count(text, token) != 1 {
			break
		}
		before, after, _ := strings.Cut(text, token)
		w.Line = 1 + strings.Count(before, "\n")
		if tc.name == "source" {
			f.goFile.Source = before + "secret-injection(" + after
		} else {
			view.Mermaid = before + "secret-injection" + after
			f.views[transform.Architecture] = view
		}
		return nil
	case "go-map", "view-map":
		ms := f.goFile.Mappings
		if tc.name == "view-map" {
			ms = f.views[transform.DataFlow].Mappings
		}
		for i, loc := range ms {
			if loc.Element != w.Element {
				continue
			}
			w.Line, w.Artifact = loc.Line, loc.Artifact
			if tc.name == "go-map" {
				ms[i].Line++
			} else {
				ms[i].Element.ID = "secret-injection"
			}
			return nil
		}
	}
	return fmt.Errorf("injection target missing or ambiguous: %s", tc.name)
}
