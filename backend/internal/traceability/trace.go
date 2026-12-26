// Package traceability connects requirements, design elements and derived artifacts.
package traceability

type Kind string

const (
	Node        Kind = "node"
	Edge        Kind = "edge"
	Requirement Kind = "requirement"
	Contract    Kind = "contract"
	Design      Kind = "design"
)

type Ref struct {
	Kind Kind   `json:"kind" yaml:"kind"`
	ID   string `json:"id" yaml:"id"`
}

// Link is scoped to one selected set of requirement and design revisions.
type Link struct {
	RequirementID string `json:"requirement_id" yaml:"requirement_id"`
	Element       Ref    `json:"element" yaml:"element"`
}

// Mapping identifies the originating element of a one-based artifact line.
type Mapping struct {
	Artifact string `json:"artifact" yaml:"artifact"`
	Line     int    `json:"line" yaml:"line"`
	Element  Ref    `json:"element" yaml:"element"`
}
