package workflow

import (
	"fmt"
	"slices"
)

const (
	NodeTypeIf      NodeType = "if"
	SelectedSuccess          = "selected_success"
)

type Condition struct {
	Node   string `json:"node" yaml:"node"`
	Branch string `json:"branch" yaml:"branch"`
}

func validateBranch(n Node, types map[string]NodeType) ValidationErrors {
	var issues ValidationErrors
	if w := n.When; w != nil && (!slices.Contains(n.DependsOn, w.Node) || types[w.Node] != NodeTypeIf || (w.Branch != "true" && w.Branch != "false")) {
		issues = append(issues, ValidationError{Code: CodeInvalid, NodeID: n.ID, Field: "when", Value: "expected direct if dependency and true or false branch"})
	}
	if n.Join != "" && n.Join != "all_success" && (n.Join != SelectedSuccess || len(n.DependsOn) == 0) {
		issues = append(issues, ValidationError{Code: CodeInvalid, NodeID: n.ID, Field: "join", Value: "expected all_success or selected_success with dependencies"})
	}
	return issues
}

// SelectedDependencies is evaluated only after every dependency has settled.
// A skipped guard never enables its opposite branch.
func SelectedDependencies(n Node, outputs map[string]any, skipped map[string]bool) ([]string, bool, error) {
	if w := n.When; w != nil {
		if skipped[w.Node] {
			return nil, false, nil
		}
		decision, _ := outputs[w.Node].(map[string]any)
		branch, _ := decision["branch"].(string)
		if branch != "true" && branch != "false" {
			return nil, false, fmt.Errorf("node %q: missing branch decision from %q", n.ID, w.Node)
		}
		if branch != w.Branch {
			return nil, false, nil
		}
	}
	if len(skipped) == 0 {
		return n.DependsOn, true, nil
	}
	active := make([]string, 0, len(n.DependsOn))
	for _, id := range n.DependsOn {
		if !skipped[id] {
			active = append(active, id)
		} else if n.Join != SelectedSuccess {
			return nil, false, nil
		}
	}
	return active, len(active) > 0 || len(n.DependsOn) == 0, nil
}
