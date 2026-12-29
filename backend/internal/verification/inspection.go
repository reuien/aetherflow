package verification

import (
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	"github.com/reuien/aetherflow/internal/lowering"
	t "github.com/reuien/aetherflow/internal/traceability"
	"github.com/reuien/aetherflow/internal/transform"
)

// InspectionInput supplies observations, not an executable implementation.
type InspectionInput struct {
	// Plans opts into event-by-event evaluation. Plan alone retains the
	// original static inspection of one projection.
	Plans   []lowering.Plan
	Plan    *lowering.Plan
	Bundle  compiler.Bundle
	Reviews []t.Review
	Go      *codegen.Artifact
	Views   map[transform.View]transform.Artifact
	Facts   map[string]string
	Trace   *Trace
}

// Verdict is the inspection wire vocabulary. Existing Status values stay intact.
type Verdict string

const (
	Pass         Verdict = "pass"
	Fail         Verdict = "fail"
	Inconclusive Verdict = "unknown"
	NotVerified  Verdict = "unverified"
	Blocked      Verdict = "blocked"
)

func verdict(s Status) Verdict {
	switch s {
	case Passed:
		return Pass
	case Failed:
		return Fail
	case Unknown:
		return Inconclusive
	default:
		return NotVerified
	}
}

// Blocked is only assigned to dependent stages. Its cause is reported separately.
func combine(a, b Verdict) Verdict {
	for _, v := range []Verdict{Fail, Inconclusive, NotVerified, Pass} {
		if a == v || b == v {
			return v
		}
	}
	return Blocked
}

type Inspection struct {
	Execution   *PlanRun             `json:"execution,omitempty"`
	DesignID    string               `json:"design_id"`
	Version     int                  `json:"version"`
	Verdict     Verdict              `json:"verdict"`
	Stages      map[string]Verdict   `json:"stages"`
	Diagnostics compiler.Diagnostics `json:"diagnostics,omitempty"`
	Checks      []InspectionCheck    `json:"checks,omitempty"`
	Behavior    *BehaviorInspection  `json:"behavior,omitempty"`
	Boundary    string               `json:"boundary"`
}

type InspectionCheck struct {
	Issue        *Issue   `json:"issue,omitempty"`
	Stage        string   `json:"stage"`
	Status       Verdict  `json:"status"`
	Check        string   `json:"check"`
	Element      t.Ref    `json:"element"`
	Requirements []string `json:"requirements,omitempty"`
	Message      string   `json:"message"`
	Artifact     string   `json:"artifact,omitempty"`
	Line         int      `json:"line,omitempty"`
}

type BehaviorInspection struct {
	State          string           `json:"state"`
	Completed      int              `json:"completed"`
	Checks         []StepInspection `json:"checks"`
	Counterexample *StepInspection  `json:"counterexample,omitempty"`
}

type StepInspection struct {
	Attributions        []Attribution `json:"attributions,omitempty"`
	TriggerStep         string        `json:"trigger_step,omitempty"`
	TriggerRequirements []string      `json:"trigger_requirements,omitempty"`
	PlanStep            string        `json:"plan_step,omitempty"`
	Effect              string        `json:"effect,omitempty"`
	Rejection           string        `json:"rejection,omitempty"`
	InspectionCheck
	Step       int            `json:"step"`
	Event      string         `json:"event,omitempty"`
	From       string         `json:"from"`
	To         string         `json:"to,omitempty"`
	Transition string         `json:"transition,omitempty"`
	Operation  string         `json:"operation,omitempty"`
	Rule       string         `json:"rule,omitempty"`
	Snapshot   *StateSnapshot `json:"snapshot,omitempty"`
	Related    []Match        `json:"related,omitempty"`
}

func checkResult(stage string, r Result) InspectionCheck {
	return InspectionCheck{Stage: stage, Status: verdict(r.Status), Check: r.Check, Element: r.Element,
		Requirements: r.Requirements, Message: r.Message, Artifact: r.Artifact, Line: r.Line}
}

