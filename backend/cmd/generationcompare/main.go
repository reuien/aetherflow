// Run from backend with go run ./cmd/generationcompare.
package main

import (
	"encoding/json"
	"fmt"
	"go/types"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	v "github.com/reuien/aetherflow/internal/verification"
	"gopkg.in/yaml.v3"
)

const blocked v.Status = "blocked"

type stages struct {
	Design   v.Status `json:"design_compile"`
	Go       v.Status `json:"go_typecheck"`
	Contract v.Status `json:"contract"`
	Trace    v.Status `json:"trace"`
}
type row struct {
	Name      string        `json:"name"`
	Basic     stages        `json:"basic"`
	Feedback  stages        `json:"feedback"`
	Shared    []finding     `json:"shared_findings,omitempty"`
	Contracts []finding     `json:"contract_findings,omitempty"`
	Stop      *v.TraceCheck `json:"trace_stop,omitempty"`
}

func evaluate(name string, b compiler.Bundle, trace v.Trace, mutation string) (row, error) {
	r := row{Name: name}
	a, ds := codegen.Generate(b)
	if ds.HasErrors() {
		r.Basic = stages{v.Failed, blocked, blocked, blocked}
		r.Feedback = r.Basic
		for _, d := range ds {
			if d.Level == compiler.Error {
				r.Shared = append(r.Shared, finding{Stage: "design_compile", Element: d.Element, Requirements: d.Requirements, Message: d.Code + ": " + d.Message})
			}
		}
		return r, nil
	}
	// Perturb a private copy before either arm observes the candidate.
	if mutation != "" {
		old, next := " string ", " int64 "
		switch mutation {
		case "undefined_type":
			next = " MissingType "
		case "wrong_output":
			old, next = ") (Contract_receipt_2Ev1, error)", ") (string, error)"
		case "wrong_field":
		default:
			return r, fmt.Errorf("unknown mutation %s", mutation)
		}
		if !strings.Contains(a.Source, old) {
			return r, fmt.Errorf("cannot inject %s", mutation)
		}
		a.Source = strings.Replace(a.Source, old, next, 1)
	}
	pkg, fs, err := typecheck(a)
	if err != nil {
		e, ok := err.(types.Error)
		if !ok {
			return r, err
		}
		r.Shared = []finding{at(b, a, fs.Position(e.Pos).Line, "go_typecheck", e.Msg)}
		r.Basic = stages{v.Passed, v.Failed, blocked, blocked}
		r.Feedback = r.Basic
		return r, nil
	}
	r.Basic = stages{v.Passed, v.Passed, v.Unverified, v.Unverified}
	r.Feedback = r.Basic
	r.Feedback.Contract, r.Contracts = contracts(b, a, pkg, fs)
	if r.Feedback.Contract != v.Passed {
		r.Feedback.Trace = blocked
		return r, nil
	}
	report := v.VerifyTrace(b, trace)
	r.Feedback.Trace = report.Status
	r.Stop = report.Counterexample
	if r.Stop == nil && report.Status != v.Passed {
		for i := range report.Checks {
			if report.Checks[i].Status == report.Status {
				r.Stop = &report.Checks[i]
				break
			}
		}
	}
	return r, nil
}

type counts map[string]map[v.Status]int

func (c counts) add(s stages) {
	for key, status := range map[string]v.Status{"design_compile": s.Design, "go_typecheck": s.Go, "contract": s.Contract, "trace": s.Trace} {
		if c[key] == nil {
			c[key] = map[v.Status]int{v.Passed: 0, v.Failed: 0, blocked: 0, v.Unknown: 0, v.Unverified: 0}
		}
		c[key][status]++
	}
}

type summary struct {
	Basic    counts `json:"basic"`
	Feedback counts `json:"feedback"`
}

func (s *summary) add(r row) {
	if s.Basic == nil {
		s.Basic = counts{}
		s.Feedback = counts{}
	}
	s.Basic.add(r.Basic)
	s.Feedback.add(r.Feedback)
}

type sample struct {
	summary
	Cases []row `json:"cases"`
}
type report struct {
	Notes   []string           `json:"notes"`
	Total   summary            `json:"total"`
	Samples map[string]*sample `json:"samples"`
}

func runSample(id string) (sample, error) {
	var s sample
	var traces map[string]v.Trace
	prefix := "examples/design/" + id
	model, err := os.ReadFile(prefix + ".behavior.yaml")
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(prefix + ".traces.yaml")
	if err != nil {
		return s, err
	}
	if err = yaml.Unmarshal(data, &traces); err != nil {
		return s, err
	}
	if len(traces["valid"].Steps) == 0 {
		return s, fmt.Errorf("missing valid trace")
	}
	run := func(name, mutation string, trace v.Trace) error {
		var b compiler.Bundle
		if err := yaml.Unmarshal(model, &b); err != nil {
			return err
		}
		if b.Design.Behavior == nil || len(b.Design.Operations) == 0 {
			return fmt.Errorf("fixture requires behavior and operations")
		}
		switch mutation {
		case "missing_contract":
			b.Design.Operations[0].Input = "missing.v1"
			mutation = ""
		case "text_guard":
			found := false
			for _, tr := range b.Design.Behavior.Transitions {
				if len(tr.Guards) > 0 {
					tr.Guards[0].Condition = nil
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("missing guard")
			}
			mutation = ""
		}
		r, err := evaluate(name, b, trace, mutation)
		if err == nil {
			s.add(r)
			s.Cases = append(s.Cases, r)
		}
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(traces)) {
		if err := run(name, "", traces[name]); err != nil {
			return s, err
		}
	}
	for _, name := range []string{"missing_contract", "undefined_type", "wrong_field", "wrong_output", "text_guard"} {
		if err := run(name, name, traces["valid"]); err != nil {
			return s, err
		}
	}
	return s, nil
}

func compare() (report, error) {
	out := report{Samples: map[string]*sample{}, Notes: []string{
		"仅采购审批和单访客房间两个固定模型。每条 YAML 轨迹一次，另各注入缺失输入契约、未定义 Go 类型、首个字符串字段类型漂移、首个操作返回类型漂移、纯文本守卫。重复使用同一模型，不是独立随机样本。",
		"两组共享候选源码和编译诊断。Go 检查为内存解析和 go/types 类型检查。反馈组按模型核对必填标量字段、JSON 标签、契约结构及操作签名，再检查模型观察轨迹。",
		"blocked 表示上游未通过。unverified 表示基础组未做该检查或反馈组规则不可自动验证。unknown 表示观测证据不足。统计按用例、阶段计算。",
		"反馈仅报告定位，不自动修复。轨迹不执行 Go 声明骨架，不证明生成业务实现正确或可推广至其他模型。",
	}}
	for _, id := range []string{"purchase", "room"} {
		s, err := runSample(id)
		if err != nil {
			return out, fmt.Errorf("%s: %w", id, err)
		}
		out.Samples[id] = &s
		for _, r := range s.Cases {
			out.Total.add(r)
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
