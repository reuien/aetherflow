package codegen

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	"github.com/reuien/aetherflow/internal/lowering"
	t "github.com/reuien/aetherflow/internal/traceability"
)

//go:embed operations.go.tmpl
var helpers string

// GenerateOperations emits a standalone companion to skeleton.go. Only
// canonical plans are accepted; model strings never become Go expressions.
func GenerateOperations(b compiler.Bundle, plans []lowering.Plan) (Artifact, compiler.Diagnostics) {
	ds := compiler.Compile(b)
	if ds.HasErrors() {
		return Artifact{}, ds
	}
	fail := func(msg string) (Artifact, compiler.Diagnostics) {
		return Artifact{}, append(ds, compiler.Diagnostic{Level: compiler.Error, Code: "operation_generation", Element: t.Ref{Kind: t.Design, ID: b.Design.ID}, Message: msg, Suggestion: "检查转移并重新生成计划"})
	}
	if len(plans) == 0 {
		return fail("缺少可执行计划")
	}
	pkg := "design_" + escape(b.Design.ID)
	a := Artifact{DesignID: b.Design.ID, Version: b.Design.Version, Path: pkg + "/operations.go"}
	var src, dispatch strings.Builder
	fmt.Fprintf(&src, "package %s\n%s\n", pkg, helpers)
	refs := map[string]t.Ref{}
	needsLimit, needsArithmetic := false, false
	for _, p := range plans {
		if d := lowering.Validate(b, p); d.HasErrors() {
			return Artifact{}, d
		}
		for _, s := range p.Steps {
			if s.Rule != nil && s.Rule.Condition != nil && s.Rule.Condition.Operator.IsIntegerBound() {
				needsLimit = true
			}
			if s.Effect != nil && s.Effect.Expression != nil {
				needsArithmetic = true
			}
		}
		fn := "Apply_" + escape(p.Transition)
		if _, ok := refs[fn]; ok {
			return fail("重复转移计划")
		}
		refs[fn] = t.Ref{Kind: t.Transition, ID: p.Transition}
		fmt.Fprintf(&dispatch, "if control==%q && event==%q{return %s(control,before,input)}\n", p.From, p.Event, fn)
		for _, tr := range b.Design.Behavior.Transitions {
			if tr.ID == p.Transition {
				emitOperation(&src, fn, p, compiler.AnalyzeEffects(b.Design, tr).Fields)
			}
		}
	}
	for _, tr := range b.Design.Behavior.Transitions {
		if _, ok := refs["Apply_"+escape(tr.ID)]; ok {
			continue
		}
		status := "blocked"
		if len(tr.Effects) == 0 {
			status = "unverified"
		}
		fmt.Fprintf(&dispatch, `if control==%q && event==%q{return BusinessResult{Event:event,Transition:%q,From:control,To:control,Status:%q,Outcome:"not_executed",After:maps.Clone(before)}}
`, tr.From, tr.Trigger(), tr.ID, status)
	}
	fmt.Fprintf(&src, `func ApplyEvent(control,event string,before,input map[string]string) BusinessResult{
 %s
 return BusinessResult{Event:event,From:control,To:control,Status:"fail",Outcome:"illegal_transition",After:maps.Clone(before)}
 }`, dispatch.String())
	for _, state := range b.Design.Behavior.States {
		if state.Initial {
			fmt.Fprintf(&src, "\nconst InitialControl = %q\n", state.ID)
		}
	}
	if needsArithmetic {
		src.WriteString(arithmeticHelper)
	}
	if needsLimit {
		src.WriteString(integerLimitHelper)
	}
	data, err := format.Source([]byte(src.String()))
	if err != nil {
		return fail(err.Error())
	}
	a.Source = string(data)
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, a.Path, data, parser.SkipObjectResolution)
	if err != nil {
		return fail(err.Error())
	}
	for _, decl := range file.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok {
			if ref, ok := refs[f.Name.Name]; ok {
				a.Mappings = append(a.Mappings, t.Mapping{Artifact: a.Path, Line: fs.Position(f.Pos()).Line, Element: ref})
				for _, link := range b.TraceLinks() {
					if link.Element == ref {
						a.Links = append(a.Links, link)
					}
				}
			}
		}
	}
	return a, ds
}