func inspectStep(x *Lineage, c TraceCheck) StepInspection {
	s := StepInspection{Effect: c.Effect, Rejection: c.Rejection, InspectionCheck: checkResult("behavior", c.Result), Step: c.Step, Event: c.Event, From: c.From, To: c.To, Transition: c.Transition, Operation: c.Operation, Rule: c.Rule, Snapshot: c.Snapshot}
	if x == nil || c.Status == Passed {
		return s
	}
	s.Related = x.Trace(Target{Element: c.Element, Constraint: c.Rule}).Matches
	// An invariant may stop an operation even though it has no Go declaration itself.
	if c.Operation != "" {
		s.Related = append(s.Related, x.Trace(Target{Element: t.Ref{Kind: t.Operation, ID: c.Operation}}).Matches...)
	}
	return s
}

func (r *Inspection) add(x *Lineage, stage string, res Result) {
	check := checkResult(stage, res)
	if res.Status == Failed {
		issue := x.issue(res)
		check.Issue = &issue
	}
	r.Checks = append(r.Checks, check)
	r.Stages[stage] = combine(r.Stages[stage], check.Status)
}

// Inspect assesses one design revision. Only compilation gates both branches:
// a stale projection cannot invalidate independent model observations.
func Inspect(in InspectionInput) Inspection {
	b := in.Bundle
	r := Inspection{DesignID: b.Design.ID, Version: b.Design.Version, Stages: map[string]Verdict{
		"compile": Pass, "structure": Blocked, "contract": Blocked, "artifact": Blocked, "lineage": Blocked, "behavior": Blocked,
	}, Boundary: "仅检查给定设计、场景、观测轨迹和投影一致性。未执行生成代码或工作流，有限样例不证明全部需求满足。"}
	if in.Plans != nil {
		r.Stages["execution"] = Blocked
		r.Stages["replay"] = Blocked
		r.Boundary = "仅在内存求值设计计划并回放观测，未运行工作流或生成代码。两条路径共享标量和约束原语，有限样例不证明全部需求满足。"
	}
	if in.Plan != nil || in.Plans != nil {
		r.Stages["plan"] = Blocked
	}
	x, ds := BuildLineage(b, in.Reviews, in.Go, in.Views, in.Facts)
	r.Diagnostics = ds
	if x == nil {
		if compiler.Compile(b).HasErrors() {
			r.Stages["compile"] = Fail
			r.Verdict = Fail
			return r
		}
		r.Stages["lineage"] = Fail
	} else {
		r.collect(x, in)
	}
	if in.Plan != nil {
		r.Stages["plan"] = Pass
		for _, d := range lowering.Validate(b, *in.Plan) {
			if d.Level != compiler.Error {
				continue
			} // Compile warnings are already in Diagnostics.
			r.Stages["plan"] = Fail
			r.Diagnostics = append(r.Diagnostics, d)
		}
	}
	replaying := false
	if in.Plans != nil {
		var input Trace
		if in.Trace != nil {
			input = *in.Trace
		}
		run := RunPlans(b, in.Plans, input)
		r.Execution = &run
		if run.Status == NotVerified {
			r.Stages["replay"] = NotVerified
		}
		r.Stages["execution"] = run.Status
		if len(in.Plans) > 0 {
			r.Stages["plan"] = combine(r.Stages["plan"], Pass)
		} else if in.Plan == nil {
			r.Stages["plan"] = NotVerified
		}
		for _, d := range run.Diagnostics {
			if d.Level == compiler.Error {
				r.Stages["plan"] = Fail
				r.Diagnostics = append(r.Diagnostics, d)
			}
		}
		if in.Trace != nil && run.replayable(len(input.Steps)) {
			in.Trace = &r.Execution.Trace
			replaying = true
		}
	}
	r.Stages["behavior"] = NotVerified
	if in.Trace != nil {
		tr := VerifyTrace(b, *in.Trace)
		r.Stages["behavior"] = verdict(tr.Status)
		h := &BehaviorInspection{State: tr.State, Completed: tr.Completed}
		for _, c := range tr.Checks {
			h.Checks = append(h.Checks, inspectStep(x, c))
		}
		if tr.Counterexample != nil {
			ce := inspectStep(x, *tr.Counterexample)
			h.Counterexample = &ce
		}
		if r.Stages["plan"] == Pass {
			if in.Plan != nil {
				h.locatePlan(in.Plan)
			}
			for i := range in.Plans {
				h.locatePlan(&in.Plans[i])
			}
		}
		r.Behavior = h
		if replaying {
			r.checkReplay(r.Execution, tr)
			h.locateInitial(r.Execution.Events[0])
		}
	}
	r.Verdict = Pass
	for _, s := range r.Stages {
		r.Verdict = combine(r.Verdict, s)
	}
	return r
}

