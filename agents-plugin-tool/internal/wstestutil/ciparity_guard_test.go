package wstestutil

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
	"testing"
)

// OS/CI-parity guards run by TestWindowsTestStaticGuards over every module
// *_test.go file. They have no baseline: a live hit is fixed in place or uses
// one of the recognized guard forms below.

// goRootAllowMarker exempts one adjacent raw runtime.GOROOT() call; the
// comment must carry a non-empty reason and an unused marker fails.
const goRootAllowMarker = "ci-parity:allow-goroot"

// ciParitySource holds the per-file facts the OS/CI-parity checks share.
type ciParitySource struct {
	rel  string
	file *ast.File
	fset *token.FileSet
	// build is the file's //go:build (or combined // +build) expression; nil
	// when unconstrained.
	build constraint.Expr
	// Local import names; empty when the package is not imported (or is
	// imported as _ or .).
	runtimePkg, osPkg, execPkg, filepathPkg string
}

type ciParityScope struct {
	node ast.Node
	name string
}

func newCIParitySource(rel string, file *ast.File, fset *token.FileSet) (*ciParitySource, error) {
	build, err := fileBuildConstraint(file)
	if err != nil {
		return nil, err
	}
	return &ciParitySource{
		rel:         rel,
		file:        file,
		fset:        fset,
		build:       build,
		runtimePkg:  importLocalName(file, "runtime"),
		osPkg:       importLocalName(file, "os"),
		execPkg:     importLocalName(file, "os/exec"),
		filepathPkg: importLocalName(file, "path/filepath"),
	}, nil
}

// ciParityDiagnostics runs the GOROOT, POSIX permission and node/esbuild
// guards on one parsed (with comments) test file.
func ciParityDiagnostics(rel string, file *ast.File, fset *token.FileSet) []string {
	src, err := newCIParitySource(rel, file, fset)
	if err != nil {
		return []string{fmt.Sprintf("%s: unparsable build constraint: %v", rel, err)}
	}
	var diags []string
	diags = append(diags, checkGOROOTFallback(src)...)
	diags = append(diags, checkPOSIXPermGuard(src)...)
	diags = append(diags, checkNodeToolchainGuard(src)...)
	return diags
}

// fileBuildConstraint returns the header build expression, preferring
// //go:build over the conjunction of legacy // +build lines.
func fileBuildConstraint(file *ast.File) (constraint.Expr, error) {
	var modern, legacy constraint.Expr
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if c.Pos() > file.Package || (!constraint.IsGoBuild(c.Text) && !constraint.IsPlusBuild(c.Text)) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			switch {
			case err != nil:
				return nil, err
			case constraint.IsGoBuild(c.Text):
				modern = expr
			case legacy == nil:
				legacy = expr
			default:
				legacy = &constraint.AndExpr{X: legacy, Y: expr}
			}
		}
	}
	if modern != nil {
		return modern, nil
	}
	return legacy, nil
}

func importLocalName(file *ast.File, importPath string) string {
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != importPath {
			continue
		}
		if imp.Name == nil {
			return path.Base(importPath)
		}
		if imp.Name.Name == "_" || imp.Name.Name == "." {
			return ""
		}
		return imp.Name.Name
	}
	return ""
}

func isPkgSelector(expr ast.Expr, pkg, name string) bool {
	if pkg == "" {
		return false
	}
	sel, ok := unparen(expr).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// ciParityScopes returns each "enclosing function" the guards consider: top
// level function bodies (including their nested literals) and package-level
// var declarations.
func ciParityScopes(file *ast.File) []ciParityScope {
	var scopes []ciParityScope
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body != nil {
				scopes = append(scopes, ciParityScope{node: d.Body, name: d.Name.Name})
			}
		case *ast.GenDecl:
			if d.Tok == token.VAR {
				scopes = append(scopes, ciParityScope{node: d, name: "package var"})
			}
		}
	}
	return scopes
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := unparen(e).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// --- Guard 4: raw runtime.GOROOT() ---

type goRootMarker struct {
	line   int
	reason string
	used   bool
}

