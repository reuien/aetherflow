package verification

import (
	"slices"
	"strings"

	t "github.com/reuien/aetherflow/internal/traceability"
)

// Target identifies an element, a local constraint, or one review link.
// Use a Requirement ref to select the requirement itself.
type Target struct {
	Element    t.Ref  `json:"element"`
	Constraint string `json:"constraint,omitempty"`
	ReviewFor  string `json:"review_for,omitempty"`
}

type Match struct {
	Element     t.Ref      `json:"element"`
	Indirect    bool       `json:"indirect"`
	Constraints []string   `json:"constraints,omitempty"`
	Evidence    []Evidence `json:"evidence,omitempty"`
	Positions   []Position `json:"positions,omitempty"`
}

// ID is one-based within the snapshot, even in a filtered selection.
type Finding struct {
	ID int `json:"id"`
	Result
}
type Selection struct {
	Matches []Match   `json:"matches"`
	Checks  []Finding `json:"checks"`
}

// At resolves a view line or any line within a current Go declaration.
func (x *Lineage) At(artifact string, line int) (Target, bool) {
	for _, p := range x.positions {
		if p.State == "current" && p.Artifact == artifact && p.Line <= line && line <= p.EndLine {
			return Target{Element: p.Element}, true
		}
	}
	return Target{}, false
}

func (x *Lineage) ForResult(id int) (Target, bool) {
	if id < 1 || id > len(x.results) {
		return Target{}, false
	}
	r := x.results[id-1]
	q := Target{Element: r.Element}
	if name, ok := strings.CutPrefix(r.Check, "constraint:"); ok {
		q.Constraint = name
	}
	if (r.Check == "trace_review" || r.Check == "declaration") && len(r.Requirements) == 1 {
		q.ReviewFor = r.Requirements[0]
	}
	return q, x.valid(q)
}

func (x *Lineage) valid(q Target) bool {
	rules, ok := x.constraints[q.Element]
	if !ok {
		return false
	}
	if q.Constraint != "" {
		return q.ReviewFor == "" && slices.Contains(rules, q.Constraint)
	}
	if q.ReviewFor != "" {
		for _, e := range x.evidence {
			if e.Link.Element == q.Element && e.Link.RequirementID == q.ReviewFor {
				return true
			}
		}
		return false
	}
	return true
}

// Trace selects direct evidence only. Impact additionally follows one structural
// hop from each direct element in the pre-change snapshot.
func (x *Lineage) Trace(q Target) Selection  { return x.selectFor(q, false) }
func (x *Lineage) Impact(q Target) Selection { return x.selectFor(q, true) }

func (x *Lineage) selectFor(q Target, expand bool) Selection {
	var out Selection
	if !x.valid(q) {
		return out
	}
	direct := map[t.Ref]bool{q.Element: true}
	scope := q.ReviewFor
	if q.Element.Kind == t.Requirement {
		scope = q.Element.ID
		for _, e := range x.evidence {
			if e.Link.RequirementID == scope {
				direct[e.Link.Element] = true
			}
		}
	}
	indirect := map[t.Ref]bool{}
	if expand && q.Constraint == "" && q.ReviewFor == "" {
		for ref := range direct {
			for _, dep := range x.neighbors[ref] {
				indirect[dep] = true
			}
		}
	}
	reqs := map[string]bool{}
	if scope != "" {
		reqs[scope] = true
	}
	for _, ref := range x.order {
		if !direct[ref] && !indirect[ref] {
			continue
		}
		if ref.Kind == t.Requirement {
			reqs[ref.ID] = true
		}
		match := Match{Element: ref, Indirect: !direct[ref], Constraints: slices.Clone(x.constraints[ref])}
		if q.Constraint != "" {
			match.Constraints = []string{q.Constraint}
		}
		for _, e := range x.evidence {
			if e.Link.Element == ref && (scope == "" || scope == e.Link.RequirementID) {
				match.Evidence = append(match.Evidence, e)
				reqs[e.Link.RequirementID] = true
			}
		}
		for _, p := range x.positions {
			if p.Element == ref {
				match.Positions = append(match.Positions, p)
			}
		}
		out.Matches = append(out.Matches, match)
	}
	for i, v := range x.results {
		include := direct[v.Element] || indirect[v.Element]
		if q.ReviewFor != "" && v.Check != "trace_review" && v.Check != "declaration" && v.Check != "acceptance" {
			continue
		}
		switch v.Check {
		case "acceptance":
			include = reqs[v.Element.ID]
		case "trace_review", "declaration":
			include = include && (scope == "" || slices.Contains(v.Requirements, scope))
		case "structure", "artifact":
			include = include || expand && q.ReviewFor == ""
		default:
			if q.Constraint != "" && strings.HasPrefix(v.Check, "constraint:") {
				include = include && v.Check == "constraint:"+q.Constraint
			}
		}
		if include {
			v.Requirements = slices.Clone(v.Requirements)
			out.Checks = append(out.Checks, Finding{ID: i + 1, Result: v})
		}
	}
	return out
}
