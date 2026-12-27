package compiler

import (
	"math"
	"regexp"
	"slices"

	"github.com/reuien/aetherflow/internal/design"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// TraceLinks includes inline operation requirements without editing the bundle.
// Duplicate declarations are retained so the compiler can diagnose them.
func (b Bundle) TraceLinks() t.Links {
	links := slices.Clip(b.Links)
	for _, op := range b.Design.Operations {
		for _, id := range op.Requirements {
			links = append(links, t.Link{RequirementID: id, Element: t.Ref{Kind: t.Operation, ID: op.Name}})
		}
	}
	return links
}

func traceTarget(k t.Kind) bool {
	return k == t.Node || k == t.Edge || k == t.Schema || k == t.Operation || k == t.State || k == t.Transition || k == t.Invariant
}

var identifier = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]*$")

func (c *checker) dataModel(g design.IR) {
	for _, s := range g.Schemas {
		ref := c.declare(t.Schema, s.Name)
		if !identifier.MatchString(s.Name) || len(s.Fields) == 0 {
			c.fail(ref, "invalid_schema", "结构名称无效或缺少字段", "名称以英文字母开头，仅使用字母、数字和下划线，至少声明一个字段")
		}
	}
	for _, v := range g.Contracts {
		if len(g.Schemas) > 0 && !c.declared[t.Ref{Kind: t.Schema, ID: v.Type}] {
			c.fail(t.Ref{Kind: t.Contract, ID: v.ID}, "unknown_schema", "契约引用未声明的结构："+v.Type, "将 type 指向已声明的 schema 名称")
		}
	}
	required := map[string][]string{}
	for _, s := range g.Schemas {
		ref := t.Ref{Kind: t.Schema, ID: s.Name}
		seen := map[string]bool{}
		for _, f := range s.Fields {
			if !identifier.MatchString(f.Name) || seen[f.ExportedName()] {
				c.fail(ref, "invalid_field", "字段名称无效或冲突："+f.Name, "使用字母开头的标识符，确保导出后的字段名唯一")
			}
			seen[f.ExportedName()] = true
			c.field(ref, f)
			if f.Required && f.Type.Kind == m.Reference {
				required[s.Name] = append(required[s.Name], f.Type.Ref)
			}
		}
	}
	// Only by-value references determine struct size. Pointers and slices break cycles.
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		if done[name] {
			return
		}
		if visiting[name] {
			c.fail(t.Ref{Kind: t.Schema, ID: name}, "recursive_schema", "必填结构引用形成环："+name, "使用可选引用或集合打断值递归")
			return
		}
		visiting[name] = true
		for _, next := range required[name] {
			visit(next)
		}
		delete(visiting, name)
		done[name] = true
	}
	for _, s := range g.Schemas {
		visit(s.Name)
	}
	for _, op := range g.Operations {
		ref := c.declare(t.Operation, op.Name)
		if !identifier.MatchString(op.Name) {
			c.fail(ref, "invalid_operation", "操作名称无效", "使用字母开头的唯一标识符")
		}
		if !c.declared[t.Ref{Kind: t.Contract, ID: op.Input}] {
			c.fail(ref, "invalid_input_contract", "输入契约不存在："+op.Input, "将 input 指向已声明契约 ID")
		}
		if !c.declared[t.Ref{Kind: t.Contract, ID: op.Output}] {
			c.fail(ref, "invalid_output_contract", "输出契约不存在："+op.Output, "将 output 指向已声明契约 ID")
		}
	}
}

func (c *checker) field(ref t.Ref, f m.Field) {
	fail := func(code, msg, fix string) { c.fail(ref, code, "字段 "+f.Name+"："+msg, fix) }
	typ := &f.Type
	for depth := 0; ; depth++ {
		if depth > 32 {
			fail("invalid_type", "集合嵌套过深", "集合嵌套最多 32 层")
			return
		}
		if (typ.Kind == m.List) != (typ.Items != nil) || (typ.Kind != m.Reference && typ.Ref != "") {
			fail("invalid_type", "类型参数不匹配", "仅 list 需要 items，仅 ref 需要 ref")
			return
		}
		if typ.Kind != m.List {
			break
		}
		typ = typ.Items
	}
	switch typ.Kind {
	case m.Reference:
		if !c.declared[t.Ref{Kind: t.Schema, ID: typ.Ref}] {
			fail("unknown_schema", "未定义的引用："+typ.Ref, "指定有效的 schema 名称")
		}
	case m.String, m.Boolean, m.Integer, m.Number:
	default:
		fail("invalid_type", "未知数据类型", "使用 string、boolean、integer、number、ref 或 list")
	}
	if f.Range != nil && !validRange(f.Type.Kind, f.Range) {
		fail("invalid_range", "数值范围无效", "仅数值字段可指定范围，至少填写一个有限边界且 min ≤ max，整数边界须为安全整数")
		return
	}
	if f.Enum == nil {
		return
	}
	if len(f.Enum) == 0 {
		fail("invalid_enum", "枚举为空", "提供非空标量枚举或移除 enum")
		return
	}
	seen := map[any]bool{}
	for _, v := range f.Enum {
		normalized, ok := f.Type.Scalar(v)
		if !ok || seen[normalized] {
			fail("invalid_enum", "枚举类型错误或值重复", "使用与字段同类型且互异的非空、有限标量值")
			return
		}
		seen[normalized] = true
		if r := f.Range; r != nil {
			var n float64
			switch v := normalized.(type) {
			case int64:
				n = float64(v)
			case float64:
				n = v
			}
			if (r.Min != nil && n < *r.Min) || (r.Max != nil && n > *r.Max) {
				fail("enum_out_of_range", "枚举值超出范围", "确保所有枚举值位于声明的闭区间内")
				return
			}
		}
	}
}

func validRange(kind m.TypeKind, r *m.Range) bool {
	if (kind != m.Integer && kind != m.Number) || (r.Min == nil && r.Max == nil) {
		return false
	}
	for _, p := range []*float64{r.Min, r.Max} {
		if p == nil {
			continue
		}
		if math.IsInf(*p, 0) || math.IsNaN(*p) {
			return false
		}
		if kind == m.Integer && (math.Trunc(*p) != *p || math.Abs(*p) > 1<<53-1) {
			return false
		}
	}
	return r.Min == nil || r.Max == nil || *r.Min <= *r.Max
}
