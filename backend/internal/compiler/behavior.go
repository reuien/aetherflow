package compiler

import (
	"math"
	"strconv"
	"strings"

	"github.com/reuien/aetherflow/internal/design"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// BehaviorFields resolves scalar operands against the state and operation contracts.
// Nested records and collections do not have scalar equality semantics.
func BehaviorFields(g design.IR, operation string) map[string]m.TypeKind {
	fields := make(map[string]m.TypeKind)
	for name, f := range effectFields(g, operation) {
		switch f.Type.Kind {
		case m.String, m.Integer, m.Boolean, m.Number:
			fields[name] = f.Type.Kind
		}
	}
	return fields
}

func effectFields(g design.IR, operation string) map[string]m.Field {
	fields := map[string]m.Field{}
	if g.Behavior == nil {
		return fields
	}
	add := func(scope, name string) {
		for _, s := range g.Schemas {
			if s.Name != name {
				continue
			}
			for _, f := range s.Fields {
				fields[scope+"."+f.Name] = f
			}
		}
	}
	add("state", g.Behavior.Schema)
	add("before", g.Behavior.Schema)
	for _, op := range g.Operations {
		if op.Name != operation {
			continue
		}
		for _, c := range g.Contracts {
			if c.ID == op.Input {
				add("input", c.Type)
			}
			if c.ID == op.Output {
				add("output", c.Type)
			}
		}
	}
	return fields
}

// BehaviorScalar uses the same conversion for design literals and observed facts.
func BehaviorScalar(kind m.TypeKind, raw string) (any, bool) {
	switch kind {
	case m.String:
		return raw, !blank(raw)
	case m.Boolean:
		return raw == "true", raw == "true" || raw == "false"
	case m.Integer:
		v, err := strconv.ParseInt(raw, 10, 64)
		return v, err == nil
	case m.Number:
		v, err := strconv.ParseFloat(raw, 64)
		return v, err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
	}
	return nil, false
}

func (c *checker) behavior(g design.IR) {
	b := g.Behavior
	root := t.Ref{Kind: t.Design, ID: g.ID}
	if !c.declared[t.Ref{Kind: t.Schema, ID: b.Schema}] {
		c.fail(root, "unknown_state_schema", "状态数据结构不存在："+b.Schema, "指定已声明的 schema")
	}
	states := map[string]m.State{}
	var initial []string
	for _, s := range b.States {
		ref := c.declare(t.State, s.ID)
		if !identifier.MatchString(s.ID) {
			c.fail(ref, "invalid_state", "状态名称无效", "使用字母开头的唯一标识符")
		}
		states[s.ID] = s
		if s.Initial {
			initial = append(initial, s.ID)
		}
	}
	if len(initial) != 1 {
		c.fail(root, "invalid_initial", "初始状态数量不为一", "仅将一个状态设置为 initial")
	}
	next := map[string][]string{}
	seen := map[[2]string]bool{}
	for _, tr := range b.Transitions {
		ref := c.declare(t.Transition, tr.ID)
		if !identifier.MatchString(tr.ID) {
			c.fail(ref, "invalid_transition", "转移名称无效", "使用字母开头的唯一标识符")
		}
		src, ok := states[tr.From]
		if !ok {
			c.fail(ref, "unknown_source", "源状态不存在："+tr.From, "修正 from 引用")
		} else if src.Terminal {
			c.fail(ref, "terminal_exit", "终态不能有出边："+tr.From, "删除转移或取消该状态的终态声明")
		}
		if _, ok := states[tr.To]; !ok {
			c.fail(ref, "unknown_target", "目标状态不存在："+tr.To, "修正 to 引用")
		}
		if tr.Operation != "" && !c.declared[t.Ref{Kind: t.Operation, ID: tr.Operation}] {
			c.fail(ref, "unknown_operation", "操作不存在："+tr.Operation, "引用已声明操作或仅指定事件")
		}
		if !identifier.MatchString(tr.Trigger()) {
			c.fail(ref, "invalid_trigger", "触发名缺失或无效", "指定有效事件名或操作名")
		}
		key := [2]string{tr.From, tr.Trigger()}
		if seen[key] {
			c.fail(ref, "ambiguous_transition", "同一源状态重复响应事件："+tr.Trigger(), "每个源状态和触发名只能有一个目标")
		}
		seen[key] = true
		next[tr.From] = append(next[tr.From], tr.To)
		fields := BehaviorFields(g, tr.Operation)
		c.constraints(ref, tr.Rules())
		if len(tr.Effects) > 0 {
			c.effects(g, ref, tr)
		}
		c.operands(ref, tr.Guards, fields, "guard")
		c.operands(ref, tr.Preconditions, fields, "precondition")
		c.operands(ref, tr.Postconditions, fields, "postcondition")
	}
	fields := BehaviorFields(g, "")
	for _, inv := range b.Invariants {
		ref := c.declare(t.Invariant, inv.ID)
		if _, ok := states[inv.State]; inv.State != "" && !ok {
			c.fail(ref, "unknown_invariant_state", "不变量状态不存在："+inv.State, "指定有效状态或省略 state 以全局检查")
		}
		rules := []m.Constraint{inv.Constraint}
		c.constraints(ref, rules)
		c.operands(ref, rules, fields, "invariant")
	}
	if len(initial) != 1 || c.diagnostics.HasErrors() {
		return
	}
	// Structural reachability ignores guards, which depend on observed inputs.
	reached := map[string]bool{initial[0]: true}
	queue := initial
	for i := 0; i < len(queue); i++ {
		for _, id := range next[queue[i]] {
			if !reached[id] {
				reached[id] = true
				queue = append(queue, id)
			}
		}
	}
	for _, s := range b.States {
		if !reached[s.ID] {
			ref := t.Ref{Kind: t.State, ID: s.ID}
			c.diagnostics = append(c.diagnostics, Diagnostic{Code: "unreachable_state", Level: Warning, Element: ref, Requirements: c.refs[ref], Message: "从初态不可达：" + s.ID, Suggestion: "补充进入该状态的转移或移除状态"})
		}
	}
}

func (c *checker) operands(ref t.Ref, rules []m.Constraint, fields map[string]m.TypeKind, phase string) {
	allowed := func(key string) bool {
		if phase == "invariant" {
			return strings.HasPrefix(key, "state.")
		}
		return phase == "postcondition" || !strings.HasPrefix(key, "output.")
	}
	for _, rule := range rules {
		if !identifier.MatchString(rule.ID) {
			c.fail(ref, "invalid_rule_id", "规则标识无效："+rule.ID, "使用字母开头的唯一标识符")
		}
		cond := rule.Condition
		if cond == nil || cond.Validate() != nil {
			continue
		}
		kind, ok := fields[cond.Field]
		if !ok || !allowed(cond.Field) {
			c.fail(ref, "invalid_operand", phase+" "+rule.ID+" 无法读取 "+cond.Field, "检查字段声明和作用域；不变量仅读取 state，output 仅在后置阶段可用")
		} else if cond.Operator.IsIntegerBound() && kind != m.Integer {
			c.fail(ref, "invalid_operand", phase+" "+rule.ID+" 的 "+cond.Field+" 不是整数", "lt、gt、lte 和 gte 的两侧都必须是整数")
		} else if cond.OtherField != "" {
			if !allowed(cond.OtherField) || fields[cond.OtherField] != kind {
				c.fail(ref, "invalid_operand", phase+" "+rule.ID+" 比较字段不可用或类型不同："+cond.OtherField, "使用本阶段同类型标量字段")
			}
		} else if _, ok := BehaviorScalar(kind, cond.Value); !ok {
			c.fail(ref, "invalid_literal", phase+" "+rule.ID+" 比较值类型不符", "提供与字段类型匹配的标量值")
		}
	}
}
