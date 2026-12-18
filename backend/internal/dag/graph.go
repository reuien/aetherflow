package dag

import "github.com/reuien/aetherflow/internal/workflow"

// Graph is an immutable, compiled workflow dependency graph.
type Graph struct {
	nodes        map[string]workflow.Node
	dependencies map[string][]string
	dependents   map[string][]string
	roots        []string
	order        []string
}

// Len returns the number of nodes in the graph.
func (graph *Graph) Len() int {
	return len(graph.nodes)
}

// Node returns an isolated copy of a node.
func (graph *Graph) Node(nodeID string) (workflow.Node, bool) {
	node, exists := graph.nodes[nodeID]
	if !exists {
		return workflow.Node{}, false
	}
	return cloneNode(node), true
}

// Dependencies returns the direct prerequisites of a node in definition order.
func (graph *Graph) Dependencies(nodeID string) []string {
	return cloneStrings(graph.dependencies[nodeID])
}

// Dependents returns nodes directly unblocked by a node in definition order.
func (graph *Graph) Dependents(nodeID string) []string {
	return cloneStrings(graph.dependents[nodeID])
}

// Roots returns nodes that have no dependencies.
func (graph *Graph) Roots() []string {
	return cloneStrings(graph.roots)
}

// TopologicalOrder returns the stable order computed during compilation.
func (graph *Graph) TopologicalOrder() []string {
	return cloneStrings(graph.order)
}

func cloneNode(node workflow.Node) workflow.Node {
	if node.When != nil {
		w := *node.When
		node.When = &w
	}
	node.DependsOn = cloneStrings(node.DependsOn)
	if node.Inputs != nil {
		inputs := make(map[string]workflow.InputBinding, len(node.Inputs))
		for key, value := range node.Inputs {
			inputs[key] = value
		}
		node.Inputs = inputs
	}
	if node.Headers != nil {
		headers := make(map[string]string, len(node.Headers))
		for key, value := range node.Headers {
			headers[key] = value
		}
		node.Headers = headers
	}
	node.Body = cloneMap(node.Body)
	return node
}

func cloneMap(values map[string]any) map[string]any {
	if values == nil {
		return nil
	}
	cloned := make(map[string]any, len(values))
	for key, value := range values {
		switch typed := value.(type) {
		case map[string]any:
			cloned[key] = cloneMap(typed)
		case []any:
			items := make([]any, len(typed))
			copy(items, typed)
			cloned[key] = items
		default:
			cloned[key] = value
		}
	}
	return cloned
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}
