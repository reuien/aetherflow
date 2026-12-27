// Package design holds a declarative design revision. It is not an execution plan.
package design

import "github.com/reuien/aetherflow/internal/design/metamodel"

type IR struct {
	Behavior   *metamodel.Behavior   `json:"behavior,omitempty" yaml:"behavior,omitempty"`
	Schemas    []metamodel.Schema    `json:"schemas,omitempty" yaml:"schemas,omitempty"`
	Operations []metamodel.Operation `json:"operations,omitempty" yaml:"operations,omitempty"`
	ID         string                `json:"id" yaml:"id"`
	Version    int                   `json:"version" yaml:"version"`
	Nodes      []metamodel.Node      `json:"nodes" yaml:"nodes"`
	Edges      []metamodel.Edge      `json:"edges" yaml:"edges"`
	Contracts  []metamodel.Contract  `json:"contracts,omitempty" yaml:"contracts,omitempty"`
}

// NodeByID resolves a node within this revision. Treat the returned slices as read-only.
func (g IR) NodeByID(id string) (metamodel.Node, bool) {
	for _, n := range g.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return metamodel.Node{}, false
}

// EdgeByID resolves an edge independently of nodes with the same ID.
func (g IR) EdgeByID(id string) (metamodel.Edge, bool) {
	for _, e := range g.Edges {
		if e.ID == id {
			return e, true
		}
	}
	return metamodel.Edge{}, false
}
