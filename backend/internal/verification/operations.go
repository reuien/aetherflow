package verification

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/compiler"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// GoObservation is the JSON boundary of generated BusinessResult values.
// Raw values are inputs to inspection only, never part of its public report.
type GoObservation struct {
	CandidateWrites                                                   map[string]string `json:"candidate_writes,omitempty" yaml:"-"`
	Step                                                              int               `json:"step,omitempty"`
	Event, Transition, From, To, Status, Outcome, Rejection, PlanStep string
	After, Output                                                     map[string]string
}

// InspectOperations compares independent observations to the plan, then
// replays successful receipts through Inspect. Rollback returns the last
// committed snapshot, not the diagnostic candidate used by VerifyTrace.
func InspectOperations(in InspectionInput, actual []GoObservation) Inspection {
	// Caller-provided expectations must never substitute for generated results.
	if in.Trace != nil {
		commands := Trace{Initial: in.Trace.Initial, Steps: make([]Step, len(in.Trace.Steps))}
		for i, s := range in.Trace.Steps {
			commands.Steps[i] = Step{Event: s.Event, Input: s.Input}
		}
		in.Trace = &commands
	}
	r := Inspect(in)
	r.Stages["go_execution"] = Blocked
	if r.Execution == nil || r.Execution.Status == Blocked || in.Trace == nil {
		return r
	}
	run := r.Execution
	trace := Trace{Initial: in.Trace.Initial, Steps: slices.Clone(in.Trace.Steps)}
	status := run.Status
	committed := trace.Initial
	// RunPlans stops before an observation-only legacy transition.
	if run.Status == NotVerified && len(run.Events) < len(trace.Steps) && len(actual) == len(run.Events)+1 {
		last := actual[len(run.Events)]
		if last.Status == string(NotVerified) && (last.Step == 0 || last.Step == len(actual)) && last.Outcome == "not_executed" && last.Event == trace.Steps[len(run.Events)].Event && last.From == run.State && last.To == run.State && maps.Equal(last.After, run.Committed) && last.Output == nil && last.Rejection == "" {
			actual = actual[:len(run.Events)]
		}
	}

	slots, extras := alignOperations(len(run.Events), actual)
	var issues []StepInspection
	for i, ev := range run.Events {
		check := StepInspection{Step: i + 1, Event: ev.Event, From: ev.From, To: ev.To, Transition: ev.Transition,
			InspectionCheck: InspectionCheck{Stage: "go_execution", Element: t.Ref{Kind: t.Transition, ID: ev.Transition}}}
		for _, node := range ev.Steps {
			if !node.Skipped && node.Status == ev.Status {
				check.PlanStep = node.ID
				check.Element = node.Element
				check.Requirements = node.Requirements
				if ev.Status != Pass {
					break
				}
			}
		}
		slot := slots[i]
		var output map[string]string
		if ev.Status == Pass {
			expected := run.Trace.Steps[i]
			committed, output = expected.After, expected.Output
		}
		if slot.problem != "" {
			problem := check
			problem.Status, problem.Check = Fail, slot.problem
			problem.Message = "这一步的结果出现了多次，请检查是否重复上报。"
			if slot.problem == "event_order" {
				problem.Message = "这一步的结果到达顺序有误，请按原始执行步号核对事件顺序。"
			}
			issues = append(issues, problem)
		}
		if slot.obs == nil {
			check.Status, check.Check, check.Message = Inconclusive, "missing_event", "没有收到这一步的执行结果，暂时无法判断是否一致。请补齐对应步号的记录。"
			issues = append(issues, check)
			continue
		}
		got := *slot.obs
		switch {
		case got.Event != ev.Event || got.Transition != ev.Transition:
			check.Message = "收到的事件或状态转移与计划不符，请检查是否把其他轮次的结果放到了这一步。"
		case got.From == ev.From && ev.Outcome == "commit" && got.Outcome == "rollback" && got.Status == string(Fail):
			locateRollback(&check, in, ev, got, committed, output)
		case got.From != ev.From || got.To != ev.To:
			check.Message = "操作前后的状态与计划不符，请核对上一步提交的状态和本次转移的目标。"
		case got.Status != string(ev.Status) || got.Outcome != ev.Outcome:
			check.Message = "操作结果与计划不符，请核对提交、业务拒绝或回滚分支。"
		case got.Rejection != ev.Rejection:
			check.Message = "拒绝码与计划不符，请核对触发拒绝的规则及对应的业务码。"
		case ev.Status != Pass && got.PlanStep != check.PlanStep || ev.Status == Pass && got.PlanStep != "":
			check.Message = "停止位置与计划不符，请检查最先未通过的规则。"
		default:
			if ev.Status == Pass {
				trace.Steps[i].After, trace.Steps[i].Output, trace.Steps[i].Rejection = got.After, got.Output, got.Rejection
			}
			check.Status, check.Check, check.Message = compareReceipt(got, committed, output)
			if check.Status == Pass {
				continue
			}
		}
		if check.Check == "" {
			check.Status, check.Check = Fail, "operation_control"
		}
		if check.Check == "operation_values" || check.Check == "missing_snapshot" {
			locateReceipt(&check, in, ev, got, committed, output)
		}
		issues = append(issues, check)
	}
	for i := range extras {
		extras[i].Element = t.Ref{Kind: t.Design, ID: r.DesignID}
	}
	issues = append(issues, extras...)
	// Replay once. Later differences remain attributable even if the model
	// stops at the first invalid observation.
	in.Trace = &trace
	r = Inspect(in)
	evidence := map[int]StepInspection{}
	if r.Behavior != nil {
		for _, c := range r.Behavior.Checks {
			if (c.Check == "frame" || c.Check == "effect_result") && c.Status != Pass {
				if prev, ok := evidence[c.Step]; !ok || prev.Status != Fail {
					evidence[c.Step] = c
				}
			}
		}
	}
	for i := range issues {
		issue := &issues[i]
		if i == 0 {
			status = issue.Status
		} else {
			status = combine(status, issue.Status)
		}
		if c, ok := evidence[issue.Step]; ok && c.Status == issue.Status && (issue.Check == "operation_values" || issue.Check == "missing_snapshot") {
			if c.PlanStep == issue.PlanStep {
				c.Message = issue.Message
			}
			c.Stage, c.Check = "go_execution", issue.Check
			issue = &c
		}
		issue.Message = fmt.Sprintf("第 %d 步：%s", issue.Step, issue.Message)
		if r.Behavior != nil {
			ce := r.Behavior.Counterexample
			if ce != nil && ce.Step == issue.Step && ce.PlanStep == issue.PlanStep && (ce.Check == "frame" || ce.Check == "effect_result") && issue.Check == "operation_values" {
				ce.Message = issue.Message
			}
		}
		r.Checks = append(r.Checks, issue.InspectionCheck)
		if r.Behavior == nil {
			r.Behavior = &BehaviorInspection{}
		}
		r.Behavior.Checks = append(r.Behavior.Checks, *issue)
		if issue.Status == Fail && (r.Behavior.Counterexample == nil || r.Behavior.Counterexample.Step > issue.Step) {
			r.Behavior.Counterexample = issue
		}
	}
	r.Stages["go_execution"] = status
	r.Verdict = combine(r.Verdict, status)
	r.Boundary = "仅对照调用方提供的 Go 运行观测、单次计划与设计回放。有限轨迹不证明全部需求满足，未运行工作流引擎。"
	return r
}