func (r *Inspection) collect(x *Lineage, in InspectionInput) {
	r.Stages["lineage"] = Pass
	// The compiler checks operation contracts even in designs without data-flow edges.
	if len(in.Bundle.Design.Operations) > 0 {
		r.Stages["contract"] = Pass
	}
	for _, res := range x.results {
		stage := res.Check
		switch {
		case strings.HasPrefix(res.Check, "constraint:"):
			stage = "constraints"
		case res.Check == "trace_review":
			stage = "lineage"
		}
		r.add(x, stage, res)
	}
	if r.Stages["contract"] == Blocked {
		r.Stages["contract"] = NotVerified
	}
	for _, view := range []transform.View{transform.Architecture, transform.DataFlow} {
		if _, ok := in.Views[view]; ok {
			r.Stages["views"] = Pass
		}
	}
	for _, drift := range x.viewDrifts {
		drift.Requirements = in.Bundle.TraceLinks().RequirementsFor(drift.Element)
		r.add(x, "views", drift)
	}
}

// locatePlan projects only checks for this exact transition. In particular,
// a state-machine loop may visit the same transition more than once.
func (h *BehaviorInspection) locatePlan(p *lowering.Plan) {
	locate := func(c *StepInspection) {
		if c.Transition != p.Transition {
			return
		}
		kind := c.Check
		switch kind {
		case "transition":
			kind = "snapshot"
		case "effect_input":
			kind = "input_contract"
		case "frame":
			if c.Rejection != "" {
				kind = "reject_frame"
			}
		case "effect_result":
			if c.Rejection != "" {
				kind = "reject_contract"
			} else if c.Effect == "" {
				kind = "result_contract"
			}
		case "rejection_mismatch":
			if c.Rejection != "" {
				kind = "reject_contract"
			} else {
				kind = "authorize"
			}
		}
		for _, s := range p.Steps {
			if s.Kind == kind && (s.Rule == nil || s.Rule.ID == c.Rule) && (s.Effect == nil || s.Kind == "authorize" || s.Effect.ID == c.Effect) {
				c.PlanStep = s.ID
				return
			}
			if (s.Kind == "assign" || s.Kind == "emit") && s.Effect.ID == c.Effect {
				c.PlanStep = s.ID
				return
			}
		}
	}
	for i := range h.Checks {
		locate(&h.Checks[i])
	}
	if h.Counterexample != nil {
		locate(h.Counterexample)
	}
}

// An initial invariant is checked before VerifyTrace selects a transition.
// Only a recorded first event can identify its actual source check.
func (h *BehaviorInspection) locateInitial(first PlanEvent) {
	locate := func(c *StepInspection) {
		if c.Step != 0 || c.Check != "invariant" {
			return
		}
		for _, n := range first.Steps {
			if n.ID == "source_invariant:"+c.Rule && !n.Skipped {
				c.PlanStep = n.ID
				return
			}
		}
	}
	for i := range h.Checks {
		locate(&h.Checks[i])
	}
	if h.Counterexample != nil {
		locate(h.Counterexample)
	}
}
