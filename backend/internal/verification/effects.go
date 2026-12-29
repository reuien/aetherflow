package verification

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
)

// EvaluatedStep is an in-memory result, separate from the redacted report.
// Only completed steps are returned. A rejection has no success output.
type EvaluatedStep struct {
	State     string
	Rejection string
	After     map[string]string `json:"-" yaml:"-"`
	Output    map[string]string `json:"-" yaml:"-"`
}

// Validate supplied inputs before a malformed value can authorize a write.
func (r *TraceReport) checkInputs(ctx TraceCheck, p compiler.EffectPlan, obs observation) {
	for _, key := range slices.Sorted(maps.Keys(p.Fields)) {
		name, input := strings.CutPrefix(key, "input.")
		if !input {
			continue
		}
		f := p.Fields[key]
		if _, ok := obs.input[name]; !ok && !f.Required {
			continue
		}
		ctx.Check = "effect_input"
		if v, ok := obs.read(key); !ok {
			ctx.Status, ctx.Message = Unknown, "缺失或不可解析的输入："+key
		} else if !compiler.AcceptsScalar(f, v) {
			ctx.Status, ctx.Message = Failed, "输入违反枚举或范围："+key
		} else {
			continue
		}
		r.record(ctx)
	}
}

func (r *TraceReport) entry(ctx TraceCheck, tr m.Transition, obs observation) *m.Effect {
	var branch, denied *m.Effect
	for i, e := range tr.Effects {
		if e.Kind == m.Reject {
			branch = &tr.Effects[i]
			if e.OnFailure == "" {
				denied = branch
			}
		}
	}
	check := func(phase string, rules []m.Constraint) {
		for _, rule := range rules {
			c := obs.check(ctx, phase, rule)
			if c.Status == Failed && branch != nil && branch.OnFailure == rule.ID {
				c.Effect, c.Rejection, c.To = branch.ID, branch.Code, tr.From
				denied = branch
				c.Status, c.Message = Passed, "命中已声明的业务拒绝分支"
			}
			r.record(c)
		}
	}
	check("guard", tr.Guards)
	check("precondition", tr.Preconditions)
	return denied
}

func (r *TraceReport) compute(ctx TraceCheck, p compiler.EffectPlan, tr m.Transition, obs observation, step Step, denied *m.Effect) EvaluatedStep {
	next := EvaluatedStep{State: tr.To, After: maps.Clone(obs.before)}
	if next.After == nil {
		next.After = map[string]string{}
	}
	record := func(kind, id string, status Status, message string) {
		c := ctx
		c.Check, c.Effect, c.Status, c.Message = kind, id, status, message
		c.Rejection = next.Rejection
		r.record(c)
	}
	if denied != nil {
		next.State, next.Rejection = tr.From, denied.Code
		ctx.To = tr.From
		record("reject", denied.ID, Passed, "业务拒绝，保持原状态")
	} else {
		next.Output = map[string]string{}
	}

	// Read all right-hand sides from obs, never from next.
	writers := map[string]string{}
	for _, e := range tr.Effects {
		if denied != nil || e.Kind == m.Reject {
			continue
		}
		writers[e.Target] = e.ID
		applyEffect(p, obs, e, &next, record)
	}
	if r.Status != Passed {
		return next
	}
	if step.Rejection != "" && step.Rejection != next.Rejection {
		id := ""
		if denied != nil {
			id = denied.ID
		}
		record("rejection_mismatch", id, Failed, "观测拒绝码与模型不一致")
	}
	compareCandidate(p, step, next, writers, record)
	return next
}

// Both the design evaluator and the plan interpreter read the immutable
// observation, never a value produced by a sibling assignment.
func applyEffect(p compiler.EffectPlan, obs observation, e m.Effect, next *EvaluatedStep, record func(string, string, Status, string)) {
	field := p.Fields[e.Target]
	var value any
	if e.Source.Field != "" {
		v, ok := obs.read(e.Source.Field)
		if !ok {
			record("effect_read", e.ID, Unknown, "缺失或不可解析的快照字段："+e.Source.Field)
			return
		}
		if !compiler.AcceptsScalar(p.Fields[e.Source.Field], v) {
			record("effect_read", e.ID, Failed, "读取值违反源字段约束："+e.Source.Field)
			return
		}
		value = v
	} else {
		value, _ = field.Type.Scalar(e.Source.Value)
	}
	if !compiler.AcceptsScalar(field, value) {
		record("effect_domain", e.ID, Failed, "计算值违反目标字段约束："+e.Target)
		return
	}
	_, key, _ := strings.Cut(e.Target, ".")
	dst := next.After
	if e.Kind == m.Emit {
		dst = next.Output
	}
	dst[key] = fmt.Sprint(value)
	record(string(e.Kind), e.ID, Passed, "已求值："+e.Target)
}

// A supplied map is an observation, never an override of the candidate.
func compareCandidate(p compiler.EffectPlan, step Step, next EvaluatedStep, writers map[string]string, record func(string, string, Status, string)) {
	for _, key := range slices.Sorted(maps.Keys(p.Fields)) {
		f := p.Fields[key]
		scope, name, _ := strings.Cut(key, ".")
		var expected, actual map[string]string
		switch scope {
		case "state":
			expected, actual = next.After, step.After
		case "output":
			expected, actual = next.Output, step.Output
		default:
			continue
		}
		id := writers[key]
		kind := "effect_result"
		if scope == "state" && (next.Rejection != "" || id == "") {
			kind = "frame"
		}
		raw, present := expected[name]
		observed, provided := actual[name]
		if !present {
			if f.Required && (scope == "state" || next.Rejection == "") {
				record(kind, id, Unknown, "缺少必要字段："+key)
			} else if provided {
				record(kind, id, Failed, "观测包含未产生的字段："+key)
			}
			continue
		}
		want, ok := compiler.BehaviorScalar(f.Type.Kind, raw)
		if !ok {
			record(kind, id, Unknown, "无法解析字段："+key)
			continue
		}
		if !compiler.AcceptsScalar(f, want) {
			record(kind, id, Failed, "字段违反声明范围或枚举："+key)
			continue
		}
		if actual == nil {
			continue
		}
		got, ok := compiler.BehaviorScalar(f.Type.Kind, observed)
		if !ok {
			record(kind, id, Unknown, "缺失或不可解析的观测："+key)
		} else if got != want {
			record(kind, id, Failed, "观测与预期不一致："+key)
		}
	}
	for k := range step.After {
		if _, ok := p.Fields["state."+k]; !ok {
			record("frame", "", Failed, "观测包含未声明状态字段")
			break
		}
	}
	for k := range step.Output {
		if _, ok := p.Fields["output."+k]; !ok {
			record("effect_result", "", Failed, "观测包含未声明输出字段")
			break
		}
	}
}
