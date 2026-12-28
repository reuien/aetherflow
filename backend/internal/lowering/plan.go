// Package lowering projects one compiled business transition to a finite
// dependency graph. It has no dependency on the workflow engine.
package lowering

import (
	"encoding/json"
	"slices"

	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

type Plan struct {
	DesignID    string       `json:"design_id"`
	Version     int          `json:"version"`
	Transition  string       `json:"transition"`
	From        string       `json:"from"`
	To          string       `json:"to"`
	Event       string       `json:"event"`
	Operation   string       `json:"operation,omitempty"`
	Input       string       `json:"input,omitempty"`
	Output      string       `json:"output,omitempty"`
	StateSchema string       `json:"state_schema"`
	Contracts   []m.Contract `json:"contracts,omitempty"`
	Schemas     []m.Schema   `json:"schemas"`
	Reads       []string     `json:"reads"`
	Writes      []string     `json:"writes"`
	Frame       []string     `json:"frame"`
	Steps       []Step       `json:"steps"`
}

// Route selects the outcome of the dependencies, not another business event.
type Route string

const (
	AllPassed  Route = "all_passed"
	Authorized Route = "authorized"
	Rejected   Route = "rejected"
	Abort      Route = "any_unhandled_failure_or_unresolved"
	// Decide combines all entry verdicts. A declared rejection consumes only
	// its matching failure, never an unknown or unverified verdict.
	Decide Route = "evaluate_entry"
)

// Needs are incoming edges. AllPassed requires all named predecessors to
// succeed. An inactive branch is skipped, never treated as passed or failed.
// Commit alone advances From to To. Reject and rollback retain From.
type Step struct {
	ID           string        `json:"id"`
	Kind         string        `json:"kind"`
	Needs        []string      `json:"needs,omitempty"`
	When         Route         `json:"when"`
	Element      t.Ref         `json:"element"`
	Requirements []string      `json:"requirements,omitempty"`
	Rule         *m.Constraint `json:"rule,omitempty"`
	Effect       *m.Effect     `json:"effect,omitempty"`
}

// Lower returns nil with a warning for observation-only transitions.
// There is no deterministic update to infer from a postcondition alone.
func Lower(b compiler.Bundle, id string) (*Plan, compiler.Diagnostics) {
	ds := compiler.Compile(b)
	if ds.HasErrors() {
		return nil, ds
	}
	if machine := b.Design.Behavior; machine != nil {
		for _, tr := range machine.Transitions {
			if tr.ID != id {
				continue
			}
			ref := t.Ref{Kind: t.Transition, ID: id}
			if len(tr.Effects) == 0 {
				return nil, append(ds, compiler.Diagnostic{Level: compiler.Warning, Code: "no_effects", Element: ref, Requirements: b.TraceLinks().RequirementsFor(ref), Message: "转移仅支持观测校验", Suggestion: "声明 effects 后再降级"})
			}
			p := project(b, tr, ref)
			// Detach nested rules, literal sources, enum slices and range pointers.
			raw, err := json.Marshal(p)
			var detached Plan
			if err != nil || json.Unmarshal(raw, &detached) != nil {
				return nil, append(ds, problem(ref, nil, "plan_encoding", "计划无法独立序列化"))
			}
			if d := graphError(&detached); d != nil {
				return nil, append(ds, *d)
			}
			return &detached, ds
		}
	}
	return nil, append(ds, problem(t.Ref{Kind: t.Transition, ID: id}, nil, "unknown_transition", "找不到指定转移"))
}

func project(b compiler.Bundle, tr m.Transition, ref t.Ref) *Plan {
	g := b.Design
	links := b.TraceLinks()
	analysis := compiler.AnalyzeEffects(g, tr)
	p := &Plan{DesignID: g.ID, Version: g.Version, Transition: tr.ID, From: tr.From, To: tr.To,
		Event: tr.Trigger(), Operation: tr.Operation, StateSchema: g.Behavior.Schema,
		Reads: analysis.Reads, Writes: analysis.Writes, Frame: analysis.Frame}
	ids := links.RequirementsFor(ref)
	for _, op := range g.Operations {
		if op.Name != tr.Operation {
			continue
		}
		p.Input, p.Output = op.Input, op.Output
		for _, id := range links.RequirementsFor(t.Ref{Kind: t.Operation, ID: op.Name}) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	schemas := map[string]bool{p.StateSchema: true}
	for _, c := range g.Contracts {
		if c.ID == p.Input || c.ID == p.Output {
			p.Contracts = append(p.Contracts, c)
			schemas[c.Type] = true
		}
	}
	for _, s := range g.Schemas {
		if schemas[s.Name] {
			p.Schemas = append(p.Schemas, s)
		}
	}
	add := func(kind string, when Route, needs []string, rule *m.Constraint, e *m.Effect) string {
		s := Step{ID: kind, Kind: kind, When: when, Needs: needs, Rule: rule, Effect: e, Element: ref, Requirements: ids}
		if rule != nil {
			s.ID += ":" + rule.ID
			if kind == "source_invariant" || kind == "invariant" {
				s.Element = t.Ref{Kind: t.Invariant, ID: rule.ID}
				s.Requirements = links.RequirementsFor(s.Element)
			}
		}
		if e != nil && kind != "authorize" {
			s.ID += ":" + e.ID
		}
		p.Steps = append(p.Steps, s)
		return s.ID
	}
	snapshot := add("snapshot", AllPassed, nil, nil, nil)
	entry := []string{add("input_contract", AllPassed, []string{snapshot}, nil, nil)}
	for _, inv := range g.Behavior.Invariants {
		if inv.State == "" || inv.State == tr.From {
			entry = append(entry, add("source_invariant", AllPassed, []string{snapshot}, &inv.Constraint, nil))
		}
	}
	for _, rule := range tr.Guards {
		entry = append(entry, add("guard", AllPassed, []string{snapshot}, &rule, nil))
	}
	for _, rule := range tr.Preconditions {
		entry = append(entry, add("precondition", AllPassed, []string{snapshot}, &rule, nil))
	}
	var rejection *m.Effect
	for _, e := range tr.Effects {
		if e.Kind == m.Reject {
			rejection = &e
		}
	}
	gate := add("authorize", Decide, entry, nil, rejection)
	// Only the gate decides whether a failed guard was handled. Rollback
	// must never race the corresponding business rejection.
	abort := []string{gate}
	if rejection != nil {
		// Rejection has an empty write set, including no success receipt.
		// Its frame covers the entire state, not just the success-path Frame.
		preserve := add("reject_frame", Rejected, []string{gate}, nil, nil)
		code := add("reject_contract", Rejected, []string{gate}, nil, nil)
		add("reject", AllPassed, []string{preserve, code}, nil, rejection)
		abort = append(abort, preserve, code)
	}
	onlyReject := rejection != nil && rejection.OnFailure == ""
	if !onlyReject {
		var actions []string
		for _, e := range tr.Effects {
			if e.Kind != m.Reject {
				actions = append(actions, add(string(e.Kind), Authorized, []string{gate}, nil, &e))
			}
		}
		abort = append(abort, actions...)
		route := AllPassed
		if len(actions) == 0 {
			actions = []string{gate}
			route = Authorized
		}
		candidate := add("candidate", route, actions, nil, nil)
		checks := []string{add("result_contract", AllPassed, []string{candidate}, nil, nil), add("frame", AllPassed, []string{candidate}, nil, nil)}
		for _, rule := range tr.Postconditions {
			checks = append(checks, add("postcondition", AllPassed, []string{candidate}, &rule, nil))
		}
		for _, inv := range g.Behavior.Invariants {
			if inv.State == "" || inv.State == tr.To {
				checks = append(checks, add("invariant", AllPassed, []string{candidate}, &inv.Constraint, nil))
			}
		}
		abort = append(abort, candidate)
		abort = append(abort, checks...)
		add("commit", AllPassed, checks, nil, nil)
	}
	add("rollback", Abort, abort, nil, nil)
	return p
}