// checkGOROOTFallback flags runtime.GOROOT() calls whose enclosing function
// has no PATH-based go fallback (exec.LookPath("go"), exec.Command("go", ...)
// or exec.CommandContext(ctx, "go", ...)) and no adjacent allow marker:
// -trimpath builds report an empty GOROOT.
func checkGOROOTFallback(src *ciParitySource) []string {
	var diags []string
	markers := map[int]*goRootMarker{}
	var ordered []*goRootMarker
	for _, cg := range src.file.Comments {
		for _, c := range cg.List {
			if !strings.HasPrefix(c.Text, "//") {
				continue
			}
			body := strings.TrimSpace(c.Text[2:])
			if !strings.HasPrefix(body, goRootAllowMarker) {
				continue
			}
			rest := body[len(goRootAllowMarker):]
			if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
				continue
			}
			m := &goRootMarker{line: src.fset.Position(c.Pos()).Line, reason: strings.TrimSpace(rest)}
			if m.reason == "" {
				diags = append(diags, fmt.Sprintf("%s:%d: // %s marker needs a non-empty reason", src.rel, m.line, goRootAllowMarker))
				continue
			}
			markers[m.line] = m
			ordered = append(ordered, m)
		}
	}
	if src.runtimePkg != "" {
		for _, scope := range ciParityScopes(src.file) {
			var calls []*ast.CallExpr
			fallback := false
			ast.Inspect(scope.node, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if len(call.Args) == 0 && isPkgSelector(call.Fun, src.runtimePkg, "GOROOT") {
					calls = append(calls, call)
				}
				if isGoToolchainFallback(src, call) {
					fallback = true
				}
				return true
			})
			if fallback {
				continue
			}
			for _, call := range calls {
				line := src.fset.Position(call.Pos()).Line
				if m := markers[line]; m != nil {
					m.used = true
					continue
				}
				if m := markers[line-1]; m != nil {
					m.used = true
					continue
				}
				diags = append(diags, fmt.Sprintf("%s:%d: raw runtime.GOROOT() in %s has no fallback; -trimpath (CI) builds report an empty GOROOT. Add an exec.LookPath(\"go\") fallback in the same function, or mark a reviewed helper with // %s <reason>", src.rel, line, scope.name, goRootAllowMarker))
			}
		}
	}
	for _, m := range ordered {
		if !m.used {
			diags = append(diags, fmt.Sprintf("%s:%d: unused // %s marker (no unguarded runtime.GOROOT() call on this or the next line); remove it", src.rel, m.line, goRootAllowMarker))
		}
	}
	return diags
}

func isGoToolchainFallback(src *ciParitySource, call *ast.CallExpr) bool {
	argIndex := -1
	switch {
	case isPkgSelector(call.Fun, src.execPkg, "LookPath"), isPkgSelector(call.Fun, src.execPkg, "Command"):
		argIndex = 0
	case isPkgSelector(call.Fun, src.execPkg, "CommandContext"):
		argIndex = 1
	default:
		return false
	}
	if len(call.Args) <= argIndex {
		return false
	}
	s, ok := stringLit(call.Args[argIndex])
	return ok && s == "go"
}

// --- Guard 5: unguarded POSIX permission assertions ---

// knownGOOS and knownGOARCH mirror go/build's filename-tag lists.
var knownGOOS = map[string]bool{
	"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true,
	"hurd": true, "illumos": true, "ios": true, "js": true, "linux": true, "nacl": true,
	"netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true,
	"windows": true, "zos": true,
}

var knownGOARCH = map[string]bool{
	"386": true, "amd64": true, "amd64p32": true, "arm": true, "armbe": true, "arm64": true,
	"arm64be": true, "loong64": true, "mips": true, "mipsle": true, "mips64": true,
	"mips64le": true, "mips64p32": true, "mips64p32le": true, "ppc": true, "ppc64": true,
	"ppc64le": true, "riscv": true, "riscv64": true, "s390": true, "s390x": true,
	"sparc": true, "sparc64": true, "wasm": true,
}

// fileNameGOOS returns the GOOS implied by a _GOOS[_GOARCH][_test].go
// filename suffix (go/build semantics), or "" when none. "unix" is not a
// filename tag.
func fileNameGOOS(name string) string {
	name = strings.TrimSuffix(name, ".go")
	i := strings.Index(name, "_")
	if i < 0 {
		return ""
	}
	l := strings.Split(name[i:], "_")
	if n := len(l); n > 0 && l[n-1] == "test" {
		l = l[:n-1]
	}
	n := len(l)
	if n >= 2 && knownGOOS[l[n-2]] && knownGOARCH[l[n-1]] {
		return l[n-2]
	}
	if n >= 1 && knownGOOS[l[n-1]] {
		return l[n-1]
	}
	return ""
}

