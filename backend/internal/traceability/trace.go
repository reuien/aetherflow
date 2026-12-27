// Package traceability connects requirements, design elements and derived artifacts.
package traceability

type Kind string

const (
	State       Kind = "state"
	Transition  Kind = "transition"
	Invariant   Kind = "invariant"
	Schema      Kind = "schema"
	Operation   Kind = "operation"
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

// Links preserves declaration order. Queries return independent, distinct results.
type Links []Link

func (links Links) ElementsFor(requirementID string) []Ref {
	var refs []Ref
	seen := make(map[Ref]bool)
	for _, link := range links {
		if link.RequirementID == requirementID && !seen[link.Element] {
			refs = append(refs, link.Element)
			seen[link.Element] = true
		}
	}
	return refs
}

func (links Links) RequirementsFor(element Ref) []string {
	var ids []string
	seen := make(map[string]bool)
	for _, link := range links {
		if link.Element == element && !seen[link.RequirementID] {
			ids = append(ids, link.RequirementID)
			seen[link.RequirementID] = true
		}
	}
	return ids
}

// Mappings may combine views of the same design revision.
type Mappings []Mapping

// SourceAt rejects ambiguous locations as well as missing ones.
func (ms Mappings) SourceAt(artifact string, line int) (Ref, bool) {
	if artifact == "" || line < 1 {
		return Ref{}, false
	}
	var ref Ref
	found := false
	for _, m := range ms {
		if m.Artifact == artifact && m.Line == line {
			if found && ref != m.Element {
				return Ref{}, false
			}
			ref, found = m.Element, true
		}
	}
	return ref, found
}

func (ms Mappings) LocationsFor(element Ref) Mappings {
	var result Mappings
	for _, m := range ms {
		if m.Element == element {
			result = append(result, m)
		}
	}
	return result
}
