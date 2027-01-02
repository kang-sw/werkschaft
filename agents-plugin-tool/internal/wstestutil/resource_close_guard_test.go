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

// resourceCloseAllowMarker exempts one adjacent flagged resource acquisition
// when ownership is transferred through a helper that static AST analysis
// cannot prove automatically. Reasonless and unused markers fail closed.
const resourceCloseAllowMarker = "resource-close:allow"

const wsalarmImportPath = "github.com/kang-sw/devenv/internal/wsalarm"

var osFileAcquireFuncs = map[string]bool{
	"Open":       true,
	"Create":     true,
	"OpenFile":   true,
	"CreateTemp": true,
}

type resourceImportBindings struct {
	osAlias      string
	osDot        bool
	wsalarmAlias string
	wsalarmDot   bool
	inWSAlarmPkg bool
}

func collectResourceImports(rel string, file *ast.File) resourceImportBindings {
	rel = filepath.ToSlash(rel)
	b := resourceImportBindings{
		inWSAlarmPkg: rel == "internal/wsalarm" || strings.HasPrefix(rel, "internal/wsalarm/"),
	}
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		switch p {
		case "os":
			if imp.Name == nil {
				b.osAlias = "os"
			} else if imp.Name.Name == "." {
				b.osDot = true
			} else if imp.Name.Name != "_" {
				b.osAlias = imp.Name.Name
			}
		case wsalarmImportPath:
			if imp.Name == nil {
				b.wsalarmAlias = "wsalarm"
			} else if imp.Name.Name == "." {
				b.wsalarmDot = true
			} else if imp.Name.Name != "_" {
				b.wsalarmAlias = imp.Name.Name
			}
		}
	}
	return b
}

// matchResourceAcquire reports whether call acquires a tracked resource
// (*os.File or *wsalarm.Watcher), returning a canonical label and whether the
// call also returns an error as its second result.
func (b resourceImportBindings) matchResourceAcquire(call *ast.CallExpr) (label string, hasErr bool, ok bool) {
	switch fun := unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		id, isID := unparen(fun.X).(*ast.Ident)
		if !isID || (id.Obj != nil && id.Obj.Kind != ast.Pkg) {
			return "", false, false
		}
		if b.osAlias != "" && id.Name == b.osAlias && osFileAcquireFuncs[fun.Sel.Name] {
			return "os." + fun.Sel.Name, true, true
		}
		if b.wsalarmAlias != "" && id.Name == b.wsalarmAlias && fun.Sel.Name == "NewWatcher" {
			return "wsalarm.NewWatcher", false, true
		}
	case *ast.Ident:
		if fun.Obj != nil && fun.Obj.Kind != ast.Fun {
			return "", false, false
		}
		if b.osDot && osFileAcquireFuncs[fun.Name] {
			return "os." + fun.Name, true, true
		}
		if (b.wsalarmDot || b.inWSAlarmPkg) && fun.Name == "NewWatcher" {
			return "wsalarm.NewWatcher", false, true
		}
	}
	return "", false, false
}

type resourceAllowMarker struct {
	line   int
	reason string
	used   bool
}

func parseResourceAllowMarkers(rel string, file *ast.File, fset *token.FileSet) (map[int]*resourceAllowMarker, []*resourceAllowMarker, []string) {
	markers := map[int]*resourceAllowMarker{}
	var ordered []*resourceAllowMarker
	var diags []string
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if !strings.HasPrefix(c.Text, "//") {
				continue
			}
			body := strings.TrimSpace(c.Text[2:])
			if !strings.HasPrefix(body, resourceCloseAllowMarker) {
				continue
			}
			rest := body[len(resourceCloseAllowMarker):]
			if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
				continue
			}
			line := fset.Position(c.Pos()).Line
			reason := strings.TrimSpace(rest)
			if reason == "" {
				diags = append(diags, fmt.Sprintf("%s:%d: // %s marker needs a non-empty reason", rel, line, resourceCloseAllowMarker))
				continue
			}
			m := &resourceAllowMarker{line: line, reason: reason}
			markers[line] = m
			ordered = append(ordered, m)
		}
	}
	return markers, ordered, diags
}

type resourceFuncScope struct {
	name          string
	funcType      *ast.FuncType
	body          *ast.BlockStmt
	namedReturns  map[string]bool
	localVars     map[string]bool
	localClosures map[string][]*ast.FuncLit
}

func collectFuncScopes(file *ast.File) []*resourceFuncScope {
	var scopes []*resourceFuncScope
	var collectLits func(node ast.Node, enclosing string)
	collectLits = func(node ast.Node, enclosing string) {
		ast.Inspect(node, func(n ast.Node) bool {
			if n == node {
				return true
			}
			if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
				name := enclosing + " func literal"
				scopes = append(scopes, newResourceFuncScope(name, lit.Type, lit.Body))
				collectLits(lit.Body, name)
				return false
			}
			return true
		})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			name := d.Name.Name
			scopes = append(scopes, newResourceFuncScope(name, d.Type, d.Body))
			collectLits(d.Body, name)
		case *ast.GenDecl:
			if d.Tok == token.VAR {
				collectLits(d, "package var")
			}
		}
	}
	return scopes
}

func newResourceFuncScope(name string, ftype *ast.FuncType, body *ast.BlockStmt) *resourceFuncScope {
	s := &resourceFuncScope{
		name:          name,
		funcType:      ftype,
		body:          body,
		namedReturns:  map[string]bool{},
		localVars:     map[string]bool{},
		localClosures: map[string][]*ast.FuncLit{},
	}
	if ftype != nil {
		if ftype.Params != nil {
			for _, f := range ftype.Params.List {
				for _, id := range f.Names {
					s.localVars[id.Name] = true
				}
			}
		}
		if ftype.Results != nil {
			for _, f := range ftype.Results.List {
				for _, id := range f.Names {
					s.localVars[id.Name] = true
					s.namedReturns[id.Name] = true
				}
			}
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		switch x := n.(type) {
		case *ast.ValueSpec:
			for _, id := range x.Names {
				if id.Name != "_" {
					s.localVars[id.Name] = true
				}
			}
			for i, val := range x.Values {
				if i < len(x.Names) && x.Names[i].Name != "_" {
					if lit, ok := unparen(val).(*ast.FuncLit); ok {
						s.localClosures[x.Names[i].Name] = append(s.localClosures[x.Names[i].Name], lit)
					}
				}
			}
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						s.localVars[id.Name] = true
					}
				}
			}
			if len(x.Lhs) == len(x.Rhs) {
				for i := range x.Lhs {
					if id, ok := x.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
						if lit, ok := unparen(x.Rhs[i]).(*ast.FuncLit); ok {
							s.localClosures[id.Name] = append(s.localClosures[id.Name], lit)
						}
					}
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok && id.Name != "_" {
					s.localVars[id.Name] = true
				}
				if id, ok := x.Value.(*ast.Ident); ok && id.Name != "_" {
					s.localVars[id.Name] = true
				}
			}
		}
		return true
	})
	return s
}