// constraintSatisfiableWith reports whether some assignment of the tags not
// fixed by fixed satisfies expr (the generalized form of requiresTag).
func constraintSatisfiableWith(expr constraint.Expr, fixed map[string]bool) bool {
	free := map[string]bool{}
	var collect func(constraint.Expr)
	collect = func(e constraint.Expr) {
		switch e := e.(type) {
		case *constraint.TagExpr:
			if _, ok := fixed[e.Tag]; !ok {
				free[e.Tag] = true
			}
		case *constraint.NotExpr:
			collect(e.X)
		case *constraint.AndExpr:
			collect(e.X)
			collect(e.Y)
		case *constraint.OrExpr:
			collect(e.X)
			collect(e.Y)
		}
	}
	collect(expr)
	names := make([]string, 0, len(free))
	for name := range free {
		names = append(names, name)
	}
	values := map[string]bool{}
	var try func(int) bool
	try = func(i int) bool {
		if i == len(names) {
			return expr.Eval(func(tag string) bool {
				if v, ok := fixed[tag]; ok {
					return v
				}
				return values[tag]
			})
		}
		for _, v := range []bool{false, true} {
			values[names[i]] = v
			if try(i + 1) {
				return true
			}
		}
		return false
	}
	return try(0)
}

// buildsOnWindows reports whether a test file can compile for GOOS=windows:
// no non-windows GOOS filename suffix and a constraint satisfiable with
// windows=true, unix=false and every other GOOS tag false.
func buildsOnWindows(rel string, build constraint.Expr) bool {
	if goos := fileNameGOOS(path.Base(rel)); goos != "" && goos != "windows" {
		return false
	}
	if build == nil {
		return true
	}
	fixed := map[string]bool{"unix": false}
	for goos := range knownGOOS {
		fixed[goos] = goos == "windows"
	}
	return constraintSatisfiableWith(build, fixed)
}

const (
	permNone = iota
	permValue
	permMasked
)

// isPOSIXOctal matches integer literals written in octal (0o600, 0600) and
// FileMode(<octal>) conversions.
func isPOSIXOctal(e ast.Expr) bool {
	lit := modeLiteral(e)
	if lit == nil {
		return false
	}
	v := strings.ReplaceAll(lit.Value, "_", "")
	return len(v) > 1 && v[0] == '0' && (v[1] == 'o' || v[1] == 'O' || (v[1] >= '0' && v[1] <= '7'))
}

// modeLiteral returns the integer literal of e or of a FileMode(<literal>)
// conversion, or nil.
func modeLiteral(e ast.Expr) *ast.BasicLit {
	e = unparen(e)
	if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
		name := ""
		switch fun := unparen(call.Fun).(type) {
		case *ast.Ident:
			name = fun.Name
		case *ast.SelectorExpr:
			name = fun.Sel.Name
		}
		if name != "FileMode" {
			return nil
		}
		return modeLiteral(call.Args[0])
	}
	if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.INT {
		return lit
	}
	return nil
}

type permScan struct {
	vars map[*ast.Object]int
}

// kind classifies an expression as a Perm() value, a Perm() value masked by
// a POSIX octal (&, &^, |), or neither; locals assigned from either keep it.
func (p *permScan) kind(e ast.Expr) int {
	switch e := unparen(e).(type) {
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Perm" && len(e.Args) == 0 {
			return permValue
		}
	case *ast.Ident:
		if e.Obj != nil {
			return p.vars[e.Obj]
		}
	case *ast.BinaryExpr:
		if e.Op == token.AND || e.Op == token.AND_NOT || e.Op == token.OR {
			if (p.kind(e.X) != permNone && isPOSIXOctal(e.Y)) || (p.kind(e.Y) != permNone && isPOSIXOctal(e.X)) {
				return permMasked
			}
		}
	}
	return permNone
}

func (p *permScan) record(lhs ast.Expr, rhs ast.Expr) {
	id, ok := lhs.(*ast.Ident)
	if !ok || id.Obj == nil {
		return
	}
	if k := p.kind(rhs); k != permNone {
		p.vars[id.Obj] = k
	}
}

func isComparisonOp(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ:
		return true
	}
	return false
}

// scopeHasWindowsGuard recognizes runtime.GOOS references and comparisons
// against os.PathSeparator anywhere in the enclosing function.
func scopeHasWindowsGuard(src *ciParitySource, node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if isPkgSelector(n, src.runtimePkg, "GOOS") {
				found = true
			}
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) && (isPkgSelector(n.X, src.osPkg, "PathSeparator") || isPkgSelector(n.Y, src.osPkg, "PathSeparator")) {
				found = true
			}
		}
		return !found
	})
	return found
}