// An absent field is incomplete evidence. A conflicting or unexpected
// value is a definite mismatch even when another observation is absent.
func compareReceipt(got GoObservation, state, output map[string]string) (Verdict, string, string) {
	if output == nil && got.Output != nil {
		return Fail, "operation_values", "操作未提交，却返回了成功回执。请检查拒绝或回滚时是否清除了候选输出。"
	}
	missing := false
	for _, pair := range []struct {
		want, have map[string]string
		label      string
	}{
		{state, got.After, "状态"}, {output, got.Output, "回执"},
	} {

		for k, v := range pair.have {
			if expected, ok := pair.want[k]; !ok || expected != v {
				return Fail, "operation_values", pair.label + "与计划不符，请核对字段是否多报或写入了错误的值。"
			}
		}
		if len(pair.have) < len(pair.want) || pair.have == nil && pair.want != nil {
			missing = true
		}
	}
	if missing {
		return Inconclusive, "missing_snapshot", "状态快照或回执不完整，请补齐缺失字段后重新核对。"
	}
	return Pass, "", ""
}

// Sequence numbers identify occurrences, not transition definitions. Never
// allocate by a supplied step number or silently sort an out-of-order trace.
type operationSlot struct {
	obs     *GoObservation
	problem string
}

func alignOperations(n int, actual []GoObservation) ([]operationSlot, []StepInspection) {
	slots := make([]operationSlot, n)
	var extras []StepInspection
	numbered := slices.ContainsFunc(actual, func(o GoObservation) bool { return o.Step != 0 })
	var order []int
	for i := range actual {
		step := i + 1
		if numbered {
			step = actual[i].Step
		}
		if step < 1 || step > n {
			if step < 1 {
				step = i + 1
			}
			extras = append(extras, StepInspection{Step: step, InspectionCheck: InspectionCheck{Stage: "go_execution", Status: Fail, Check: "extra_event", Message: "步号缺失或超出计划范围，请检查编号是否从 1 开始，以及操作停止后是否仍在上报。"}})
			continue
		}
		slot := &slots[step-1]
		if slot.obs != nil {
			slot.problem = "duplicate_event"
			continue
		}
		order = append(order, step)
		slot.obs = &actual[i]
	}
	// Compare ranks only among present, unique observations. A gap must
	// not shift later events. Report the earlier displaced occurrence.
	rank := 0
	for i, slot := range slots {
		if slot.obs == nil {
			continue
		}
		if order[rank] > i+1 && slot.problem == "" {
			slots[i].problem = "event_order"
		}
		rank++
	}
	return slots, extras
}

