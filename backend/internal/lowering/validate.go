package lowering

import (
	"bytes"
	"encoding/json"

	"github.com/reuien/aetherflow/internal/compiler"
	t "github.com/reuien/aetherflow/internal/traceability"
)

func problem(ref t.Ref, ids []string, code, msg string) compiler.Diagnostic {
	return compiler.Diagnostic{Level: compiler.Error, Code: code, Element: ref, Requirements: ids, Message: msg, Suggestion: "依据当前设计修订重新生成单次转移计划"}
}

// The wire order is topological by contract. Requiring every dependency
// to precede its consumer rules out self loops and longer cycles in O(V+E).
func graphError(p *Plan) *compiler.Diagnostic {
	seen := map[string]bool{}
	for _, s := range p.Steps {
		invalid := s.ID == "" || seen[s.ID]
		deps := map[string]bool{}
		for _, id := range s.Needs {
			if !seen[id] || deps[id] {
				invalid = true
			}
			deps[id] = true
		}
		if invalid {
			d := problem(t.Ref{Kind: t.Transition, ID: p.Transition}, nil, "invalid_plan_dependency", "计划含重复步骤、重复依赖、悬空引用或非拓扑序依赖")
			return &d
		}
		seen[s.ID] = true
	}
	return nil
}

// Validate checks the candidate against a fresh canonical projection. Never
// use the submitted plan's provenance to attribute drift to an element.
func Validate(b compiler.Bundle, got Plan) compiler.Diagnostics {
	want, ds := Lower(b, got.Transition)
	if want == nil {
		if !ds.HasErrors() {
			ds = append(ds, problem(t.Ref{Kind: t.Transition, ID: got.Transition}, nil, "unexpected_plan", "未声明动作的转移无法提供可执行计划"))
		}
		return ds
	}
	root := want.Steps[0]
	if d := graphError(&got); d != nil {
		d.Requirements = root.Requirements
		return append(ds, *d)
	}
	steps := got.Steps
	got.Steps = want.Steps
	if !same(got, *want) {
		return append(ds, problem(root.Element, root.Requirements, "plan_contract_drift", "设计版本、状态、操作契约或读写集合不一致"))
	}
	for i, s := range want.Steps {
		if i >= len(steps) || !same(steps[i], s) {
			return append(ds, problem(s.Element, s.Requirements, "plan_step_drift", "步骤或分支与当前设计不一致："+s.ID))
		}
	}
	if len(steps) > len(want.Steps) {
		return append(ds, problem(root.Element, root.Requirements, "plan_step_drift", "计划含额外步骤"))
	}
	return ds
}

// Compare wire values so YAML ints and JSON int64 literals agree.
func same(a, b any) bool {
	x, err := json.Marshal(a)
	y, other := json.Marshal(b)
	return err == nil && other == nil && bytes.Equal(x, y)
}