// checkPOSIXPermGuard flags comparisons and bitmask tests of Perm() values
// against POSIX octal literals in Windows-buildable files whose enclosing
// function has no runtime.GOOS / os.PathSeparator guard. Perm() used as data
// (passed, printed, stored) is not flagged.
func checkPOSIXPermGuard(src *ciParitySource) []string {
	if !buildsOnWindows(src.rel, src.build) {
		return nil
	}
	var diags []string
	for _, scope := range ciParityScopes(src.file) {
		if scopeHasWindowsGuard(src, scope.node) {
			continue
		}
		p := &permScan{vars: map[*ast.Object]int{}}
		ast.Inspect(scope.node, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i := range n.Lhs {
						p.record(n.Lhs[i], n.Rhs[i])
					}
				}
			case *ast.ValueSpec:
				if len(n.Names) == len(n.Values) {
					for i := range n.Names {
						p.record(n.Names[i], n.Values[i])
					}
				}
			case *ast.BinaryExpr:
				if !isComparisonOp(n.Op) {
					return true
				}
				// A Perm() value is asserted against an octal literal; a masked
				// value against any integer literal (typically 0). Comparing
				// two computed modes (e.g. perm|0o700 != perm) is data flow.
				kx, ky := p.kind(n.X), p.kind(n.Y)
				if (kx == permMasked && modeLiteral(n.Y) != nil) || (ky == permMasked && modeLiteral(n.X) != nil) ||
					(kx == permValue && isPOSIXOctal(n.Y)) || (ky == permValue && isPOSIXOctal(n.X)) {
					pos := src.fset.Position(n.Pos())
					diags = append(diags, fmt.Sprintf("%s:%d: POSIX permission assertion on Perm() in %s fails on Windows (synthesized modes); guard it with a runtime.GOOS check (e.g. if runtime.GOOS != \"windows\") or an os.PathSeparator comparison in the same function, or move it to a file constrained //go:build !windows", src.rel, pos.Line, scope.name))
				}
			}
			return true
		})
	}
	return diags
}

// --- Guard 6: node/npm/esbuild requirements in default-buildable tests ---

const preparedAssetsEnv = "CI_TEST_SHARD_PREPARED_ASSETS"

var nodeToolNames = map[string]bool{"node_modules": true, "esbuild": true, "node": true, "npm": true, "npx": true}

// nodeToolPathElems splits a program/path argument (string literal or
// filepath.Join of literals and expressions) into path elements; a
// non-literal Join argument becomes "" and an unrecognized argument yields nil.
func nodeToolPathElems(src *ciParitySource, e ast.Expr) []string {
	split := func(s string) []string {
		var elems []string
		for _, elem := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
			elem = strings.ToLower(elem)
			elems = append(elems, strings.TrimSuffix(strings.TrimSuffix(elem, ".exe"), ".cmd"))
		}
		return elems
	}
	if s, ok := stringLit(e); ok {
		return split(s)
	}
	call, ok := unparen(e).(*ast.CallExpr)
	if !ok || !isPkgSelector(call.Fun, src.filepathPkg, "Join") {
		return nil
	}
	var elems []string
	for _, arg := range call.Args {
		if s, ok := stringLit(arg); ok {
			elems = append(elems, split(s)...)
		} else {
			elems = append(elems, "")
		}
	}
	return elems
}

// namesNodeTool reports whether a path names node, npm, npx or esbuild, or
// reaches node_modules from the repository (a fully literal path, or a path
// continuing inside node_modules). A bare node_modules leaf under a
// non-literal root (e.g. filepath.Join(tmp, "node_modules")) is fixture data.
func namesNodeTool(src *ciParitySource, e ast.Expr) bool {
	elems := nodeToolPathElems(src, e)
	sawDynamic := false
	for i, elem := range elems {
		switch {
		case elem == "":
			sawDynamic = true
		case elem == "node_modules":
			if !sawDynamic || i < len(elems)-1 {
				return true
			}
		case nodeToolNames[elem]:
			return true
		}
	}
	return false
}