type resourceAcq struct {
	call           *ast.CallExpr
	label          string
	hasErr         bool
	line           int
	varName        string // empty if discarded or directly transferred
	errVar         string
	discard        bool
	transfer       bool
	declIn         ast.Node // enclosing stmt/block if declared with := or var
	acqLoop        ast.Node // innermost loop containing call, or nil
	enclosingLoops []string // labels of acqLoop and any outer loops enclosing it
}

// findAcquisitions finds every tracked resource acquisition directly inside scope.body
// (excluding nested FuncLits).
func (s *resourceFuncScope) findAcquisitions(b resourceImportBindings, fset *token.FileSet) []resourceAcq {
	var acqs []resourceAcq
	seen := map[*ast.CallExpr]bool{}

	type loopEntry struct {
		node  ast.Node
		label string
	}
	var loopStack []loopEntry

	currentLoopInfo := func() (ast.Node, []string) {
		if len(loopStack) == 0 {
			return nil, nil
		}
		top := loopStack[len(loopStack)-1].node
		var labels []string
		for _, le := range loopStack {
			if le.label != "" {
				labels = append(labels, le.label)
			}
		}
		return top, labels
	}

	var walkStmt func(stmt ast.Stmt, parent ast.Node, pendingLabel string)
	var walkBlock func(blk *ast.BlockStmt)
	var walkExprFallback func(node ast.Node, inTransferCtx bool)

	recordDirectCall := func(call *ast.CallExpr, inTransferCtx bool) {
		if seen[call] {
			return
		}
		label, hasErr, ok := b.matchResourceAcquire(call)
		if !ok {
			return
		}
		seen[call] = true
		acqLoop, loopLabels := currentLoopInfo()
		acqs = append(acqs, resourceAcq{
			call:           call,
			label:          label,
			hasErr:         hasErr,
			line:           fset.Position(call.Pos()).Line,
			discard:        !inTransferCtx,
			transfer:       inTransferCtx,
			acqLoop:        acqLoop,
			enclosingLoops: loopLabels,
		})
	}

	walkExprFallback = func(node ast.Node, inTransferCtx bool) {
		if node == nil {
			return
		}
		ast.Inspect(node, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			if _, isLit := n.(*ast.FuncLit); isLit {
				return false
			}
			switch x := n.(type) {
			case *ast.CompositeLit:
				walkExprFallback(x.Type, inTransferCtx)
				for _, elt := range x.Elts {
					walkExprFallback(elt, inTransferCtx)
				}
				return false
			case *ast.CallExpr:
				if !seen[x] {
					if _, _, ok := b.matchResourceAcquire(x); ok {
						recordDirectCall(x, inTransferCtx)
						return false
					}
				}
				if id, ok := unparen(x.Fun).(*ast.Ident); ok && id.Name == "append" {
					for i, arg := range x.Args {
						walkExprFallback(arg, i > 0 || inTransferCtx)
					}
					return false
				}
			}
			return true
		})
	}

	handleAssign := func(lhs []ast.Expr, rhs []ast.Expr, tok token.Token, declIn ast.Node) {
		if len(rhs) == 1 {
			if call, ok := unparen(rhs[0]).(*ast.CallExpr); ok {
				if label, hasErr, matched := b.matchResourceAcquire(call); matched {
					seen[call] = true
					line := fset.Position(call.Pos()).Line
					acqLoop, loopLabels := currentLoopInfo()
					acq := resourceAcq{
						call:           call,
						label:          label,
						hasErr:         hasErr,
						line:           line,
						acqLoop:        acqLoop,
						enclosingLoops: loopLabels,
					}
					if len(lhs) == 0 {
						acq.discard = true
					} else {
						target := unparen(lhs[0])
						if id, ok := target.(*ast.Ident); ok {
							if id.Name == "_" {
								acq.discard = true
							} else if !s.localVars[id.Name] && tok != token.DEFINE {
								acq.transfer = true
							} else {
								acq.varName = id.Name
								if tok == token.DEFINE {
									acq.declIn = declIn
								}
								if hasErr && len(lhs) >= 2 {
									if errID, ok := unparen(lhs[1]).(*ast.Ident); ok && errID.Name != "_" {
										acq.errVar = errID.Name
									}
								}
							}
						} else {
							// Struct field, slice index, map index, or pointer deref: ownership transfer.
							acq.transfer = true
						}
					}
					acqs = append(acqs, acq)
					for _, arg := range call.Args {
						walkExprFallback(arg, false)
					}
					return
				}
			}
		}
		for i, r := range rhs {
			transfer := false
			if len(lhs) == len(rhs) {
				target := unparen(lhs[i])
				if id, ok := target.(*ast.Ident); !ok {
					transfer = true
				} else if id.Name != "_" && !s.localVars[id.Name] && tok != token.DEFINE {
					transfer = true
				}
			}
			walkExprFallback(r, transfer)
		}
	}

	walkBlock = func(blk *ast.BlockStmt) {
		if blk == nil {
			return
		}
		for _, st := range blk.List {
			walkStmt(st, blk, "")
		}
	}

	walkStmt = func(stmt ast.Stmt, parent ast.Node, pendingLabel string) {
		if stmt == nil {
			return
		}
		switch st := stmt.(type) {
		case *ast.BlockStmt:
			walkBlock(st)
		case *ast.AssignStmt:
			handleAssign(st.Lhs, st.Rhs, st.Tok, parent)
		case *ast.DeclStmt:
			if gd, ok := st.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
				for _, sp := range gd.Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok && len(vs.Values) > 0 {
						lhs := make([]ast.Expr, len(vs.Names))
						for i, id := range vs.Names {
							lhs[i] = id
						}
						handleAssign(lhs, vs.Values, token.DEFINE, parent)
					}
				}
			}
		case *ast.ReturnStmt:
			for _, res := range st.Results {
				walkExprFallback(res, true)
			}
		case *ast.SendStmt:
			walkExprFallback(st.Chan, false)
			walkExprFallback(st.Value, true)
		case *ast.ExprStmt:
			walkExprFallback(st.X, false)
		case *ast.DeferStmt:
			walkExprFallback(st.Call, false)
		case *ast.GoStmt:
			walkExprFallback(st.Call, false)
		case *ast.IfStmt:
			if st.Init != nil {
				walkStmt(st.Init, st, "")
			}
			walkExprFallback(st.Cond, false)
			walkBlock(st.Body)
			if st.Else != nil {
				walkStmt(st.Else, parent, "")
			}
		case *ast.ForStmt:
			if st.Init != nil {
				walkStmt(st.Init, st, "")
			}
			walkExprFallback(st.Cond, false)
			if st.Post != nil {
				walkStmt(st.Post, st, "")
			}
			loopStack = append(loopStack, loopEntry{node: st, label: pendingLabel})
			walkBlock(st.Body)
			loopStack = loopStack[:len(loopStack)-1]
		case *ast.RangeStmt:
			walkExprFallback(st.X, false)
			loopStack = append(loopStack, loopEntry{node: st, label: pendingLabel})
			walkBlock(st.Body)
			loopStack = loopStack[:len(loopStack)-1]
		case *ast.SwitchStmt:
			if st.Init != nil {
				walkStmt(st.Init, st, "")
			}
			walkExprFallback(st.Tag, false)
			walkBlock(st.Body)
		case *ast.TypeSwitchStmt:
			if st.Init != nil {
				walkStmt(st.Init, st, "")
			}
			walkStmt(st.Assign, st, "")
			walkBlock(st.Body)
		case *ast.SelectStmt:
			walkBlock(st.Body)
		case *ast.CaseClause:
			for _, e := range st.List {
				walkExprFallback(e, false)
			}
			for _, s := range st.Body {
				walkStmt(s, st, "")
			}
		case *ast.CommClause:
			if st.Comm != nil {
				walkStmt(st.Comm, st, "")
			}
			for _, s := range st.Body {
				walkStmt(s, st, "")
			}
		case *ast.LabeledStmt:
			walkStmt(st.Stmt, parent, st.Label.Name)
		}
	}

	walkBlock(s.body)
	return acqs
}

