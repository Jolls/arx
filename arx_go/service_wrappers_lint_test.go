package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Lint guards for #512: handlers call the domain services directly, not through
// one-line Handler wrappers or type aliases that only rename a service type.

// parseNonTestFiles parses every non-test .go file in package main.
func parseNonTestFiles(t *testing.T) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files found (err %v)", err)
	}
	fset := token.NewFileSet()
	out := map[string]*ast.File{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out[f] = af
	}
	return fset, out
}

// usesIdent reports whether n references the identifier name anywhere.
func usesIdent(n ast.Node, name string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return !found
	})
	return found
}

// isServiceReceiver matches h.inventory(), h.reports(), inventory.New(...) and reports.New(...).
func isServiceReceiver(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	switch {
	case x.Name == "h" && (sel.Sel.Name == "inventory" || sel.Sel.Name == "reports"):
		return true
	case (x.Name == "inventory" || x.Name == "reports") && sel.Sel.Name == "New":
		return true
	}
	return false
}

func TestNoServicePassThroughWrappers(t *testing.T) {
	fset, files := parseNonTestFiles(t)
	for _, af := range files {
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Body == nil || len(fd.Body.List) != 1 {
				continue
			}
			ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
			if !ok || len(ret.Results) != 1 {
				continue
			}
			call, ok := ret.Results[0].(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !isServiceReceiver(sel.X) {
				continue
			}
			argsUseH := false
			for _, a := range call.Args {
				argsUseH = argsUseH || usesIdent(a, "h")
			}
			if !argsUseH {
				t.Errorf("%s: %s is a one-line pass-through; call the service directly", fset.Position(fd.Pos()), fd.Name.Name)
			}
		}
	}
}

func TestNoServiceTypeAliases(t *testing.T) {
	fset, files := parseNonTestFiles(t)
	for _, af := range files {
		for _, d := range af.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, s := range gd.Specs {
				ts := s.(*ast.TypeSpec)
				if _, sel := ts.Type.(*ast.SelectorExpr); ts.Assign.IsValid() && sel && ts.Name.Name != "User" {
					t.Errorf("%s: type alias %s; use the service type directly", fset.Position(ts.Pos()), ts.Name.Name)
				}
			}
		}
	}
}

func TestAuthServiceViaAccessor(t *testing.T) {
	fset, files := parseNonTestFiles(t)
	for name, af := range files {
		if name == "services.go" {
			continue
		}
		ast.Inspect(af, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "auth" && sel.Sel.Name == "New" {
					t.Errorf("%s: auth.New; use h.users()", fset.Position(sel.Pos()))
				}
			}
			return true
		})
	}
}

// Password hashing and checking live in auth.Service (#513), so no handler file
// imports bcrypt.
func TestNoBcryptInHandlers(t *testing.T) {
	fset, files := parseNonTestFiles(t)
	for _, af := range files {
		for _, imp := range af.Imports {
			if imp.Path.Value == `"golang.org/x/crypto/bcrypt"` {
				t.Errorf("%s: imports bcrypt; hash in auth.Service (#513)", fset.Position(imp.Pos()))
			}
		}
	}
}