func emitOperation(src *strings.Builder, fn string, p lowering.Plan, fields map[string]m.Field) {
	out := func(pattern string, args ...any) { fmt.Fprintf(src, pattern+"\n", args...) }
	out(`func %s(control string,before,input map[string]string) BusinessResult{
 r:=BusinessResult{Event:%q,From:control,To:control,After:maps.Clone(before),Status:"fail",Outcome:"illegal_transition"}
 if control!=%q{return r}
 r.Transition=%q
 r.Status="pass"
 r.Outcome="rollback"
 state:=map[string]string{}
 maps.Copy(state,before)
 e:=evaluation{result:r,values:map[string]map[string]string{"before":before,"state":state,"input":input,"output":{}},fields:map[string]domain{`, fn, p.Event, p.From, p.Transition)
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		f := fields[key]
		lo, hi := -math.MaxFloat64, math.MaxFloat64
		if f.Range != nil {
			if f.Range.Min != nil {
				lo = *f.Range.Min
			}
			if f.Range.Max != nil {
				hi = *f.Range.Max
			}
		}
		var enum []string
		for _, v := range f.Enum {
			x, _ := f.Type.Scalar(v)
			enum = append(enum, fmt.Sprint(x))
		}
		out("%q:{%q,%t,%#v,%g,%g},", key, f.Type.Kind, f.Required, enum, lo, hi)
	}
	out("}}")
	var deny *m.Effect
	for _, s := range p.Steps {
		if s.Kind == "authorize" {
			deny = s.Effect
		}
	}
	// Each barrier waits for all sibling checks so fail dominates unknown.
	for _, s := range p.Steps {
		switch s.Kind {
		case "input_contract":
			out(`e.record(%q,e.validate("input"))`, s.ID)
		case "source_invariant", "guard", "precondition", "postcondition", "invariant":
			c := s.Rule.Condition
			if c == nil {
				out(`e.record(%q,"unverified")`, s.ID)
				continue
			}
			code := ""
			if deny != nil && deny.OnFailure == s.Rule.ID && (s.Kind == "guard" || s.Kind == "precondition") {
				code = deny.Code
			}
			if c.Operator.IsIntegerBound() {
				out("e.record(%q,e.integerBound(%q,%q,%q,%q,%q))", s.ID, c.Field, c.OtherField, c.Value, code, c.Operator)
				continue
			}
			out("e.record(%q,e.condition(%q,%q,%q,%t,%q))", s.ID, c.Field, c.OtherField, c.Value, c.Operator == m.Equal, code)
		case "authorize", "candidate":
			out(`if e.result.Status!="pass"{return e.result}`)
			if s.Kind == "authorize" && deny != nil && deny.OnFailure == "" {
				out("e.denied=%q", deny.Code)
			}
		case "reject_frame":
			out(`if e.denied!=""{e.record(%q,e.validate("state"))`, s.ID)
		case "reject":
			out(`if e.result.Status=="pass"{e.result.Outcome="reject";e.result.Rejection=e.denied};return e.result}`)
		case "assign", "emit":
			effect := s.Effect
			if x := effect.Expression; x != nil {
				if inner := x.LeftExpression; inner != nil {
					out("{ v,status:=e.arithmetic(%q,%q,%q); if status==%q {status=e.calculate(%q,%q,v,%q)}; e.record(%q,status) }", inner.Operator, inner.Left, inner.Right, "pass", effect.Target, x.Operator, x.Right, s.ID)
				} else {
					out("e.record(%q,e.calculate(%q,%q,%q,%q))", s.ID, effect.Target, x.Operator, x.Left, x.Right)
				}
				continue
			}
			literal := ""
			if effect.Source.Field == "" {
				v, _ := fields[effect.Target].Type.Scalar(effect.Source.Value)
				literal = fmt.Sprint(v)
			}
			out("e.record(%q,e.write(%q,%q,%q))", s.ID, effect.Target, effect.Source.Field, literal)
		case "frame":
			out(`e.record(%q,e.validate("state"))`, s.ID)
		case "result_contract":
			out(`e.record(%q,e.validate("output"))`, s.ID)
		case "commit":
			// Capture only declared writes after all actions succeeded. Entry
			// failures and rejected branches return before this point.
			out(`if e.result.Status!="pass"{e.result.candidateWrites=map[string]string{}`)
			for _, target := range p.Writes {
				out("e.result.candidateWrites[%q]=e.raw(%q)", target, target)
			}
			out("return e.result}")
			out(`e.result.To=%q;e.result.Outcome="commit";e.result.After=state;e.result.Output=e.values["output"]`, p.To)
		}
	}
	out("return e.result\n}")
}

// Only emit the integer comparator for models that use it, preserving
// existing generated sources and declaration offsets.
const integerLimitHelper = `
func (e *evaluation) integerBound(left, other, literal, reject, operator string) string {
    if other != "" { literal = e.raw(other) }
    value, err := strconv.ParseInt(e.raw(left),10,64)
    limit, invalid := strconv.ParseInt(literal,10,64)
    if err != nil || invalid != nil { return "unknown" }
    var satisfied bool
    switch operator {
    case "gt": satisfied = value > limit
    case "lt": satisfied = value < limit
    case "lte": satisfied = value <= limit
    case "gte": satisfied = value >= limit
    default: return "unverified"
    }
    if !satisfied {
        if reject == "" {return "fail"}
        e.denied = reject
    }
    return "pass"
}
`

// Go defines signed overflow. Detect a reversal before any candidate write.
const arithmeticHelper = `
func (e *evaluation) calculate(target, op, left, right string) string {
 value,status:=e.arithmetic(op,left,right)
 if status!="pass"{return status}
 return e.write(target,"",value)
}
func (e *evaluation) arithmetic(op,left,right string) (string,string) {
 var args [2]int64
 for i,key:=range []string{left,right}{
    raw:=key
    if field,ok:=e.fields[key];ok{
        raw=e.raw(key)
        if status:=field.check(raw);status!="pass"{return "",status}
    }
    n,err:=strconv.ParseInt(raw,10,64)
    if err!=nil{return "", "unknown"}
    args[i]=n
 }
 a,b:=args[0],args[1]
 var result int64
 switch op {
 case "mod":
    if b == 0 {return "", "fail"}
    result = a % b
 case "div":
    if b == 0 || (a == math.MinInt64 && b == -1) {return "", "fail"}
    result = a / b
 case "mul":
    result=a*b
    // MinInt64 / -1 wraps in Go and would mask this overflow.
    if (b == -1 && a == math.MinInt64) || (b != 0 && result/b != a) {return "", "fail"}
 case "add":
    result=a+b
    if (b>0 && result<a)||(b<0 && result>a){return "", "fail"}
 case "sub":
    result=a-b
    if (b>0 && result>a)||(b<0 && result<a){return "", "fail"}
 default:return "", "unverified"
 }
 return strconv.FormatInt(result,10),"pass"
}
`