type resState int

const (
	resUnborn resState = iota
	resOpen
	resClosed
)

type flowState struct {
	state            resState
	errGuardVar      string // non-empty right after acquisition before error check completes
	aliases          map[string]bool
	deferred         bool
	inAcqLoop        bool // directly in acq.acqLoop (not a nested inner loop)
	inSwitchOrSelect bool // directly inside a switch/select (unlabeled break exits switch, not loop)
}

type leakFinding struct {
	line   int
	reason string
}

func (f flowState) clone() flowState {
	cp := flowState{
		state:            f.state,
		errGuardVar:      f.errGuardVar,
		deferred:         f.deferred,
		inAcqLoop:        f.inAcqLoop,
		inSwitchOrSelect: f.inSwitchOrSelect,
		aliases:          make(map[string]bool, len(f.aliases)),
	}
	for k, v := range f.aliases {
		cp.aliases[k] = v
	}
	return cp
}

type resourceFlowChecker struct {
	scope  *resourceFuncScope
	acq    resourceAcq
	fset   *token.FileSet
	leaks  []leakFinding
	sawKey map[string]bool
}

func (c *resourceFlowChecker) addLeak(pos token.Pos, reason string) {
	line := c.fset.Position(pos).Line
	key := fmt.Sprintf("%d:%s", line, reason)
	if c.sawKey[key] {
		return
	}
	c.sawKey[key] = true
	c.leaks = append(c.leaks, leakFinding{line: line, reason: reason})
}

func (c *resourceFlowChecker) check() []leakFinding {
	c.sawKey = map[string]bool{}
	st := flowState{
		state:   resUnborn,
		aliases: map[string]bool{},
	}
	endState, term := c.evalBlock(c.scope.body, st)
	if !term && endState.state == resOpen {
		c.addLeak(c.scope.body.Rbrace, "missing Close() before function exit")
	}
	return c.leaks
}

func (c *resourceFlowChecker) isAlias(expr ast.Expr, aliases map[string]bool) bool {
	id, ok := unparen(expr).(*ast.Ident)
	return ok && aliases[id.Name]
}

// exprContainsClose reports whether expr unconditionally invokes .Close() on
// any alias of the tracked variable (or invokes a local closure that closes it).
func (c *resourceFlowChecker) exprContainsClose(expr ast.Expr, aliases map[string]bool) bool {
	if expr == nil {
		return false
	}
	switch e := unparen(expr).(type) {
	case *ast.BinaryExpr:
		if e.Op == token.LAND || e.Op == token.LOR {
			return c.exprContainsClose(e.X, aliases)
		}
		return c.exprContainsClose(e.X, aliases) || c.exprContainsClose(e.Y, aliases)
	case *ast.UnaryExpr:
		return c.exprContainsClose(e.X, aliases)
	case *ast.CallExpr:
		if c.isDirectCloseCall(e, aliases) {
			return true
		}
		if c.exprContainsClose(e.Fun, aliases) {
			return true
		}
		for _, arg := range e.Args {
			if c.exprContainsClose(arg, aliases) {
				return true
			}
		}
		return false
	case *ast.FuncLit:
		return false
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			if c.exprContainsClose(elt, aliases) {
				return true
			}
		}
		return false
	case *ast.KeyValueExpr:
		return c.exprContainsClose(e.Key, aliases) || c.exprContainsClose(e.Value, aliases)
	case *ast.IndexExpr:
		return c.exprContainsClose(e.X, aliases) || c.exprContainsClose(e.Index, aliases)
	case *ast.SliceExpr:
		return c.exprContainsClose(e.X, aliases) || c.exprContainsClose(e.Low, aliases) || c.exprContainsClose(e.High, aliases) || c.exprContainsClose(e.Max, aliases)
	case *ast.SelectorExpr:
		return c.exprContainsClose(e.X, aliases)
	case *ast.StarExpr:
		return c.exprContainsClose(e.X, aliases)
	case *ast.TypeAssertExpr:
		return c.exprContainsClose(e.X, aliases)
	}
	return false
}

func (c *resourceFlowChecker) isDirectCloseCall(call *ast.CallExpr, aliases map[string]bool) bool {
	if call == nil {
		return false
	}
	switch fun := unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		if fun.Sel.Name == "Close" && c.isAlias(fun.X, aliases) {
			return true
		}
	case *ast.FuncLit:
		return c.nodeCallsClose(fun.Body, aliases)
	case *ast.Ident:
		for _, lit := range c.scope.localClosures[fun.Name] {
			if c.nodeCallsClose(lit.Body, aliases) {
				return true
			}
		}
	}
	return false
}

func (c *resourceFlowChecker) nodeCallsClose(node ast.Node, aliases map[string]bool) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := unparen(call.Fun).(*ast.SelectorExpr); ok && sel.Sel.Name == "Close" && c.isAlias(sel.X, aliases) {
			found = true
			return false
		}
		if id, ok := unparen(call.Fun).(*ast.Ident); ok {
			for _, lit := range c.scope.localClosures[id.Name] {
				if lit.Body != node && c.nodeCallsClose(lit.Body, aliases) {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

// exprTransfersAlias reports whether expr (in a return statement) directly
// returns an alias, a composite literal containing it, a parenthesized/pointer
// type conversion of it, or a closure that calls Close() on it. Passing an
// alias to an arbitrary call such as `return io.ReadAll(f)` does NOT transfer
// ownership and returns false.
func (c *resourceFlowChecker) exprTransfersAlias(expr ast.Expr, aliases map[string]bool) bool {
	if expr == nil {
		return false
	}
	e := unparen(expr)
	if c.isAlias(e, aliases) {
		return true
	}
	if c.exprContainsCompositeWrappingAlias(e, aliases) {
		return true
	}
	switch x := e.(type) {
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return c.exprTransfersAlias(x.X, aliases)
		}
	case *ast.FuncLit:
		return c.nodeCallsClose(x.Body, aliases)
	case *ast.Ident:
		for _, lit := range c.scope.localClosures[x.Name] {
			if c.nodeCallsClose(lit.Body, aliases) {
				return true
			}
		}
	case *ast.CallExpr:
		// Recognize explicit type conversions whose Fun is a non-ident/non-selector
		// type expression (e.g. (*os.File)(f)); ordinary calls do not transfer ownership.
		if len(x.Args) == 1 {
			switch unparen(x.Fun).(type) {
			case *ast.StarExpr, *ast.InterfaceType:
				return c.exprTransfersAlias(x.Args[0], aliases)
			}
		}
	}
	return false
}

// exprContainsCompositeWrappingAlias reports whether expr is a composite literal
// (or &CompositeLit) containing an alias as a field/element value.
func (c *resourceFlowChecker) exprContainsCompositeWrappingAlias(expr ast.Expr, aliases map[string]bool) bool {
	e := unparen(expr)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = unparen(u.X)
	}
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, elt := range lit.Elts {
		val := elt
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			val = kv.Value
		}
		if c.isAlias(val, aliases) || c.exprContainsCompositeWrappingAlias(val, aliases) {
			return true
		}
	}
	return false
}

