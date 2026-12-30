// Package compiler validates a design bundle without executing it.
package compiler

import (
	"strings"

	"github.com/reuien/aetherflow/internal/design"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	"github.com/reuien/aetherflow/internal/requirement"
	t "github.com/reuien/aetherflow/internal/traceability"
)

type Bundle struct {
	Requirements []requirement.Requirement `json:"requirements" yaml:"requirements"`
	Design       design.IR                 `json:"design" yaml:"design"`
	Links        t.Links                   `json:"links,omitempty" yaml:"links,omitempty"`
}
type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

type Diagnostic struct {
	Code         string   `json:"code" yaml:"code"`
	Level        Severity `json:"level" yaml:"level"`
	Element      t.Ref    `json:"element" yaml:"element"`
	Requirements []string `json:"requirements,omitempty" yaml:"requirements,omitempty"`
	Message      string   `json:"message" yaml:"message"`
	Suggestion   string   `json:"suggestion" yaml:"suggestion"`
}
type Diagnostics []Diagnostic

func (ds Diagnostics) HasErrors() bool {
	for _, d := range ds {
		if d.Level == Error {
			return true
		}
	}
	return false
}

type checker struct {
	diagnostics Diagnostics
	refs        map[t.Ref][]string
	declared    map[t.Ref]bool
	ports       map[string]map[string]m.Port
	contracts   map[string]string
}

func (c *checker) fail(ref t.Ref, code, msg, fix string) {
	c.diagnostics = append(c.diagnostics, Diagnostic{Code: code, Level: Error, Element: ref, Requirements: c.refs[ref], Message: msg, Suggestion: fix})
}
func blank(s string) bool { return strings.TrimSpace(s) == "" }
func (c *checker) declare(kind t.Kind, id string) t.Ref {
	ref := t.Ref{Kind: kind, ID: id}
	if blank(id) || c.declared[ref] {
		c.fail(ref, "invalid_id", "元素 ID 为空或重复", "为同类元素指定唯一且稳定的 ID")
	} else {
		c.declared[ref] = true
	}
	return ref
}

// Compile reports diagnostics in input order within each pass. It never mutates the bundle.
func Compile(b Bundle) Diagnostics {
	c := checker{refs: make(map[t.Ref][]string), declared: make(map[t.Ref]bool), ports: make(map[string]map[string]m.Port), contracts: make(map[string]string)}
	b.Links = b.TraceLinks()
	seen := make(map[t.Link]bool)
	for _, l := range b.Links {
		if !seen[l] && traceTarget(l.Element.Kind) {
			c.refs[l.Element] = append(c.refs[l.Element], l.RequirementID)
			seen[l] = true
		}
	}
	for _, r := range b.Requirements {
		ref := c.declare(t.Requirement, r.ID)
		c.refs[ref] = []string{r.ID}
		if err := r.Validate(); err != nil {
			c.fail(ref, "invalid_requirement", err.Error(), "修正需求字段和验收条件")
		}
		if r.Status == requirement.Pending {
			c.diagnostics = append(c.diagnostics, Diagnostic{Level: Warning, Code: "pending_requirement", Element: ref, Requirements: c.refs[ref], Message: "需求尚未确认", Suggestion: "请需求方核对验收条件"})
		}
	}
	for _, r := range b.Requirements {
		for _, id := range r.Related {
			if !c.declared[t.Ref{Kind: t.Requirement, ID: id}] {
				c.fail(t.Ref{Kind: t.Requirement, ID: r.ID}, "unknown_requirement", "关联需求不存在："+id, "补充关联需求或修正引用")
			}
		}
	}
	g := b.Design
	root := c.declare(t.Design, g.ID)
	if g.Version < 1 || len(g.Nodes) == 0 {
		c.fail(root, "invalid_design", "设计缺少正版本号或节点", "指定正整数版本并至少定义一个节点")
	}
	for _, v := range g.Contracts {
		ref := c.declare(t.Contract, v.ID)
		if blank(v.Type) || strings.TrimSpace(v.Type) != v.Type {
			c.fail(ref, "invalid_contract", "契约类型为空或含首尾空格", "指定无首尾空格的契约类型")
		}
		c.contracts[v.ID] = v.Type
	}
	c.dataModel(g)
	if g.Behavior != nil {
		c.behavior(g)
	}
	for _, n := range g.Nodes {
		c.node(n)
	}
	for _, e := range g.Edges {
		c.edge(e)
	}
	c.checkLinks(b)
	return c.diagnostics
}

