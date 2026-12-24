package wsagent

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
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
// field selection (c.rec.X, &c.rec.X) or an assignment target (c.rec = ...).
// Banned uses therefore include call arguments, := / = / var right-hand
// sides, returns, composite-literal elements, &c.rec, and method selections
// on c.rec (calls and method values alike): a value-receiver method
// (c.rec.handedOff()) binds a copy of the whole record as its receiver, and a
// pointer-receiver method takes &c.rec implicitly, so it is classified like
// &c.rec.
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
//     statement the lock state is the intersection over every path that
//     reaches the next statement; return and panic end a path, so an
//     early-return Unlock does not close the region for the fall-through
//     path. break carries its state to the exit of its target loop, switch
//     or select (labels resolved), and continue carries its state to the
//     loop head. A loop head is the fixpoint intersection of the entry state
//     and every back edge (body end, continue). A goto target label starts
//     unlocked. Function literals never inherit a lock region.
//   - A function literal passed directly as an argument to <c>.update,
//     <c>.setStatus or <c>.commitDurableRecordIf starts with <c> exempt (the
//     callee holds <c>.mu around it) — only that literal's own body.
//     commitRecordPublishAfterPersist is deliberately absent: its stage runs
//     with c.mu released (under c.wmu only) on its primary path.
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

// convRecCallbackCallees hold c.mu around the function literals passed to
// them.
var convRecCallbackCallees = map[string]bool{
	"update":                true,
	"setStatus":             true,
	"commitDurableRecordIf": true,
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

// convRecLockState maps a receiver expression text (e.g. "c") to the reason its
// c.mu is held at the current program point.
type convRecLockState map[string]convRecClass

func (s convRecLockState) clone() convRecLockState {
	out := make(convRecLockState, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}

// convRecMergeLockStates intersects the states of the fall-through paths.
func convRecMergeLockStates(states []convRecLockState) convRecLockState {
	if len(states) == 0 {
		return convRecLockState{}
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

	frames       []*convRecFlowFrame // enclosing break/continue targets of the current function
	pendingLabel string              // label of the statement about to be walked
	gotoLabels   map[string]bool     // goto targets of the current function
	silent       int                 // >0 while a loop-head fixpoint pass walks a body
}

// convRecFlowFrame collects the lock states that break and continue carry
// to a loop, switch or select.
type convRecFlowFrame struct {
	label  string
	loop   bool
	breaks []convRecLockState
	conts  []convRecLockState
}

func (a *convRecAnalyzer) pushFrame(label string, loop bool) *convRecFlowFrame {
	f := &convRecFlowFrame{label: label, loop: loop}
	a.frames = append(a.frames, f)
	return f
}

func (a *convRecAnalyzer) popFrame() { a.frames = a.frames[:len(a.frames)-1] }

// findFrame resolves a break (loopOnly=false) or continue target.
func (a *convRecAnalyzer) findFrame(label *ast.Ident, loopOnly bool) *convRecFlowFrame {
	for i := len(a.frames) - 1; i >= 0; i-- {
		f := a.frames[i]
		if label != nil {
			if f.label == label.Name {
				return f
			}
			continue
		}
		if !loopOnly || f.loop {
			return f
		}
	}
	return nil
}

// convRecGotoLabels returns the goto target labels of one function body
// (function literals have their own label scope).
func convRecGotoLabels(body *ast.BlockStmt) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BranchStmt:
			if n.Tok == token.GOTO && n.Label != nil {
				out[n.Label.Name] = true
			}
		}
		return true
	})
	return out
}

