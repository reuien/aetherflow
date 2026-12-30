package verification

import (
	"maps"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// Legacy steps supply a replacement After. With effects, nil After/Output
// request calculation and non-nil maps are independent observations.
type Trace struct {
	Initial map[string]string `json:"initial" yaml:"initial"`
	Steps   []Step            `json:"steps" yaml:"steps"`
}
type Step struct {
	Rejection string            `json:"rejection,omitempty" yaml:"rejection,omitempty"`
	Event     string            `json:"event" yaml:"event"`
	Input     map[string]string `json:"input,omitempty" yaml:"input,omitempty"`
	Output    map[string]string `json:"output,omitempty" yaml:"output,omitempty"`
	After     map[string]string `json:"after" yaml:"after"`
}

// TraceCheck records the control-state snapshot, never raw business values.
// Step zero denotes the initial snapshot; To is a candidate until committed.
type TraceCheck struct {
	Effect     string         `json:"effect,omitempty" yaml:"effect,omitempty"`
	Rejection  string         `json:"rejection,omitempty" yaml:"rejection,omitempty"`
	Snapshot   *StateSnapshot `json:"snapshot,omitempty" yaml:"snapshot,omitempty"`
	Result     `yaml:",inline"`
	Step       int    `json:"step" yaml:"step"`
	Event      string `json:"event,omitempty" yaml:"event,omitempty"`
	From       string `json:"from" yaml:"from"`
	To         string `json:"to,omitempty" yaml:"to,omitempty"`
	Transition string `json:"transition,omitempty" yaml:"transition,omitempty"`
	Operation  string `json:"operation,omitempty" yaml:"operation,omitempty"`
	Rule       string `json:"rule,omitempty" yaml:"rule,omitempty"`
}

type TraceReport struct {
	Diagnostics    compiler.Diagnostics `json:"diagnostics,omitempty" yaml:"diagnostics,omitempty"`
	Status         Status               `json:"status" yaml:"status"`
	State          string               `json:"state,omitempty" yaml:"state,omitempty"`
	Completed      int                  `json:"completed" yaml:"completed"`
	Checks         []TraceCheck         `json:"checks,omitempty" yaml:"checks,omitempty"`
	Counterexample *TraceCheck          `json:"counterexample,omitempty" yaml:"counterexample,omitempty"`
}

// VerifyTrace checks a prefix, not terminal reachability or runtime behavior.
// Only fully supported steps advance the last confirmed state.
func VerifyTrace(b compiler.Bundle, trace Trace) TraceReport {
	return verifyTrace(b, trace, nil)
}

// EvaluateTrace additionally returns detached results of the confirmed prefix.
func EvaluateTrace(b compiler.Bundle, trace Trace) (TraceReport, []EvaluatedStep) {
	var results []EvaluatedStep
	report := verifyTrace(b, trace, &results)
	return report, results
}

func verifyTrace(b compiler.Bundle, trace Trace, results *[]EvaluatedStep) TraceReport {
	report := TraceReport{Diagnostics: compiler.Compile(b), Status: Unverified}
	machine := b.Design.Behavior
	if report.Diagnostics.HasErrors() || machine == nil {
		return report
	}
	links := b.TraceLinks()
	for _, s := range machine.States {
		if s.Initial {
			report.State = s.ID
		}
	}
	transitions := map[[2]string]m.Transition{}
	plans := map[string]compiler.EffectPlan{}
	for _, tr := range machine.Transitions {
		transitions[[2]string{tr.From, tr.Trigger()}] = tr
	}
	report.Status = Passed
	before := trace.Initial
	initial := TraceCheck{From: report.State, To: report.State}
	// Repeated operations share their resolved scalar field scopes within this trace.
	scopes := map[string]map[string]m.TypeKind{"": compiler.BehaviorFields(b.Design, "")}
	report.invariants(machine, links, initial, observation{types: scopes[""], state: before})
	if report.Status != Passed {
		report.attachSnapshot(b, before, nil)
		return report
	}
	if len(trace.Steps) == 0 && len(report.Checks) == 0 {
		report.Status = Unverified
	}
	for i, step := range trace.Steps {
		ctx := TraceCheck{Step: i + 1, Event: step.Event, From: report.State}
		tr, ok := transitions[[2]string{report.State, step.Event}]
		if !ok {
			ref := t.Ref{Kind: t.State, ID: report.State}
			ctx.Result = Result{Check: "illegal_transition", Status: Failed, Element: ref, Requirements: links.RequirementsFor(ref), Message: "当前状态不允许此事件"}
			report.record(ctx)
			report.attachSnapshot(b, before, nil)
			break
		}
		ctx.Transition, ctx.Operation, ctx.To = tr.ID, tr.Operation, tr.To
		ref := t.Ref{Kind: t.Transition, ID: tr.ID}
		ids := links.RequirementsFor(ref)
		if tr.Operation != "" {
			for _, id := range links.RequirementsFor(t.Ref{Kind: t.Operation, ID: tr.Operation}) {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		ctx.Result = Result{Check: "transition", Status: Passed, Element: ref, Requirements: ids, Message: "源状态与事件匹配"}
		report.record(ctx)
		if scopes[tr.Operation] == nil {
			scopes[tr.Operation] = compiler.BehaviorFields(b.Design, tr.Operation)
		}
		obs := observation{types: scopes[tr.Operation], before: before, state: before, input: step.Input}
		var plan compiler.EffectPlan
		if len(tr.Effects) > 0 {
			plan = plans[tr.ID]
			if plan.Fields == nil {
				plan = compiler.AnalyzeEffects(b.Design, tr)
				plans[tr.ID] = plan
			}
			report.checkInputs(ctx, plan, obs)
		}
		denied := report.entry(ctx, tr, obs)
		if report.Status != Passed {
			report.attachSnapshot(b, before, nil)
			break
		}
		next := EvaluatedStep{State: tr.To, After: step.After, Output: step.Output}
		if len(tr.Effects) > 0 {
			next = report.compute(ctx, plan, tr, obs, step, denied)
		} else if step.Rejection != "" {
			ctx.Status, ctx.Check, ctx.Message = Unverified, "reject", "转移未声明拒绝语义"
			report.record(ctx)
		}
		if report.Status == Passed && denied == nil {
			obs.state, obs.output = next.After, next.Output
			report.rules(ctx, "postcondition", tr.Postconditions, obs)
			report.invariants(machine, links, ctx, obs)
		}
		if report.Status != Passed {
			if step.After == nil {
				step.After = next.After
			}
			report.attachSnapshot(b, before, &step)
			break
		}
		before, report.State = next.After, next.State
		if results != nil {
			next.After, next.Output = maps.Clone(next.After), maps.Clone(next.Output)
			*results = append(*results, next)
		}
		report.Completed++
	}
	return report
}

// Preserve every outcome in a phase. A definite violation takes precedence
// over missing evidence; uncertainty alone never creates a counterexample.
func (r *TraceReport) record(check TraceCheck) {
	r.Checks = append(r.Checks, check)
	switch check.Status {
	case Failed:
		if r.Counterexample == nil {
			r.Counterexample = &check
		}
		r.Status = Failed
	case Unknown:
		if r.Status != Failed {
			r.Status = Unknown
		}
	case Unverified:
		if r.Status == Passed {
			r.Status = Unverified
		}
	}
}

func (r *TraceReport) invariants(machine *m.Behavior, links t.Links, ctx TraceCheck, obs observation) {
	for _, inv := range machine.Invariants {
		if inv.State != "" && inv.State != ctx.To {
			continue
		}
		ctx.Element = t.Ref{Kind: t.Invariant, ID: inv.ID}
		ctx.Requirements = links.RequirementsFor(ctx.Element)
		r.rules(ctx, "invariant", []m.Constraint{inv.Constraint}, obs)
	}
}

func (r *TraceReport) rules(ctx TraceCheck, phase string, rules []m.Constraint, obs observation) {
	for _, rule := range rules {
		r.record(obs.check(ctx, phase, rule))
	}
}

func (o observation) check(ctx TraceCheck, phase string, rule m.Constraint) TraceCheck {
	ctx.Check, ctx.Rule = phase, rule.ID
	ctx.Status, ctx.Message = o.evaluate(rule.Condition)
	ctx.Message = rule.Rule + "：" + ctx.Message
	return ctx
}

type observation struct {
	types                        map[string]m.TypeKind
	state, before, input, output map[string]string
}

func (o observation) read(key string) (any, bool) {
	scope, name, _ := strings.Cut(key, ".")
	var facts map[string]string
	switch scope {
	case "state":
		facts = o.state
	case "before":
		facts = o.before
	case "input":
		facts = o.input
	case "output":
		facts = o.output
	}
	return compiler.BehaviorScalar(o.types[key], facts[name])
}

func (o observation) evaluate(c *m.Condition) (Status, string) {
	if c == nil {
		return Unverified, "仅有文本规则，无法自动验证"
	}
	left, ok := o.read(c.Field)
	if !ok {
		return Unknown, "字段缺失或无法解析：" + c.Field
	}
	var right any
	if c.OtherField != "" {
		right, ok = o.read(c.OtherField)
		if !ok {
			return Unknown, "字段缺失或无法解析：" + c.OtherField
		}
	} else {
		right, _ = compiler.BehaviorScalar(o.types[c.Field], c.Value)
	}
	if c.Operator.IsIntegerBound() {
		// Compiler validation restricts both operands to signed integers.
		value, validValue := left.(int64)
		limit, validLimit := right.(int64)
		if !validValue || !validLimit {
			return Unknown, "无法读取整数或比较边界"
		}
		if c.Operator == m.Greater {
			if value <= limit {
				return Failed, "字段 " + c.Field + " 必须严格大于下限"
			}
			return Passed, "字段 " + c.Field + " 大于下限"
		}
		if c.Operator == m.Less {
			if value >= limit {
				return Failed, "字段 " + c.Field + " 必须严格小于上限"
			}
			return Passed, "字段 " + c.Field + " 小于上限"
		}
		if c.Operator == m.GreaterEqual {
			if value < limit {
				return Failed, "字段 " + c.Field + " 低于允许下限"
			}
			return Passed, "字段 " + c.Field + " 达到允许下限"
		}
		if value > limit {
			return Failed, "字段 " + c.Field + " 超过允许上限"
		}
		return Passed, "字段 " + c.Field + " 未超过允许上限"
	}
	if (left == right) != (c.Operator == m.Equal) {
		return Failed, "观察值违反声明条件"
	}
	return Passed, "观察值满足声明条件"
}

// StateSnapshot shows the evidence available at a stopping point. Outgoing
// events are structural alternatives, not assertions that their guards pass.
type StateSnapshot struct {
	Schema    string         `json:"schema" yaml:"schema"`
	Terminal  bool           `json:"terminal" yaml:"terminal"`
	Outgoing  []string       `json:"outgoing" yaml:"outgoing"`
	Before    FieldSnapshot  `json:"before" yaml:"before"`
	Candidate *FieldSnapshot `json:"candidate,omitempty" yaml:"candidate,omitempty"`
	Changed   []string       `json:"changed,omitempty" yaml:"changed,omitempty"`
}

// FieldSnapshot lists only declared scalar field names. Unknown values are
// never treated as changes, and raw observations are not retained.
type FieldSnapshot struct {
	Observed []string `json:"observed,omitempty" yaml:"observed,omitempty"`
	Unknown  []string `json:"unknown,omitempty" yaml:"unknown,omitempty"`
}

func (s *FieldSnapshot) observe(f m.Field, facts map[string]string) any {
	value, ok := compiler.BehaviorScalar(f.Type.Kind, facts[f.Name])
	if !ok {
		s.Unknown = append(s.Unknown, f.Name)
		return nil
	}
	s.Observed = append(s.Observed, f.Name)
	return value
}

// A nil candidate means the transition never reached its postcondition phase.
// A present but empty candidate means that phase lacked state observations.
func (r *TraceReport) attachSnapshot(b compiler.Bundle, before map[string]string, candidate *Step) {
	machine := b.Design.Behavior
	snap := &StateSnapshot{Schema: machine.Schema, Outgoing: []string{}}
	for _, s := range machine.States {
		if s.ID == r.State {
			snap.Terminal = s.Terminal
			break
		}
	}
	for _, tr := range machine.Transitions {
		if tr.From == r.State {
			snap.Outgoing = append(snap.Outgoing, tr.Trigger())
		}
	}
	if candidate != nil {
		snap.Candidate = &FieldSnapshot{}
	}
	for _, schema := range b.Design.Schemas {
		if schema.Name != machine.Schema {
			continue
		}
		for _, f := range schema.Fields {
			if f.Type.Kind == m.List || f.Type.Kind == m.Reference {
				continue
			}
			old := snap.Before.observe(f, before)
			if candidate != nil {
				next := snap.Candidate.observe(f, candidate.After)
				if old != nil && next != nil && old != next {
					snap.Changed = append(snap.Changed, f.Name)
				}
			}
		}
	}
	if r.Counterexample != nil {
		r.Counterexample.Snapshot = snap
	}
	// Earlier steps have passed. All non-passing checks belong to this phase.
	for i := range r.Checks {
		if r.Checks[i].Status != Passed {
			r.Checks[i].Snapshot = snap
		}
	}
}
