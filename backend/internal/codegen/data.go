package codegen

import (
	"fmt"
	"strconv"
	"strings"

	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
)

func goType(d m.DataType) string {
	switch d.Kind {
	case m.Reference:
		return "Data_" + escape(d.Ref)
	case m.List:
		return "[]" + goType(*d.Items)
	case m.Integer:
		return "int64"
	case m.Number:
		return "float64"
	case m.Boolean:
		return "bool"
	default:
		return "string"
	}
}

// Enum names use escaped components so a separator inside an ID cannot collide.
func (g *generator) schema(s m.Schema) {
	ref := t.Ref{Kind: t.Schema, ID: s.Name}
	var fields strings.Builder
	for _, f := range s.Fields {
		typ := goType(f.Type)
		if len(f.Enum) > 0 {
			name := "Enum_" + escape(s.Name) + "__" + escape(f.Name)
			g.declare(ref, "type "+name+" "+typ)
			for i, value := range f.Enum {
				scalar, _ := f.Type.Scalar(value)
				g.declare(ref, fmt.Sprintf("const %s_%d %s = %#v", name, i+1, name, scalar))
			}
			typ = name
		}
		tag := f.Name
		if !f.Required {
			typ = "*" + typ
			tag += ",omitempty"
		}
		fmt.Fprintf(&fields, "%s %s %cjson:%q", f.ExportedName(), typ, '`', tag)
		if r := f.Range; r != nil {
			if r.Min != nil {
				fmt.Fprintf(&fields, " min:%q", strconv.FormatFloat(*r.Min, 'g', -1, 64))
			}
			if r.Max != nil {
				fmt.Fprintf(&fields, " max:%q", strconv.FormatFloat(*r.Max, 'g', -1, 64))
			}
		}
		fields.WriteString("`\n")
	}
	g.declare(ref, "type Data_"+escape(s.Name)+" struct {\n"+fields.String()+"}")
}

func (g *generator) operation(op m.Operation) {
	ref := t.Ref{Kind: t.Operation, ID: op.Name}
	g.declare(ref, fmt.Sprintf("type Operation_%s func(Contract_%s) (Contract_%s, error)", escape(op.Name), escape(op.Input), escape(op.Output)))
}