// exprAppendsAlias reports whether expr calls append(..., alias) or
// append(..., &T{field: alias}).
func (c *resourceFlowChecker) exprAppendsAlias(expr ast.Expr, aliases map[string]bool) bool {
	if expr == nil {
		return false
	}
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := unparen(call.Fun).(*ast.Ident); ok && id.Name == "append" {
			for i := 1; i < len(call.Args); i++ {
				if c.isAlias(call.Args[i], aliases) || c.exprContainsCompositeWrappingAlias(call.Args[i], aliases) {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

type errGuardKind int

const (
	errGuardNone errGuardKind = iota
	errGuardFailAll
	errGuardFailSubset
	errGuardSuccess
)

func isNilIdent(e ast.Expr) bool {
	id, ok := unparen(e).(*ast.Ident)
	return ok && id.Name == "nil"
}

func isIdentNamed(e ast.Expr, name string) bool {
	id, ok := unparen(e).(*ast.Ident)
	return ok && id.Name == name
}

func isVarNilComparison(e ast.Expr, name string) (notNil bool, isNil bool) {
	if name == "" || e == nil {
		return false, false
	}
	bin, ok := unparen(e).(*ast.BinaryExpr)
	if !ok {
		return false, false
	}
	matched := (isIdentNamed(bin.X, name) && isNilIdent(bin.Y)) || (isIdentNamed(bin.Y, name) && isNilIdent(bin.X))
	if !matched {
		return false, false
	}
	if bin.Op == token.NEQ {
		return true, false
	}
	if bin.Op == token.EQL {
		return false, true
	}
	return false, false
}

// isErrClassifierCall matches standard error predicates whose true return
// implies errVar != nil: errors.Is(err, ...), errors.As(err, ...),
// os.IsNotExist(err), os.IsExist(err), os.IsPermission(err), os.IsTimeout(err).
func isErrClassifierCall(e ast.Expr, errVar string) bool {
	call, ok := unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) == 0 || !isIdentNamed(call.Args[0], errVar) {
		return false
	}
	sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "Is", "As", "IsNotExist", "IsExist", "IsPermission", "IsTimeout":
		return true
	}
	return false
}

func classifyErrGuard(cond ast.Expr, errVar, resVar string) errGuardKind {
	if errVar == "" || cond == nil {
		return errGuardNone
	}
	if notNil, isNil := isVarNilComparison(cond, errVar); notNil {
		return errGuardFailAll
	} else if isNil {
		return errGuardSuccess
	}
	if isErrClassifierCall(cond, errVar) {
		return errGuardFailSubset
	}
	if bin, ok := unparen(cond).(*ast.BinaryExpr); ok {
		switch bin.Op {
		case token.LAND:
			// `err != nil && ...` is a subset of failure cases.
			if notNil, _ := isVarNilComparison(bin.X, errVar); notNil {
				return errGuardFailSubset
			}
			if notNil, _ := isVarNilComparison(bin.Y, errVar); notNil {
				return errGuardFailSubset
			}
			// `err == nil && f != nil` is success.
			if _, isNil := isVarNilComparison(bin.X, errVar); isNil {
				if notNil, _ := isVarNilComparison(bin.Y, resVar); notNil {
					return errGuardSuccess
				}
			}
		case token.LOR:
			// `err != nil || f == nil` fails whenever either holds.
			if notNil, _ := isVarNilComparison(bin.X, errVar); notNil {
				if _, isNil := isVarNilComparison(bin.Y, resVar); isNil {
					return errGuardFailAll
				}
			}
		}
	}
	return errGuardNone
}

func (c *resourceFlowChecker) stmtContainsAcqCall(node ast.Node) bool {
	if node == nil {
		return false
	}
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if n == c.acq.call {
			found = true
			return false
		}
		return true
	})
	return found
}

func (c *resourceFlowChecker) evalBlock(blk *ast.BlockStmt, st flowState) (flowState, bool) {
	if blk == nil {
		return st, false
	}
	return c.evalStmts(blk.List, st, blk)
}

func (c *resourceFlowChecker) evalStmts(stmts []ast.Stmt, st flowState, scopeNode ast.Node) (flowState, bool) {
	for _, stmt := range stmts {
		var term bool
		st, term = c.evalStmt(stmt, st)
		if term {
			return st, true
		}
	}
	if scopeNode != c.scope.body && c.acq.declIn == scopeNode && st.state == resOpen {
		c.addLeak(scopeNode.End(), "missing Close() before block exit")
		st.state = resClosed
	}
	return st, false
}

func (c *resourceFlowChecker) branchTargetsAcqLoop(label string) bool {
	if label == "" {
		return false
	}
	for _, l := range c.acq.enclosingLoops {
		if l == label {
			return true
		}
	}
	return false
}

