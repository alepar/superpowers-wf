package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// main's first statement sets the engine's GC target for a one-call process:
// main calls cli itself, not wf.MainWith, so it opts in explicitly.
func TestMainTunesGCFirst(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "main" || fn.Recv != nil {
			continue
		}
		if len(fn.Body.List) > 0 {
			if stmt, ok := fn.Body.List[0].(*ast.ExprStmt); ok {
				if call, ok := stmt.X.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						if x, ok := sel.X.(*ast.Ident); ok && x.Name == "wf" && sel.Sel.Name == "TuneGCForCLI" {
							return
						}
					}
				}
			}
		}
		t.Fatal("main's first statement is not wf.TuneGCForCLI()")
	}
	t.Fatal("main.go has no func main")
}