// nodeToolArgument returns the program/path argument of exec.Command,
// exec.CommandContext, exec.LookPath, os.Stat and os.Lstat calls.
func nodeToolArgument(src *ciParitySource, call *ast.CallExpr) (string, ast.Expr) {
	var fn string
	idx := 0
	switch {
	case isPkgSelector(call.Fun, src.execPkg, "Command"):
		fn = "exec.Command"
	case isPkgSelector(call.Fun, src.execPkg, "CommandContext"):
		fn, idx = "exec.CommandContext", 1
	case isPkgSelector(call.Fun, src.execPkg, "LookPath"):
		fn = "exec.LookPath"
	case isPkgSelector(call.Fun, src.osPkg, "Stat"):
		fn = "os.Stat"
	case isPkgSelector(call.Fun, src.osPkg, "Lstat"):
		fn = "os.Lstat"
	default:
		return "", nil
	}
	if len(call.Args) <= idx {
		return "", nil
	}
	return fn, call.Args[idx]
}

// checkNodeToolchainGuard flags direct node/npm/npx/esbuild/node_modules
// execution or existence checks in files buildable without the browser tag,
// unless the enclosing function skips (t.Skip*) or honors
// CI_TEST_SHARD_PREPARED_ASSETS.
func checkNodeToolchainGuard(src *ciParitySource) []string {
	if src.build != nil && requiresTag(src.build, "browser") {
		return nil
	}
	if src.execPkg == "" && src.osPkg == "" {
		return nil
	}
	var diags []string
	for _, scope := range ciParityScopes(src.file) {
		type hit struct {
			fn   string
			line int
		}
		var hits []hit
		fallback := false
		ast.Inspect(scope.node, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
					switch sel.Sel.Name {
					case "Skip", "Skipf", "SkipNow":
						fallback = true
					}
				}
				if fn, arg := nodeToolArgument(src, n); arg != nil && namesNodeTool(src, arg) {
					hits = append(hits, hit{fn: fn, line: src.fset.Position(n.Pos()).Line})
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING && strings.Contains(n.Value, preparedAssetsEnv) {
					fallback = true
				}
			case *ast.Ident:
				if n.Name == preparedAssetsEnv {
					fallback = true
				}
			}
			return true
		})
		if fallback {
			continue
		}
		for _, h := range hits {
			diags = append(diags, fmt.Sprintf("%s:%d: %s in %s requires node/npm/esbuild tooling from a default-buildable test; constrain the file with //go:build browser, or add a t.Skip* when the tool is missing (or a %s fallback) in the same function", src.rel, h.line, h.fn, scope.name, preparedAssetsEnv))
		}
	}
	return diags
}

// --- Fixtures ---

type ciParityCase struct {
	name string
	rel  string
	src  string
	// want lists one substring per expected diagnostic, in order.
	want []string
}

