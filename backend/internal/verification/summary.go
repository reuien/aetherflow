package verification

import (
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	t "github.com/reuien/aetherflow/internal/traceability"
	"github.com/reuien/aetherflow/internal/transform"
)

// Issue embeds the original compiler fields. Line is a difference in the
// expected artifact, not proof that the edited line still maps to Element.
type Issue struct {
	compiler.Diagnostic
	Artifact   string     `json:"artifact,omitempty"`
	Line       int        `json:"line,omitempty"`
	Constraint string     `json:"constraint,omitempty"`
	Positions  []Position `json:"positions,omitempty"`
	Recheck    []CheckRef `json:"recheck,omitempty"`
}

// ID is the snapshot finding number. Compiler retries have no finding yet.
type CheckRef struct {
	ID           int      `json:"id,omitempty"`
	Check        string   `json:"check"`
	Element      t.Ref    `json:"element"`
	Requirements []string `json:"requirements,omitempty"`
}

type Summary struct {
	Blocked    bool    `json:"blocked"`
	Issues     []Issue `json:"issues"`
	Unknown    int     `json:"unknown"`
	Unverified int     `json:"unverified"`
}

// Summarize retains warnings and reports concrete inconsistencies only.
// Unknown and unverified evidence counts are not a business acceptance verdict.
func Summarize(b compiler.Bundle, reviews []t.Review, actual *codegen.Artifact, views map[transform.View]transform.Artifact, facts map[string]string) Summary {
	x, ds := BuildLineage(b, reviews, actual, views, facts)
	s := Summary{Blocked: ds.HasErrors(), Issues: []Issue{}}
	for _, d := range ds {
		issue := Issue{Diagnostic: d}
		if x != nil {
			x.locate(&issue, Target{Element: d.Element})
		} else {
			issue.Recheck = []CheckRef{{Check: "compiler:" + d.Code, Element: d.Element, Requirements: d.Requirements}}
		}
		s.Issues = append(s.Issues, issue)
	}
	if x == nil {
		return s
	}
	for i, r := range x.results {
		switch r.Status {
		case Unknown:
			s.Unknown++
		case Unverified:
			s.Unverified++
		case Failed:
			issue := x.issue(r)
			if len(issue.Recheck) == 0 {
				issue.Recheck = []CheckRef{{ID: i + 1, Check: r.Check, Element: r.Element, Requirements: r.Requirements}}
			}
			s.Issues = append(s.Issues, issue)
		}
	}
	for _, r := range x.viewDrifts {
		r.Requirements = b.Links.RequirementsFor(r.Element)
		s.Issues = append(s.Issues, x.issue(r))
	}
	return s
}

func (x *Lineage) issue(r Result) Issue {
	q := Target{Element: r.Element}
	d := compiler.Diagnostic{Level: compiler.Error, Code: r.Check, Element: r.Element, Requirements: r.Requirements, Message: r.Message}
	switch {
	case strings.HasPrefix(r.Check, "constraint:"):
		q.Constraint = strings.TrimPrefix(r.Check, "constraint:")
		d.Code = "constraint_violation"
		d.Suggestion = "核对该约束的比较字段与场景输入"
	case r.Check == "trace_review":
		q.ReviewFor = r.Requirements[0]
		d.Code = "review_orphan"
		for _, ev := range x.evidence {
			if ev.Link.Element == r.Element && ev.Link.RequirementID == q.ReviewFor {
				d.Code = "review_" + ev.State
				break
			}
		}
		d.Suggestion = "核对追踪关系及需求和设计版本，重新审查"
	case r.Check == "artifact":
		d.Code = "go_artifact_drift"
		d.Suggestion = "比对当前设计生成的 Go 声明、映射和需求关联"
	case r.Check == "view_text_drift" || r.Check == "view_mapping_drift":
		d.Suggestion = "从当前设计重新生成视图及其行号映射"
	}
	issue := Issue{Diagnostic: d, Artifact: r.Artifact, Line: r.Line, Constraint: q.Constraint}
	x.locate(&issue, q)
	return issue
}

func (x *Lineage) locate(issue *Issue, q Target) {
	selection := x.Impact(q)
	for _, m := range selection.Matches {
		if !m.Indirect {
			issue.Positions = append(issue.Positions, m.Positions...)
		}
	}
	for _, v := range selection.Checks {
		issue.Recheck = append(issue.Recheck, CheckRef{ID: v.ID, Check: v.Check, Element: v.Element, Requirements: v.Requirements})
	}
}

// Report the first differing line per view. Never attribute an extra mapping
// supplied by the caller to a design element without a corresponding baseline.
func viewDrift(root t.Ref, view transform.View, want, got transform.Artifact) Result {
	r := Result{Status: Failed, Element: root, Artifact: string(view)}
	if want.Mermaid != got.Mermaid {
		r.Check = "view_text_drift"
		r.Message = "视图内容与当前设计不一致"
		r.Line = firstDifference(want.Mermaid, got.Mermaid)
		if ref, ok := want.Mappings.SourceAt(r.Artifact, r.Line); ok {
			r.Element = ref
		}
	} else {
		r.Check = "view_mapping_drift"
		r.Message = "视图行号映射与当前设计不一致"
		if m, ok := firstMismatch(want.Mappings, got.Mappings); ok {
			r.Line, r.Element = m.Line, m.Element
		}
	}
	return r
}
