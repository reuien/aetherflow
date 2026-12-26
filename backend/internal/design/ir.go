// Package design holds a declarative design revision. It is not an execution plan.
package design

import "github.com/reuien/aetherflow/internal/design/metamodel"

type IR struct {
	ID        string               `json:"id" yaml:"id"`
	Version   int                  `json:"version" yaml:"version"`
	Nodes     []metamodel.Node     `json:"nodes" yaml:"nodes"`
	Edges     []metamodel.Edge     `json:"edges" yaml:"edges"`
	Contracts []metamodel.Contract `json:"contracts,omitempty" yaml:"contracts,omitempty"`
}
