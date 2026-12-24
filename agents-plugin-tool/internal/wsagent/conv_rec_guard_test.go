package wsagent

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// conv.rec static guard (ticket 261225-bug-wsagent-conv-rec-unsynchronized-read-race,
// decisions (7732)/(7735)).
//
// The guard type-checks the package's non-test sources with go/types (imports
// are stubbed, so only package-local types resolve) and visits every selector
// whose field is conv.rec (including promotions through embedding). A
// selection is in scope when it is a whole-struct use: anything other than a
// field selection (c.rec.X, &c.rec.X), a method call on it (c.rec.m()), or an
// assignment target (c.rec = ...). Banned uses therefore include call
// arguments, := / = / var right-hand sides, returns, composite-literal
// elements and &c.rec.
//
// Classification is deterministic and fail-closed:
//   - workflowModeIntentOf(<x>.rec) is banned for any <x>, with no exemption.
//   - A `.rec` selector whose receiver type cannot be resolved is treated as
//     a conv.rec selection (it must then sit in an exempt context).
//   - Lock regions are keyed by the receiver expression text (`c` in c.rec)
//     and tracked lexically: c.mu.Lock() opens, c.mu.Unlock() closes,
//     `defer c.mu.Unlock()` changes nothing (the hold lasts to return),
//     `if c.mu.TryLock() {...}` locks the then-branch and
//     `if !c.mu.TryLock() {...}` locks the else/fall-through. After a branch
//     statement the lock state is the intersection over the paths that fall
//     through; a block whose last statement is return/break/continue/goto/
//     panic does not fall through, so an early-return Unlock does not close
//     the region for the fall-through path. Loops merge the body's end state
//     with the entry state. Function literals never inherit a lock region.
//   - A function literal passed directly as an argument to <c>.update,
//     <c>.setStatus, <c>.commitDurableRecordIf or
//     <c>.commitRecordPublishAfterPersist starts with <c> exempt (the callee
//     holds <c>.mu, or, for commitRecordPublishAfterPersist's stage, the
//     callee's c.update fallback does) — only that literal's own body.
//   - A function whose name ends in "Locked" starts with its *conv receiver
//     and *conv parameters exempt (callers hold their c.mu, e.g.
//     railCloseLiveMatchesLocked(c *conv, ...)); other bases stay checked.
//   - convRecAllowlist (file, func) exempts the FuncDecl's own body
//     (nested function literals are analysed normally). Every entry must
//     exempt at least one site, so stale entries fail the test.

// convRecAllowlist is keyed by (file base name, FuncDecl name); no line numbers.
var convRecAllowlist = map[convRecFuncKey]string{
	{"codex_shard.go", "configureShard"}:            "Class B pre-publish: runs only at fresh holder starts from runner_create.go, before the conv is exposed",
	{"steer_coverage.go", "restoreSendCoverage"}:    "Class B pre-publish: startConvInternal calls it after the inbox snapshot, before replay/exposure",
	{"unanswered_recovery.go", "recoverUnanswered"}: "Class B pre-publish: called from startConvInternal before the actor is exposed",
	{"runner_conversation.go", "startConvInternal"}: "Class B pre-publish: re-reads the record it is constructing before the conv is published",
	{"harness_switch.go", "applySwitchSettings"}:    "Class A caller-locked: both callers (beginHarnessSwitch, commitHarnessSwitch) hold c.mu",
}

type convRecFuncKey struct{ file, fn string }

type convRecClass string

const (
	convRecViolation    convRecClass = "violation"
	convRecLockRegion   convRecClass = "lock-region"
	convRecCallback     convRecClass = "callback-literal"
	convRecLockedHelper convRecClass = "locked-helper"
	convRecAllowlisted  convRecClass = "allowlist"
)

type convRecSite struct {
	file, fn string
	line     int
	expr     string
	why      string
	class    convRecClass
}