func (c *resourceFlowChecker) evalStmt(stmt ast.Stmt, st flowState) (flowState, bool) {
	if stmt == nil {
		return st, false
	}

	// Immediate post-acquisition error check:
	//   f, err := os.Open(...)
	//   if errors.Is(err, ...) { ... }
	//   if err != nil { ... }
	//   if err == nil { ... }
	if st.state == resOpen && st.errGuardVar != "" {
		if ifStmt, ok := stmt.(*ast.IfStmt); ok && ifStmt.Init == nil {
			kind := classifyErrGuard(ifStmt.Cond, st.errGuardVar, c.acq.varName)
			if kind != errGuardNone {
				nextGuardVar := ""
				if kind == errGuardFailSubset {
					nextGuardVar = st.errGuardVar
				}
				switch kind {
				case errGuardFailAll, errGuardFailSubset:
					_, bodyTerm := c.evalBlock(ifStmt.Body, flowState{state: resClosed, aliases: map[string]bool{}})
					if ifStmt.Else != nil {
						elseSt := st.clone()
						elseSt.errGuardVar = nextGuardVar
						elseState, elseTerm := c.evalStmt(ifStmt.Else, elseSt)
						if bodyTerm && elseTerm {
							return flowState{state: resClosed, aliases: map[string]bool{}}, true
						}
						if bodyTerm {
							return elseState, false
						}
						if elseTerm {
							return flowState{state: resClosed, aliases: map[string]bool{}}, false
						}
						return elseState, false
					}
					st.errGuardVar = nextGuardVar
					return st, false

				case errGuardSuccess:
					bodySt := st.clone()
					bodySt.errGuardVar = ""
					bodyState, bodyTerm := c.evalBlock(ifStmt.Body, bodySt)
					if ifStmt.Else != nil {
						_, elseTerm := c.evalStmt(ifStmt.Else, flowState{state: resClosed, aliases: map[string]bool{}})
						if bodyTerm && elseTerm {
							return flowState{state: resClosed, aliases: map[string]bool{}}, true
						}
						if bodyTerm {
							return flowState{state: resClosed, aliases: map[string]bool{}}, false
						}
						return bodyState, false
					}
					if bodyTerm {
						return flowState{state: resClosed, aliases: map[string]bool{}}, false
					}
					return bodyState, false
				}
			}
		}
		st.errGuardVar = ""
	}

	switch s := stmt.(type) {
	case *ast.BlockStmt:
		return c.evalBlock(s, st)

	case *ast.AssignStmt:
		return c.evalAssign(s, st), false

	case *ast.DeclStmt:
		if gd, ok := s.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
			for _, sp := range gd.Specs {
				if vs, ok := sp.(*ast.ValueSpec); ok {
					st = c.evalValueSpec(vs, st)
				}
			}
		}
		return st, false

	case *ast.DeferStmt:
		if st.state == resOpen {
			if c.isDirectCloseCall(s.Call, st.aliases) || c.exprContainsClose(s.Call, st.aliases) {
				st.state = resClosed
				st.deferred = true
			}
		}
		return st, false

	case *ast.GoStmt:
		if st.state == resOpen {
			if lit, ok := unparen(s.Call.Fun).(*ast.FuncLit); ok && c.nodeCallsClose(lit.Body, st.aliases) {
				st.state = resClosed
			}
		}
		return st, false

	case *ast.ExprStmt:
		if st.state == resOpen {
			if c.exprContainsClose(s.X, st.aliases) || c.exprAppendsAlias(s.X, st.aliases) {
				st.state = resClosed
			}
		}
		return st, false

	case *ast.SendStmt:
		if st.state == resOpen {
			if c.isAlias(s.Value, st.aliases) || c.exprContainsCompositeWrappingAlias(s.Value, st.aliases) || c.exprContainsClose(s.Value, st.aliases) {
				st.state = resClosed
			}
		}
		return st, false

	case *ast.ReturnStmt:
		if st.state == resOpen {
			closedOrTransferred := false
			if len(s.Results) == 0 {
				for alias := range st.aliases {
					if c.scope.namedReturns[alias] {
						closedOrTransferred = true
						break
					}
				}
			} else {
				for _, res := range s.Results {
					if c.exprContainsClose(res, st.aliases) || c.exprTransfersAlias(res, st.aliases) {
						closedOrTransferred = true
						break
					}
				}
			}
			if !closedOrTransferred {
				c.addLeak(s.Pos(), "early return without Close()")
			}
		}
		return flowState{state: resClosed, aliases: map[string]bool{}}, true

	case *ast.BranchStmt:
		label := ""
		if s.Label != nil {
			label = s.Label.Name
		}
		switch s.Tok {
		case token.CONTINUE:
			if st.state == resOpen && (st.inAcqLoop && label == "" || c.branchTargetsAcqLoop(label)) {
				c.addLeak(s.Pos(), "continue in loop without Close()")
			}
			return st, true
		case token.BREAK:
			targetsAcqLoop := (st.inAcqLoop && !st.inSwitchOrSelect && label == "") || c.branchTargetsAcqLoop(label)
			if st.state == resOpen && targetsAcqLoop && c.acq.declIn != nil {
				c.addLeak(s.Pos(), "break in loop without Close()")
			}
			return st, true
		case token.GOTO:
			return st, true
		case token.FALLTHROUGH:
			return st, false
		}
		return st, false

	case *ast.IfStmt:
		if s.Init != nil && c.stmtContainsAcqCall(s.Init) {
			initState, _ := c.evalStmt(s.Init, st)
			kind := classifyErrGuard(s.Cond, initState.errGuardVar, c.acq.varName)
			initState.errGuardVar = ""
			scopedToIf := c.acq.declIn == s
			switch kind {
			case errGuardFailAll, errGuardFailSubset:
				_, bodyTerm := c.evalBlock(s.Body, flowState{state: resClosed, aliases: map[string]bool{}})
				if s.Else != nil {
					elseState, elseTerm := c.evalStmt(s.Else, initState.clone())
					if scopedToIf {
						if !elseTerm && elseState.state == resOpen {
							c.addLeak(s.Else.End(), "missing Close() before if-else exit")
						}
						return flowState{state: resClosed, aliases: map[string]bool{}}, bodyTerm && elseTerm
					}
					if bodyTerm && elseTerm {
						return flowState{state: resClosed, aliases: map[string]bool{}}, true
					}
					if bodyTerm {
						return elseState, false
					}
					if elseTerm {
						return flowState{state: resClosed, aliases: map[string]bool{}}, false
					}
					return elseState, false
				}
				if scopedToIf {
					c.addLeak(s.End(), "missing Close() on err == nil path of if-init")
					return flowState{state: resClosed, aliases: map[string]bool{}}, false
				}
				// Assigned with `=` to an outer variable: handle remains open after `if err != nil { return }`.
				if kind == errGuardFailSubset {
					initState.errGuardVar = c.acq.errVar
				}
				return initState, false

			case errGuardSuccess:
				bodyState, bodyTerm := c.evalBlock(s.Body, initState.clone())
				if scopedToIf && !bodyTerm && bodyState.state == resOpen {
					c.addLeak(s.Body.Rbrace, "missing Close() before if-init block exit")
				}
				elseTerm := false
				if s.Else != nil {
					_, elseTerm = c.evalStmt(s.Else, flowState{state: resClosed, aliases: map[string]bool{}})
				}
				if scopedToIf {
					return flowState{state: resClosed, aliases: map[string]bool{}}, bodyTerm && elseTerm
				}
				if bodyTerm {
					return flowState{state: resClosed, aliases: map[string]bool{}}, bodyTerm && elseTerm
				}
				return bodyState, false

			default:
				bodyState, bodyTerm := c.evalBlock(s.Body, initState.clone())
				if scopedToIf && !bodyTerm && bodyState.state == resOpen {
					c.addLeak(s.Body.Rbrace, "missing Close() before if-init block exit")
				}
				if s.Else != nil {
					elseState, elseTerm := c.evalStmt(s.Else, initState.clone())
					if scopedToIf && !elseTerm && elseState.state == resOpen {
						c.addLeak(s.Else.End(), "missing Close() before if-init else exit")
					}
					if scopedToIf {
						return flowState{state: resClosed, aliases: map[string]bool{}}, bodyTerm && elseTerm
					}
					return mergeBranches(bodyState, bodyTerm, elseState, elseTerm)
				}
				if scopedToIf {
					return flowState{state: resClosed, aliases: map[string]bool{}}, false
				}
				return mergeBranches(bodyState, bodyTerm, initState.clone(), false)
			}
		}

		if s.Init != nil {
			st, _ = c.evalStmt(s.Init, st)
		}
		if st.state == resOpen && c.exprContainsClose(s.Cond, st.aliases) {
			st.state = resClosed
		}
		if st.state == resOpen {
			_, isNil := isVarNilComparison(s.Cond, c.acq.varName)
			if isNil {
				_, bodyTerm := c.evalBlock(s.Body, flowState{state: resClosed, aliases: map[string]bool{}})
				if s.Else != nil {
					elseState, elseTerm := c.evalStmt(s.Else, st.clone())
					if bodyTerm && elseTerm {
						return flowState{state: resClosed, aliases: map[string]bool{}}, true
					}
					return elseState, false
				}
				return st, false
			}
		}

		bodyState, bodyTerm := c.evalBlock(s.Body, st.clone())
		var elseState flowState
		var elseTerm bool
		if s.Else != nil {
			elseState, elseTerm = c.evalStmt(s.Else, st.clone())
		} else {
			elseState = st.clone()
			elseTerm = false
		}
		return mergeBranches(bodyState, bodyTerm, elseState, elseTerm)

	case *ast.SwitchStmt:
		if s.Init != nil {
			st, _ = c.evalStmt(s.Init, st)
		}
		if st.state == resOpen && c.exprContainsClose(s.Tag, st.aliases) {
			st.state = resClosed
		}
		return c.evalSwitchBody(s.Body, st)

	case *ast.TypeSwitchStmt:
		if s.Init != nil {
			st, _ = c.evalStmt(s.Init, st)
		}
		if s.Assign != nil {
			st, _ = c.evalStmt(s.Assign, st)
		}
		return c.evalSwitchBody(s.Body, st)

	case *ast.SelectStmt:
		return c.evalSelectBody(s.Body, st)

	case *ast.ForStmt:
		if s.Init != nil {
			st, _ = c.evalStmt(s.Init, st)
		}
		return c.evalLoop(s, s.Body, st)

	case *ast.RangeStmt:
		return c.evalLoop(s, s.Body, st)

	case *ast.LabeledStmt:
		return c.evalStmt(s.Stmt, st)
	}

	return st, false
}

