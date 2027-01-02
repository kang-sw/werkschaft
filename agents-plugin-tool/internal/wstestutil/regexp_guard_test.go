package wstestutil

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// bannedRegexpFuncs are the regexp compilation entry points forbidden inside
// non-init() production function bodies outside internal/regexcache.
var bannedRegexpFuncs = map[string]bool{
	"Compile":          true,
	"MustCompile":      true,
	"CompilePOSIX":     true,
	"MustCompilePOSIX": true,
}

func isRegexpCachePath(rel string) bool {
	rel = filepath.ToSlash(rel)
	return rel == "internal/regexcache" || strings.HasPrefix(rel, "internal/regexcache/")
}

// regexpImportBindings returns the local alias (if imported normally) and
// whether "regexp" is dot-imported in file.
func regexpImportBindings(file *ast.File) (alias string, dot bool) {
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != "regexp" {
			continue
		}
		if imp.Name == nil {
			alias = "regexp"
			continue
		}
		switch imp.Name.Name {
		case "_":
		case ".":
			dot = true
		default:
			alias = imp.Name.Name
		}
	}
	return alias, dot
}

// regexpCompileDiagnostics inspects one non-test Go file and flags any call to
// regexp.Compile, regexp.MustCompile, regexp.CompilePOSIX, or
// regexp.MustCompilePOSIX inside a non-init() FuncDecl body (including methods
// and closures nested inside such functions). Package-level var initializers
// (including IIFEs directly in a GenDecl), func init() bodies, internal/regexcache,
// and *_test.go files are permitted.
func regexpCompileDiagnostics(rel string, file *ast.File, fset *token.FileSet) []string {
	rel = filepath.ToSlash(rel)
	if strings.HasSuffix(rel, "_test.go") || isRegexpCachePath(rel) {
		return nil
	}
	alias, dot := regexpImportBindings(file)
	if alias == "" && !dot {
		return nil
	}
	var diags []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if fn.Recv == nil && fn.Name.Name == "init" {
			continue
		}
		funcName := fn.Name.Name
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var callee string
			switch fun := unparen(call.Fun).(type) {
			case *ast.SelectorExpr:
				if alias == "" || !bannedRegexpFuncs[fun.Sel.Name] {
					return true
				}
				id, ok := unparen(fun.X).(*ast.Ident)
				if !ok || id.Name != alias {
					return true
				}
				callee = "regexp." + fun.Sel.Name
			case *ast.Ident:
				if !dot || !bannedRegexpFuncs[fun.Name] {
					return true
				}
				callee = "regexp." + fun.Name + " (dot import)"
			default:
				return true
			}
			line := fset.Position(call.Pos()).Line
			diags = append(diags, fmt.Sprintf("%s:%d: %s inside non-init function %s; hoist to a package-level var/init() initializer or use internal/regexcache.Compile", rel, line, callee, funcName))
			return true
		})
	}
	return diags
}

// TestRegexpCompileGuard scans every non-test Go file in the module (excluding
// internal/regexcache) independent of cwd, OS, and build tags and fails if any
// non-init() function or method compiles a regular expression directly via
// package regexp.
func TestRegexpCompileGuard(t *testing.T) {
	root, err := testwaitModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	var diags []string
	files := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "testdata", "node_modules":
				return filepath.SkipDir
			}
			if isRegexpCachePath(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, rel, data, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		files++
		diags = append(diags, regexpCompileDiagnostics(rel, file, fset)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(diags)
	for _, diag := range diags {
		t.Error(diag)
	}
	t.Logf("scanned %d non-test Go files outside internal/regexcache", files)
}

func TestRegexpCompileGuardFixtures(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		src  string
		want []string
	}{
		{
			name: "function body Compile",
			src: `package p
import "regexp"
func f(s string) (*regexp.Regexp, error) { return regexp.Compile(s) }
`,
			want: []string{"fixture.go:3: regexp.Compile inside non-init function f"},
		},
		{
			name: "function body MustCompile",
			src: `package p
import "regexp"
func f(s string) *regexp.Regexp { return regexp.MustCompile(s) }
`,
			want: []string{"fixture.go:3: regexp.MustCompile inside non-init function f"},
		},
		{
			name: "function body CompilePOSIX",
			src: `package p
import "regexp"
func f(s string) (*regexp.Regexp, error) { return regexp.CompilePOSIX(s) }
`,
			want: []string{"fixture.go:3: regexp.CompilePOSIX inside non-init function f"},
		},
		{
			name: "function body MustCompilePOSIX",
			src: `package p
import "regexp"
func f(s string) *regexp.Regexp { return regexp.MustCompilePOSIX(s) }
`,
			want: []string{"fixture.go:3: regexp.MustCompilePOSIX inside non-init function f"},
		},
		{
			name: "aliased import Compile",
			src: `package p
import re "regexp"
func f(s string) (*re.Regexp, error) { return re.Compile(s) }
`,
			want: []string{"fixture.go:3: regexp.Compile inside non-init function f"},
		},
		{
			name: "dot import Compile",
			src: `package p
import . "regexp"
func f(s string) (*Regexp, error) { return Compile(s) }
`,
			want: []string{"fixture.go:3: regexp.Compile (dot import) inside non-init function f"},
		},
		{
			name: "closure inside non-init function",
			src: `package p
import "regexp"
func f(s string) func() *regexp.Regexp {
	return func() *regexp.Regexp { return regexp.MustCompile(s) }
}
`,
			want: []string{"fixture.go:4: regexp.MustCompile inside non-init function f"},
		},
		{
			name: "method named init is not package init",
			src: `package p
import "regexp"
type T struct{}
func (T) init(s string) *regexp.Regexp { return regexp.MustCompile(s) }
`,
			want: []string{"fixture.go:4: regexp.MustCompile inside non-init function init"},
		},
		{
			name: "package-level var literal allowed",
			src: `package p
import "regexp"
var pat = regexp.MustCompile("abc")
`,
		},
		{
			name: "package-level var IIFE allowed",
			src: `package p
import "regexp"
var pat = func() *regexp.Regexp {
	return regexp.MustCompile("abc")
}()
`,
		},
		{
			name: "package init allowed",
			src: `package p
import "regexp"
var pat *regexp.Regexp
func init() {
	pat = regexp.MustCompile("abc")
}
`,
		},
		{
			name: "internal/regexcache allowed",
			rel:  "internal/regexcache/cache.go",
			src: `package regexcache
import "regexp"
func Compile(s string) (*regexp.Regexp, error) { return regexp.Compile(s) }
`,
		},
		{
			name: "test file allowed",
			rel:  "internal/fixture/foo_test.go",
			src: `package fixture
import "regexp"
func helper(s string) *regexp.Regexp { return regexp.MustCompile(s) }
`,
		},
		{
			name: "non-regexp Compile method allowed",
			src: `package p
type compiler struct{}
func (compiler) Compile(string) error { return nil }
func f(c compiler) error { return c.Compile("x") }
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rel := tc.rel
			if rel == "" {
				rel = "internal/fixture/fixture.go"
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, rel, tc.src, 0)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			got := regexpCompileDiagnostics(rel, file, fset)
			if len(got) != len(tc.want) {
				t.Fatalf("diagnostics = %d %q, want %d matching %q", len(got), got, len(tc.want), tc.want)
			}
			for i, want := range tc.want {
				if !strings.Contains(got[i], want) {
					t.Fatalf("diagnostic[%d] = %q, want substring %q", i, got[i], want)
				}
			}
		})
	}
}
