package runservice

import (
	"slices"

	"github.com/reuien/aetherflow/internal/workflow"
)

// TopologyNode intentionally excludes prompts, parameters and credentials.
type TopologyNode struct {
	ID        string              `json:"id"`
	Type      workflow.NodeType   `json:"type"`
	DependsOn []string            `json:"depends_on,omitempty"`
	When      *workflow.Condition `json:"when,omitempty"`
	Join      string              `json:"join,omitempty"`
}

func Topology(d workflow.Definition) []TopologyNode {
	var nodes []TopologyNode
	for _, n := range d.Nodes {
		nodes = append(nodes, TopologyNode{ID: n.ID, Type: n.Type, DependsOn: n.DependsOn, When: n.When, Join: n.Join})
	}
	return cloneTopology(nodes)
}
func cloneTopology(nodes []TopologyNode) []TopologyNode {
	out := slices.Clone(nodes)
	for i, n := range out {
		out[i].DependsOn = slices.Clone(n.DependsOn)
		if n.When != nil {
			w := *n.When
			out[i].When = &w
		}
	}
	return out
}