func runCIParityCases(t *testing.T, check func(*ciParitySource) []string, cases []ciParityCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rel := tc.rel
			if rel == "" {
				rel = "internal/fixture/fixture_test.go"
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, rel, tc.src, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			src, err := newCIParitySource(rel, file, fset)
			if err != nil {
				t.Fatalf("fixture constraint: %v", err)
			}
			got := check(src)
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

func TestCIParityGOROOTGuardFixtures(t *testing.T) {
	const flagged = "raw runtime.GOROOT() in"
	runCIParityCases(t, checkGOROOTFallback, []ciParityCase{
		{name: "raw call without fallback", src: `package p
import "runtime"
func goBin() string { return runtime.GOROOT() + "/bin/go" }
`, want: []string{"fixture_test.go:3: " + flagged + " goBin"}},
		{name: "aliased runtime import", src: `package p
import rt "runtime"
func goBin() string { return rt.GOROOT() }
`, want: []string{flagged}},
		{name: "package var initializer", src: `package p
import "runtime"
var root = runtime.GOROOT()
`, want: []string{flagged + " package var"}},
		{name: "LookPath fallback in the same function", src: `package p
import (
	"os/exec"
	"runtime"
)
func goBin() string {
	if root := runtime.GOROOT(); root != "" {
		return root + "/bin/go"
	}
	path, _ := exec.LookPath("go")
	return path
}
`},
		{name: "go env command fallback", src: `package p
import (
	"os/exec"
	"runtime"
)
func goRoot() string {
	if root := runtime.GOROOT(); root != "" {
		return root
	}
	out, _ := exec.Command("go", "env", "GOROOT").Output()
	return string(out)
}
`},
		{name: "fallback in another function does not count", src: `package p
import (
	"os/exec"
	"runtime"
)
func goRoot() string { return runtime.GOROOT() }
func goBin() string { p, _ := exec.LookPath("go"); return p }
`, want: []string{flagged + " goRoot"}},
		{name: "LookPath of another program is not a fallback", src: `package p
import (
	"os/exec"
	"runtime"
)
func goRoot() string { _, _ = exec.LookPath("git"); return runtime.GOROOT() }
`, want: []string{flagged}},
		{name: "marker on the preceding line", src: `package p
import "runtime"
func goRoot() string {
	// ci-parity:allow-goroot reports the toolchain root for diagnostics only
	return runtime.GOROOT()
}
`},
		{name: "marker on the same line", src: `package p
import "runtime"
func goRoot() string {
	return runtime.GOROOT() // ci-parity:allow-goroot diagnostics only
}
`},
		{name: "empty marker reason", src: `package p
import "runtime"
func goRoot() string {
	// ci-parity:allow-goroot
	return runtime.GOROOT()
}
`, want: []string{"fixture_test.go:4: // ci-parity:allow-goroot marker needs a non-empty reason", flagged}},
		{name: "unused marker", src: `package p
// ci-parity:allow-goroot stale exemption
func goRoot() string { return "" }
`, want: []string{"fixture_test.go:2: unused // ci-parity:allow-goroot marker"}},
		{name: "marker on a call that already has a fallback is unused", src: `package p
import (
	"os/exec"
	"runtime"
)
func goBin() string {
	// ci-parity:allow-goroot redundant
	if root := runtime.GOROOT(); root != "" {
		return root
	}
	p, _ := exec.LookPath("go")
	return p
}
`, want: []string{"unused // ci-parity:allow-goroot marker"}},
		{name: "marker two lines away does not apply", src: `package p
import "runtime"
func goRoot() string {
	// ci-parity:allow-goroot too far away

	return runtime.GOROOT()
}
`, want: []string{flagged, "unused"}},
		{name: "non-runtime GOROOT method", src: `package p
type env struct{}
func (env) GOROOT() string { return "" }
func root(e env) string { return e.GOROOT() }
`},
	})
}

func TestCIParityPermGuardFixtures(t *testing.T) {
	const flagged = "POSIX permission assertion on Perm() in"
	body := `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
}
`
	header := "package p\nimport (\n\t\"os\"\n\t\"testing\"\n)\n"
	runCIParityCases(t, checkPOSIXPermGuard, []ciParityCase{
		{name: "direct comparison", src: header + body, want: []string{"fixture_test.go:9: " + flagged + " TestMode"}},
		{name: "legacy octal literal", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm() == 0600 {
		t.Fatal("mode")
	}
}
`, want: []string{flagged}},
		{name: "FileMode conversion on the left", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if os.FileMode(0o700) != info.Mode().Perm() {
		t.Fatal("mode")
	}
}
`, want: []string{flagged}},
		{name: "bitmask test", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatal("mode")
	}
}
`, want: []string{flagged}},
		{name: "and-not bitmask test", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm()&^0o700 != 0 {
		t.Fatal("mode")
	}
}
`, want: []string{flagged}},
		{name: "via local Perm variable", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	perm := info.Mode().Perm()
	if perm != 0o755 {
		t.Fatal("mode")
	}
}
`, want: []string{flagged}},
		{name: "via local masked variable", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	var bits = info.Mode().Perm() & 0o022
	if bits != 0 {
		t.Fatal("mode")
	}
}
`, want: []string{flagged}},
		{name: "inside a subtest closure", src: header + `
func TestMode(t *testing.T) {
	t.Run("sub", func(t *testing.T) {
		info, _ := os.Stat("x")
		if got := info.Mode().Perm(); got != 0o644 {
			t.Fatal("mode")
		}
	})
}
`, want: []string{flagged + " TestMode"}},
		{name: "Perm as data", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	t.Logf("mode %v", info.Mode().Perm())
	_ = os.WriteFile("y", nil, info.Mode().Perm())
	kept := info.Mode().Perm()
	modes := []os.FileMode{kept}
	_ = modes
}
`},
		{name: "computed modes compared", src: header + `
func copyDir(info os.FileInfo) {
	orig := info.Mode().Perm()
	create := orig | 0o700
	if create != orig {
		_ = os.Chmod("x", orig)
	}
}
`},
		{name: "decimal literal is not POSIX octal", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm() == 0 {
		t.Fatal("mode")
	}
}
`},
		{name: "runtime.GOOS guard", src: "package p\nimport (\n\t\"os\"\n\t\"runtime\"\n\t\"testing\"\n)\n" + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
}
`},
		{name: "runtime.GOOS skip elsewhere in the function", src: "package p\nimport (\n\t\"os\"\n\tgoruntime \"runtime\"\n\t\"testing\"\n)\n" + `
