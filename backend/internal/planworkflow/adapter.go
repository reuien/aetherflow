// Package planworkflow adapts validated single-transition plans to the local
// Workflow engine. Only routing booleans cross the scheduler output boundary.
package planworkflow

import (
	"context"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/lowering"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

// Definition projects a canonical plan. Code nodes are local evaluator calls,
// never executable user source. The definition needs the matching driver.
func Definition(p lowering.Plan) workflow.Definition {
	d := workflow.Definition{Name: p.Transition}
	// Authorized actions and rejected checks respectively share a single
	// decision: their sole dependency is the authorization step.
	shared := map[lowering.Route]string{}
	for _, s := range p.Steps {
		n := workflow.Node{ID: s.ID, Type: workflow.NodeTypeCode, DependsOn: slices.Clone(s.Needs)}
		// Snapshot and candidate always pass when executed. Native skip
		// propagation is sufficient for their direct all-passed successors.
		direct := s.When == lowering.Decide || len(s.Needs) == 0 ||
			(s.When == lowering.AllPassed && len(s.Needs) == 1 && (s.Needs[0] == "snapshot" || s.Needs[0] == "candidate"))
		if !direct {
			share := (s.When == lowering.Authorized || s.When == lowering.Rejected) && len(s.Needs) == 1 && s.Needs[0] == "authorize"
			var branch string
			if share {
				branch = shared[s.When]
			}
			if branch == "" {
				gate := workflow.Node{ID: "route/" + s.ID, Type: workflow.NodeTypeCode, DependsOn: n.DependsOn}
				if s.When == lowering.Abort {
					gate.Join = workflow.SelectedSuccess
				}
				branch = "if/" + s.ID
				d.Nodes = append(d.Nodes, gate, workflow.Node{ID: branch, Type: workflow.NodeTypeIf, DependsOn: []string{gate.ID}, Body: map[string]any{"path": "", "operator": "truthy"}})
				if share {
					shared[s.When] = branch
				}
			}
			n.DependsOn = []string{branch}
			n.When = &workflow.Condition{Node: branch, Branch: "true"}
		}
		d.Nodes = append(d.Nodes, n)
	}
	return d
}

// Compile is the compiler hook for verification.RunPlansWithCompiler.
func Compile(p lowering.Plan) (func(context.Context, func(string) bool, func(string) error) error, error) {
	graph, err := dag.Compile(Definition(p))
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, ready func(string) bool, apply func(string) error) error {
		r := executor.NewRegistry()
		if err := executor.RegisterDataNodes(r); err != nil {
			return err
		}
		err := r.Register(workflow.NodeTypeCode, executor.ExecutorFunc(func(ctx context.Context, req executor.Request) (executor.Result, error) {
			if err := ctx.Err(); err != nil {
				return executor.Result{}, err
			}
			if id, ok := strings.CutPrefix(req.Node.ID, "route/"); ok {
				return executor.Result{Output: ready(id)}, nil
			}
			return executor.Result{Output: true}, apply(req.Node.ID)
		}))
		if err != nil {
			return err
		}
		// Candidate data is event-local and must have a single writer.
		engine, err := scheduler.New(r, scheduler.Config{MaxParallelism: 1, QueueCapacity: 1})
		if err != nil {
			return err
		}
		_, err = engine.Run(ctx, graph, nil)
		return err
	}, nil
}
