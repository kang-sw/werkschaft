package wstestutil

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// privfileBannedOSFuncs maps os write/chmod entry points that accept a POSIX
// permission mode to the index of that permission argument.
var privfileBannedOSFuncs = map[string]int{
	"WriteFile": 2,
	"OpenFile":  2,
	"Chmod":     1,
}

// privfileGuardedPackages are auth/secret packages where Windows-buildable
// production code must use wsprivfile.CreateExclusive or
// wscred.RestrictPrivateFile instead of raw 0600 os.* calls.
var privfileGuardedPackages = []string{
	"internal/wscred",
	"internal/wshttpauth",
	"internal/wssecret",
	"internal/wsconvidx",
}

// isPrivfileGuardedPath reports whether a module-relative slash path is inside
// Guard 3's auth/secret scope and not explicitly excluded.
func isPrivfileGuardedPath(rel string) bool {
	rel = path.Clean(filepath.ToSlash(rel))
	if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
		return false
	}
	// internal/wsprivfile is the canonical owner-only creation helper;
	// internal/wscred/private_file.go's writePrivateFile immediately calls restrictFile.
	if rel == "internal/wscred/private_file.go" ||
		rel == "internal/wsprivfile" || strings.HasPrefix(rel, "internal/wsprivfile/") {
		return false
	}
	for _, pkg := range privfileGuardedPackages {
		if strings.HasPrefix(rel, pkg+"/") {
			return true
		}
	}
	if rel == "internal/wsagent/agy_slots.go" {
		return true
	}
	if path.Dir(rel) == "internal/wsdashboard" && strings.HasPrefix(path.Base(rel), "access") {
		return true
	}
	return false
}

// privfileImportBindings returns local names for "os" (plus whether "os" is
// dot-imported) and local names for "os" / "io/fs" (plus dot-import status)
// that may qualify FileMode.
func privfileImportBindings(file *ast.File) (osAliases map[string]bool, dotOS bool, modeAliases map[string]bool, dotMode bool) {
	osAliases = map[string]bool{}
	modeAliases = map[string]bool{}
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if p != "os" && p != "io/fs" {
			continue
		}
		if imp.Name == nil {
			name := path.Base(p)
			modeAliases[name] = true
			if p == "os" {
				osAliases[name] = true
			}
			continue
		}
		switch imp.Name.Name {
		case "_":
		case ".":
			dotMode = true
			if p == "os" {
				dotOS = true
			}
		default:
			modeAliases[imp.Name.Name] = true
			if p == "os" {
				osAliases[imp.Name.Name] = true
			}
		}
	}
	return osAliases, dotOS, modeAliases, dotMode
}

// collectFileModeConsts extracts simple package-level integer const values
// (including FileMode(...) wrappers and constant binary expressions) so raw
// 0o600 constants passed to os.WriteFile/OpenFile/Chmod are detected.
func collectFileModeConsts(file *ast.File, modeAliases map[string]bool, dotMode bool) map[string]constant.Value {
	pending := map[string]ast.Expr{}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if name.Name == "_" || i >= len(vs.Values) {
					continue
				}
				pending[name.Name] = vs.Values[i]
			}
		}
	}
	resolved := map[string]constant.Value{}
	visiting := map[string]bool{}
	var resolve func(string) (constant.Value, bool)
	resolve = func(name string) (constant.Value, bool) {
		if v, ok := resolved[name]; ok {
			return v, true
		}
		expr, ok := pending[name]
		if !ok || visiting[name] {
			return nil, false
		}
		visiting[name] = true
		v := evalModeConst(expr, modeAliases, dotMode, resolve, nil)
		delete(visiting, name)
		if v == nil {
			return nil, false
		}
		resolved[name] = v
		return v, true
	}
	for name := range pending {
		resolve(name)
	}
	return resolved
}