func (c *resourceFlowChecker) evalAssign(s *ast.AssignStmt, st flowState) flowState {
	if c.stmtContainsAcqCall(s) {
		st.state = resOpen
		st.errGuardVar = c.acq.errVar
		st.aliases = map[string]bool{c.acq.varName: true}
		return st
	}
	if st.state != resOpen {
		return st
	}
	for _, rhs := range s.Rhs {
		if c.exprContainsClose(rhs, st.aliases) || c.exprAppendsAlias(rhs, st.aliases) {
			st.state = resClosed
			return st
		}
	}
	if len(s.Lhs) == len(s.Rhs) {
		for i := range s.Lhs {
			rhsTransfers := c.isAlias(s.Rhs[i], st.aliases) || c.exprContainsCompositeWrappingAlias(s.Rhs[i], st.aliases)
			if rhsTransfers {
				target := unparen(s.Lhs[i])
				if id, ok := target.(*ast.Ident); ok {
					if id.Name != "_" {
						if !c.scope.localVars[id.Name] && s.Tok != token.DEFINE {
							st.state = resClosed
							return st
						}
						st.aliases[id.Name] = true
					}
				} else {
					st.state = resClosed
					return st
				}
			} else if id, ok := unparen(s.Lhs[i]).(*ast.Ident); ok && st.aliases[id.Name] {
				if id.Name == c.acq.varName && len(st.aliases) == 1 {
					c.addLeak(s.Pos(), "reassigned without Close()")
					st.state = resClosed
					return st
				}
				delete(st.aliases, id.Name)
			}
		}
	} else {
		// Multi-return call assignment (e.g. `f, err = os.Open(...)`): check if
		// an open tracked variable is overwritten without Close().
		for _, lhs := range s.Lhs {
			if id, ok := unparen(lhs).(*ast.Ident); ok && st.aliases[id.Name] {
				if id.Name == c.acq.varName && len(st.aliases) == 1 {
					c.addLeak(s.Pos(), "reassigned without Close()")
					st.state = resClosed
					return st
				}
				delete(st.aliases, id.Name)
			}
		}
	}
	return st
}

func (c *resourceFlowChecker) evalValueSpec(vs *ast.ValueSpec, st flowState) flowState {
	if c.stmtContainsAcqCall(vs) {
		st.state = resOpen
		st.errGuardVar = c.acq.errVar
		st.aliases = map[string]bool{c.acq.varName: true}
		return st
	}
	if st.state != resOpen {
		return st
	}
	for _, val := range vs.Values {
		if c.exprContainsClose(val, st.aliases) || c.exprAppendsAlias(val, st.aliases) {
			st.state = resClosed
			return st
		}
	}
	if len(vs.Names) == len(vs.Values) {
		for i := range vs.Names {
			if (c.isAlias(vs.Values[i], st.aliases) || c.exprContainsCompositeWrappingAlias(vs.Values[i], st.aliases)) && vs.Names[i].Name != "_" {
				st.aliases[vs.Names[i].Name] = true
			}
		}
	}
	return st
}

func (c *resourceFlowChecker) evalSwitchBody(body *ast.BlockStmt, st flowState) (flowState, bool) {
	if body == nil {
		return st, false
	}
	hasDefault := false
	allTerm := true
	anyOpen := false
	merged := st.clone()
	merged.state = resClosed

	for _, raw := range body.List {
		cc, ok := raw.(*ast.CaseClause)
		if !ok {
			continue
		}
		if len(cc.List) == 0 {
			hasDefault = true
		}
		caseSt := st.clone()
		caseSt.inSwitchOrSelect = true
		cs, term := c.evalStmts(cc.Body, caseSt, cc)
		if !term {
			allTerm = false
			if cs.state == resOpen {
				anyOpen = true
				merged = cs
			} else if cs.state == resUnborn && merged.state != resOpen {
				merged = cs
			}
		}
	}
	if !hasDefault {
		allTerm = false
		if st.state == resOpen {
			anyOpen = true
			merged = st.clone()
		} else if st.state == resUnborn && merged.state != resOpen {
			merged = st.clone()
		}
	}
	if allTerm {
		return flowState{state: resClosed, aliases: map[string]bool{}}, true
	}
	if anyOpen {
		merged.state = resOpen
	}
	merged.inSwitchOrSelect = st.inSwitchOrSelect
	return merged, false
}

func (c *resourceFlowChecker) evalSelectBody(body *ast.BlockStmt, st flowState) (flowState, bool) {
	if body == nil {
		return st, false
	}
	allTerm := true
	anyOpen := false
	merged := st.clone()
	merged.state = resClosed

	for _, raw := range body.List {
		cc, ok := raw.(*ast.CommClause)
		if !ok {
			continue
		}
		cs := st.clone()
		cs.inSwitchOrSelect = true
		if cc.Comm != nil {
			cs, _ = c.evalStmt(cc.Comm, cs)
		}
		cs, term := c.evalStmts(cc.Body, cs, cc)
		if !term {
			allTerm = false
			if cs.state == resOpen {
				anyOpen = true
				merged = cs
			} else if cs.state == resUnborn && merged.state != resOpen {
				merged = cs
			}
		}
	}
	if allTerm {
		return flowState{state: resClosed, aliases: map[string]bool{}}, true
	}
	if anyOpen {
		merged.state = resOpen
	}
	merged.inSwitchOrSelect = st.inSwitchOrSelect
	return merged, false
}

