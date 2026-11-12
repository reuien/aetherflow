// Package dag 负责把工作流定义转换成可执行的节点关系图。
package dag

import (
	"errors"
	"fmt"
	"strings"

	"github.com/reuien/aetherflow/internal/workflow"
)

// ErrCycleDetected identifies a workflow graph that cannot be topologically ordered.
var ErrCycleDetected = errors.New("workflow cycle detected")

// CycleError reports nodes that remain blocked by one or more cycles.
type CycleError struct {
	NodeIDs []string
}

func (cycleError CycleError) Error() string {
	return fmt.Sprintf("%s: %s", ErrCycleDetected, strings.Join(cycleError.NodeIDs, ", "))
}

func (cycleError CycleError) Is(target error) bool {
	return target == ErrCycleDetected
}

// Compile validates a definition and builds an immutable dependency graph.
func Compile(definition workflow.Definition) (*Graph, error) {
	if err := workflow.Validate(definition); err != nil {
		return nil, err
	}

	graph := &Graph{
		nodes:        make(map[string]workflow.Node, len(definition.Nodes)),
		dependencies: make(map[string][]string, len(definition.Nodes)),
		dependents:   make(map[string][]string, len(definition.Nodes)),
		roots:        make([]string, 0),
		order:        make([]string, 0, len(definition.Nodes)),
	}
	indegree := make(map[string]int, len(definition.Nodes))

	for _, node := range definition.Nodes {
		graph.nodes[node.ID] = cloneNode(node)
		graph.dependencies[node.ID] = cloneStrings(node.DependsOn)
		indegree[node.ID] = len(node.DependsOn)
		if len(node.DependsOn) == 0 {
			graph.roots = append(graph.roots, node.ID)
		}
		for _, dependency := range node.DependsOn {
			graph.dependents[dependency] = append(graph.dependents[dependency], node.ID)
		}
	}

	ready := cloneStrings(graph.roots)
	for head := 0; head < len(ready); head++ {
		nodeID := ready[head]
		graph.order = append(graph.order, nodeID)
		for _, dependentID := range graph.dependents[nodeID] {
			indegree[dependentID]--
			if indegree[dependentID] == 0 {
				ready = append(ready, dependentID)
			}
		}
	}

	if len(graph.order) != len(definition.Nodes) {
		blocked := make([]string, 0, len(definition.Nodes)-len(graph.order))
		for _, node := range definition.Nodes {
			if indegree[node.ID] > 0 {
				blocked = append(blocked, node.ID)
			}
		}
		return nil, CycleError{NodeIDs: blocked}
	}

	return graph, nil
}