func (s convRecSite) String() string {
	return fmt.Sprintf("%s:%d in func %s: `%s` (%s): read the record through `rec := c.record()` (takes c.mu only; never inside a c.mu-held callback)",
		s.file, s.line, s.fn, s.expr, s.why)
}

// convRecCallbackCallees hold c.mu (or fall back to c.update) around the
// function literals passed to them.
var convRecCallbackCallees = map[string]bool{
	"update":                          true,
	"setStatus":                       true,
	"commitDurableRecordIf":           true,
	"commitRecordPublishAfterPersist": true,
}

// convRecTypeCheck type-checks files as one package with every import
// stubbed out; type errors from unresolved imports are ignored. It returns
// the conv.rec field object (nil when the package declares no conv.rec).
func convRecTypeCheck(fset *token.FileSet, files []*ast.File) (*types.Info, *types.Var) {
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	stubs := map[string]*types.Package{}
	conf := types.Config{
		Importer: convRecImporter(func(p string) (*types.Package, error) {
			if pkg, ok := stubs[p]; ok {
				return pkg, nil
			}
			name := path.Base(p)
			if i := strings.LastIndex(name, ".v"); i > 0 {
				name = name[:i]
			}
			name = strings.ReplaceAll(name, "-", "_")
			pkg := types.NewPackage(p, name)
			pkg.MarkComplete()
			stubs[p] = pkg
			return pkg, nil
		}),
		Error:                    func(error) {},
		FakeImportC:              true,
		DisableUnusedImportCheck: true,
	}
	pkg, _ := conf.Check(files[0].Name.Name, fset, files, info)
	if pkg == nil {
		return info, nil
	}
	obj, ok := pkg.Scope().Lookup("conv").(*types.TypeName)
	if !ok {
		return info, nil
	}
	st, ok := obj.Type().Underlying().(*types.Struct)
	if !ok {
		return info, nil
	}
	for i := 0; i < st.NumFields(); i++ {
		if f := st.Field(i); f.Name() == "rec" {
			return info, f
		}
	}
	return info, nil
}

type convRecImporter func(string) (*types.Package, error)

func (f convRecImporter) Import(p string) (*types.Package, error) { return f(p) }

// lockState maps a receiver expression text (e.g. "c") to the reason its
// c.mu is held at the current program point.
type lockState map[string]convRecClass

func (s lockState) clone() lockState {
	out := make(lockState, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}

// mergeLockStates intersects the states of the fall-through paths.
func mergeLockStates(states []lockState) lockState {
	if len(states) == 0 {
		return lockState{}
	}
	out := states[0].clone()
	for _, s := range states[1:] {
		for k := range out {
			if _, ok := s[k]; !ok {
				delete(out, k)
			}
		}
	}
	return out
}

type convRecAnalyzer struct {
	fset      *token.FileSet
	file      string
	info      *types.Info
	recField  *types.Var
	allowlist map[convRecFuncKey]string

	fn          string // enclosing FuncDecl name
	allowlisted bool   // current body is the allowlisted FuncDecl's own body
	sites       []convRecSite
	handled     map[*ast.SelectorExpr]bool
}

// analyzeConvRecFile reports every whole-struct conv.rec use and banned
// workflowModeIntentOf(<x>.rec) call in f with its classification. Callers
// treat class convRecViolation as a failure.
func analyzeConvRecFile(fset *token.FileSet, f *ast.File, filename string, info *types.Info, recField *types.Var, allowlist map[convRecFuncKey]string) []convRecSite {
	a := &convRecAnalyzer{fset: fset, file: filename, info: info, recField: recField, allowlist: allowlist, handled: map[*ast.SelectorExpr]bool{}}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			a.fn = d.Name.Name
			_, a.allowlisted = allowlist[convRecFuncKey{filename, d.Name.Name}]
			st := lockState{}
			if strings.HasSuffix(d.Name.Name, "Locked") {
				var fields []*ast.Field
				if d.Recv != nil {
					fields = append(fields, d.Recv.List...)
				}
				fields = append(fields, d.Type.Params.List...)
				for _, field := range fields {
					if _, ptr := field.Type.(*ast.StarExpr); !ptr || !a.isConvType(a.info.TypeOf(field.Type)) {
						continue
					}
					for _, name := range field.Names {
						st[name.Name] = convRecLockedHelper
					}
				}
			}
			a.walkStmts(d.Body.List, st)
		case *ast.GenDecl:
			a.allowlisted = false
			a.fn = "<package scope>"
			a.scan(d, lockState{})
		}
	}
	return a.sites
}