func TestMode(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	info, _ := os.Stat("x")
	if info.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
}
`},
		{name: "GOOS guard in another function does not count", src: "package p\nimport (\n\t\"os\"\n\t\"runtime\"\n\t\"testing\"\n)\n" + `
func posix() bool { return runtime.GOOS != "windows" }
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
}
`, want: []string{flagged + " TestMode"}},
		{name: "os.PathSeparator guard (access_test form)", src: header + `
func TestMode(t *testing.T) {
	if info, err := os.Stat("x"); err != nil || (info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Fatal("mode")
	}
}
`},
		{name: "os.PathSeparator guard (bridge_test form)", src: header + `
func TestMode(t *testing.T) {
	info, _ := os.Stat("x")
	if info.Mode().Perm() != 0700 && os.PathSeparator != '\\' {
		t.Fatal("mode")
	}
}
`},
		{name: "go:build !windows", src: "//go:build !windows\n\n" + header + body},
		{name: "go:build unix", src: "//go:build unix\n\n" + header + body},
		{name: "legacy +build darwin linux", src: "// +build darwin linux\n\n" + header + body},
		{name: "go:build heavy stays Windows-buildable", src: "//go:build heavy\n\n" + header + body, want: []string{flagged}},
		{name: "go:build linux || windows stays Windows-buildable", src: "//go:build linux || windows\n\n" + header + body, want: []string{flagged}},
		{name: "linux filename suffix", rel: "internal/fixture/mode_linux_test.go", src: header + body},
		{name: "darwin arm64 filename suffix", rel: "internal/fixture/mode_darwin_arm64_test.go", src: header + body},
		{name: "unix filename suffix is not a Go tag", rel: "internal/fixture/mode_unix_test.go", src: header + body, want: []string{"mode_unix_test.go:9: " + flagged}},
		{name: "unix filename suffix with a constraint", rel: "internal/fixture/mode_unix_test.go", src: "//go:build unix\n\n" + header + body},
		{name: "windows filename suffix", rel: "internal/fixture/mode_windows_test.go", src: header + body, want: []string{flagged}},
	})
}

func TestCIParityNodeToolGuardFixtures(t *testing.T) {
	const flagged = "requires node/npm/esbuild tooling"
	header := "package p\nimport (\n\t\"context\"\n\t\"os\"\n\t\"os/exec\"\n\t\"path/filepath\"\n\t\"testing\"\n)\nvar _ = context.Background\nvar _ = filepath.Join\nvar _ testing.T\n"
	esbuildStat := `
func TestBundle(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "frontend", "node_modules", "esbuild")); err != nil {
		t.Fatal(err)
	}
}
`
	runCIParityCases(t, checkNodeToolchainGuard, []ciParityCase{
		{name: "Stat of repository esbuild", src: header + esbuildStat, want: []string{"fixture_test.go:14: os.Stat in TestBundle " + flagged}},
		{name: "Stat of literal esbuild path", src: header + `
func TestBundle(t *testing.T) {
	if _, err := os.Stat("../../frontend/node_modules/.bin/esbuild"); err != nil {
		t.Fatal(err)
	}
}
`, want: []string{"os.Stat"}},
		{name: "Lstat inside node_modules under a module root", src: header + `
func TestBundle(t *testing.T) {
	root := t.TempDir()
	if _, err := os.Lstat(filepath.Join(root, "frontend", "node_modules", "playwright")); err != nil {
		t.Fatal(err)
	}
}
`, want: []string{"os.Lstat"}},
		{name: "LookPath node without skip", src: header + `
func TestClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	_ = exec.Command(node, "client.mjs").Run()
}
`, want: []string{"exec.LookPath"}},
		{name: "exec.Command node", src: header + `
func TestClient(t *testing.T) {
	_ = exec.Command("node", "client.mjs").Run()
}
`, want: []string{"exec.Command in TestClient"}},
		{name: "exec.CommandContext npx", src: header + `
func TestClient(t *testing.T) {
	_ = exec.CommandContext(context.Background(), "npx", "playwright").Run()
}
`, want: []string{"exec.CommandContext"}},
		{name: "npm.cmd on Windows", src: header + `