func (c *resourceFlowChecker) evalLoop(loopNode ast.Node, body *ast.BlockStmt, st flowState) (flowState, bool) {
	if loopNode == c.acq.acqLoop {
		loopSt := st.clone()
		loopSt.inAcqLoop = true
		loopSt.inSwitchOrSelect = false
		endSt, term := c.evalBlock(body, loopSt)
		if !term && endSt.state == resOpen {
			c.addLeak(body.Rbrace, "missing Close() before loop iteration end")
		}
		if c.acq.declIn == nil && c.loopHasBreak(body) {
			after := st.clone()
			after.state = resOpen
			after.aliases = map[string]bool{c.acq.varName: true}
			return after, false
		}
		return flowState{state: resClosed, aliases: map[string]bool{}}, false
	}
	// Either an outer loop containing acqLoop, or an inner loop inside acqLoop.
	innerSt := st.clone()
	innerSt.inAcqLoop = false
	innerSt.inSwitchOrSelect = false
	_, _ = c.evalBlock(body, innerSt)
	return st, false
}

func (c *resourceFlowChecker) loopHasBreak(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if br, ok := n.(*ast.BranchStmt); ok && br.Tok == token.BREAK {
			found = true
			return false
		}
		return true
	})
	return found
}

func mergeBranches(a flowState, aTerm bool, b flowState, bTerm bool) (flowState, bool) {
	if aTerm && bTerm {
		return flowState{state: resClosed, aliases: map[string]bool{}}, true
	}
	if aTerm {
		return b, false
	}
	if bTerm {
		return a, false
	}
	if a.state == resOpen {
		return a, false
	}
	if b.state == resOpen {
		return b, false
	}
	if a.state == resUnborn {
		return a, false
	}
	return b, false
}

func resourceCloseDiagnostics(rel string, file *ast.File, fset *token.FileSet) []string {
	rel = filepath.ToSlash(rel)
	if strings.HasSuffix(rel, "_test.go") {
		return nil
	}
	markers, orderedMarkers, diags := parseResourceAllowMarkers(rel, file, fset)
	bindings := collectResourceImports(rel, file)
	if bindings.osAlias == "" && !bindings.osDot && bindings.wsalarmAlias == "" && !bindings.wsalarmDot && !bindings.inWSAlarmPkg {
		for _, m := range orderedMarkers {
			diags = append(diags, fmt.Sprintf("%s:%d: unused // %s marker (no flagged resource acquisition on this or the next line); remove it", rel, m.line, resourceCloseAllowMarker))
		}
		return diags
	}

	useMarker := func(acqLine int) bool {
		if m := markers[acqLine]; m != nil {
			m.used = true
			return true
		}
		if m := markers[acqLine-1]; m != nil {
			m.used = true
			return true
		}
		return false
	}

	for _, scope := range collectFuncScopes(file) {
		acqs := scope.findAcquisitions(bindings, fset)
		for _, acq := range acqs {
			if acq.transfer {
				continue
			}
			if acq.discard {
				if useMarker(acq.line) {
					continue
				}
				diags = append(diags, fmt.Sprintf("%s:%d: %s in %s discards acquired handle without Close(); bind and close it or mark a verified ownership transfer with // %s <reason>", rel, acq.line, acq.label, scope.name, resourceCloseAllowMarker))
				continue
			}
			checker := &resourceFlowChecker{
				scope: scope,
				acq:   acq,
				fset:  fset,
			}
			leaks := checker.check()
			if len(leaks) == 0 {
				continue
			}
			if useMarker(acq.line) {
				continue
			}
			for _, lk := range leaks {
				diags = append(diags, fmt.Sprintf("%s:%d: %s (%s) in %s: %s (at line %d); add defer %s.Close(), close before returning, or mark a verified ownership transfer with // %s <reason>", rel, acq.line, acq.label, acq.varName, scope.name, lk.reason, lk.line, acq.varName, resourceCloseAllowMarker))
			}
		}
	}

	for _, m := range orderedMarkers {
		if !m.used {
			diags = append(diags, fmt.Sprintf("%s:%d: unused // %s marker (no flagged resource acquisition on this or the next line); remove it", rel, m.line, resourceCloseAllowMarker))
		}
	}
	return diags
}