func (a *convRecAnalyzer) isConvType(t types.Type) bool {
	if t == nil || a.recField == nil {
		return false
	}
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == "conv" && n.Obj().Pkg() == a.recField.Pkg()
}

// muCall matches <base>.mu.<method>() and returns the base text.
func muCall(e ast.Expr, method string) (string, bool) {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return "", false
	}
	mu, ok := sel.X.(*ast.SelectorExpr)
	if !ok || mu.Sel.Name != "mu" {
		return "", false
	}
	return types.ExprString(mu.X), true
}

func isTerminating(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.BranchStmt:
		return s.Tok != token.FALLTHROUGH
	case *ast.ExprStmt:
		if call, ok := s.X.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
				return true
			}
		}
	case *ast.BlockStmt:
		return len(s.List) > 0 && isTerminating(s.List[len(s.List)-1])
	case *ast.IfStmt:
		return s.Else != nil && isTerminating(s.Body) && isTerminating(s.Else)
	}
	return false
}

// walkStmts walks a statement list and returns the lock state at its end
// and whether control cannot fall off the end.
func (a *convRecAnalyzer) walkStmts(list []ast.Stmt, st lockState) (lockState, bool) {
	for _, s := range list {
		var term bool
		st, term = a.walkStmt(s, st)
		if term {
			return st, true
		}
	}
	return st, false
}

func (a *convRecAnalyzer) walkStmt(s ast.Stmt, st lockState) (lockState, bool) {
	switch s := s.(type) {
	case nil:
		return st, false
	case *ast.ExprStmt:
		a.scan(s.X, st)
		if base, ok := muCall(s.X, "Lock"); ok {
			st = st.clone()
			st[base] = convRecLockRegion
		} else if base, ok := muCall(s.X, "Unlock"); ok {
			st = st.clone()
			delete(st, base)
		}
		return st, isTerminating(s)
	case *ast.DeferStmt:
		// defer c.mu.Unlock() keeps the hold to return: no state change.
		a.scan(s.Call, st)
		return st, false
	case *ast.ReturnStmt:
		a.scan(s, st)
		return st, true
	case *ast.BranchStmt:
		return st, s.Tok != token.FALLTHROUGH
	case *ast.BlockStmt:
		return a.walkStmts(s.List, st.clone())
	case *ast.LabeledStmt:
		return a.walkStmt(s.Stmt, st)
	case *ast.IfStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Cond, st)
		thenSt, elseSt := st.clone(), st.clone()
		if base, ok := muCall(s.Cond, "TryLock"); ok {
			thenSt[base] = convRecLockRegion
		} else if u, ok := s.Cond.(*ast.UnaryExpr); ok && u.Op == token.NOT {
			if base, ok := muCall(u.X, "TryLock"); ok {
				elseSt[base] = convRecLockRegion
			}
		}
		var ends []lockState
		bEnd, bTerm := a.walkStmts(s.Body.List, thenSt)
		if !bTerm {
			ends = append(ends, bEnd)
		}
		eEnd, eTerm := elseSt, false
		if s.Else != nil {
			eEnd, eTerm = a.walkStmt(s.Else, elseSt)
		}
		if !eTerm {
			ends = append(ends, eEnd)
		}
		if len(ends) == 0 {
			return st, true
		}
		return mergeLockStates(ends), false
	case *ast.ForStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Cond, st)
		bEnd, bTerm := a.walkStmts(s.Body.List, st.clone())
		a.walkStmt(s.Post, bEnd)
		if bTerm {
			return st, false
		}
		return mergeLockStates([]lockState{st, bEnd}), false
	case *ast.RangeStmt:
		a.scan(s.X, st)
		bEnd, bTerm := a.walkStmts(s.Body.List, st.clone())
		if bTerm {
			return st, false
		}
		return mergeLockStates([]lockState{st, bEnd}), false
	case *ast.SwitchStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Tag, st)
		return a.walkClauses(s.Body, st, true)
	case *ast.TypeSwitchStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Assign, st)
		return a.walkClauses(s.Body, st, true)
	case *ast.SelectStmt:
		return a.walkClauses(s.Body, st, false)
	default:
		// AssignStmt, DeclStmt, GoStmt, SendStmt, IncDecStmt, EmptyStmt.
		a.scan(s, st)
		return st, false
	}
}

