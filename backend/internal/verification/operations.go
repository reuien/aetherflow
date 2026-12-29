package verification

import (
	"maps"
	"slices"

	t "github.com/reuien/aetherflow/internal/traceability"
)

// GoObservation is the JSON boundary of generated BusinessResult values.
// Raw values are inputs to inspection only, never part of its public report.
type GoObservation struct {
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
	var issue *StepInspection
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
		if i >= len(actual) {
			check.Status, check.Check, check.Message = Inconclusive, "missing_event", "缺少生成函数的运行观测"
			status = Inconclusive
			issue = &check
			break
		}
		got := actual[i]
		var output map[string]string
		if ev.Status == Pass {
			expected := run.Trace.Steps[i]
			committed, output = expected.After, expected.Output
			trace.Steps[i].After, trace.Steps[i].Output, trace.Steps[i].Rejection = got.After, got.Output, got.Rejection
		}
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
			check.Status, check.Check, check.Message = compareReceipt(got, committed, output)
			if check.Status == Pass {
				continue
			}
		}
		if check.Check == "" {
			check.Status, check.Check = Fail, "operation_control"
		}
		issue = &check
		status = check.Status
		break
	}
	// RunPlans stops before an observation-only legacy transition.
	if run.Status == NotVerified && len(run.Events) < len(trace.Steps) && len(actual) == len(run.Events)+1 {
		last := actual[len(run.Events)]
		if last.Status == string(NotVerified) && last.Outcome == "not_executed" && last.Event == trace.Steps[len(run.Events)].Event && last.From == run.State && last.To == run.State && maps.Equal(last.After, committed) && last.Output == nil && last.Rejection == "" {
			actual = actual[:len(run.Events)]
		}
	}
	if issue == nil && len(actual) > len(run.Events) {
		status = Fail
		issue = &StepInspection{Step: len(run.Events) + 1, InspectionCheck: InspectionCheck{Stage: "go_execution", Status: Fail, Check: "extra_event", Message: "生成操作存在多余事件", Element: t.Ref{Kind: t.Design, ID: r.DesignID}}}
	}
	if issue == nil || (issue.Check == "operation_values" || issue.Check == "missing_snapshot") && run.Events[issue.Step-1].Status == Pass {
		in.Trace = &trace
		r = Inspect(in)
		// Reuse the model's attribution, including frame vs. reject_frame.
		// Only use evidence from this event, never a later failing rule.
		if issue != nil && r.Behavior != nil {
			for _, c := range r.Behavior.Checks {
				if c.Step == issue.Step && c.Status == status && (c.Check == "frame" || c.Check == "effect_result") {
					c.Stage, c.Check = "go_execution", issue.Check
					issue = &c
					break
				}
			}
		}
	}
	if issue != nil {
		r.Checks = append(r.Checks, issue.InspectionCheck)
		if r.Behavior == nil {
			r.Behavior = &BehaviorInspection{}
		}
		r.Behavior.Checks = append(r.Behavior.Checks, *issue)
		if status == Fail && (r.Behavior.Counterexample == nil || r.Behavior.Counterexample.Step > issue.Step) {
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