// TestResourceCloseGuard scans every non-test Go file in the module independent
// of cwd, OS, and build tags and verifies that acquired *os.File and
// *wsalarm.Watcher handles are either transferred out of the function or closed
// on all cleanup and error paths.
func TestResourceCloseGuard(t *testing.T) {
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
		file, err := parser.ParseFile(fset, rel, data, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		files++
		diags = append(diags, resourceCloseDiagnostics(rel, file, fset)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(diags)
	for _, diag := range diags {
		t.Error(diag)
	}
	t.Logf("scanned %d non-test Go files", files)
}

func TestResourceCloseGuardFixtures(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		src  string
		want []string
	}{
		// --- Negative cases: leaks and invalid markers must be caught ---
		{
			name: "missing Close on os.Open",
			src: `package p
import "os"
func read(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	_ = f.Name()
	return nil
}
`,
			want: []string{"fixture.go:4: os.Open (f) in read: early return without Close() (at line 9)"},
		},
		{
			name: "missing Close on os.Create",
			src: `package p
import "os"
func makeFile(p string) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte("hi"))
	return err
}
`,
			want: []string{"fixture.go:4: os.Create (f) in makeFile: early return without Close() (at line 9)"},
		},
		{
			name: "missing Close on os.OpenFile",
			src: `package p
import "os"
func touch(p string) {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = f.Sync()
}
`,
			want: []string{"fixture.go:4: os.OpenFile (f) in touch: missing Close() before function exit"},
		},
		{
			name: "missing Close on os.CreateTemp",
			src: `package p
import "os"
func stage(dir string) (string, error) {
	f, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		return "", err
	}
	return f.Name(), nil
}
`,
			want: []string{"fixture.go:4: os.CreateTemp (f) in stage: early return without Close() (at line 8)"},
		},
		{
			name: "early error return leaks before explicit Close",
			src: `package p
import "os"
func writeAll(p string, b []byte) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	return f.Close()
}
`,
			want: []string{"fixture.go:4: os.Create (f) in writeAll: early return without Close() (at line 9)"},
		},
		{
			name: "early error return before defer Close leaks",
			src: `package p
import (
	"errors"
	"os"
)
func openAndCheck(p string, bad bool) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	if bad {
		return errors.New("bad")
	}
	defer f.Close()
	return nil
}
`,
			want: []string{"fixture.go:7: os.Open (f) in openAndCheck: early return without Close() (at line 12)"},
		},
		{
			name: "passing file to helper in return does not transfer ownership",
			src: `package p
import (
	"io"
	"os"
)
func readAll(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}
`,
			want: []string{"fixture.go:7: os.Open (f) in readAll: early return without Close() (at line 11)"},
		},
		{
			name: "discarded handle from os.Open",
			src: `package p
import "os"
func probe(p string) error {
	_, err := os.Open(p)
	return err
}
`,
			want: []string{"fixture.go:4: os.Open in probe discards acquired handle without Close()"},
		},
		{
			name: "missing Close on wsalarm.NewWatcher",
			src: `package p
import "github.com/kang-sw/devenv/internal/wsalarm"
func watch(o wsalarm.WatcherOptions) {
	w := wsalarm.NewWatcher(o)
	w.OnLeadBusy("id")
}
`,
			want: []string{"fixture.go:4: wsalarm.NewWatcher (w) in watch: missing Close() before function exit"},
		},
		{
			name: "aliased os and wsalarm imports caught",
			src: `package p
import (
	myos "os"
	al "github.com/kang-sw/devenv/internal/wsalarm"
)
func both(p string, o al.WatcherOptions) {
	f, err := myos.Open(p)
	if err == nil {
		_ = f.Name()
	}
	w := al.NewWatcher(o)
	w.OnLeadBusy("id")
}
`,
			want: []string{
				"fixture.go:7: os.Open (f) in both: missing Close() before function exit",
				"fixture.go:11: wsalarm.NewWatcher (w) in both: missing Close() before function exit",
			},
		},
		{
			name: "dot import caught",
			src: `package p
import . "os"
func read(p string) error {
	f, err := Open(p)
	if err != nil {
		return err
	}
	_ = f.Name()
	return nil
}
`,
			want: []string{"fixture.go:4: os.Open (f) in read: early return without Close() (at line 9)"},
		},
		{
			name: "leak inside closure FuncLit caught",
			src: `package p
import "os"
func makeRunner(p string) func() error {
	return func() error {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_ = f.Name()
		return nil
	}
}
`,
			want: []string{"fixture.go:5: os.Open (f) in makeRunner func literal: early return without Close() (at line 10)"},
		},
		{
			name: "loop continue without Close leaks",
			src: `package p
import "os"
func scan(paths []string) {
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		if f.Name() == "" {
			continue
		}
		_ = f.Close()
	}
}
`,
			want: []string{"fixture.go:5: os.Open (f) in scan: continue in loop without Close() (at line 10)"},
		},
		{
			name: "unused exemption comment without any acquisition",
			src: `package p
// resource-close:allow stale exemption
func noop() {}
`,
			want: []string{"fixture.go:2: unused // resource-close:allow marker"},
		},
		{
			name: "unused exemption comment on already closed acquisition",
			src: `package p
import "os"
func clean(p string) error {
	// resource-close:allow redundant marker
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return nil
}
`,
			want: []string{"fixture.go:4: unused // resource-close:allow marker"},
		},
		{
			name: "reasonless exemption comment fails closed",
			src: `package p
import "os"
func leak(p string) error {
	// resource-close:allow
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	_ = f.Name()
	return nil
}
`,
			want: []string{
				"fixture.go:4: // resource-close:allow marker needs a non-empty reason",
				"fixture.go:5: os.Open (f) in leak: early return without Close() (at line 10)",
			},
		},
		{
			name: "marker two lines away does not apply",
			src: `package p
import "os"
func leak(p string) error {
	// resource-close:allow too far away

	f, err := os.Open(p)
	if err != nil {
		return err
	}
	return nil
}
`,
			want: []string{
				"fixture.go:6: os.Open (f) in leak: early return without Close() (at line 10)",
				"fixture.go:4: unused // resource-close:allow marker",
			},
		},

		// --- Positive cases: valid cleanup, transfers, and markers allowed ---
		{
			name: "defer f.Close allowed",
			src: `package p
import (
	"errors"
	"os"
)
func read(p string) error {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Stat(); err != nil {
		return err
	}
	return nil
}
`,
		},
		{
			name: "defer closure calling f.Close allowed",
			src: `package p
import (
	"errors"
	"os"
)
func read(p string) (err error) {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	_, err = f.Stat()
	return err
}
`,
		},
		{
			name: "errors.Join with f.Close and no intervening early return allowed",
			src: `package p
import (
	"errors"
	"os"
)
func writeAll(p string, b []byte) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(b)
	return errors.Join(writeErr, f.Close())
}
`,
		},
		{
			name: "explicit close on every early error return allowed",
			src: `package p
import "os"
func writeAll(p string, b []byte) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	closeErr := f.Close()
	return closeErr
}
`,
		},
		{
			name: "ownership transfer via return variable and direct return",
			src: `package p
import (
	"io"
	"os"
	"github.com/kang-sw/devenv/internal/wsalarm"
)
func openDirect(p string) (*os.File, error) { return os.Open(p) }
func openChecked(p string) (io.ReadCloser, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	if _, err := f.Stat(); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
type box struct{ f *os.File }
func openWrapped(p string) (*box, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return &box{f: f}, nil
}
func newAlarm(o wsalarm.WatcherOptions) *wsalarm.Watcher {
	return wsalarm.NewWatcher(o)
}
`,
		},
		{
			name: "struct field, cmd.Stdout, and slice append assignments allowed",
			src: `package p
import (
	"os"
	"os/exec"
	"github.com/kang-sw/devenv/internal/wsalarm"
)
type holder struct {
	file    *os.File
	watcher *wsalarm.Watcher
	files   []*os.File
}
func attach(h *holder, cmd *exec.Cmd, p string, o wsalarm.WatcherOptions) error {
	f1, err := os.Create(p)
	if err != nil {
		return err
	}
	cmd.Stdout = f1

	f2, err := os.Open(p)
	if err != nil {
		return err
	}
	h.file = f2

	f3, err := os.Open(p)
	if err != nil {
		return err
	}
	h.files = append(h.files, f3)

	w := wsalarm.NewWatcher(o)
	h.watcher = w
	return nil
}
`,
		},
		{
			name: "valid resource-close:allow marker on preceding and same line",
			src: `package p
import "os"
func takeOwnership(f *os.File) error { return f.Close() }
func caller(p string) error {
	// resource-close:allow takeOwnership closes f1
	f1, err := os.Open(p)
	if err != nil {
		return err
	}
	if err := takeOwnership(f1); err != nil {
		return err
	}
	f2, err := os.Open(p) // resource-close:allow takeOwnership closes f2
	if err != nil {
		return err
	}
	return takeOwnership(f2)
}
`,
		},
		{
			name: "inner loop continue and break do not falsely flag outer loop file",
			src: `package p
import "os"
func walkDirs(dirs []string) {
	for _, d := range dirs {
		f, err := os.Open(d)
		if err != nil {
			continue
		}
		for {
			ents, err := f.ReadDir(16)
			for _, e := range ents {
				if e.Name() == ".git" {
					continue
				}
			}
			if err != nil || len(ents) == 0 {
				break
			}
		}
		_ = f.Close()
	}
}
`,
		},
		{
			name: "test files are ignored",
			rel:  "internal/fixture/foo_test.go",
			src: `package fixture
import "os"
func helper(p string) {
	f, _ := os.Open(p)
	_ = f
}
`,
		},
		{
			name: "non-os Open and non-wsalarm NewWatcher allowed",
			src: `package p
type store struct{}
func (store) Open(string) (*store, error) { return nil, nil }
type alarm struct{}
func (alarm) NewWatcher() *alarm { return nil }
func run(s store, a alarm) {
	x, _ := s.Open("a")
	y := a.NewWatcher()
	_, _ = x, y
}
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
			file, err := parser.ParseFile(fset, rel, tc.src, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			got := resourceCloseDiagnostics(rel, file, fset)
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