func (a *convRecAnalyzer) walkClauses(body *ast.BlockStmt, st lockState, isSwitch bool) (lockState, bool) {
	var ends []lockState
	hasDefault := false
	var carry lockState // state flowing in via fallthrough
	for _, c := range body.List {
		start := st.clone()
		if carry != nil {
			start = mergeLockStates([]lockState{start, carry})
			carry = nil
		}
		var stmts []ast.Stmt
		switch c := c.(type) {
		case *ast.CaseClause:
			if c.List == nil {
				hasDefault = true
			}
			for _, e := range c.List {
				a.scan(e, st)
			}
			stmts = c.Body
		case *ast.CommClause:
			if c.Comm == nil {
				hasDefault = true
			}
			start, _ = a.walkStmt(c.Comm, start)
			stmts = c.Body
		}
		end, term := a.walkStmts(stmts, start)
		if n := len(stmts); n > 0 {
			if b, ok := stmts[n-1].(*ast.BranchStmt); ok && b.Tok == token.FALLTHROUGH {
				carry = end
				continue
			}
		}
		if !term {
			ends = append(ends, end)
		}
	}
	if isSwitch && !hasDefault {
		ends = append(ends, st)
	}
	if len(ends) == 0 {
		return st, true
	}
	return mergeLockStates(ends), false
}

// scan visits the expressions of n under lock state st. Function literals
// are analysed separately with a fresh state (or the callback exemption).
func (a *convRecAnalyzer) scan(n ast.Node, st lockState) {
	if n == nil {
		return
	}
	var stack []ast.Node
	ast.Inspect(n, func(node ast.Node) bool {
		if node == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		var parent ast.Node
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		switch node := node.(type) {
		case *ast.FuncLit:
			a.funcLit(node, parent)
			return false
		case *ast.CallExpr:
			if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "workflowModeIntentOf" {
				for _, arg := range node.Args {
					if sel, ok := ast.Unparen(arg).(*ast.SelectorExpr); ok && sel.Sel.Name == "rec" {
						a.handled[sel] = true
						a.record(sel, types.ExprString(node), "workflowModeIntentOf(<x>.rec) is banned everywhere", convRecViolation)
					}
				}
			}
		case *ast.SelectorExpr:
			if node.Sel.Name == "rec" && !a.handled[node] {
				a.selector(node, parent, st)
			}
		}
		stack = append(stack, node)
		return true
	})
}

func (a *convRecAnalyzer) funcLit(lit *ast.FuncLit, parent ast.Node) {
	st := lockState{}
	if call, ok := parent.(*ast.CallExpr); ok {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && convRecCallbackCallees[sel.Sel.Name] {
			for _, arg := range call.Args {
				if arg == lit {
					st[types.ExprString(sel.X)] = convRecCallback
				}
			}
		}
	}
	saved := a.allowlisted
	a.allowlisted = false
	a.walkStmts(lit.Body.List, st)
	a.allowlisted = saved
}

