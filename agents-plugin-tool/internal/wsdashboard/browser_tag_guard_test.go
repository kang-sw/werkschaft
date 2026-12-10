package wsdashboard

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestBrowserTagGuard keeps Node processes out of the default Go suite. Heavy
// and timing suites retain their separate opt-in contracts.
func TestBrowserTagGuard(t *testing.T) {
	paths, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no test sources found")
	}
	fset := token.NewFileSet()
	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		var build constraint.Expr
		for _, group := range file.Comments {
			if group.Pos() > file.Package {
				break
			}
			for _, comment := range group.List {
				if constraint.IsGoBuild(comment.Text) {
					build, err = constraint.Parse(comment.Text)
					if err != nil {
						t.Fatalf("%s: %v", fset.Position(comment.Pos()), err)
					}
				}
			}
		}
		if strings.HasSuffix(path, "_browser_test.go") && (build == nil || build.Eval(func(tag string) bool { return tag != "browser" })) {
			t.Errorf("%s:1: browser test file must require the browser build tag", path)
		}

		defaultBuildable := build == nil
		for _, goos := range strings.Fields("darwin linux windows") {
			for _, arch := range strings.Fields("amd64 arm64") {
				if build != nil && build.Eval(func(tag string) bool {
					return tag == goos || tag == arch || (tag == "unix" && goos != "windows")
				}) {
					defaultBuildable = true
				}
			}
		}
		if !defaultBuildable {
			continue
		}
		execPackage := ""
		for _, imp := range file.Imports {
			if imp.Path.Value == `"os/exec"` {
				execPackage = "exec"
				if imp.Name != nil {
					execPackage = imp.Name.Name
				}
			}
		}
		if execPackage == "" {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := selector.X.(*ast.Ident)
			if !ok || pkg.Name != execPackage {
				return true
			}
			arg := 0
			switch selector.Sel.Name {
			case "LookPath", "Command":
			case "CommandContext":
				arg = 1
			default:
				return true
			}
			if len(call.Args) <= arg {
				return true
			}
			spawnsNode := false
			switch name := call.Args[arg].(type) {
			case *ast.BasicLit:
				value, err := strconv.Unquote(name.Value)
				spawnsNode = err == nil && value == "node"
			case *ast.Ident:
				if selector.Sel.Name != "LookPath" {
					switch strings.ToLower(name.Name) {
					case "node", "nodebin", "nodepath", "nodeexe":
						spawnsNode = true
					}
				}
			}
			if spawnsNode {
				t.Errorf("%s: Node subprocess requires the browser build tag", fset.Position(call.Pos()))
			}
			return true
		})
	}
}