// After replay stops, attribute later writes directly from the validated
// plan. Do not include untrusted observation keys or values in the report.
func locateReceipt(c *StepInspection, in InspectionInput, ev PlanEvent, got GoObservation, state, output map[string]string) {
	if ev.Status != Pass {
		return
	}
	for _, p := range in.Plans {
		if p.Transition != ev.Transition {
			continue
		}
		c.Operation = p.Operation
		c.Rejection = ev.Rejection
		for _, field := range []struct {
			scope, step string
			want, have  map[string]string
		}{
			{"state", "frame", state, got.After}, {"output", "result_contract", output, got.Output},
		} {
			for _, key := range slices.Sorted(maps.Keys(field.want)) {
				value, ok := field.have[key]
				if (c.Status == Inconclusive && ok) || (c.Status == Fail && (!ok || value == field.want[key])) {
					continue
				}
				target := field.scope + "." + key
				// Only interpolate names declared by the validated model.
				if !slices.Contains(p.Frame, target) && !slices.Contains(p.Writes, target) {
					continue
				}
				c.PlanStep = field.step
				switch {
				case !ok:
					c.Message = fmt.Sprintf("缺少字段 %s，暂时无法判断结果。请补齐这一步的记录。", target)
				case ev.Outcome == "reject":
					c.Message = fmt.Sprintf("操作已被拒绝，%s 应保持原值。请检查是否误用了候选状态。", target)
				case field.scope == "output":
					c.Message = fmt.Sprintf("回执字段 %s 与计划计算的结果不符，请核对生成回执时读取的值。", target)
				case slices.Contains(p.Frame, target):
					c.Message = fmt.Sprintf("本次操作不应修改 %s，请检查是否覆盖了上一步保留的值。", target)
				default:
					c.Message = fmt.Sprintf("写入 %s 的值与计划不符，请核对赋值来源和操作前的快照。", target)
				}
				if ev.Outcome == "reject" {
					c.PlanStep = "reject_frame"
					return
				}
				for _, s := range p.Steps {
					if s.Effect != nil && s.Effect.Target == field.scope+"."+key {
						c.PlanStep, c.Effect = s.ID, s.Effect.ID
						c.Requirements = s.Requirements
						return
					}
				}
				return
			}
		}
	}
}