func convRecSameLockState(x, y convRecLockState) bool {
	if len(x) != len(y) {
		return false
	}
	for k := range x {
		if _, ok := y[k]; !ok {
			return false
		}
	}
	return true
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
			st := convRecLockState{}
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
			a.frames, a.pendingLabel, a.gotoLabels = nil, "", convRecGotoLabels(d.Body)
			a.walkStmts(d.Body.List, st)
		case *ast.GenDecl:
			a.allowlisted = false
			a.fn = "<package scope>"
			a.scan(d, convRecLockState{})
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

// convRecMuCall matches <base>.mu.<method>() and returns the base text.
func convRecMuCall(e ast.Expr, method string) (string, bool) {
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

func convRecIsPanicCall(x ast.Expr) bool {
	if call, ok := x.(*ast.CallExpr); ok {
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
			return true
		}
	}
	return false
}

// walkStmts walks a statement list and returns the lock state at its end
// and whether control cannot fall off the end. Statements after a
// terminating one are unreachable until a label (a goto target), which
// starts unlocked.
func (a *convRecAnalyzer) walkStmts(list []ast.Stmt, st convRecLockState) (convRecLockState, bool) {
	dead := false
	for _, s := range list {
		if dead {
			if _, ok := s.(*ast.LabeledStmt); !ok {
				continue
			}
			st, dead = convRecLockState{}, false
		}
		st, dead = a.walkStmt(s, st)
	}
	return st, dead
}

// walkLoop computes the loop head state as the fixpoint of the entry state
// intersected with the back edges body returns (walking silently), then
// walks the body once more at that head with reporting on. The exit state
// merges the break states and, when the loop can end by itself (canEnd), the
// head state.
func (a *convRecAnalyzer) walkLoop(label string, entry convRecLockState, canEnd bool, body func(head convRecLockState, f *convRecFlowFrame) []convRecLockState) (convRecLockState, bool) {
	head := entry
	a.silent++
	for i := 0; ; i++ {
		f := a.pushFrame(label, true)
		back := body(head.clone(), f)
		a.popFrame()
		next := convRecMergeLockStates(append([]convRecLockState{entry}, back...))
		if convRecSameLockState(next, head) {
			break
		}
		head = next
		if i > 64 { // cannot happen (states only shrink); fail closed
			head = convRecLockState{}
			break
		}
	}
	a.silent--
	f := a.pushFrame(label, true)
	body(head.clone(), f)
	a.popFrame()
	exits := f.breaks
	if canEnd {
		exits = append(exits, head)
	}
	if len(exits) == 0 {
		return head, true
	}
	return convRecMergeLockStates(exits), false
}

func (a *convRecAnalyzer) walkStmt(s ast.Stmt, st convRecLockState) (convRecLockState, bool) {
	label := a.pendingLabel
	a.pendingLabel = ""
	switch s := s.(type) {
	case nil:
		return st, false
	case *ast.ExprStmt:
		a.scan(s.X, st)
		if base, ok := convRecMuCall(s.X, "Lock"); ok {
			st = st.clone()
			st[base] = convRecLockRegion
		} else if base, ok := convRecMuCall(s.X, "Unlock"); ok {
			st = st.clone()
			delete(st, base)
		}
		return st, convRecIsPanicCall(s.X)
	case *ast.DeferStmt:
		// defer c.mu.Unlock() keeps the hold to return: no state change.
		a.scan(s.Call, st)
		return st, false
	case *ast.ReturnStmt:
		a.scan(s, st)
		return st, true
	case *ast.BranchStmt:
		switch s.Tok {
		case token.FALLTHROUGH:
			return st, false // walkClauses carries the state into the next clause
		case token.BREAK:
			if f := a.findFrame(s.Label, false); f != nil {
				f.breaks = append(f.breaks, st.clone())
			}
		case token.CONTINUE:
			if f := a.findFrame(s.Label, true); f != nil {
				f.conts = append(f.conts, st.clone())
			}
		}
		// goto: its target label starts unlocked (see LabeledStmt).
		return st, true
	case *ast.BlockStmt:
		return a.walkStmts(s.List, st.clone())
	case *ast.LabeledStmt:
		if a.gotoLabels[s.Label.Name] {
			st = convRecLockState{}
		}
		a.pendingLabel = s.Label.Name
		end, term := a.walkStmt(s.Stmt, st)
		a.pendingLabel = ""
		return end, term
	case *ast.IfStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Cond, st)
		thenSt, elseSt := st.clone(), st.clone()
		if base, ok := convRecMuCall(s.Cond, "TryLock"); ok {
			thenSt[base] = convRecLockRegion
		} else if u, ok := s.Cond.(*ast.UnaryExpr); ok && u.Op == token.NOT {
			if base, ok := convRecMuCall(u.X, "TryLock"); ok {
				elseSt[base] = convRecLockRegion
			}
		}
		var ends []convRecLockState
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
		return convRecMergeLockStates(ends), false
	case *ast.ForStmt:
		st, _ = a.walkStmt(s.Init, st)
		return a.walkLoop(label, st, s.Cond != nil, func(head convRecLockState, f *convRecFlowFrame) []convRecLockState {
			a.scan(s.Cond, head)
			bEnd, bTerm := a.walkStmts(s.Body.List, head)
			in := f.conts
			if !bTerm {
				in = append(in, bEnd)
			}
			if len(in) == 0 {
				return nil
			}
			post, _ := a.walkStmt(s.Post, convRecMergeLockStates(in))
			return []convRecLockState{post}
		})
	case *ast.RangeStmt:
		a.scan(s.X, st)
		return a.walkLoop(label, st, true, func(head convRecLockState, f *convRecFlowFrame) []convRecLockState {
			bEnd, bTerm := a.walkStmts(s.Body.List, head)
			back := f.conts
			if !bTerm {
				back = append(back, bEnd)
			}
			return back
		})
	case *ast.SwitchStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Tag, st)
		return a.walkClauses(label, s.Body, st, true)
	case *ast.TypeSwitchStmt:
		st, _ = a.walkStmt(s.Init, st)
		a.scan(s.Assign, st)
		return a.walkClauses(label, s.Body, st, true)
	case *ast.SelectStmt:
		return a.walkClauses(label, s.Body, st, false)
	default:
		// AssignStmt, DeclStmt, GoStmt, SendStmt, IncDecStmt, EmptyStmt.
		a.scan(s, st)
		return st, false
	}
}