func (c *checker) checkLinks(b Bundle) {
	seen := make(map[t.Link]bool)
	covered := make(map[string]bool)
	for _, l := range b.Links {
		code := "invalid_trace"
		var msg, fix string
		switch {
		case seen[l]:
			code = "duplicate_trace"
			msg, fix = "重复追踪同一需求和元素", "删除重复关联，保留一条追踪"
		case !c.declared[t.Ref{Kind: t.Requirement, ID: l.RequirementID}]:
			msg, fix = "追踪引用的需求不存在", "补充需求声明或修正 requirement_id"
		case !traceTarget(l.Element.Kind):
			msg, fix = "不支持的追踪目标", "使用 node、edge、schema、operation、state、transition 或 invariant"
		case !c.declared[l.Element]:
			msg, fix = "追踪目标不存在", "检查目标的种类与 ID 是否属于当前设计"
		default:
			covered[l.RequirementID] = true
		}
		seen[l] = true
		if msg != "" {
			c.diagnostics = append(c.diagnostics, Diagnostic{Code: code, Level: Error, Element: l.Element, Requirements: []string{l.RequirementID}, Message: msg + "：" + l.RequirementID, Suggestion: fix})
		}
	}
	for _, r := range b.Requirements {
		if r.Status == requirement.Confirmed && !covered[r.ID] {
			ref := t.Ref{Kind: t.Requirement, ID: r.ID}
			c.diagnostics = append(c.diagnostics, Diagnostic{Code: "untraced_requirement", Level: Warning, Element: ref, Requirements: []string{r.ID}, Message: "已确认需求没有有效设计追踪", Suggestion: "将需求关联到实现它的节点或边"})
		}
	}
}

func (c *checker) constraints(ref t.Ref, rules []m.Constraint) {
	seen := make(map[string]bool)
	for _, r := range rules {
		if blank(r.ID) || seen[r.ID] || blank(r.Rule) {
			c.fail(ref, "invalid_constraint", "无效约束："+r.ID, "在元素内使用唯一约束 ID 并填写规则")
		}
		if r.Condition != nil {
			if r.Condition.Operator.IsIntegerBound() && (ref.Kind == t.Node || ref.Kind == t.Edge) {
				c.fail(ref, "invalid_condition", "约束 "+r.ID+" 缺少整数类型信息", "请将 lt、gt、lte 和 gte 用于有类型声明的行为规则")
			} else if err := r.Condition.Validate(); err != nil {
				c.fail(ref, "invalid_condition", "约束条件无效："+r.ID, err.Error())
			}
		}
		seen[r.ID] = true
	}
}
func (c *checker) node(n m.Node) {
	ref := c.declare(t.Node, n.ID)
	if !n.Kind.Valid() || blank(n.Name) {
		c.fail(ref, "invalid_node", "节点类型未知或名称为空", "使用支持的节点类型并填写名称")
	}
	c.constraints(ref, n.Constraints)
	ports := make(map[string]m.Port)
	c.ports[n.ID] = ports
	for _, p := range n.Ports {
		_, exists := ports[p.ID]
		switch {
		case blank(p.ID) || exists:
			c.fail(ref, "invalid_port", "端口 ID 为空或重复："+p.ID, "在节点内使用唯一端口 ID")
			continue
		case blank(p.Type) || strings.TrimSpace(p.Type) != p.Type:
			c.fail(ref, "invalid_port", "端口类型无效："+p.ID, "填写无首尾空格的数据类型")
		case p.Direction != m.Input && p.Direction != m.Output:
			c.fail(ref, "invalid_port", "端口方向无效："+p.ID, "方向仅允许 in 或 out")
		}
		ports[p.ID] = p
		if p.Contract != "" {
			if typ, ok := c.contracts[p.Contract]; !ok {
				c.fail(ref, "invalid_port_contract", "端口 "+p.ID+" 引用了未声明契约 "+p.Contract, "补充契约声明或修正契约 ID")
			} else if typ != p.Type {
				c.fail(ref, "invalid_port_contract", "端口 "+p.ID+" 类型与契约 "+p.Contract+" 不一致", "将端口类型设为 "+typ+" 或选择匹配契约")
			}
		}
	}
}
func (c *checker) edge(e m.Edge) {
	ref := c.declare(t.Edge, e.ID)
	if !e.Kind.Valid() {
		c.fail(ref, "invalid_edge", "未知边类型", "使用支持的边类型")
	}
	c.constraints(ref, e.Constraints)
	if c.ports[e.From.Node] == nil || c.ports[e.To.Node] == nil {
		c.fail(ref, "unknown_node", "边引用不存在的节点："+e.From.Node+" → "+e.To.Node, "检查两端节点 ID")
		return
	}
	// Structural relations may omit ports. A bound connection always needs both ends.
	if e.Kind != m.DataFlow && e.From.Port == "" && e.To.Port == "" {
		return
	}
	from, ok1 := c.ports[e.From.Node][e.From.Port]
	to, ok2 := c.ports[e.To.Node][e.To.Port]
	path := e.From.Node + "." + e.From.Port + " → " + e.To.Node + "." + e.To.Port
	if !ok1 || !ok2 {
		c.fail(ref, "unknown_port", "缺失端口或端口不存在："+path, "为两端指定所属节点的端口")
		return
	}
	if from.Direction != m.Output || to.Direction != m.Input {
		c.fail(ref, "port_direction", "端口方向错误："+path, "将源端口设为 out，目标端口设为 in")
	}
	if from.Type != to.Type {
		c.fail(ref, "type_mismatch", "端口类型不匹配："+from.Type+" → "+to.Type, "两端类型须完全一致，检查大小写或显式增加转换节点")
	}
	if from.Contract != to.Contract {
		c.fail(ref, "contract_mismatch", "端口契约不匹配："+from.Contract+" → "+to.Contract, "两端须引用相同契约 ID（含版本），或均不绑定契约")
	}
}