func TestClient(t *testing.T) {
	_ = exec.Command("npm.cmd", "ci").Run()
}
`, want: []string{"exec.Command"}},
		{name: "aliased exec import", src: "package p\nimport osexec \"os/exec\"\n" + `
func helper() { _ = osexec.Command("esbuild", "--version").Run() }
`, want: []string{"exec.Command in helper"}},
		{name: "fixture-owned node_modules leaf", src: header + `
func TestSync(t *testing.T) {
	root := t.TempDir()
	if _, err := os.Lstat(filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
}
`},
		{name: "unrelated programs and paths", src: header + `
func TestOther(t *testing.T) {
	_ = exec.Command("git", "node").Run()
	_, _ = os.Stat("nodes/esbuild-like")
	_, _ = exec.LookPath(filepath.Join("bin", "nodejs"))
}
`},
		{name: "go:build browser", src: "//go:build browser\n\n" + header + esbuildStat},
		{name: "go:build browser && heavy", src: "//go:build browser && heavy\n\n" + header + esbuildStat},
		{name: "go:build browser || heavy stays default-buildable", src: "//go:build browser || heavy\n\n" + header + esbuildStat, want: []string{"os.Stat"}},
		{name: "browser filename alone is not a tag", rel: "internal/fixture/client_browser_test.go", src: header + esbuildStat, want: []string{"client_browser_test.go:14: os.Stat"}},
		{name: "t.Skip fallback", src: header + `
func TestClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	_ = exec.Command(node, "client.mjs").Run()
}
`},
		{name: "t.Skipf fallback for esbuild", src: header + `
func TestBundle(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "..", "frontend", "node_modules", "esbuild")); err != nil {
		t.Skipf("esbuild unavailable: %v", err)
	}
}
`},
		{name: "SkipNow fallback", src: header + `
func requireNode(tb testing.TB) {
	if _, err := exec.LookPath("node"); err != nil {
		tb.SkipNow()
	}
}
`},
		{name: "prepared assets fallback", src: header + `
func TestAssets(t *testing.T) {
	if os.Getenv("CI_TEST_SHARD_PREPARED_ASSETS") != "" {
		return
	}
	if err := exec.Command("npm", "run", "build").Run(); err != nil {
		t.Fatal(err)
	}
}
`},
		{name: "skip in another function does not count", src: header + `
func skipNoNode(t *testing.T) { t.Skip("no node") }
func TestClient(t *testing.T) {
	_ = exec.Command("node", "client.mjs").Run()
}
`, want: []string{"exec.Command in TestClient"}},
	})
}

func TestCIParityFileNameGOOS(t *testing.T) {
	for name, want := range map[string]string{
		"mode_test.go":              "",
		"linux_test.go":             "",
		"mode_linux_test.go":        "linux",
		"mode_darwin_arm64_test.go": "darwin",
		"mode_amd64_test.go":        "",
		"mode_unix_test.go":         "",
		"mode_windows_test.go":      "windows",
		"mode_browser_test.go":      "",
	} {
		if got := fileNameGOOS(name); got != want {
			t.Errorf("fileNameGOOS(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestWindowsStaticGuardDiagnosticsFixture(t *testing.T) {
	const src = `//go:build linux || windows

package p

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAll(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	info, _ := os.Stat(dir)
	if info.Mode().Perm() != 0o700 {
		t.Fatal(runtime.GOROOT())
	}
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "internal/fixture/all_test.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	got := windowsStaticGuardDiagnostics("internal/fixture/all_test.go", file, fset)
	want := []string{
		"all_test.go:13: use wstestutil.CanonicalTempDir",
		"all_test.go:16: raw runtime.GOROOT()",
		"all_test.go:15: POSIX permission assertion",
	}
	if len(got) != len(want) {
		t.Fatalf("diagnostics = %q, want %d", got, len(want))
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Fatalf("diagnostic[%d] = %q, want substring %q", i, got[i], want[i])
		}
	}

	bad, err := parser.ParseFile(fset, "internal/fixture/bad_test.go", "//go:build (\n\npackage p\n", parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if got := ciParityDiagnostics("internal/fixture/bad_test.go", bad, fset); len(got) != 1 || !strings.Contains(got[0], "unparsable build constraint") {
		t.Fatalf("bad constraint diagnostics = %q", got)
	}
}
