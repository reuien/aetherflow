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
		case got.Event != ev.Event || got.From != ev.From || got.To != ev.To ||
			got.Transition != ev.Transition || got.Outcome != ev.Outcome ||
			got.Status != string(ev.Status) || got.Rejection != ev.Rejection ||
			ev.Status != Pass && got.PlanStep != check.PlanStep || ev.Status == Pass && got.PlanStep != "":
			check.Status, check.Check, check.Message = Fail, "operation_control", "生成操作的状态、分支或停止位置与计划不一致"
		case got.After == nil && committed != nil || output != nil && got.Output == nil:
			check.Status, check.Check, check.Message = Inconclusive, "missing_snapshot", "缺少状态或回执观测"
		case !maps.Equal(got.After, committed) || !maps.Equal(got.Output, output) || output == nil && got.Output != nil:
			check.Status, check.Check, check.Message = Fail, "operation_values", "生成操作的已提交快照或回执与计划不一致"
		default:
			continue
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
	if issue == nil || issue.Check == "operation_values" && run.Events[issue.Step-1].Status == Pass {
		in.Trace = &trace
		r = Inspect(in)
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