func (a *convRecAnalyzer) selector(sel *ast.SelectorExpr, parent ast.Node, st lockState) {
	why := ""
	if s, ok := a.info.Selections[sel]; ok {
		if s.Obj() != a.recField {
			return // some other type's rec field
		}
	} else if a.info.Uses[sel.Sel] != nil {
		return // qualified identifier pkg.rec, not a field
	} else {
		why = "unresolved receiver type, treated as conv.rec; "
	}
	expr := types.ExprString(sel)
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		if p.X == sel {
			return // field selection / method call: out of scope
		}
	case *ast.AssignStmt:
		for _, l := range p.Lhs {
			if l == sel {
				return // assignment target: a write, out of scope
			}
		}
		why += "whole-struct copy (assignment)"
	case *ast.ValueSpec:
		why += "whole-struct copy (var declaration)"
	case *ast.UnaryExpr:
		if p.Op == token.AND {
			expr = "&" + expr
			why += "address-of"
		} else {
			why += "whole-struct use"
		}
	case *ast.CallExpr:
		why += "whole-struct copy (call argument)"
		expr = convRecShorten(types.ExprString(p))
	case *ast.ReturnStmt:
		why += "whole-struct copy (return)"
	case *ast.CompositeLit, *ast.KeyValueExpr:
		why += "whole-struct copy (composite literal element)"
	default:
		why += "whole-struct use"
	}
	class := convRecViolation
	if c, ok := st[types.ExprString(sel.X)]; ok {
		class = c
	} else if a.allowlisted {
		class = convRecAllowlisted
	}
	a.record(sel, expr, why, class)
}

func convRecShorten(s string) string {
	if len(s) > 120 {
		return s[:117] + "..."
	}
	return s
}

func (a *convRecAnalyzer) record(n ast.Node, expr, why string, class convRecClass) {
	a.sites = append(a.sites, convRecSite{
		file:  a.file,
		fn:    a.fn,
		line:  a.fset.Position(n.Pos()).Line,
		expr:  expr,
		why:   why,
		class: class,
	})
}

func TestConvRecStaticGuard(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	var bases []string
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
		bases = append(bases, filepath.Base(name))
	}
	if len(files) == 0 {
		t.Fatal("no non-test Go files found in package directory")
	}
	info, recField := convRecTypeCheck(fset, files)
	if recField == nil {
		t.Fatal("conv.rec field not found: the guard cannot classify sites")
	}
	var sites []convRecSite
	declared := map[convRecFuncKey]bool{}
	for i, f := range files {
		sites = append(sites, analyzeConvRecFile(fset, f, bases[i], info, recField, convRecAllowlist)...)
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok {
				declared[convRecFuncKey{bases[i], fd.Name.Name}] = true
			}
		}
	}
	counts := map[convRecClass]int{}
	allowUsed := map[convRecFuncKey]int{}
	for _, s := range sites {
		counts[s.class]++
		if s.class == convRecViolation {
			t.Errorf("unsynchronized conv.rec use: %s", s)
		}
		if s.class == convRecAllowlisted {
			allowUsed[convRecFuncKey{s.file, s.fn}]++
		}
	}
	var keys []convRecFuncKey
	for k := range convRecAllowlist {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].file+keys[i].fn < keys[j].file+keys[j].fn })
	for _, k := range keys {
		switch {
		case !declared[k]:
			t.Errorf("stale conv.rec allowlist entry (%s, %s): no such function; remove it", k.file, k.fn)
		case allowUsed[k] == 0:
			t.Errorf("stale conv.rec allowlist entry (%s, %s): no longer exempts any whole-struct conv.rec use; remove it", k.file, k.fn)
		}
	}
	t.Logf("conv.rec whole-struct sites: lock-region=%d callback-literal=%d locked-helper=%d allowlist=%d violation=%d",
		counts[convRecLockRegion], counts[convRecCallback], counts[convRecLockedHelper], counts[convRecAllowlisted], counts[convRecViolation])
	for _, k := range keys {
		t.Logf("allowlist (%s, %s): %d site(s)", k.file, k.fn, allowUsed[k])
	}
}

