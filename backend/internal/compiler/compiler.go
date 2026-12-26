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
	Links        []t.Link                  `json:"links,omitempty" yaml:"links,omitempty"`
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
	for _, l := range b.Links {
		c.refs[l.Element] = append(c.refs[l.Element], l.RequirementID)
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
		if blank(v.Type) {
			c.fail(ref, "invalid_contract", "契约缺少数据类型", "指定契约类型")
		}
		c.contracts[v.ID] = v.Type
	}
	for _, n := range g.Nodes {
		c.node(n)
	}
	for _, e := range g.Edges {
		c.edge(e)
	}
	for _, l := range b.Links {
		if !c.declared[t.Ref{Kind: t.Requirement, ID: l.RequirementID}] || (l.Element.Kind != t.Node && l.Element.Kind != t.Edge) || !c.declared[l.Element] {
			c.fail(l.Element, "invalid_trace", "无法解析需求追踪："+l.RequirementID, "检查需求 ID、元素种类和节点或边 ID")
		}
	}
	return c.diagnostics
}

func (c *checker) constraints(ref t.Ref, rules []m.Constraint) {
	seen := make(map[string]bool)
	for _, r := range rules {
		if blank(r.ID) || seen[r.ID] || blank(r.Rule) {
			c.fail(ref, "invalid_constraint", "无效约束："+r.ID, "在元素内使用唯一约束 ID 并填写规则")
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
		if blank(p.ID) || exists || blank(p.Type) || (p.Direction != m.Input && p.Direction != m.Output) {
			c.fail(ref, "invalid_port", "无效端口："+p.ID, "检查端口 ID 唯一性、数据类型和 in/out 方向")
		}
		ports[p.ID] = p
		if p.Contract != "" {
			if typ, ok := c.contracts[p.Contract]; !ok || typ != p.Type {
				c.fail(ref, "invalid_port_contract", "端口 "+p.ID+" 无法匹配契约 "+p.Contract, "声明同类型契约并检查 ID")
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
	if !ok1 || !ok2 {
		c.fail(ref, "unknown_port", "缺失端口或端口不存在："+e.From.Port+" → "+e.To.Port, "为两端指定所属节点的端口")
		return
	}
	if from.Direction != m.Output || to.Direction != m.Input {
		c.fail(ref, "port_direction", "端口方向错误", "从 out 端口连接到 in 端口")
	}
	if from.Type != to.Type {
		c.fail(ref, "type_mismatch", "端口类型不匹配："+from.Type+" → "+to.Type, "统一两端数据类型")
	}
	if from.Contract != to.Contract {
		c.fail(ref, "contract_mismatch", "端口契约不匹配："+from.Contract+" → "+to.Contract, "为两端引用相同契约")
	}
}
