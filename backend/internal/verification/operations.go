package verification

import (
	"maps"
	"slices"

	t "github.com/reuien/aetherflow/internal/traceability"
)

// GoObservation is the JSON boundary of generated BusinessResult values.
// Raw values are inputs to inspection only, never part of its public report.
type GoObservation struct {
	Step                                                              int `json:"step,omitempty"`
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
			problem.Status, problem.Check, problem.Message = Fail, slot.problem, "生成操作的步号重复或顺序错误"
			issues = append(issues, problem)
		}
		if slot.obs == nil {
			check.Status, check.Check, check.Message = Inconclusive, "missing_event", "缺少生成函数的运行观测"
			issues = append(issues, check)
			continue
		}
		got := *slot.obs
		switch {
		case got.Event != ev.Event || got.Transition != ev.Transition:
			check.Message = "事件步序或转移标识与计划不一致"
		case got.From != ev.From || got.To != ev.To:
			check.Message = "操作前后控制状态与计划不一致"
		case got.Status != string(ev.Status) || got.Outcome != ev.Outcome:
			check.Message = "操作判定或提交分支与计划不一致"
		case got.Rejection != ev.Rejection:
			check.Message = "业务拒绝码与计划不一致"
		case ev.Status != Pass && got.PlanStep != check.PlanStep || ev.Status == Pass && got.PlanStep != "":
			check.Message = "操作停止步骤与计划不一致"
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
			c.Stage, c.Check = "go_execution", issue.Check
			issue = &c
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
		return Fail, "operation_values", "未提交的操作产生了成功回执"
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
				return Fail, "operation_values", pair.label + "与计划不一致"
			}
		}
		if len(pair.have) < len(pair.want) || pair.have == nil && pair.want != nil {
			missing = true
		}
	}
	if missing {
		return Inconclusive, "missing_snapshot", "缺少状态或回执观测"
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
			extras = append(extras, StepInspection{Step: step, InspectionCheck: InspectionCheck{Stage: "go_execution", Status: Fail, Check: "extra_event", Message: "生成操作步号缺失或超出计划轨迹"}})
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
				c.PlanStep = field.step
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
