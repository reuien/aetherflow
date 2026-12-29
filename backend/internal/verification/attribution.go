package verification

import (
	"fmt"
	"strings"

	"github.com/reuien/aetherflow/internal/compiler"
	"github.com/reuien/aetherflow/internal/lowering"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// Attribution records one observed failure. A writer is a diagnostic lead,
// never inferred from an unrelated rule or from an absent observation.
type Attribution struct {
	TriggerStep         string   `json:"trigger_step"`
	TriggerElement      t.Ref    `json:"trigger_element"`
	TriggerRequirements []string `json:"trigger_requirements,omitempty"`
	Rule                string   `json:"rule,omitempty"`
	Evidence            string   `json:"evidence"`
	RelatedStep         string   `json:"related_step,omitempty"`
	RelatedRequirements []string `json:"related_requirements,omitempty"`
	Effect              string   `json:"effect,omitempty"`
	Message             string   `json:"message"`
}

// A failed barrier prevents execution of subsequent groups.
func checkGroup(kind string) string {
	switch kind {
	case "input_contract", "source_invariant", "guard", "precondition":
		return "entry"
	case "assign", "emit":
		return "actions"
	case "frame", "result_contract", "postcondition", "invariant":
		return "candidate"
	case "reject_frame", "reject_contract":
		return "denial"
	}
	return ""
}

// Keep the first reported failure in the legacy fields. Visit the validated
// plan, not the observation list, to order and deduplicate the full set.
func locateRollback(c *StepInspection, in InspectionInput, ev PlanEvent, got GoObservation, state, output map[string]string) {
	c.PlanStep = ""
	c.Message = "计划应提交，实际却回滚了。请核对生成操作返回的停止步骤。"
	var plan *lowering.Plan
	for i := range in.Plans {
		if in.Plans[i].Transition == ev.Transition {
			plan = &in.Plans[i]
			break
		}
	}
	if plan == nil {
		return
	}
	active := map[string]bool{}
	for _, n := range ev.Steps {
		active[n.ID] = !n.Skipped
	}
	if !active[got.PlanStep] {
		return
	}
	group := ""
	writers := map[string]lowering.Step{}
	for _, s := range plan.Steps {
		if s.ID == got.PlanStep {
			group = checkGroup(s.Kind)
		}
		if s.Kind == "assign" || s.Kind == "emit" {
			writers[s.Effect.Target] = s
		}
	}
	if group == "" {
		return
	}
	observed := map[string]bool{got.PlanStep: true}
	for _, id := range got.FailedSteps {
		if active[id] {
			observed[id] = true
		}
	}
	var effects compiler.EffectPlan
	if group == "candidate" && ev.Outcome == "commit" {
		for _, tr := range in.Bundle.Design.Behavior.Transitions {
			if tr.ID == plan.Transition {
				effects = compiler.AnalyzeEffects(in.Bundle.Design, tr)
				break
			}
		}
	}
	for _, s := range plan.Steps {
		if !observed[s.ID] || checkGroup(s.Kind) != group {
			continue
		}
		a := Attribution{TriggerStep: s.ID, TriggerElement: s.Element, TriggerRequirements: s.Requirements, Evidence: "trigger_only",
			Message: fmt.Sprintf("操作在 %s 回滚。请检查该步骤的输入和约束。", s.ID)}
		if s.Effect != nil {
			a.Effect = s.Effect.ID
		}
		if s.Rule != nil {
			a.Rule = s.Rule.ID
			a.Message = fmt.Sprintf("操作在 %s 回滚。请核对规则“%s”及其输入。", s.ID, s.Rule.Rule)
			if group == "candidate" && s.Rule.Condition != nil && ev.Outcome == "commit" {
				cond := s.Rule.Condition
				a.linkWriter([]string{cond.Field, cond.OtherField}, writers, effects, got.CandidateWrites, state, output)
			}
		}
		c.Attributions = append(c.Attributions, a)
		if s.ID != got.PlanStep {
			continue
		}
		c.Operation = plan.Operation
		c.TriggerStep, c.TriggerRequirements, c.Rule = s.ID, s.Requirements, a.Rule
		c.PlanStep, c.Element, c.Requirements = s.ID, s.Element, s.Requirements
		c.Effect, c.Message = a.Effect, a.Message
		if a.RelatedStep != "" {
			c.PlanStep, c.Requirements = a.RelatedStep, a.RelatedRequirements
			c.Element = t.Ref{Kind: t.Transition, ID: plan.Transition}
		}
	}
}

func (a *Attribution) linkWriter(keys []string, writers map[string]lowering.Step, effects compiler.EffectPlan, values, state, output map[string]string) {
	var changed lowering.Step
	for _, key := range keys {
		w, ok := writers[key]
		if !ok || w.ID == changed.ID {
			continue
		}
		field := effects.Fields[key]
		raw, present := values[key]
		value, valid := compiler.BehaviorScalar(field.Type.Kind, raw)
		expected := state
		if w.Kind == "emit" {
			expected = output
		}
		_, name, _ := strings.Cut(key, ".")
		want, parsed := compiler.BehaviorScalar(field.Type.Kind, expected[name])
		if !present || !valid || !parsed || !compiler.AcceptsScalar(field, value) {
			a.Evidence = "incomplete"
			a.Message = fmt.Sprintf("操作在 %s 回滚。字段 %s 的候选值缺失或不符合契约，暂时无法确定写入来源。请核对诊断记录。", a.TriggerStep, key)
			return
		}
		if want == value {
			continue
		}
		if changed.ID != "" {
			a.Evidence = "ambiguous"
			a.Message = fmt.Sprintf("操作在 %s 回滚。多个候选值与计划不符，无法确定唯一来源。请分别核对 %s 和 %s 的写入。", a.TriggerStep, keys[0], keys[1])
			return
		}
		changed = w
	}
	if changed.ID != "" {
		a.Evidence = "write_mismatch"
		a.RelatedStep, a.RelatedRequirements, a.Effect = changed.ID, changed.Requirements, changed.Effect.ID
		a.Message = fmt.Sprintf("操作在 %s 回滚。此前写入的 %s 与计划不符，请先核对 %s 的赋值来源。", a.TriggerStep, changed.Effect.Target, changed.ID)
	}
}

// When both backends rolled back, a different first check is harmless
// only if the complete sets agree. The gate propagates entry failures.
func matchesFailures(ev PlanEvent, actual []Attribution) bool {
	remaining := make(map[string]bool)
	for _, node := range ev.Steps {
		if !node.Skipped && node.Status == Fail && node.ID != "authorize" {
			remaining[node.ID] = true
		}
	}
	if len(remaining) != len(actual) || len(actual) == 0 {
		return false
	}
	for _, a := range actual {
		if !remaining[a.TriggerStep] {
			return false
		}
	}
	return true
}
