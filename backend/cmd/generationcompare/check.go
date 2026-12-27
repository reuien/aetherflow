package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"

	"github.com/reuien/aetherflow/internal/codegen"
	"github.com/reuien/aetherflow/internal/compiler"
	m "github.com/reuien/aetherflow/internal/design/metamodel"
	t "github.com/reuien/aetherflow/internal/traceability"
	v "github.com/reuien/aetherflow/internal/verification"
)

type finding struct {
	Stage        string   `json:"stage"`
	Element      t.Ref    `json:"element"`
	Requirements []string `json:"requirements,omitempty"`
	File         string   `json:"file,omitempty"`
	Line         int      `json:"line,omitempty"`
	Message      string   `json:"message"`
}

// The controlled mutations preserve line numbers. Attribute an error inside
// a struct to the enclosing declaration, not the preceding field.
func at(b compiler.Bundle, a codegen.Artifact, line int, stage, msg string) finding {
	ref := t.Ref{Kind: t.Design, ID: b.Design.ID}
	for _, loc := range a.Mappings {
		if loc.Line > line {
			break
		}
		ref = loc.Element
	}
	return finding{stage, ref, b.TraceLinks().RequirementsFor(ref), a.Path, line, msg}
}

func typecheck(a codegen.Artifact) (*types.Package, *token.FileSet, error) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, a.Path, a.Source, parser.SkipObjectResolution)
	if err != nil {
		return nil, fs, err
	}
	pkg, err := new(types.Config).Check(file.Name.Name, fs, []*ast.File{file}, nil)
	return pkg, fs, err
}

// This independent oracle covers the required scalar fields and unary
// operations in these two fixtures. Refuse unsupported shapes explicitly.
func contracts(b compiler.Bundle, a codegen.Artifact, pkg *types.Package, fs *token.FileSet) (v.Status, []finding) {
	var findings []finding
	check := func(ref t.Ref, name, want string) {
		obj := pkg.Scope().Lookup(name)
		line := 0
		got := "missing"
		if obj != nil {
			line = fs.Position(obj.Pos()).Line
			got = types.TypeString(obj.Type().Underlying(), func(*types.Package) string { return "" })
		}
		if got != want {
			findings = append(findings, finding{"contract", ref, b.TraceLinks().RequirementsFor(ref), a.Path, line, fmt.Sprintf("%s: want %s, got %s", name, want, got)})
		}
	}
	schemas := map[string]string{}
	for _, s := range b.Design.Schemas {
		var fields []string
		for _, f := range s.Fields {
			typ := map[m.TypeKind]string{m.String: "string", m.Boolean: "bool"}[f.Type.Kind]
			if typ == "" || !f.Required || len(f.Enum) > 0 || f.Range != nil {
				return v.Unverified, nil
			}
			fields = append(fields, fmt.Sprintf("%s %s %q", f.ExportedName(), typ, fmt.Sprintf("json:%q", f.Name)))
		}
		schemas[s.Name] = "struct{" + strings.Join(fields, "; ") + "}"
		check(t.Ref{Kind: t.Schema, ID: s.Name}, "Data_"+s.Name, schemas[s.Name])
	}
	contractName := func(id string) string { return "Contract_" + strings.ReplaceAll(id, ".", "_2E") }
	for _, c := range b.Design.Contracts {
		check(t.Ref{Kind: t.Contract, ID: c.ID}, contractName(c.ID), schemas[c.Type])
	}
	for _, op := range b.Design.Operations {
		want := fmt.Sprintf("func(%s) (%s, error)", contractName(op.Input), contractName(op.Output))
		check(t.Ref{Kind: t.Operation, ID: op.Name}, "Operation_"+op.Name, want)
	}
	if len(findings) > 0 {
		return v.Failed, findings
	}
	return v.Passed, nil
}
