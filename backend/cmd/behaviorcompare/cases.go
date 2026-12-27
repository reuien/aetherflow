package main

import (
	"fmt"
	"os"

	"github.com/reuien/aetherflow/internal/compiler"
	t "github.com/reuien/aetherflow/internal/traceability"
	v "github.com/reuien/aetherflow/internal/verification"
	"gopkg.in/yaml.v3"
)

// Expectations are independent of compiler diagnostics and observed counterexamples.
type location struct {
	Code        string `json:"code"`
	Element     t.Ref  `json:"element"`
	Requirement string `json:"requirement"`
	Step        int    `json:"step,omitempty"`
	Event       string `json:"event,omitempty"`
	Rule        string `json:"rule,omitempty"`
}
type trial struct {
	Name      string    `json:"name"`
	Dimension string    `json:"dimension"`
	Expected  v.Status  `json:"expected"`
	Target    *location `json:"target,omitempty"`
}

func cases(sample string) []trial {
	var rows []trial
	add := func(name, dim, code string, ref t.Ref, req string, step int, event, rule string) {
		rows = append(rows, trial{name, dim, v.Failed, &location{code, ref, req, step, event, rule}})
	}
	transition, operation, req := "approve", "Approve", "REQ-02"
	if sample == "room" {
		transition, operation, req = "close", "Close", "REQ-13"
	}
	add("dangling_target", "structure", "unknown_target", t.Ref{Kind: t.Transition, ID: transition}, req, 0, "", "")
	add("missing_contract", "contract", "invalid_input_contract", t.Ref{Kind: t.Operation, ID: operation}, req, 0, "", "")
	rows = append(rows, trial{"valid", "behavior", v.Passed, nil}, trial{"missing_actor", "behavior", v.Unknown, nil}, trial{"text_guard", "behavior", v.Unverified, nil})
	if sample == "purchase" {
		add("repeat", "behavior", "illegal_transition", t.Ref{Kind: t.State, ID: "approved"}, req, 3, "Approve", "")
		add("self_approval", "behavior", "precondition", t.Ref{Kind: t.Transition, ID: "approve"}, req, 2, "Approve", "no_self_approval")
		add("missing_signature", "behavior", "invariant", t.Ref{Kind: t.Invariant, ID: "signed"}, req, 2, "Approve", "signed")
	} else {
		rows = append(rows, trial{"rejoin", "behavior", v.Passed, nil})
		add("full_room", "behavior", "illegal_transition", t.Ref{Kind: t.State, ID: "occupied"}, "REQ-12", 3, "Join", "")
		add("close_occupied", "behavior", "illegal_transition", t.Ref{Kind: t.State, ID: "occupied"}, req, 3, "Close", "")
		add("join_closed", "behavior", "illegal_transition", t.Ref{Kind: t.State, ID: "closed"}, req, 3, "Join", "")
		add("owner_join", "behavior", "precondition", t.Ref{Kind: t.Transition, ID: "join"}, "REQ-12", 2, "Join", "distinct_guest")
		add("wrong_guest", "behavior", "guard", t.Ref{Kind: t.Transition, ID: "leave"}, "REQ-12", 3, "Leave", "guest_only")
		add("owner_changed", "behavior", "postcondition", t.Ref{Kind: t.Transition, ID: "leave"}, "REQ-11", 3, "Leave", "stable_owner")
		add("slot_not_released", "behavior", "invariant", t.Ref{Kind: t.Invariant, ID: "empty_slot"}, "REQ-12", 3, "Leave", "empty_slot")
		add("guest_close", "behavior", "guard", t.Ref{Kind: t.Transition, ID: "close"}, req, 4, "Close", "owner_only")
	}
	return rows
}

type fixture struct{ model, traces []byte }

func load(sample string) (fixture, error) {
	prefix := "examples/design/" + sample
	model, err := os.ReadFile(prefix + ".behavior.yaml")
	if err != nil {
		return fixture{}, err
	}
	traces, err := os.ReadFile(prefix + ".traces.yaml")
	return fixture{model, traces}, err
}

// Decode fresh copies to isolate nested maps and YAML aliases between trials.
func (f fixture) prepare(c trial) (compiler.Bundle, v.Trace, error) {
	var b compiler.Bundle
	var traces map[string]v.Trace
	var empty v.Trace
	if err := yaml.Unmarshal(f.model, &b); err != nil {
		return b, empty, err
	}
	if err := yaml.Unmarshal(f.traces, &traces); err != nil {
		return b, empty, err
	}
	if b.Design.Behavior == nil {
		return b, empty, fmt.Errorf("missing behavior")
	}
	name := c.Name
	switch name {
	case "missing_contract":
		for i, op := range b.Design.Operations {
			if op.Name == c.Target.Element.ID {
				b.Design.Operations[i].Input = "missing.v1"
				return b, empty, nil
			}
		}
	case "dangling_target":
		for i, tr := range b.Design.Behavior.Transitions {
			if tr.ID == c.Target.Element.ID {
				b.Design.Behavior.Transitions[i].To = "missing"
				return b, empty, nil
			}
		}
	case "text_guard":
		guard := "manager_only"
		if b.Design.ID == "room" {
			guard = "owner_only"
		}
		for _, tr := range b.Design.Behavior.Transitions {
			for i, g := range tr.Guards {
				if g.ID == guard {
					tr.Guards[i].Condition = nil
					name = "valid"
				}
			}
		}
	case "missing_actor":
		if b.Design.ID == "purchase" {
			for _, step := range traces["valid"].Steps {
				if step.Event == "Approve" && step.Input["reviewer"] != "" {
					delete(step.Input, "reviewer")
					name = "valid"
				}
			}
		}
	}
	trace, ok := traces[name]
	if !ok || len(trace.Steps) == 0 {
		return b, empty, fmt.Errorf("cannot prepare %s", c.Name)
	}
	return b, trace, nil
}