func (a *convRecAnalyzer) walkClauses(label string, body *ast.BlockStmt, st convRecLockState, isSwitch bool) (convRecLockState, bool) {
	frame := a.pushFrame(label, false)
	defer a.popFrame()
	var ends []convRecLockState
	hasDefault := false
	var carry convRecLockState // state flowing in via fallthrough
	for _, c := range body.List {
		start := st.clone()
		if carry != nil {
			start = convRecMergeLockStates([]convRecLockState{start, carry})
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
	ends = append(ends, frame.breaks...)
	if len(ends) == 0 {
		return st, true
	}
	return convRecMergeLockStates(ends), false
}

// scan visits the expressions of n under lock state st. Function literals
// are analysed separately with a fresh state (or the callback exemption).
func (a *convRecAnalyzer) scan(n ast.Node, st convRecLockState) {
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
	st := convRecLockState{}
	if call, ok := parent.(*ast.CallExpr); ok {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && convRecCallbackCallees[sel.Sel.Name] {
			for _, arg := range call.Args {
				if arg == lit {
					st[types.ExprString(sel.X)] = convRecCallback
				}
			}
		}
	}
	saved, frames, labels := a.allowlisted, a.frames, a.gotoLabels
	a.allowlisted, a.frames, a.gotoLabels = false, nil, convRecGotoLabels(lit.Body)
	a.walkStmts(lit.Body.List, st)
	a.allowlisted, a.frames, a.gotoLabels = saved, frames, labels
}

// methodOn reports whether p (whose X is a conv.rec selector) selects a
// method, and whether that method has a pointer receiver. An unresolved
// selection falls back to looking the name up on the record type.
func (a *convRecAnalyzer) methodOn(p *ast.SelectorExpr) (method, ptr bool) {
	var obj types.Object
	if s, ok := a.info.Selections[p]; ok {
		if s.Kind() == types.FieldVal {
			return false, false
		}
		obj = s.Obj()
	} else {
		obj, _, _ = types.LookupFieldOrMethod(a.recField.Type(), true, a.recField.Pkg(), p.Sel.Name)
	}
	fn, ok := obj.(*types.Func)
	if !ok {
		return false, false
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return true, false
	}
	_, ptr = sig.Recv().Type().(*types.Pointer)
	return true, ptr
}

func (a *convRecAnalyzer) selector(sel *ast.SelectorExpr, parent ast.Node, st convRecLockState) {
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
		method, ptr := a.methodOn(p)
		if !method {
			return // field selection: out of scope
		}
		expr = types.ExprString(p)
		if ptr {
			why += "address-of (pointer-receiver method " + p.Sel.Name + ")"
		} else {
			why += "whole-struct copy (value-receiver method " + p.Sel.Name + ")"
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
	if a.silent > 0 {
		return
	}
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
	t.Parallel()
	names, err := filepath.Glob("*.go")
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

func (r Record) val() bool  { return r.ReplyID != "" }
func (r *Record) ptr() bool { return r.ReplyID != "" }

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
	t.Parallel()
	cases := []struct {
		name string
		body string
		want []convRecClass // classes of the reported sites, in source order
		why  []string       // optional: substring of each site's reason, in source order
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
		{
			name: "method selections on c.rec fire outside a lock, field reads stay out of scope",
			body: `
func (c *conv) f() {
	_ = c.rec.val()
	fn := c.rec.val
	_ = fn
	_ = c.rec.ptr()
	_ = c.rec.ReplyID
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.rec.val()
}`,
			want: []convRecClass{convRecViolation, convRecViolation, convRecViolation, convRecLockRegion},
			why:  []string{"value-receiver method val", "value-receiver method val", "pointer-receiver method ptr", "value-receiver method val"},
		},
		{
			name: "break out of a loop carries its unlocked state to the loop exit",
			body: `
func (c *conv) f(y bool) {
	c.mu.Lock()
	for {
		if y {
			c.mu.Unlock()
			break
		}
	}
	use(c.rec)
}`,
			want: []convRecClass{convRecViolation},
		},
		{
			name: "break out of a switch carries its unlocked state to the switch exit",
			body: `
func (c *conv) f(x int) {
	c.mu.Lock()
	switch x {
	case 1:
		c.mu.Unlock()
		break
	}
	use(c.rec)
}`,
			want: []convRecClass{convRecViolation},
		},
		{
			name: "continue and labelled break reach the loop head and the labelled exit",
			body: `
func (c *conv) f(xs []int) {
	c.mu.Lock()
	for _, x := range xs {
		use(c.rec)
		if x > 0 {
			c.mu.Unlock()
			continue
		}
	}
}

func (c *conv) g(xs []int) {
	for range xs {
		c.mu.Lock()
		use(c.rec)
		c.mu.Unlock()
	}
	c.mu.Lock()
outer:
	for range xs {
		select {
		default:
			c.mu.Unlock()
			break outer
		}
	}
	use(c.rec)
}`,
			want: []convRecClass{convRecViolation, convRecLockRegion, convRecViolation},
		},
		{
			name: "goto target starts unlocked",
			body: `
func (c *conv) f() {
	c.mu.Lock()
	goto done
done:
	use(c.rec)
	c.mu.Unlock()
}`,
			want: []convRecClass{convRecViolation},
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
			for i, w := range tc.why {
				if !strings.Contains(sites[i].why, w) {
					t.Errorf("site %d reason = %q, want it to contain %q", i, sites[i].why, w)
				}
			}
			for _, s := range sites {
				if s.class == convRecViolation && !strings.Contains(s.String(), "rec := c.record()") {
					t.Fatalf("violation message lacks the c.record() fix: %s", s)
				}
			}
		})
	}
}
