package verification

import (
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

// CheckScenario checks one snapshot of facts against the design, not the
// behavior of generated code. Dotted field names are literal keys.
// Results from Check, including unverified acceptance criteria, are preserved.
func CheckScenario(b compiler.Bundle, reviews []t.Review, actual *codegen.Artifact, facts map[string]string) Report {
	report := Check(b, reviews, actual)
	if report.Diagnostics.HasErrors() {
		return report
	}

	// Only a matching artifact can supply trustworthy declaration locations.
	var mappings t.Mappings
	for _, result := range report.Results {
		if result.Check == "artifact" && result.Status == Passed && actual != nil {
			mappings = actual.Mappings
			break
		}
	}
	check := func(ref t.Ref, rules []m.Constraint) {
		if len(rules) == 0 {
			return
		}
		ids := b.Links.RequirementsFor(ref)
		locations := mappings.LocationsFor(ref)
		for _, rule := range rules {
			status, msg := evaluate(rule.Condition, facts)
			result := Result{
				Check: "constraint:" + rule.ID, Status: status, Element: ref,
				Requirements: ids, Message: rule.Rule + "：" + msg,
			}
			if len(locations) > 0 {
				result.Artifact, result.Line = locations[0].Artifact, locations[0].Line
			}
			report.Results = append(report.Results, result)
		}
	}
	for _, n := range b.Design.Nodes {
		check(t.Ref{Kind: t.Node, ID: n.ID}, n.Constraints)
	}
	for _, e := range b.Design.Edges {
		check(t.Ref{Kind: t.Edge, ID: e.ID}, e.Constraints)
	}
	return report
}

// evaluate receives compiler-validated conditions. Never echo fact values.
func evaluate(c *m.Condition, facts map[string]string) (Status, string) {
	if c == nil {
		return Unverified, "仅有文本规则，未执行比较"
	}
	left := facts[c.Field]
	if strings.TrimSpace(left) == "" {
		return Unknown, "缺少字段 " + c.Field
	}
	right := c.Value
	if c.OtherField != "" {
		right = facts[c.OtherField]
		if strings.TrimSpace(right) == "" {
			return Unknown, "缺少字段 " + c.OtherField
		}
	}
	switch c.Operator {
	case m.Equal:
		if left != right {
			return Failed, "样例不满足相等条件"
		}
	case m.NotEqual:
		if left == right {
			return Failed, "样例不满足不等条件"
		}
	default:
		return Unverified, "不支持的比较操作符"
	}
	return Passed, "当前样例满足条件"
}
