package wstestutil

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func playwrightResolutionDiagnostics(rel string, file *ast.File, fset *token.FileSet) []string {
	if strings.HasPrefix(rel, "internal/wstestutil/") || filepath.Base(rel) == "browser_tag_guard_test.go" || filepath.Base(rel) == "localhost_cookie_helper_test.go" {
		return nil
	}
	osName := importLocalName(file, "os")
	var diagnostics []string
	ast.Inspect(file, func(node ast.Node) bool {
		var body *ast.BlockStmt
		switch fn := node.(type) {
		case *ast.FuncDecl:
			body = fn.Body
		case *ast.FuncLit:
			body = fn.Body
		default:
			return true
		}
		if body == nil {
			return true
		}
		raw, skip := false, false
		ast.Inspect(body, func(n ast.Node) bool {
			// Each closure is checked independently from its containing function.
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Skip", "Skipf", "SkipNow":
				skip = true
			}
			if recv, ok := sel.X.(*ast.Ident); ok && recv.Name == osName && sel.Sel.Name == "Getenv" && len(call.Args) == 1 {
				if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					name, _ := strconv.Unquote(lit.Value)
					switch name {
					case "WS_PLAYWRIGHT_MODULE", "CODE_BLOCK_PLAYWRIGHT_MODULE", "WS_VIEWED_PERF_PLAYWRIGHT":
						raw = true
					}
				}
			}
			return true
		})
		if raw && skip {
			diagnostics = append(diagnostics, fmt.Sprintf("%s:%d: raw Playwright environment lookup with t.Skip*: use wstestutil.RequirePlaywright", rel, fset.Position(body.Pos()).Line))
		}
		return true
	})
	return diagnostics
}

func TestPlaywrightResolutionGuard(t *testing.T) {
	root, err := testwaitModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, data, 0)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		for _, diag := range playwrightResolutionDiagnostics(filepath.ToSlash(rel), file, fset) {
			t.Error(diag)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlaywrightResolutionGuardFixtures(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"compound", `func f(t *testing.T) {if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE")=="" {t.Skip("missing")}}`, 1},
		{"split", `func f(t *testing.T) {p:=os.Getenv("CODE_BLOCK_PLAYWRIGHT_MODULE");if p=="" {t.Skipf("missing")}}`, 1},
		{"closure", `func f(t *testing.T) {run(func(){os.Getenv("WS_VIEWED_PERF_PLAYWRIGHT");t.SkipNow()})}`, 1},
		{"tb-receiver", `func f(tb testing.TB) {if os.Getenv("WS_PLAYWRIGHT_MODULE")=="" {tb.Skip("missing")}}`, 1},
		{"renamed-subtest", `func f(t *testing.T) {t.Run("sub", func(sub *testing.T) {if os.Getenv("WS_PLAYWRIGHT_MODULE")=="" {sub.Skipf("missing")}})}`, 1},
		{"separate-functions", `func f(){os.Getenv("WS_PLAYWRIGHT_MODULE")};func g(t *testing.T){t.SkipNow()}`, 0},
		{"separate-closure", `func f(t *testing.T){os.Getenv("WS_PLAYWRIGHT_MODULE");run(func(){t.SkipNow()})}`, 0},
		{"helper", `func f(t *testing.T){if testing.Short(){t.SkipNow()};wstestutil.RequirePlaywright(t)}`, 0},
		{"unrelated", `func f(t *testing.T){os.Getenv("OTHER");t.SkipNow()}`, 0},
		{"literal", `func f(){println("os.Getenv t.Skip")}`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "fixture_test.go", "package fixture; import \"os\";"+tc.body, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, rel := range []string{"internal/example/example_test.go", "internal/wstestutil/example_test.go", "internal/example/browser_tag_guard_test.go", "internal/example/localhost_cookie_helper_test.go"} {
				want := tc.want
				if rel != "internal/example/example_test.go" {
					want = 0
				}
				got := playwrightResolutionDiagnostics(rel, file, fset)
				if len(got) != want {
					t.Errorf("%s: got %v, want %d diagnostics", rel, got, want)
				}
			}
		})
	}
}