const convRecFixturePrelude = `package fixture

type mutex struct{}

func (*mutex) Lock()         {}
func (*mutex) Unlock()       {}
func (*mutex) TryLock() bool { return true }

type Record struct{ ReplyID string }

type conv struct {
	mu  mutex
	rec Record
}

func (c *conv) update(fn func(*Record)) error { return nil }
func (c *conv) setStatus(fn func())           {}
func use(Record)                              {}
func workflowModeIntentOf(Record) *int        { return nil }
`

func analyzeConvRecFixture(t *testing.T, body string) []convRecSite {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "fixture.go", convRecFixturePrelude+body, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	info, recField := convRecTypeCheck(fset, []*ast.File{f})
	if recField == nil {
		t.Fatal("fixture conv.rec not resolved")
	}
	return analyzeConvRecFile(fset, f, "fixture.go", info, recField, nil)
}

func TestConvRecStaticGuardFixtures(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []convRecClass // classes of the reported sites, in source order
	}{
		{
			name: "copy after Unlock in a lock-containing func fires",
			body: `
func (c *conv) f() {
	c.mu.Lock()
	a := c.rec
	c.mu.Unlock()
	x := c.rec
	use(a); use(x)
}`,
			want: []convRecClass{convRecLockRegion, convRecViolation},
		},
		{
			name: "bare copy beside an update literal fires, use inside the literal does not",
			body: `
func (c *conv) f() {
	c.update(func(r *Record) {
		use(c.rec)
	})
	use(c.rec)
	c.setStatus(func() { _ = &c.rec })
}`,
			want: []convRecClass{convRecCallback, convRecViolation, convRecCallback},
		},
		{
			name: "workflowModeIntentOf(c.rec) fires even inside a lock region",
			body: `
func (c *conv) f() {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = workflowModeIntentOf(c.rec)
}`,
			want: []convRecClass{convRecViolation},
		},
		{
			name: "early-return Unlock does not close the region for fall-through",
			body: `
func (c *conv) f(stop bool) {
	c.mu.Lock()
	if stop {
		c.mu.Unlock()
		return
	}
	rec := c.rec
	c.mu.Unlock()
	use(rec)
	if !c.mu.TryLock() {
		return
	}
	rec = c.rec
	c.mu.Unlock()
	if c.mu.TryLock() {
		rec = c.rec
		c.mu.Unlock()
	}
	rec = c.rec
	use(rec)
}`,
			want: []convRecClass{convRecLockRegion, convRecLockRegion, convRecLockRegion, convRecViolation},
		},
		{
			name: "non-terminating Unlock branch closes the region",
			body: `
func (c *conv) f(stop bool) {
	c.mu.Lock()
	if stop {
		c.mu.Unlock()
	}
	rec := c.rec
	use(rec)
}`,
			want: []convRecClass{convRecViolation},
		},
		{
			name: "copy inside Lock/defer Unlock and Locked helper is clean; literal in region is not",
			body: `
func (c *conv) f() Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	go func() { use(c.rec) }()
	return c.rec
}

func (c *conv) snapLocked() *Record { return &c.rec }

func (c *conv) g() {
	c.rec = Record{}
	c.rec.ReplyID = "x"
	_ = &c.rec.ReplyID
	use(Record{ReplyID: c.rec.ReplyID})
}`,
			want: []convRecClass{convRecViolation, convRecLockRegion, convRecLockedHelper},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sites := analyzeConvRecFixture(t, tc.body)
			var got []convRecClass
			for _, s := range sites {
				got = append(got, s.class)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				for _, s := range sites {
					t.Logf("site: %s [%s]", s, s.class)
				}
				t.Fatalf("classes = %v, want %v", got, tc.want)
			}
			for _, s := range sites {
				if s.class == convRecViolation && !strings.Contains(s.String(), "rec := c.record()") {
					t.Fatalf("violation message lacks the c.record() fix: %s", s)
				}
			}
		})
	}
}
