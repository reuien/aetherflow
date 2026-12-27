// Package verification records scoped evidence. No aggregate requirement verdict
// is derived from structural checks, a trace review or a generated declaration.
package verification

import (
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

type Status string

const (
	Passed     Status = "passed"
	Failed     Status = "failed"
	Unknown    Status = "unknown"
	Unverified Status = "unverified"
)

type Result struct {
	Check        string   `json:"check" yaml:"check"`
	Status       Status   `json:"status" yaml:"status"`
	Element      t.Ref    `json:"element" yaml:"element"`
	Requirements []string `json:"requirements,omitempty" yaml:"requirements,omitempty"`
	Artifact     string   `json:"artifact,omitempty" yaml:"artifact,omitempty"`
	Line         int      `json:"line,omitempty" yaml:"line,omitempty"`
	Message      string   `json:"message" yaml:"message"`
}
type Report struct {
	Diagnostics compiler.Diagnostics `json:"diagnostics,omitempty" yaml:"diagnostics,omitempty"`
	Results     []Result             `json:"results" yaml:"results"`
}

// Check compares an optional unedited artifact with a fresh projection.
// Reviews are scoped to this bundle, never carried forward across revisions.
func Check(b compiler.Bundle, reviews []t.Review, actual *codegen.Artifact) Report {
	expected, ds := codegen.Generate(b)
	b.Links = b.TraceLinks()
	report := Report{Diagnostics: ds}
	root := t.Ref{Kind: t.Design, ID: b.Design.ID}
	for _, r := range b.Requirements {
		for _, criterion := range r.Acceptance {
			report.Results = append(report.Results, Result{Check: "acceptance", Status: Unverified, Element: t.Ref{Kind: t.Requirement, ID: r.ID}, Requirements: []string{r.ID}, Message: criterion})
		}
	}
	report.reviewLinks(b, reviews)
	if ds.HasErrors() {
		for _, d := range ds {
			if d.Level == compiler.Error {
				check := "structure"
				switch d.Code {
				case "contract_mismatch", "invalid_contract", "invalid_port_contract", "type_mismatch":
					check = "contract"
				case "invalid_trace", "duplicate_trace":
					check = "trace"
				}
				report.Results = append(report.Results, Result{Check: check, Status: Failed, Element: d.Element, Requirements: d.Requirements, Message: d.Message})
			}
		}
		report.Results = append(report.Results, Result{Check: "artifact", Status: Unverified, Element: root, Message: "没有可比较的有效设计"})
		return report
	}
	report.Results = append(report.Results, Result{Check: "structure", Status: Passed, Element: root, Message: "设计通过编译器静态检查"})
	// The compiler already checked direction, type equality and contract identity.
	// Matching types alone are not evidence of an explicitly declared contract.
	contracts := map[m.Endpoint]string{}
	for _, n := range b.Design.Nodes {
		for _, p := range n.Ports {
			contracts[m.Endpoint{Node: n.ID, Port: p.ID}] = p.Contract
		}
	}
	for _, e := range b.Design.Edges {
		if e.Kind != m.DataFlow {
			continue
		}
		ref := t.Ref{Kind: t.Edge, ID: e.ID}
		id := contracts[e.From]
		result := Result{Check: "contract", Element: ref, Requirements: b.Links.RequirementsFor(ref), Status: Passed, Message: "两端绑定同一契约：" + id}
		if id == "" {
			result.Status = Unknown
			result.Message = "端口类型匹配，未声明契约"
		}
		report.Results = append(report.Results, result)
	}
	artifact := compare(root, expected, actual)
	report.Results = append(report.Results, artifact)
	if artifact.Status == Passed {
		for _, link := range b.Links {
			result := Result{Check: "declaration", Element: link.Element, Requirements: []string{link.RequirementID}}
			if locs := expected.Mappings.LocationsFor(link.Element); len(locs) > 0 {
				result.Status, result.Message = Passed, "找到对应 Go 声明"
				result.Artifact, result.Line = locs[0].Artifact, locs[0].Line
			} else {
				result.Status, result.Message = Unverified, "该设计关系不生成独立 Go 声明"
			}
			report.Results = append(report.Results, result)
		}
	}
	return report
}

func (r *Report) reviewLinks(b compiler.Bundle, reviews []t.Review) {
	versions := make(map[string]int)
	for _, req := range b.Requirements {
		versions[req.ID] = req.Version
	}
	invalid := make(map[t.Link]bool)
	for _, d := range r.Diagnostics {
		if d.Code == "invalid_trace" || d.Code == "duplicate_trace" {
			for _, id := range d.Requirements {
				invalid[t.Link{RequirementID: id, Element: d.Element}] = true
			}
		}
	}
	counts := make(map[t.Link]int)
	records := make(map[t.Link]t.Review)
	for _, v := range reviews {
		counts[v.Link]++
		records[v.Link] = v
	}
	for _, l := range b.Links {
		v := records[l]
		result := Result{Check: "trace_review", Element: l.Element, Requirements: []string{l.RequirementID}}
		switch {
		case invalid[l]:
			result.Status, result.Message = Failed, "追踪关系未通过一致性检查"
		case counts[l] == 0:
			result.Status, result.Message = Unknown, "没有审查记录"
		case counts[l] > 1:
			result.Status, result.Message = Failed, "同一追踪存在多条审查记录"
		case !v.Valid():
			result.Status, result.Message = Failed, "无效的审查版本、追踪来源或状态"
		case v.DesignID != b.Design.ID || v.DesignVersion != b.Design.Version || v.RequirementVersion != versions[l.RequirementID]:
			result.Status, result.Message = Failed, "审查记录与当前设计或需求版本不一致"
		case v.Status == t.Invalidated:
			result.Status, result.Message = Failed, "追踪已失效"
		case v.Status == t.Pending:
			result.Status, result.Message = Unverified, "追踪待审查"
		default:
			result.Status, result.Message = Passed, "追踪关系已确认"
		}
		r.Results = append(r.Results, result)
		delete(records, l)
	}
	for _, v := range reviews {
		if _, ok := records[v.Link]; ok {
			r.Results = append(r.Results, Result{Check: "trace_review", Status: Failed, Element: v.Link.Element, Requirements: []string{v.Link.RequirementID}, Message: "审查记录未匹配当前设计的追踪关系"})
			delete(records, v.Link)
		}
	}
}

func compare(root t.Ref, want codegen.Artifact, got *codegen.Artifact) Result {
	result := Result{Check: "artifact", Element: root, Artifact: want.Path}
	switch {
	case got == nil:
		result.Status, result.Message = Unverified, "未提供 Go 产物"
	case got.DesignID != want.DesignID || got.Version != want.Version || got.Path != want.Path:
		result.Status, result.Message = Failed, "产物路径或设计修订不匹配"
	case got.Source != want.Source:
		result.Status, result.Message = Failed, "Go 产物与当前设计生成的源码不一致"
		result.Line = firstDifference(want.Source, got.Source)
		for _, loc := range want.Mappings {
			if loc.Line > result.Line {
				break
			}
			result.Element = loc.Element
		}
		result.Requirements = want.Links.RequirementsFor(result.Element)
	case !slices.Equal(got.Mappings, want.Mappings):
		result.Status, result.Message = Failed, "声明位置与设计元素映射不一致"
		loc, ok := firstMismatch(want.Mappings, got.Mappings)
		if !ok {
			return result
		}
		result.Line, result.Element = loc.Line, loc.Element
		result.Requirements = want.Links.RequirementsFor(loc.Element)
	case !slices.Equal(got.Links, want.Links):
		result.Status, result.Message = Failed, "产物需求追踪不一致"
		link, ok := firstMismatch(want.Links, got.Links)
		if !ok {
			return result
		}
		result.Element, result.Requirements = link.Element, []string{link.RequirementID}
		if locs := want.Mappings.LocationsFor(link.Element); len(locs) > 0 {
			result.Line = locs[0].Line
		}
	default:
		result.Status, result.Message = Passed, "源码、声明位置和需求追踪与当前设计一致"
	}
	return result
}

func firstDifference(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return 1 + strings.Count(a[:i], "\n")
}

// Only expected entries can establish a location. Extra trailing entries
// have no baseline counterpart and must not supply an element or line.
func firstMismatch[T comparable](want, got []T) (T, bool) {
	for i, v := range want {
		if i >= len(got) || v != got[i] {
			return v, true
		}
	}
	var zero T
	return zero, false
}