func evalModeConst(
	expr ast.Expr,
	modeAliases map[string]bool,
	dotMode bool,
	lookup func(string) (constant.Value, bool),
	shadowed map[string]bool,
) constant.Value {
	expr = unparen(expr)
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.INT {
			return nil
		}
		v := constant.MakeFromLiteral(e.Value, token.INT, 0)
		if v.Kind() != constant.Int {
			return nil
		}
		return v
	case *ast.CallExpr:
		if len(e.Args) != 1 || !isFileModeType(e.Fun, modeAliases, dotMode) {
			return nil
		}
		return evalModeConst(e.Args[0], modeAliases, dotMode, lookup, shadowed)
	case *ast.Ident:
		if shadowed[e.Name] || lookup == nil {
			return nil
		}
		v, ok := lookup(e.Name)
		if !ok {
			return nil
		}
		return v
	case *ast.BinaryExpr:
		x := evalModeConst(e.X, modeAliases, dotMode, lookup, shadowed)
		y := evalModeConst(e.Y, modeAliases, dotMode, lookup, shadowed)
		if x == nil || y == nil {
			return nil
		}
		switch e.Op {
		case token.OR, token.AND, token.XOR, token.AND_NOT, token.ADD, token.SUB:
			return constant.BinaryOp(x, e.Op, y)
		case token.SHL, token.SHR:
			s, exact := constant.Uint64Val(y)
			if !exact || s > 64 {
				return nil
			}
			return constant.Shift(x, e.Op, uint(s))
		}
	}
	return nil
}

func isFileModeType(expr ast.Expr, modeAliases map[string]bool, dotMode bool) bool {
	switch fun := unparen(expr).(type) {
	case *ast.SelectorExpr:
		if fun.Sel.Name != "FileMode" {
			return false
		}
		id, ok := unparen(fun.X).(*ast.Ident)
		return ok && modeAliases[id.Name]
	case *ast.Ident:
		return dotMode && fun.Name == "FileMode"
	}
	return false
}

func collectShadowedNames(fn *ast.FuncDecl) map[string]bool {
	shadowed := map[string]bool{}
	addFieldList := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, field := range fl.List {
			for _, name := range field.Names {
				if name.Name != "_" {
					shadowed[name.Name] = true
				}
			}
		}
	}
	addFieldList(fn.Recv)
	addFieldList(fn.Type.Params)
	addFieldList(fn.Type.Results)
	if fn.Body == nil {
		return shadowed
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE {
				for _, lhs := range s.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						shadowed[id.Name] = true
					}
				}
			}
		case *ast.GenDecl:
			for _, spec := range s.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					for _, name := range vs.Names {
						if name.Name != "_" {
							shadowed[name.Name] = true
						}
					}
				}
			}
		case *ast.FuncLit:
			addFieldList(s.Type.Params)
			addFieldList(s.Type.Results)
		case *ast.RangeStmt:
			if s.Tok == token.DEFINE {
				if id, ok := s.Key.(*ast.Ident); ok && id.Name != "_" {
					shadowed[id.Name] = true
				}
				if id, ok := s.Value.(*ast.Ident); ok && id.Name != "_" {
					shadowed[id.Name] = true
				}
			}
		}
		return true
	})
	return shadowed
}

// privfileDiagnostics inspects one parsed (with comments) Go file and flags
// raw 0600 permission arguments passed to os.WriteFile, os.OpenFile, or
// os.Chmod in guarded Windows-buildable auth/secret production files.
func privfileDiagnostics(rel string, file *ast.File, fset *token.FileSet) []string {
	rel = path.Clean(filepath.ToSlash(rel))
	if !isPrivfileGuardedPath(rel) {
		return nil
	}
	build, err := fileBuildConstraint(file)
	if err != nil {
		return []string{fmt.Sprintf("%s: unparsable build constraint: %v", rel, err)}
	}
	if !buildsOnWindows(rel, build) {
		return nil
	}
	osAliases, dotOS, modeAliases, dotMode := privfileImportBindings(file)
	if len(osAliases) == 0 && !dotOS {
		return nil
	}
	consts := collectFileModeConsts(file, modeAliases, dotMode)
	lookup := func(name string) (constant.Value, bool) {
		v, ok := consts[name]
		return v, ok
	}

	var diags []string
	checkCall := func(call *ast.CallExpr, shadowed map[string]bool) {
		var fnName string
		switch fun := unparen(call.Fun).(type) {
		case *ast.SelectorExpr:
			id, ok := unparen(fun.X).(*ast.Ident)
			if !ok || !osAliases[id.Name] {
				return
			}
			fnName = fun.Sel.Name
		case *ast.Ident:
			if !dotOS {
				return
			}
			fnName = fun.Name
		default:
			return
		}
		permIdx, banned := privfileBannedOSFuncs[fnName]
		if !banned || len(call.Args) <= permIdx {
			return
		}
		v := evalModeConst(call.Args[permIdx], modeAliases, dotMode, lookup, shadowed)
		if v == nil {
			return
		}
		mode, exact := constant.Uint64Val(v)
		if !exact || mode != 0o600 {
			return
		}
		line := fset.Position(call.Pos()).Line
		diags = append(diags, fmt.Sprintf("%s:%d: raw 0600 permission passed to os.%s; use wsprivfile.CreateExclusive or wscred.RestrictPrivateFile so Windows applies a protected owner-only DACL", rel, line, fnName))
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			shadowed := collectShadowedNames(d)
			ast.Inspect(d.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					checkCall(call, shadowed)
				}
				return true
			})
		case *ast.GenDecl:
			ast.Inspect(d, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					checkCall(call, nil)
				}
				return true
			})
		}
	}
	return diags
}