// locateRollback separates the first failing check from a possible
// upstream writer. Only accept IDs on the expected active plan path.
func locateRollback(c *StepInspection, in InspectionInput, ev PlanEvent, got GoObservation, state, output map[string]string) {
	c.PlanStep = ""
	c.Message = "计划应提交，实际却回滚了。请核对生成操作返回的停止步骤。"
	if !slices.ContainsFunc(ev.Steps, func(n PlanNode) bool { return !n.Skipped && n.ID == got.PlanStep }) {
		return
	}
	for _, p := range in.Plans {
		if p.Transition != ev.Transition {
			continue
		}
		for _, s := range p.Steps {
			if s.ID != got.PlanStep || s.Kind == "commit" || s.Kind == "snapshot" || s.Kind == "candidate" || s.Kind == "authorize" {
				continue
			}
			c.Operation = p.Operation
			c.PlanStep, c.TriggerStep = s.ID, s.ID
			c.Element, c.Requirements, c.TriggerRequirements = s.Element, s.Requirements, s.Requirements
			c.Message = fmt.Sprintf("计划应提交，实际在 %s 回滚。请检查该步骤的输入和约束。", s.ID)
			if s.Effect != nil {
				c.Effect = s.Effect.ID
			}
			if s.Rule == nil {
				return
			}
			c.Rule = s.Rule.ID
			c.Message = fmt.Sprintf("操作在 %s 回滚。请核对规则“%s”及其输入。", s.ID, s.Rule.Rule)
			cond := s.Rule.Condition
			if cond == nil || s.Kind != "postcondition" && s.Kind != "invariant" {
				return
			}
			// Read only fields used by this rule. Multiple differing operands
			// cannot identify a unique writer.
			var effects compiler.EffectPlan
			for _, tr := range in.Bundle.Design.Behavior.Transitions {
				if tr.ID == p.Transition {
					effects = compiler.AnalyzeEffects(in.Bundle.Design, tr)
					break
				}
			}
			writer := -1
			for j, w := range p.Steps {
				if w.Kind != "assign" && w.Kind != "emit" {
					continue
				}
				key := w.Effect.Target
				if key != cond.Field && key != cond.OtherField {
					continue
				}
				// Diagnostic observations may have been re-encoded by an adapter.
				// Only comparable, in-domain operands can identify an upstream write.
				field := effects.Fields[key]
				raw, present := got.CandidateWrites[key]
				value, valid := compiler.BehaviorScalar(field.Type.Kind, raw)
				if !present || !valid || !compiler.AcceptsScalar(field, value) {
					c.Message = fmt.Sprintf("操作在 %s 回滚。字段 %s 的候选值缺失或不符合契约，暂时无法确定写入来源。请核对诊断记录。", s.ID, key)
					return
				}
				expected := state
				if w.Kind == "emit" {
					expected = output
				}
				_, name, _ := strings.Cut(key, ".")
				want, ok := compiler.BehaviorScalar(field.Type.Kind, expected[name])
				if !ok {
					return
				}
				if want == value {
					continue
				}
				if writer >= 0 {
					c.Message = fmt.Sprintf("操作在 %s 回滚。多个候选值与计划不符，无法确定唯一来源。请分别核对 %s 和 %s 的写入。", s.ID, cond.Field, cond.OtherField)
					return
				}
				writer = j
			}
			if writer >= 0 {
				w := p.Steps[writer]
				c.PlanStep, c.Element, c.Effect, c.Requirements = w.ID, w.Element, w.Effect.ID, w.Requirements
				c.Message = fmt.Sprintf("操作在 %s 回滚。此前写入的 %s 与计划不符，请先核对 %s 的赋值来源。", s.ID, w.Effect.Target, w.ID)
			}
			return
		}
	}
}
