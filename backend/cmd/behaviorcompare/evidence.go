package main

import (
	"slices"

	t "github.com/reuien/aetherflow/internal/traceability"
	v "github.com/reuien/aetherflow/internal/verification"
)

// The two arms share a counterexample. Mask only link-derived data, never
// change the model or run detection again. Keep the original IDs as a control.
type pair struct {
	Element     t.Ref        `json:"element"`
	ElementHit  bool         `json:"element_hit"`
	OriginalIDs []string     `json:"original_ids"`
	Links       []v.Evidence `json:"links"`
	ReviewIDs   []string     `json:"review_ids"`
	MissingLink bool         `json:"missing_link"`
}

func compareEvidence(a *v.TraceCheck, p location, matches []v.Match) *pair {
	q := &pair{Element: a.Element, ElementHit: a.Element == p.Element, OriginalIDs: a.Requirements}
	for _, m := range matches {
		if m.Element != a.Element || m.Indirect {
			continue
		}
		for _, e := range m.Evidence {
			if e.Link.Element != a.Element {
				continue
			}
			q.Links = append(q.Links, e)
			if e.State != string(t.Confirmed) {
				q.ReviewIDs = append(q.ReviewIDs, e.Link.RequirementID)
			}
		}
	}
	q.MissingLink = len(q.Links) == 0
	return q
}

type arm struct {
	ElementHits     int      `json:"element_hits"`
	RequirementHits int      `json:"requirement_hits"`
	ElementRate     *float64 `json:"element_rate"`
	RequirementRate *float64 `json:"requirement_rate"`
	NoIDs           int      `json:"no_requirement_ids"`
	Multiple        int      `json:"multiple_ids"`
	ReviewCases     int      `json:"cases_with_review_hints"`
	ReviewItems     int      `json:"review_items"`
	MissingHints    int      `json:"missing_link_hints"`
}

func (a *arm) count(n int, hit bool, req string, ids []string) {
	if hit {
		a.ElementHits++
	}
	if slices.Contains(ids, req) {
		a.RequirementHits++
	}
	if len(ids) == 0 {
		a.NoIDs++
	}
	if len(ids) > 1 {
		a.Multiple++
	}
	a.ElementRate = ratio(a.ElementHits, n)
	a.RequirementRate = ratio(a.RequirementHits, n)
}

type pairedStats struct {
	N        int `json:"paired_detections"`
	Without  arm `json:"without_evidence"`
	Original arm `json:"original_counterexample"`
	With     arm `json:"with_evidence"`
}

func (s *pairedStats) add(q *pair, req string) {
	s.N++
	s.Without.count(s.N, q.ElementHit, req, nil)
	s.Original.count(s.N, q.ElementHit, req, q.OriginalIDs)
	var ids []string
	for _, e := range q.Links {
		ids = append(ids, e.Link.RequirementID)
	}
	s.With.count(s.N, q.ElementHit, req, ids)
	if len(q.ReviewIDs) > 0 {
		s.With.ReviewCases++
		s.With.ReviewItems += len(q.ReviewIDs)
	}
	if q.MissingLink {
		s.With.MissingHints++
	}
}

type evidenceReport struct {
	Notes   []string                    `json:"notes"`
	Total   pairedStats                 `json:"total"`
	Samples map[string]*pairedStats     `json:"samples"`
	Cases   map[string]map[string]*pair `json:"cases"`
}

func newEvidenceReport() evidenceReport {
	return evidenceReport{Samples: map[string]*pairedStats{}, Cases: map[string]map[string]*pair{}, Notes: []string{
		"仅配对两个固定模型中已检出的行为故障，排除编译阻断、正常及证据不足用例。两组共用同一反例，不能据此推断检出能力或一般定位效果。",
		"无证据组隐藏追踪派生的需求编号，保留反例元素。有证据组仅从实际元素和规则查询直接关联。原始反例另列，隐藏字段造成的差异不代表相对现有反例的提升。",
		"元素按类型和编号匹配，需求按候选集包含预期编号计，不表示唯一定位或已确认。分母均为配对检出数。",
		"无编号表示不可见，只有查询后无直接关联才提示缺失。未确认的关联逐例列为复查项，跨例不去重。未提供人工审查记录。",
	}}
}
func (e *evidenceReport) add(sample string, r result) {
	if r.Dimension != "behavior" || r.Expected != v.Failed || r.Trace != string(v.Failed) || r.evidence == nil {
		return
	}
	if e.Samples[sample] == nil {
		e.Samples[sample] = &pairedStats{}
		e.Cases[sample] = map[string]*pair{}
	}
	e.Cases[sample][r.Name] = r.evidence
	e.Samples[sample].add(r.evidence, r.Target.Requirement)
	e.Total.add(r.evidence, r.Target.Requirement)
}
