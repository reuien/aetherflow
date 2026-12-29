package verification

import (
	"maps"
	"slices"

	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	"github.com/reuien/aetherflow/internal/lowering"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// PlanRun carries replayable observations separately from the last committed
// state. Neither business values nor the raw replay input belong in reports.
type PlanRun struct {
	Status      Verdict              `json:"status"`
	State       string               `json:"state"`
	Completed   int                  `json:"completed"`
	Events      []PlanEvent          `json:"events,omitempty"`
	Diagnostics compiler.Diagnostics `json:"diagnostics,omitempty"`
	Trace       Trace                `json:"-" yaml:"-"`
	Committed   map[string]string    `json:"-" yaml:"-"`
}

type PlanEvent struct {
	Step       int        `json:"step"`
	Event      string     `json:"event"`
	Transition string     `json:"transition"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	Outcome    string     `json:"outcome"`
	Rejection  string     `json:"rejection,omitempty"`
	Status     Verdict    `json:"status"`
	Steps      []PlanNode `json:"steps"`
}

type PlanNode struct {
	ID           string   `json:"id"`
	Status       Verdict  `json:"status,omitempty"`
	Skipped      bool     `json:"skipped,omitempty"`
	Element      t.Ref    `json:"element"`
	Requirements []string `json:"requirements,omitempty"`
}

type planKey struct{ state, event string }

// RunPlans evaluates a sequence from the design's initial state. Plans may be
// reused across events. Supplied observations are assertions, never writes.
func RunPlans(b compiler.Bundle, plans []lowering.Plan, input Trace) PlanRun {
	run := PlanRun{Status: Blocked, Diagnostics: compiler.Compile(b)}
	if run.Diagnostics.HasErrors() {
		return run
	}
	index := map[planKey]lowering.Plan{}
	for _, p := range plans {
		for _, d := range lowering.Validate(b, p) {
			if d.Level == compiler.Error {
				run.Diagnostics = append(run.Diagnostics, d)
			}
		}
		k := planKey{p.From, p.Event}
		if _, ok := index[k]; ok {
			run.Diagnostics = append(run.Diagnostics, compiler.Diagnostic{Level: compiler.Error, Code: "duplicate_plan", Element: t.Ref{Kind: t.Transition, ID: p.Transition}, Message: "同一状态和事件提供了多个计划", Suggestion: "每个转移只提供一个计划"})
		}
		index[k] = p
	}
	if run.Diagnostics.HasErrors() {
		return run
	}
	run.Status = NotVerified
	machine := b.Design.Behavior
	if machine == nil {
		return run
	}
	for _, s := range machine.States {
		if s.Initial {
			run.State = s.ID
		}
	}
	run.Trace.Initial = maps.Clone(input.Initial)
	run.Committed = maps.Clone(input.Initial)
	transitions := map[planKey]m.Transition{}
	for _, tr := range machine.Transitions {
		transitions[planKey{tr.From, tr.Trigger()}] = tr
	}
	for i, raw := range input.Steps {
		step := Step{Event: raw.Event, Input: maps.Clone(raw.Input), After: maps.Clone(raw.After), Output: maps.Clone(raw.Output), Rejection: raw.Rejection}
		k := planKey{run.State, step.Event}
		tr, exists := transitions[k]
		p, available := index[k]
		if !available {
			run.Status = NotVerified
			if !exists {
				run.Status = Fail
				run.Events = append(run.Events, PlanEvent{Step: i + 1, Event: step.Event, From: run.State, To: run.State, Outcome: "illegal_transition", Status: Fail})
			} else if len(tr.Effects) > 0 {
				run.Status = Blocked
				run.Diagnostics = append(run.Diagnostics, compiler.Diagnostic{Level: compiler.Error, Code: "missing_plan", Element: t.Ref{Kind: t.Transition, ID: tr.ID}, Message: "缺少当前转移的执行计划", Suggestion: "对该转移执行 Lower"})
			}
			if !exists {
				run.Trace.Steps = append(run.Trace.Steps, step)
			}
			break
		}
		event, next := executePlan(b, p, tr, run.Committed, step, i+1)
		run.Events = append(run.Events, event)
		run.Status = event.Status
		// Fill only omitted observations. Keep discrepancies for Inspect, including
		// an explicitly empty map, so replay cannot hide a failed frame check.
		if next.After != nil && step.After == nil {
			step.After = maps.Clone(next.After)
		}
		if step.Output == nil {
			step.Output = maps.Clone(next.Output)
		}
		if step.Rejection == "" {
			step.Rejection = next.Rejection
		}
		run.Trace.Steps = append(run.Trace.Steps, step)
		if event.Status != Pass || event.Outcome == "rollback" {
			break
		}
		run.State = event.To
		run.Committed = next.After
		run.Completed++
	}
	return run
}

// An inactive branch contributes neither a success nor a failure. The gate
// consumes entry checks, including an explicitly handled guard failure.
func enabled(s lowering.Step, done map[string]Verdict, rejected bool) bool {
	switch s.When {
	case lowering.Decide:
		return true
	case lowering.Abort:
		for _, id := range s.Needs {
			if v := done[id]; v != "" && v != Pass {
				return true
			}
		}
		return false
	case lowering.Authorized, lowering.Rejected:
		if rejected != (s.When == lowering.Rejected) {
			return false
		}
	}
	for _, id := range s.Needs {
		if done[id] != Pass {
			return false
		}
	}
	return true
}

func executePlan(b compiler.Bundle, p lowering.Plan, tr m.Transition, before map[string]string, step Step, n int) (PlanEvent, EvaluatedStep) {
	ev := PlanEvent{Step: n, Event: p.Event, Transition: p.Transition, From: p.From, To: p.From, Status: Pass}
	obs := observation{types: compiler.BehaviorFields(b.Design, p.Operation), before: before, state: before, input: step.Input}
	fields := compiler.AnalyzeEffects(b.Design, tr)
	next := EvaluatedStep{State: p.To, After: maps.Clone(before), Output: map[string]string{}}
	if next.After == nil {
		next.After = map[string]string{}
	}
	done := map[string]Verdict{}
	writers := map[string]string{}
	var deny *m.Effect
	for _, s := range p.Steps {
		if s.Kind == "authorize" {
			deny = s.Effect
		}
	}
	denied := deny != nil && deny.OnFailure == ""
	for _, s := range p.Steps {
		node := PlanNode{ID: s.ID, Element: s.Element, Requirements: slices.Clone(s.Requirements)}
		if !enabled(s, done, denied) {
			node.Skipped = true
			ev.Steps = append(ev.Steps, node)
			continue
		}
		node.Status = Pass
		record := func(_, _ string, status Status, _ string) {
			node.Status = combine(node.Status, verdict(status))
		}
		switch s.Kind {
		case "snapshot": // obs.before is immutable for the whole event.
		case "input_contract":
			checks := TraceReport{Status: Passed}
			checks.checkInputs(TraceCheck{}, fields, obs)
			node.Status = verdict(checks.Status)
		case "source_invariant", "guard", "precondition", "postcondition", "invariant":
			status, _ := obs.evaluate(s.Rule.Condition)
			node.Status = verdict(status)
			if (s.Kind == "guard" || s.Kind == "precondition") && status == Failed && deny != nil && deny.OnFailure == s.Rule.ID {
				denied = true
				node.Status = Pass
			}
		case "authorize":
			for _, id := range s.Needs {
				node.Status = combine(node.Status, done[id])
			}
			if denied && node.Status == Pass {
				next.State, next.Output, next.Rejection = p.From, nil, deny.Code
			}
		case "assign", "emit":
			writers[s.Effect.Target] = s.Effect.ID
			applyEffect(fields, obs, *s.Effect, &next, record)
		case "candidate":
			obs.state, obs.output = next.After, next.Output
		case "result_contract", "frame", "reject_frame", "reject_contract":
			frame := s.Kind == "frame" || s.Kind == "reject_frame"
			if !frame && step.Rejection != "" && step.Rejection != next.Rejection {
				node.Status = Fail
			}
			compareCandidate(fields, step, next, writers, func(kind, id string, status Status, msg string) {
				if (kind == "frame") == frame {
					record(kind, id, status, msg)
				}
			})
		case "commit", "reject", "rollback":
			ev.Outcome = s.Kind
			if s.Kind == "commit" {
				ev.To = p.To
			}
			if s.Kind == "reject" {
				ev.Rejection = next.Rejection
			}
		default:
			node.Status = NotVerified
		}
		done[s.ID] = node.Status
		ev.Status = combine(ev.Status, node.Status)
		ev.Steps = append(ev.Steps, node)
	}
	// No candidate exists if authorization or a right-hand side failed.
	if done["candidate"] != Pass && next.Rejection == "" {
		next.After, next.Output = nil, nil
	}
	return ev, next
}

// A legacy transition without effects has no computed event. In that case
// Inspect still checks the caller's original observations in their entirety.
func (r PlanRun) replayable(requested int) bool {
	if r.Status == Blocked || len(r.Events) == 0 {
		return false
	}
	return len(r.Events) == requested || r.Events[len(r.Events)-1].Outcome == "rollback" || r.Status == Fail
}

// The reference verifier checks field values and outcomes from the generated
// trace. Compare its control-state projection and prefix length separately.
func (r *Inspection) checkReplay(run *PlanRun, tr TraceReport) {
	status := verdict(tr.Status)
	if status == Fail || run.Status == Fail {
		r.Stages["replay"] = Fail
		return
	}
	if status != Pass || run.Status != Pass {
		r.Stages["replay"] = combine(status, run.Status)
		return
	}
	r.Stages["replay"] = Pass
	if tr.State != run.State || tr.Completed != run.Completed {
		r.Stages["replay"] = Fail
		r.Checks = append(r.Checks, InspectionCheck{Stage: "replay", Check: "plan_state_mismatch", Status: Fail, Element: t.Ref{Kind: t.Design, ID: r.DesignID}, Message: "计划与模型回放的最终状态或完成步数不一致"})
	}
}
