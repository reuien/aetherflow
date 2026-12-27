// Command experiment1 compares two verification scopes on the same purchase trials.
// Run from backend with go run ./cmd/experiment1.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/reuien/aetherflow/internal/compiler"
	t "github.com/reuien/aetherflow/internal/traceability"
	"github.com/reuien/aetherflow/internal/verification"
)

type observation struct {
	Code         string   `json:"code"`
	Element      t.Ref    `json:"element"`
	Requirements []string `json:"requirements,omitempty"`
	Constraint   string   `json:"constraint,omitempty"`
	Artifact     string   `json:"artifact,omitempty"`
	Line         int      `json:"line,omitempty"`
}
type outcome struct {
	Errors     []observation `json:"errors"`
	Warnings   int           `json:"warnings"`
	Unknown    *int          `json:"unknown"`
	Unverified *int          `json:"unverified"`
	Detected   bool          `json:"detected"`
	Located    bool          `json:"located"`
}
type row struct {
	Category string       `json:"category"`
	Expected *expectation `json:"expected"`
	Compiler outcome      `json:"compiler_only"`
	Cross    outcome      `json:"cross_stage"`
}
type metrics struct {
	Faults            int      `json:"fault_cases"`
	Detected          int      `json:"detected"`
	DetectionRate     *float64 `json:"detection_rate"`
	Located           int      `json:"located"`
	LocalizationRate  *float64 `json:"location_rate_all_faults"`
	Accuracy          *float64 `json:"location_accuracy_detected"`
	Controls          int      `json:"controls"`
	FalsePositives    int      `json:"false_positive_controls"`
	FalsePositiveRate *float64 `json:"false_positive_rate"`
	UnexpectedErrors  int      `json:"unexpected_errors_in_fault_cases"`
}
type report struct {
	Compiler metrics  `json:"compiler_only"`
	Cross    metrics  `json:"cross_stage"`
	Cases    []row    `json:"cases"`
	Notes    []string `json:"notes"`
}

func (o *outcome) record(d compiler.Diagnostic, constraint, artifact string, line int) {
	if d.Level != compiler.Error {
		o.Warnings++
		return
	}
	o.Errors = append(o.Errors, observation{d.Code, d.Element, d.Requirements, constraint, artifact, line})
}

// Each fault contributes at most one detection and one correct location.
func (m *metrics) score(w *expectation, o *outcome) {
	if w == nil {
		m.Controls++
		if len(o.Errors) > 0 {
			m.FalsePositives++
		}
		return
	}
	m.Faults++
	for _, v := range o.Errors {
		if v.Code != w.Code {
			m.UnexpectedErrors++
			continue
		}
		o.Detected = true
		if v.Element != w.Element || !slices.Contains(v.Requirements, w.Requirement) {
			continue
		}
		if w.Constraint != "" && v.Constraint != w.Constraint {
			continue
		}
		if w.Artifact != "" && (v.Artifact != w.Artifact || v.Line != w.Line) {
			continue
		}
		o.Located = true
	}
	if o.Detected {
		m.Detected++
	}
	if o.Located {
		m.Located++
	}
}
func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	r := float64(n) / float64(d)
	return &r
}
func (m *metrics) finish() {
	m.DetectionRate = ratio(m.Detected, m.Faults)
	m.LocalizationRate = ratio(m.Located, m.Faults)
	m.Accuracy = ratio(m.Located, m.Detected)
	m.FalsePositiveRate = ratio(m.FalsePositives, m.Controls)
}

func run(in inputs) (report, error) {
	r := report{Notes: []string{
		"同一采购样例，每类仅一次单故障注入，正常对照一次。结果体现两种检查范围，不能外推到其他系统或故障分布。",
		"仅编译器读取设计包。跨阶段验证另读取审查、场景、视图与 Go 产物。仅匹配预期错误码的 error 计为检出，每例最多一次。",
		"定位须同时匹配元素种类、ID 和需求，涉及约束或产物时还须匹配约束 ID 或基线文件及行号。分别按全部故障和已检出故障计算。",
		"误报按正常对照出现 error 的样例数统计。警告、unknown（证据不足）、unverified（尚未验证）均不计为错误，也不证明业务满足。null 表示未测、不适用或分母为零。",
	}}
	for _, tc := range trials() {
		f, err := in.baseline()
		if err != nil {
			return report{}, err
		}
		if err := tc.inject(f); err != nil {
			return report{}, err
		}
		item := row{Category: tc.name, Compiler: outcome{Errors: []observation{}}, Cross: outcome{Errors: []observation{}}}
		if tc.name != "control" {
			item.Expected = &tc.want
		}
		for _, d := range compiler.Compile(f.bundle) {
			item.Compiler.record(d, "", "", 0)
		}
		s := verification.Summarize(f.bundle, f.reviews, &f.goFile, f.views, f.facts)
		if !s.Blocked {
			item.Cross.Unknown = &s.Unknown
			item.Cross.Unverified = &s.Unverified
		}
		for _, issue := range s.Issues {
			item.Cross.record(issue.Diagnostic, issue.Constraint, issue.Artifact, issue.Line)
		}
		r.Compiler.score(item.Expected, &item.Compiler)
		r.Cross.score(item.Expected, &item.Cross)
		r.Cases = append(r.Cases, item)
	}
	r.Compiler.finish()
	r.Cross.finish()
	return r, nil
}

func execute() error {
	in, err := load(os.DirFS("examples/design"))
	if err != nil {
		return err
	}
	result, err := run(in)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

func main() {
	if err := execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
