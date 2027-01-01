package compiler

import (
	"maps"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/design"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// EffectPlan describes the successful path. A rejection preserves every field.
type EffectPlan struct {
	Reads, Writes, Frame []string
	Fields               map[string]m.Field
}

func AnalyzeEffects(g design.IR, tr m.Transition) EffectPlan {
	p := EffectPlan{Fields: effectFields(g, tr.Operation)}
	reads, writes := map[string]bool{}, map[string]bool{}
	for _, e := range tr.Effects {
		if e.Kind == m.Reject {
			continue
		}
		writes[e.Target] = true
		if x := e.Expression; x != nil {
			for _, op := range x.Operations() {
				for _, key := range []string{op.Left, op.Right} {
					if key == "" {
						continue
					}
					if _, literal := m.IntegerLiteral(key); !literal {
						reads[key] = true
					}
				}
			}
		}
		if e.Source != nil && e.Source.Field != "" {
			reads[e.Source.Field] = true
		}
	}
	p.Reads = slices.Sorted(maps.Keys(reads))
	p.Writes = slices.Sorted(maps.Keys(writes))
	for key := range p.Fields {
		if strings.HasPrefix(key, "state.") && !writes[key] {
			p.Frame = append(p.Frame, key)
		}
	}
	slices.Sort(p.Frame)
	return p
}

// AcceptsScalar applies the declared domain after type normalization.
func AcceptsScalar(f m.Field, value any) bool {
	v, ok := f.Type.Scalar(value)
	if !ok {
		return false
	}
	if len(f.Enum) > 0 && !slices.ContainsFunc(f.Enum, func(item any) bool { n, valid := f.Type.Scalar(item); return valid && n == v }) {
		return false
	}
	if r := f.Range; r != nil {
		var n float64
		switch x := v.(type) {
		case int64:
			n = float64(x)
		case float64:
			n = x
		default:
			return false
		}
		return (r.Min == nil || n >= *r.Min) && (r.Max == nil || n <= *r.Max)
	}
	return true
}

func (c *checker) effects(g design.IR, ref t.Ref, tr m.Transition) {
	p := AnalyzeEffects(g, tr)
	ids, branches, written := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range tr.Rules() {
		ids[r.ID] = true
	}
	for _, r := range slices.Concat(tr.Guards, tr.Preconditions) {
		branches[r.ID] = true
	}
	rejected := false
	rejectOnly := false
	for _, e := range tr.Effects {
		fail := func(code, msg string) {
			c.fail(ref, code, e.ID+" "+msg, "检查动作 ID、快照读取、写入目标及拒绝分支")
		}
		if !identifier.MatchString(e.ID) || ids[e.ID] {
			fail("invalid_effect_id", "动作 ID 无效、重复或与规则冲突")
		}
		ids[e.ID] = true
		if e.Kind == m.Reject {
			if rejected || e.Expression != nil || e.Source != nil || e.Target != "" || !identifier.MatchString(e.Code) {
				fail("invalid_reject", "仅允许一个带业务码且无写入的拒绝分支")
			}
			rejected = true
			if e.OnFailure == "" {
				rejectOnly = true
				if len(tr.Effects) != 1 || tr.To != tr.From || len(tr.Postconditions) > 0 {
					fail("invalid_reject", "独立拒绝必须保持原状态且无成功动作和后置条件")
				}
			} else if !branches[e.OnFailure] {
				fail("invalid_reject_rule", "拒绝分支只能绑定本转移的守卫或前置条件")
			}
			continue
		}
		if e.Kind != m.Assign && e.Kind != m.Emit {
			fail("invalid_effect_kind", "不支持的动作")
			continue
		}
		target, ok := p.Fields[e.Target]
		prefix := "state."
		if e.Kind == m.Emit {
			prefix = "output."
		}
		if !ok || !strings.HasPrefix(e.Target, prefix) || e.Code != "" || e.OnFailure != "" {
			fail("invalid_effect_target", "目标必须为对应作用域的已声明标量")
			continue
		}
		if written[e.Target] {
			fail("duplicate_effect_write", "目标重复写入："+e.Target)
		}
		written[e.Target] = true
		if x := e.Expression; x != nil {
			if inner := x.LeftExpression; inner != nil && (x.Left != "" || inner.LeftExpression != nil) {
				fail("invalid_expression_shape", "left_expression 只能嵌套一层，且不能同时填写 left")
				continue
			}
			for _, op := range x.Operations() {
				if e.Kind != m.Assign || e.Source != nil || target.Type.Kind != m.Integer || (op.Operator != m.Add && op.Operator != m.Sub && op.Operator != m.Mul && op.Operator != m.Div && op.Operator != m.Mod) {
					fail("invalid_expression", "整数赋值只能单独使用 add、sub、mul、div 或 mod 表达式，不能同时指定 source")
					continue
				}
				for i, key := range []string{op.Left, op.Right} {
					if i == 0 && op.LeftExpression != nil {
						continue
					}
					if n, literal := m.IntegerLiteral(key); literal {
						if i == 1 && n == 0 && (op.Operator == m.Div || op.Operator == m.Mod) {
							c.fail(ref, "zero_expression_divisor", e.ID+" 的常量除数不能为零", "将右操作数改为非零整数或有效的整数字段")
						}
						continue
					}
					if p.Fields[key].Type.Kind != m.Integer || !(strings.HasPrefix(key, "before.") || strings.HasPrefix(key, "input.")) {
						fail("invalid_expression_operand", "操作数必须是十进制 int64 常量或已声明的 before、input 整数字段")
					}
				}
			}
			continue
		}
		src := e.Source
		if src == nil || (src.Field == "") == (src.Value == nil) {
			fail("invalid_effect_source", "必须且只能提供 field 或 value")
			continue
		}
		if src.Field != "" {
			f, exists := p.Fields[src.Field]
			if !exists || (!strings.HasPrefix(src.Field, "before.") && !strings.HasPrefix(src.Field, "input.")) || f.Type.Kind != target.Type.Kind {
				fail("invalid_effect_read", "仅可读取同类型的 before 或 input 字段")
			}
		} else if !AcceptsScalar(target, src.Value) {
			fail("invalid_effect_literal", "常量类型、枚举或范围不符合目标声明")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(p.Fields)) {
		f := p.Fields[key]
		if f.Type.Kind == m.Reference || f.Type.Kind == m.List {
			c.fail(ref, "unsupported_effect_shape", "动作仅支持标量："+key, "使用平坦的标量契约")
		}
		if strings.HasPrefix(key, "output.") && f.Required && !written[key] && !rejectOnly {
			c.fail(ref, "missing_emit", "缺少必填输出："+key, "用 emit 生成该字段")
		}
	}
}