// TestPrivfileGuard scans guarded auth/secret production files (independent of
// host OS and build tags) and fails if any Windows-buildable file passes raw
// 0600 permissions to os.WriteFile, os.OpenFile, or os.Chmod.
func TestPrivfileGuard(t *testing.T) {
	root, err := testwaitModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	var diags []string
	files := 0
	err = filepath.WalkDir(filepath.Join(root, "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !isPrivfileGuardedPath(rel) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, rel, data, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		files++
		diags = append(diags, privfileDiagnostics(rel, file, fset)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("privfile guard scanned 0 files; guarded path filter is broken")
	}
	sort.Strings(diags)
	for _, diag := range diags {
		t.Error(diag)
	}
	t.Logf("scanned %d guarded auth/secret Go files", files)
}

func TestPrivfileGuardFixtures(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		src  string
		want []string
	}{
		{
			name: "os.WriteFile 0o600 in wscred",
			rel:  "internal/wscred/slot_login_agy.go",
			src: `package wscred
import "os"
func f(p string) error { return os.WriteFile(p, nil, 0o600) }
`,
			want: []string{"internal/wscred/slot_login_agy.go:3: raw 0600 permission passed to os.WriteFile"},
		},
		{
			name: "os.OpenFile 0600 in wsagent agy_slots",
			rel:  "internal/wsagent/agy_slots.go",
			src: `package wsagent
import "os"
func f(p string) (*os.File, error) { return os.OpenFile(p, os.O_CREATE|os.O_EXCL, 0600) }
`,
			want: []string{"internal/wsagent/agy_slots.go:3: raw 0600 permission passed to os.OpenFile"},
		},
		{
			name: "os.Chmod 0o600 in wsdashboard access file",
			rel:  "internal/wsdashboard/access_foo.go",
			src: `package wsdashboard
import "os"
func f(p string) error { return os.Chmod(p, 0o600) }
`,
			want: []string{"internal/wsdashboard/access_foo.go:3: raw 0600 permission passed to os.Chmod"},
		},
		{
			name: "os.FileMode(0o600) in wshttpauth",
			rel:  "internal/wshttpauth/store.go",
			src: `package wshttpauth
import "os"
func f(p string) error { return os.WriteFile(p, nil, os.FileMode(0o600)) }
`,
			want: []string{"internal/wshttpauth/store.go:3: raw 0600 permission passed to os.WriteFile"},
		},
		{
			name: "fs.FileMode(0o600) in wssecret",
			rel:  "internal/wssecret/x.go",
			src: `package wssecret
import (
	"io/fs"
	"os"
)
func f(p string) error { return os.Chmod(p, fs.FileMode(0o600)) }
`,
			want: []string{"internal/wssecret/x.go:6: raw 0600 permission passed to os.Chmod"},
		},
		{
			name: "hex 0x180 and decimal 384 and const in wsconvidx",
			rel:  "internal/wsconvidx/x.go",
			src: `package wsconvidx
import "os"
const ownerRW os.FileMode = 0o400 | 0o200
func f(p string) {
	_ = os.WriteFile(p, nil, 0x180)
	_ = os.Chmod(p, 384)
	_ = os.Chmod(p, ownerRW)
}
`,
			want: []string{
				"internal/wsconvidx/x.go:5: raw 0600 permission passed to os.WriteFile",
				"internal/wsconvidx/x.go:6: raw 0600 permission passed to os.Chmod",
				"internal/wsconvidx/x.go:7: raw 0600 permission passed to os.Chmod",
			},
		},
		{
			name: "aliased os and io/fs imports",
			rel:  "internal/wscred/alias.go",
			src: `package wscred
import (
	myfs "io/fs"
	myos "os"
)
func f(p string) error { return myos.WriteFile(p, nil, myfs.FileMode(0600)) }
`,
			want: []string{"internal/wscred/alias.go:6: raw 0600 permission passed to os.WriteFile"},
		},
		{
			name: "dot import os",
			rel:  "internal/wscred/dot.go",
			src: `package wscred
import . "os"
func f(p string) error { return Chmod(p, 0o600) }
`,
			want: []string{"internal/wscred/dot.go:3: raw 0600 permission passed to os.Chmod"},
		},
		{
			name: "unparsable build constraint fails closed",
			rel:  "internal/wscred/bad_build.go",
			src: `//go:build windows &&
package wscred
import "os"
func f(p string) error { return os.Chmod(p, 0o600) }
`,
			want: []string{"internal/wscred/bad_build.go: unparsable build constraint"},
		},
		{
			name: "not windows build constraint allowed",
			rel:  "internal/wsconvidx/private_unix.go",
			src: `//go:build !windows

package wsconvidx
import "os"
func f(p string) (*os.File, error) { return os.OpenFile(p, os.O_CREATE, 0o600) }
`,
		},
		{
			name: "unix build constraint allowed",
			rel:  "internal/wscred/private_file_unix.go",
			src: `//go:build unix

package wscred
import "os"
func f(p string) error { return os.Chmod(p, 0o600) }
`,
		},
		{
			name: "legacy plus build not windows allowed",
			rel:  "internal/wscred/legacy_other.go",
			src: `// +build !windows

package wscred
import "os"
func f(p string) error { return os.Chmod(p, 0o600) }
`,
		},
		{
			name: "wsprivfile package allowed",
			rel:  "internal/wsprivfile/helper.go",
			src: `package wsprivfile
import "os"
func Create(p string) (*os.File, error) { return os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600) }
`,
		},
		{
			name: "wscred private_file.go allowed",
			rel:  "internal/wscred/private_file.go",
			src: `package wscred
import "os"
func writePrivateFile(p string) (*os.File, error) { return os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) }
`,
		},
		{
			name: "unguarded wsagent file allowed",
			rel:  "internal/wsagent/other.go",
			src: `package wsagent
import "os"
func f(p string) error { return os.WriteFile(p, nil, 0o600) }
`,
		},
		{
			name: "unguarded wsdashboard non-access file allowed",
			rel:  "internal/wsdashboard/settings.go",
			src: `package wsdashboard
import "os"
func f(p string) error { return os.WriteFile(p, nil, 0o600) }
`,
		},
		{
			name: "test file in guarded package allowed",
			rel:  "internal/wscred/foo_test.go",
			src: `package wscred
import "os"
func f(p string) error { return os.WriteFile(p, nil, 0o600) }
`,
		},
		{
			name: "wsprivfile.CreateExclusive and wscred.RestrictPrivateFile allowed",
			rel:  "internal/wsagent/agy_slots.go",
			src: `package wsagent
import (
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsprivfile"
)
func f(p string) error {
	f, err := wsprivfile.CreateExclusive(p)
	if err != nil {
		return err
	}
	_ = f.Close()
	return wscred.RestrictPrivateFile(p)
}
`,
		},
		{
			name: "shadowed const parameter allowed",
			rel:  "internal/wscred/shadow.go",
			src: `package wscred
import "os"
const mode = 0o600
func f(p string, mode os.FileMode) error { return os.Chmod(p, mode) }
`,
		},
		{
			name: "non-0600 mode allowed",
			rel:  "internal/wscred/dir.go",
			src: `package wscred
import "os"
func f(p string) error { return os.Chmod(p, 0o700) }
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, tc.rel, tc.src, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			got := privfileDiagnostics(tc.rel, file, fset)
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
