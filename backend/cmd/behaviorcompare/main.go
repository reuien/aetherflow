// Run from backend with go run ./cmd/behaviorcompare.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/reuien/aetherflow/internal/compiler"
	t "github.com/reuien/aetherflow/internal/traceability"
	v "github.com/reuien/aetherflow/internal/verification"
)

type result struct {
	evidence *pair
	trial
	Compiler       v.Status              `json:"compiler"`
	Trace          string                `json:"trace"`
	Errors         []compiler.Diagnostic `json:"errors,omitempty"`
	Counterexample *v.TraceCheck         `json:"counterexample,omitempty"`
	Located        bool                  `json:"located"`
	Indexed        bool                  `json:"indexed"`
}

func run(f fixture, c trial) (result, error) {
	r := result{trial: c, Compiler: v.Passed, Trace: "blocked"}
	b, trace, err := f.prepare(c)
	if err != nil {
		return r, err
	}
	p := c.Target
	for _, d := range compiler.Compile(b) {
		if d.Level != compiler.Error {
			continue
		}
		r.Compiler = v.Failed
		r.Errors = append(r.Errors, d)
		if p != nil && p.Step == 0 && p.Code == d.Code && p.Element == d.Element && slices.Contains(d.Requirements, p.Requirement) {
			r.Located = true
		}
	}
	if r.Compiler == v.Failed {
		return r, nil
	}
	report := v.VerifyTrace(b, trace)
	r.Trace = string(report.Status)
	a := report.Counterexample
	r.Counterexample = a
	if p == nil || a == nil {
		return r, nil
	}
	r.Located = a.Check == p.Code && a.Element == p.Element && a.Step == p.Step && a.Event == p.Event && a.Rule == p.Rule && slices.Contains(a.Requirements, p.Requirement)
	x, d := v.BuildLineage(b, nil, nil, nil, nil)
	if d.HasErrors() {
		return r, fmt.Errorf("lineage: %v", d)
	}
	// Resolve the actual local rule and independently follow the expected requirement.
	matches := x.Trace(v.Target{Element: a.Element, Constraint: a.Rule}).Matches
	r.evidence = compareEvidence(a, *p, matches)
	reverse := x.Trace(v.Target{Element: t.Ref{Kind: t.Requirement, ID: p.Requirement}}).Matches
	r.Indexed = r.Located && len(matches) == 1 && slices.ContainsFunc(reverse, func(m v.Match) bool { return m.Element == a.Element })
	return r, nil
}

type metrics struct {
	Faults             int      `json:"faults"`
	Detected           int      `json:"detected"`
	Located            int      `json:"located"`
	DetectionRate      *float64 `json:"detection_rate"`
	Accuracy           *float64 `json:"location_accuracy_detected"`
	Controls           int      `json:"controls"`
	FalsePositives     int      `json:"false_positives"`
	Unknown            int      `json:"unknown"`
	Unverified         int      `json:"unverified"`
	InconclusiveAlarms int      `json:"alarms_on_inconclusive"`
}

func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	x := float64(n) / float64(d)
	return &x
}
func (m *metrics) count(expected, actual v.Status, located bool) {
	switch expected {
	case v.Failed:
		m.Faults++
		if actual == v.Failed {
			m.Detected++
			if located {
				m.Located++
			}
		}
	case v.Passed:
		m.Controls++
		if actual == v.Failed {
			m.FalsePositives++
		}
	default:
		if actual == v.Failed {
			m.InconclusiveAlarms++
		}
	}
	if actual == v.Unknown {
		m.Unknown++
	}
	if actual == v.Unverified {
		m.Unverified++
	}
	m.DetectionRate = ratio(m.Detected, m.Faults)
	m.Accuracy = ratio(m.Located, m.Detected)
}

type comparison struct {
	Compiler metrics `json:"compiler_only"`
	Cross    metrics `json:"cross_stage"`
}
type summary struct {
	ByDimension map[string]*comparison `json:"by_dimension"`
	All         comparison             `json:"all"`
	Indexed     int                    `json:"indexed_behavior_faults"`
	IndexRate   *float64               `json:"indexed_over_behavior_faults"`
}

func (s *summary) add(r result) {
	if s.ByDimension == nil {
		s.ByDimension = map[string]*comparison{}
	}
	if s.ByDimension[r.Dimension] == nil {
		s.ByDimension[r.Dimension] = &comparison{}
	}
	actual := v.Status(r.Trace)
	if r.Compiler == v.Failed {
		actual = v.Failed
	}
	for _, pair := range []*comparison{&s.All, s.ByDimension[r.Dimension]} {
		pair.Compiler.count(r.Expected, r.Compiler, r.Located)
		pair.Cross.count(r.Expected, actual, r.Located)
	}
	if r.Indexed {
		s.Indexed++
	}
	if b := s.ByDimension["behavior"]; b != nil {
		s.IndexRate = ratio(s.Indexed, b.Cross.Faults)
	}
}

type report struct {
	Evidence evidenceReport      `json:"trace_evidence"`
	Notes    []string            `json:"notes"`
	Total    summary             `json:"total"`
	Samples  map[string]*summary `json:"samples"`
	Cases    map[string][]result `json:"cases"`
}

func compare() (report, error) {
	out := report{Samples: map[string]*summary{}, Cases: map[string][]result{}, Notes: []string{
		"仅采购审批和单访客房间两个模型，每类注入为有限固定样本，不能推断一般检出率或业务正确性。",
		"按用例计数。结构和契约各注入一个悬空引用。编译错误阻断行为验证，编译通过仅表示静态检查通过。",
		"检出率以预设故障为分母，定位准确率以检出为分母，零分母为 null。定位要求错误类型、元素、需求匹配，行为另核对步序、事件和规则。",
		"索引命中要求反例定位正确且规则或状态可查、需求可反查元素，不代表映射已审查。分母为全部行为故障。",
		"误报仅计正常轨迹上的失败。缺失身份和纯文本守卫独立计数，不进入正常或故障分母。unknown 与 unverified 按最终判定统计。",
	}}
	out.Evidence = newEvidenceReport()
	for _, name := range []string{"purchase", "room"} {
		f, err := load(name)
		if err != nil {
			return out, err
		}
		s := &summary{}
		out.Samples[name] = s
		for _, c := range cases(name) {
			r, err := run(f, c)
			if err != nil {
				return out, fmt.Errorf("%s/%s: %w", name, c.Name, err)
			}
			out.Evidence.add(name, r)
			s.add(r)
			out.Total.add(r)
			out.Cases[name] = append(out.Cases[name], r)
		}
	}
	return out, nil
}
func main() {
	out, err := compare()
	if err == nil {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		err = enc.Encode(out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
