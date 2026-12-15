package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestTextMeasuredInTheThemeFont: ui.ShapeText and ui.ShapeRichText lay text
// out in the system's font, not the theme's MiSans, which is wider on
// Windows: a width taken so cut ETH to E…. Measure as the window shows it.
func TestTextMeasuredInTheThemeFont(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "ShapeText" && sel.Sel.Name != "ShapeRichText" {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "ui" {
				return true
			}
			if namesFont(call) {
				return true
			}
			t.Errorf("%s: ui.%s measures in the system's font; use ui.Current().%[2]s, or the Painter's, which use the theme's", fset.Position(call.Pos()), sel.Sel.Name)
			return true
		})
	}
}

// namesFont reports whether a call's style names its font itself.
func namesFont(call *ast.CallExpr) bool {
	found := false
	ast.Inspect(call, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Font" {
			found = true
		}
		return !found
	})
	return found
}
