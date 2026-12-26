package main

// Self-spawn guard: production Go may create ws-mcp only through classified
// roles. AST based; comments/raw text are never matched; unlisted spawns fail.

import (
	"fmt"
	"go/ast"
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

const selfSpawnModule = "github.com/kang-sw/devenv"

var carrierTypeFields = map[string]map[string]bool{
	"EnsureOptions":         {"Executable": true},
	"ExecutableIdentity":    {"Path": true},
	"ServeOptions":          {"Executable": true},
	"HostedOptions":         {"LockBinary": true},
	"SyncOptions":           {"BridgeExe": true},
	"SyncPlan":              {"BridgeExe": true},
	"lockControllerOptions": {"Executable": true},
	"lockRuntime":           {"Executable": true},
	"LaunchOptions":         {"Executable": true},
	"DaemonOptions":         {"Executable": true},
}

var carrierFieldTypes = map[string]map[string]string{
	"Hosted": {"opts": "HostedOptions"},
}

type guardFile struct {
	rel, dir string
	af       *ast.File
	imports  map[string]string
}
type guardFunc struct {
	f    *guardFile
	decl *ast.FuncDecl
	name string
}
type guardModel struct {
	files      map[string]*guardFile
	funcs      []*guardFunc
	byPkg      map[string][]*guardFunc
	retSelf    map[*guardFunc]bool
	sinkParams map[*guardFunc]map[int]bool
	info       map[*guardFunc]*guardFuncInfo
}
type guardBinding struct {
	name, typeName string
}
type guardAssign struct {
	targets []*guardBinding
	rhs     []ast.Expr
}
type guardFuncInfo struct {
	fn      *guardFunc
	uses    map[*ast.Ident]*guardBinding
	assigns []guardAssign
	params  map[string]*guardBinding
}
type guardScope struct {
	parent *guardScope
	vars   map[string]*guardBinding
}
type spawnHit struct {
	File, Func, Sink string
	Node             ast.Node
}

func parseGuard(files map[string]string) (*guardModel, error) {
	m := &guardModel{files: map[string]*guardFile{}, byPkg: map[string][]*guardFunc{}, retSelf: map[*guardFunc]bool{}, sinkParams: map[*guardFunc]map[int]bool{}, info: map[*guardFunc]*guardFuncInfo{}}
	var rels []string
	norm := map[string]string{}
	for k, v := range files {
		k = strings.TrimPrefix(path.Clean(strings.ReplaceAll(k, "\\", "/")), "./")
		norm[k] = v
		rels = append(rels, k)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		af, err := parser.ParseFile(token.NewFileSet(), rel, norm[rel], parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		gf := &guardFile{rel: rel, dir: path.Dir(rel), af: af, imports: map[string]string{}}
		for _, imp := range af.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			alias := path.Base(p)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			if alias != "_" && alias != "." {
				gf.imports[alias] = p
			}
		}
		m.files[rel] = gf
		for _, d := range af.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				fn := &guardFunc{gf, fd, fd.Name.Name}
				m.funcs = append(m.funcs, fn)
				key := gf.dir + "|" + fn.name
				m.byPkg[key] = append(m.byPkg[key], fn)
			}
		}
	}
	return m, nil
}
func (m *guardModel) fn(rel, name string) *guardFunc {
	for _, fn := range m.funcs {
		if fn.f.rel == rel && fn.name == name {
			return fn
		}
	}
	return nil
}
func exprText(e ast.Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprText(x.X) + "." + x.Sel.Name
	case *ast.IndexExpr:
		return exprText(x.X) + "[" + exprText(x.Index) + "]"
	case *ast.SliceExpr:
		return exprText(x.X) + "[" + exprText(x.Low) + ":" + exprText(x.High) + "]"
	case *ast.CallExpr:
		var a []string
		for _, e := range x.Args {
			a = append(a, exprText(e))
		}
		s := exprText(x.Fun) + "(" + strings.Join(a, ", ") + ")"
		if x.Ellipsis != token.NoPos {
			s += "..."
		}
		return s
	case *ast.BasicLit:
		return x.Value
	case *ast.UnaryExpr:
		return x.Op.String() + exprText(x.X)
	case *ast.BinaryExpr:
		return exprText(x.X) + x.Op.String() + exprText(x.Y)
	case *ast.ParenExpr:
		return exprText(x.X)
	case *ast.StarExpr:
		return "*" + exprText(x.X)
	case *ast.CompositeLit:
		if x.Type != nil {
			return exprText(x.Type) + "{}"
		}
	}
	return ""
}
func unquoteString(e ast.Expr) (string, bool) {
	b, ok := e.(*ast.BasicLit)
	if !ok || b.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return s, err == nil
}
func strIs(e ast.Expr, want string) bool   { s, ok := unquoteString(e); return ok && s == want }
func identIs(e ast.Expr, want string) bool { id, ok := e.(*ast.Ident); return ok && id.Name == want }
func isSelfLiteral(e ast.Expr) bool {
	s, ok := unquoteString(e)
	if !ok {
		return false
	}
	b := path.Base(strings.ReplaceAll(s, "\\", "/"))
	return b == "ws-mcp" || b == "ws-mcp.exe"
}
func pkgCall(f *guardFile, c *ast.CallExpr, imp, name string) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && f.imports[id.Name] == imp && sel.Sel.Name == name
}
func anyNode(n ast.Node, pred func(ast.Node) bool) bool {
	found := false
	ast.Inspect(n, func(c ast.Node) bool {
		if c == nil || found {
			return !found
		}
		if pred(c) {
			found = true
			return false
		}
		return true
	})
	return found
}
func hasStr(n ast.Node, w string) bool {
	return anyNode(n, func(c ast.Node) bool { b, ok := c.(*ast.BasicLit); return ok && b.Kind == token.STRING && strIs(b, w) })
}
func hasPart(n ast.Node, p string) bool {
	return anyNode(n, func(c ast.Node) bool {
		b, ok := c.(*ast.BasicLit)
		if !ok || b.Kind != token.STRING {
			return false
		}
		s, e := strconv.Unquote(b.Value)
		return e == nil && strings.Contains(s, p)
	})
}
func hasCallName(n ast.Node, w string) bool {
	return anyNode(n, func(c ast.Node) bool { call, ok := c.(*ast.CallExpr); return ok && identIs(call.Fun, w) })
}
func hasCallPath(n ast.Node, w string) bool {
	return anyNode(n, func(c ast.Node) bool { call, ok := c.(*ast.CallExpr); return ok && exprText(call.Fun) == w })
}
func hasPkgCall(n ast.Node, f *guardFile, imp, w string) bool {
	return anyNode(n, func(c ast.Node) bool { call, ok := c.(*ast.CallExpr); return ok && pkgCall(f, call, imp, w) })
}
func hasIdent(n ast.Node, w string) bool {
	return anyNode(n, func(c ast.Node) bool { id, ok := c.(*ast.Ident); return ok && id.Name == w })
}
func assignRHS(fn *guardFunc, name string) ast.Expr {
	var out ast.Expr
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		if out != nil {
			return false
		}
		var lhs, rhs []ast.Expr
		switch s := n.(type) {
		case *ast.AssignStmt:
			lhs, rhs = s.Lhs, s.Rhs
		case *ast.ValueSpec:
			for _, nm := range s.Names {
				lhs = append(lhs, nm)
			}
			rhs = s.Values
		default:
			return true
		}
		if len(rhs) == 1 {
			for _, l := range lhs {
				if identIs(l, name) {
					out = rhs[0]
					return false
				}
			}
		}
		return true
	})
	return out
}
func fields(lit *ast.CompositeLit) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if k, ok := kv.Key.(*ast.Ident); ok {
				out[k.Name] = kv.Value
			}
		}
	}
	return out
}
func findComposite(n ast.Node, f *guardFile, imp, typ string) *ast.CompositeLit {
	var out *ast.CompositeLit
	ast.Inspect(n, func(c ast.Node) bool {
		if out != nil {
			return false
		}
		cl, ok := c.(*ast.CompositeLit)
		if !ok || cl.Type == nil {
			return true
		}
		if sel, ok := cl.Type.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && f.imports[id.Name] == imp && sel.Sel.Name == typ {
				out = cl
			}
		} else if id, ok := cl.Type.(*ast.Ident); ok && imp == "" && id.Name == typ {
			out = cl
		}
		return out == nil
	})
	return out
}
func execCalls(f *guardFile, fn *guardFunc) []*ast.CallExpr {
	var out []*ast.CallExpr
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && (pkgCall(f, c, "os/exec", "Command") || pkgCall(f, c, "os/exec", "CommandContext")) {
			out = append(out, c)
		}
		return true
	})
	return out
}

func (s *guardScope) lookup(name string) *guardBinding {
	for ; s != nil; s = s.parent {
		if b := s.vars[name]; b != nil {
			return b
		}
	}
	return nil
}
func typeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	case *ast.StarExpr:
		return typeName(x.X)
	case *ast.ParenExpr:
		return typeName(x.X)
	}
	return ""
}
func compositeTypeName(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.CompositeLit:
			return typeName(x.Type)
		case *ast.UnaryExpr:
			e = x.X
			continue
		}
		return ""
	}
}
func rhsTypeName(rhs []ast.Expr, i, n int) string {
	if len(rhs) == 1 && n == 1 {
		return compositeTypeName(rhs[0])
	}
	if i < len(rhs) {
		return compositeTypeName(rhs[i])
	}
	return ""
}
func (m *guardModel) infoFor(fn *guardFunc) *guardFuncInfo {
	if a := m.info[fn]; a != nil {
		return a
	}
	a := &guardFuncInfo{fn: fn, uses: map[*ast.Ident]*guardBinding{}, params: map[string]*guardBinding{}}
	m.info[fn] = a
	scope := &guardScope{vars: map[string]*guardBinding{}}
	declareField := func(field *ast.Field, recordParam bool) {
		tn := typeName(field.Type)
		if len(field.Names) == 0 {
			return
		}
		for _, n := range field.Names {
			if n.Name == "_" {
				continue
			}
			b := &guardBinding{name: n.Name, typeName: tn}
			scope.vars[n.Name] = b
			a.uses[n] = b
			if recordParam {
				a.params[n.Name] = b
			}
		}
	}
	if fn.decl.Recv != nil {
		for _, f := range fn.decl.Recv.List {
			declareField(f, false)
		}
	}
	for _, f := range fn.decl.Type.Params.List {
		declareField(f, true)
	}
	if fn.decl.Type.Results != nil {
		for _, f := range fn.decl.Type.Results.List {
			declareField(f, false)
		}
	}
	a.walkStmts(fn.decl.Body.List, scope)
	return a
}
func (a *guardFuncInfo) recordUse(id *ast.Ident, scope *guardScope) {
	if id.Name == "_" {
		return
	}
	if b := scope.lookup(id.Name); b != nil {
		a.uses[id] = b
	}
}
func (a *guardFuncInfo) walkExpr(e ast.Expr, scope *guardScope) {
	if e == nil {
		return
	}
	ast.Inspect(e, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		switch x := n.(type) {
		case *ast.FuncLit:
			a.walkFuncLit(x, scope)
			return false
		case *ast.Ident:
			a.recordUse(x, scope)
			return false
		case *ast.SelectorExpr:
			a.walkExpr(x.X, scope)
			return false
		case *ast.KeyValueExpr:
			if _, ok := x.Key.(*ast.Ident); !ok {
				a.walkExpr(x.Key, scope)
			}
			a.walkExpr(x.Value, scope)
			return false
		case *ast.CompositeLit:
			for _, elt := range x.Elts {
				a.walkExpr(elt, scope)
			}
			return false
		case *ast.BasicLit:
			return false
		}
		return true
	})
}
func (a *guardFuncInfo) walkFuncLit(fl *ast.FuncLit, parent *guardScope) {
	scope := &guardScope{parent: parent, vars: map[string]*guardBinding{}}
	declare := func(fields *ast.FieldList) {
		if fields == nil {
			return
		}
		for _, f := range fields.List {
			tn := typeName(f.Type)
			for _, n := range f.Names {
				if n.Name == "_" {
					continue
				}
				b := &guardBinding{name: n.Name, typeName: tn}
				scope.vars[n.Name] = b
				a.uses[n] = b
			}
		}
	}
	declare(fl.Type.Params)
	declare(fl.Type.Results)
	a.walkStmts(fl.Body.List, scope)
}
func (a *guardFuncInfo) walkBlock(block *ast.BlockStmt, parent *guardScope) {
	if block == nil {
		return
	}
	a.walkStmts(block.List, &guardScope{parent: parent, vars: map[string]*guardBinding{}})
}
func (a *guardFuncInfo) walkStmts(stmts []ast.Stmt, scope *guardScope) {
	for _, s := range stmts {
		a.walkStmt(s, scope)
	}
}
func (a *guardFuncInfo) walkStmt(s ast.Stmt, scope *guardScope) {
	if s == nil {
		return
	}
	switch x := s.(type) {
	case *ast.BlockStmt:
		a.walkBlock(x, scope)
	case *ast.AssignStmt:
		a.walkAssign(x, scope)
	case *ast.DeclStmt:
		if gd, ok := x.Decl.(*ast.GenDecl); ok {
			for _, spec := range gd.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					a.walkValueSpec(vs, scope)
				}
			}
		}
	case *ast.ExprStmt:
		a.walkExpr(x.X, scope)
	case *ast.ReturnStmt:
		for _, r := range x.Results {
			a.walkExpr(r, scope)
		}
	case *ast.IfStmt:
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		a.walkStmt(x.Init, inner)
		a.walkExpr(x.Cond, inner)
		a.walkBlock(x.Body, inner)
		a.walkStmt(x.Else, inner)
	case *ast.ForStmt:
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		a.walkStmt(x.Init, inner)
		a.walkExpr(x.Cond, inner)
		a.walkStmt(x.Post, inner)
		a.walkBlock(x.Body, inner)
	case *ast.RangeStmt:
		a.walkExpr(x.X, scope)
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		if x.Tok == token.DEFINE {
			for _, e := range []ast.Expr{x.Key, x.Value} {
				if id, ok := e.(*ast.Ident); ok && id.Name != "_" {
					b := &guardBinding{name: id.Name}
					inner.vars[id.Name] = b
					a.uses[id] = b
				}
			}
		} else {
			a.walkExpr(x.Key, inner)
			a.walkExpr(x.Value, inner)
		}
		a.walkBlock(x.Body, inner)
	case *ast.SwitchStmt:
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		a.walkStmt(x.Init, inner)
		a.walkExpr(x.Tag, inner)
		a.walkBlock(x.Body, inner)
	case *ast.TypeSwitchStmt:
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		a.walkStmt(x.Init, inner)
		a.walkStmt(x.Assign, inner)
		a.walkBlock(x.Body, inner)
	case *ast.CaseClause:
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		for _, e := range x.List {
			a.walkExpr(e, inner)
		}
		a.walkStmts(x.Body, inner)
	case *ast.SelectStmt:
		a.walkBlock(x.Body, scope)
	case *ast.CommClause:
		inner := &guardScope{parent: scope, vars: map[string]*guardBinding{}}
		a.walkStmt(x.Comm, inner)
		a.walkStmts(x.Body, inner)
	case *ast.LabeledStmt:
		a.walkStmt(x.Stmt, scope)
	case *ast.GoStmt:
		a.walkExpr(x.Call, scope)
	case *ast.DeferStmt:
		a.walkExpr(x.Call, scope)
	case *ast.SendStmt:
		a.walkExpr(x.Chan, scope)
		a.walkExpr(x.Value, scope)
	case *ast.IncDecStmt:
		a.walkExpr(x.X, scope)
	}
}
func (a *guardFuncInfo) walkAssign(x *ast.AssignStmt, scope *guardScope) {
	for _, r := range x.Rhs {
		a.walkExpr(r, scope)
	}
	var targets []*guardBinding
	for i, l := range x.Lhs {
		id, ok := l.(*ast.Ident)
		if !ok {
			a.walkExpr(l, scope)
			targets = append(targets, nil)
			continue
		}
		if id.Name == "_" {
			targets = append(targets, nil)
			continue
		}
		if x.Tok == token.DEFINE {
			if b := scope.vars[id.Name]; b != nil {
				a.uses[id] = b
				targets = append(targets, b)
			} else {
				b := &guardBinding{name: id.Name, typeName: rhsTypeName(x.Rhs, i, len(x.Lhs))}
				scope.vars[id.Name] = b
				a.uses[id] = b
				targets = append(targets, b)
			}
		} else {
			b := scope.lookup(id.Name)
			if b != nil {
				a.uses[id] = b
			}
			targets = append(targets, b)
		}
	}
	if len(x.Rhs) == 1 {
		var ts []*guardBinding
		for _, t := range targets {
			if t != nil {
				ts = append(ts, t)
			}
		}
		if len(ts) > 0 {
			a.assigns = append(a.assigns, guardAssign{targets: ts, rhs: x.Rhs})
		}
		return
	}
	for i, t := range targets {
		if t != nil && i < len(x.Rhs) {
			a.assigns = append(a.assigns, guardAssign{targets: []*guardBinding{t}, rhs: []ast.Expr{x.Rhs[i]}})
		}
	}
}
func (a *guardFuncInfo) walkValueSpec(vs *ast.ValueSpec, scope *guardScope) {
	for _, v := range vs.Values {
		a.walkExpr(v, scope)
	}
	baseType := typeName(vs.Type)
	var targets []*guardBinding
	for i, n := range vs.Names {
		if n.Name == "_" {
			targets = append(targets, nil)
			continue
		}
		tn := baseType
		if tn == "" {
			tn = rhsTypeName(vs.Values, i, len(vs.Names))
		}
		b := &guardBinding{name: n.Name, typeName: tn}
		scope.vars[n.Name] = b
		a.uses[n] = b
		targets = append(targets, b)
	}
	if len(vs.Values) == 1 {
		var ts []*guardBinding
		for _, t := range targets {
			if t != nil {
				ts = append(ts, t)
			}
		}
		if len(ts) > 0 {
			a.assigns = append(a.assigns, guardAssign{targets: ts, rhs: vs.Values})
		}
		return
	}
	for i, t := range targets {
		if t != nil && i < len(vs.Values) {
			a.assigns = append(a.assigns, guardAssign{targets: []*guardBinding{t}, rhs: []ast.Expr{vs.Values[i]}})
		}
	}
}
func (m *guardModel) computeTaints(a *guardFuncInfo, seed map[string]bool) map[*guardBinding]bool {
	taints := map[*guardBinding]bool{}
	for name, on := range seed {
		if on {
			if b := a.params[name]; b != nil {
				taints[b] = true
			}
		}
	}
	for pass := 0; pass < len(a.assigns)+2; pass++ {
		changed := false
		for _, as := range a.assigns {
			if len(as.rhs) == 1 {
				if m.selfExpr(a, taints, as.rhs[0]) {
					for _, b := range as.targets {
						if !taints[b] {
							taints[b] = true
							changed = true
						}
					}
				}
				continue
			}
			for i, b := range as.targets {
				if i < len(as.rhs) && m.selfExpr(a, taints, as.rhs[i]) && !taints[b] {
					taints[b] = true
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	return taints
}
func (m *guardModel) selfExpr(a *guardFuncInfo, taints map[*guardBinding]bool, e ast.Expr) bool {
	if e == nil {
		return false
	}
	f := a.fn.f
	switch x := e.(type) {
	case *ast.Ident:
		return taints[a.uses[x]]
	case *ast.BasicLit:
		return isSelfLiteral(x)
	case *ast.ParenExpr:
		return m.selfExpr(a, taints, x.X)
	case *ast.UnaryExpr:
		return m.selfExpr(a, taints, x.X)
	case *ast.StarExpr:
		return m.selfExpr(a, taints, x.X)
	case *ast.TypeAssertExpr:
		return m.selfExpr(a, taints, x.X)
	case *ast.SliceExpr:
		return m.selfExpr(a, taints, x.X)
	case *ast.IndexExpr:
		if sel, ok := x.X.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && f.imports[id.Name] == "os" && sel.Sel.Name == "Args" && exprText(x.Index) == "0" {
				return true
			}
		}
		return m.selfExpr(a, taints, x.X)
	case *ast.BinaryExpr:
		return m.selfExpr(a, taints, x.X) || m.selfExpr(a, taints, x.Y)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && f.imports[id.Name] == "os" && x.Sel.Name == "Executable" {
			return true
		}
		if rt := carrierFieldChain(a, x.X); carrierTypeFields[rt][x.Sel.Name] {
			return true
		}
		return m.selfExpr(a, taints, x.X)
	case *ast.CompositeLit:
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if m.selfExpr(a, taints, kv.Value) {
					return true
				}
			} else if m.selfExpr(a, taints, elt) {
				return true
			}
		}
	case *ast.CallExpr:
		if pkgCall(f, x, "os", "Executable") {
			return true
		}
		for _, fn := range m.callees(f, x) {
			if m.retSelf[fn] {
				return true
			}
		}
		for _, arg := range x.Args {
			if m.selfExpr(a, taints, arg) {
				return true
			}
		}
	}
	return false
}
func carrierFieldChain(a *guardFuncInfo, e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		if b := a.uses[x]; b != nil {
			return b.typeName
		}
	case *ast.ParenExpr:
		return carrierFieldChain(a, x.X)
	case *ast.StarExpr:
		return carrierFieldChain(a, x.X)
	case *ast.SelectorExpr:
		if nested, ok := carrierFieldTypes[carrierFieldChain(a, x.X)]; ok {
			return nested[x.Sel.Name]
		}
	}
	return ""
}
func (m *guardModel) callees(f *guardFile, c *ast.CallExpr) []*guardFunc {
	switch fun := c.Fun.(type) {
	case *ast.Ident:
		return m.byPkg[f.dir+"|"+fun.Name]
	case *ast.SelectorExpr:
		if id, ok := fun.X.(*ast.Ident); ok {
			if imp := f.imports[id.Name]; strings.HasPrefix(imp, selfSpawnModule+"/") {
				return m.byPkg[strings.TrimPrefix(imp, selfSpawnModule+"/")+"|"+fun.Sel.Name]
			}
		}
	}
	return nil
}
func paramNames(fn *guardFunc) []string {
	var out []string
	if fn.decl.Type.Params == nil {
		return out
	}
	for _, f := range fn.decl.Type.Params.List {
		if len(f.Names) == 0 {
			out = append(out, "")
		}
		for _, n := range f.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

var directSinks = []struct {
	imp, name, sink string
	prog            int
}{
	{"os/exec", "Command", "os/exec.Command", 0},
	{"os/exec", "CommandContext", "os/exec.CommandContext", 1},
	{selfSpawnModule + "/internal/wsexec", "Command", "wsexec.Command", 1},
	{selfSpawnModule + "/internal/wsexec", "CommandContext", "wsexec.CommandContext", 2},
	{"os", "StartProcess", "os.StartProcess", 0},
	{"syscall", "Exec", "syscall.Exec", 0},
	{"syscall", "StartProcess", "syscall.StartProcess", 0},
}

func directSpawn(f *guardFile, c *ast.CallExpr) (string, int, bool) {
	for _, p := range directSinks {
		if pkgCall(f, c, p.imp, p.name) {
			return p.sink, p.prog, true
		}
	}
	return "", 0, false
}
func execCmdLit(f *guardFile, lit *ast.CompositeLit) bool {
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && f.imports[id.Name] == "os/exec" && sel.Sel.Name == "Cmd"
}
func shellProgram(e ast.Expr) bool {
	s, ok := unquoteString(e)
	if !ok {
		return false
	}
	switch strings.ToLower(path.Base(strings.ReplaceAll(s, "\\", "/"))) {
	case "sh", "bash", "zsh", "dash", "ksh", "fish", "cmd", "cmd.exe", "powershell", "powershell.exe", "pwsh", "pwsh.exe", "env", "env.exe":
		return true
	}
	return false
}
func (m *guardModel) scanFunc(fn *guardFunc, taints map[*guardBinding]bool, wrappers bool) []spawnHit {
	a := m.infoFor(fn)
	var hits []spawnHit
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sink, prog, ok := directSpawn(fn.f, x); ok {
				direct := prog < len(x.Args) && m.selfExpr(a, taints, x.Args[prog])
				if !direct && prog < len(x.Args) && shellProgram(x.Args[prog]) {
					for i, arg := range x.Args {
						if i != prog && m.selfExpr(a, taints, arg) {
							direct = true
							break
						}
					}
				}
				if direct {
					hits = append(hits, spawnHit{fn.f.rel, fn.name, sink, x})
				}
				return true
			}
			if wrappers {
				for _, callee := range m.callees(fn.f, x) {
					matched := false
					for idx := range m.sinkParams[callee] {
						if idx < len(x.Args) && m.selfExpr(a, taints, x.Args[idx]) {
							matched = true
							break
						}
					}
					if matched {
						hits = append(hits, spawnHit{fn.f.rel, fn.name, "wrapper:" + callee.name, x})
					}
				}
			}
		case *ast.CompositeLit:
			if execCmdLit(fn.f, x) {
				for _, e := range x.Elts {
					kv, ok := e.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.Ident)
					if ok && (key.Name == "Path" || key.Name == "Args") && m.selfExpr(a, taints, kv.Value) {
						hits = append(hits, spawnHit{fn.f.rel, fn.name, "os/exec.Cmd", x})
						break
					}
				}
			}
		}
		return true
	})
	return hits
}
func (m *guardModel) bodyHasDirectSpawn(fn *guardFunc) bool {
	return anyNode(fn.decl.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			_, _, ok = directSpawn(fn.f, c)
			return ok
		}
		cl, ok := n.(*ast.CompositeLit)
		return ok && execCmdLit(fn.f, cl)
	})
}
func (m *guardModel) bodyHasSpawnish(fn *guardFunc) bool {
	return anyNode(fn.decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if _, _, ok := directSpawn(fn.f, x); ok {
				return true
			}
			for _, callee := range m.callees(fn.f, x) {
				if len(m.sinkParams[callee]) > 0 {
					return true
				}
			}
		case *ast.CompositeLit:
			return execCmdLit(fn.f, x)
		}
		return false
	})
}
func (m *guardModel) prepareSummaries() {
	for pass := 0; pass < 3; pass++ {
		changed := false
		for _, fn := range m.funcs {
			if m.retSelf[fn] {
				continue
			}
			a := m.infoFor(fn)
			taints := m.computeTaints(a, nil)
			if anyNode(fn.decl.Body, func(n ast.Node) bool {
				ret, ok := n.(*ast.ReturnStmt)
				if !ok {
					return false
				}
				for _, r := range ret.Results {
					if m.selfExpr(a, taints, r) {
						return true
					}
				}
				return false
			}) {
				m.retSelf[fn] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for _, fn := range m.funcs {
		if !m.bodyHasDirectSpawn(fn) {
			continue
		}
		a := m.infoFor(fn)
		for i, name := range paramNames(fn) {
			if name == "" || name == "_" {
				continue
			}
			if len(m.scanFunc(fn, m.computeTaints(a, map[string]bool{name: true}), false)) > 0 {
				if m.sinkParams[fn] == nil {
					m.sinkParams[fn] = map[int]bool{}
				}
				m.sinkParams[fn][i] = true
			}
		}
	}
}
func (m *guardModel) detectSelfSpawns() []spawnHit {
	m.prepareSummaries()
	var out []spawnHit
	for _, fn := range m.funcs {
		if m.bodyHasSpawnish(fn) {
			a := m.infoFor(fn)
			out = append(out, m.scanFunc(fn, m.computeTaints(a, nil), true)...)
		}
	}
	return out
}

func validateExec(fn *guardFunc, prog, args string, add func(string, ...any)) *ast.CallExpr {
	calls := execCalls(fn.f, fn)
	if len(calls) != 1 || (prog != "" && exprText(calls[0].Args[0]) != prog) || (args != "" && (len(calls[0].Args) < 2 || exprText(calls[0].Args[1]) != args)) {
		add("%s: %s must spawn exactly once with program %q and argv %q", fn.f.rel, fn.name, prog, args)
		return nil
	}
	return calls[0]
}
func (m *guardModel) validateRoles(add func(string, ...any), allow func(ast.Node, string)) {
	for _, s := range []struct {
		rel, fn, role, prog, args string
		extra                     func(*guardFunc) bool
		extraMsg                  string
	}{
		{"internal/wsdashboard/spawn_unix.go", "startDetachedWithPipes", "daemon", "exe", "args", nil, ""},
		{"internal/wsdashboard/spawn_windows.go", "startDetachedWithEnvironment", "daemon", "exe", "args", nil, ""},
		{"internal/wsholdergo/process_unix.go", "Start", "holder-child", "exe", "spec.Argv[1:]", func(fn *guardFunc) bool {
			return hasCallName(fn.decl.Body, "executableFor") && hasCallName(fn.decl.Body, "startPTY")
		}, "nativeStarter.Start must use executableFor and startPTY"},
		{"internal/wsholdergo/pty_unix.go", "startPTY", "holder-child", "exe", "spec.Argv[1:]", func(fn *guardFunc) bool {
			return hasCallName(fn.decl.Body, "executableFor")
		}, "startPTY must use executableFor"},
		{"internal/wssplash/launcher.go", "defaultProcessStarter", "splash", "exe", "args", nil, ""},
		{"internal/wslock/anchor_windows.go", "Admit", "lock-anchor", "resolved", "spec.Argv[1:]", func(fn *guardFunc) bool {
			return hasCallName(fn.decl.Body, "resolveAnchorPath")
		}, "windowsAnchor.Admit must resolve spec.Argv[0] via resolveAnchorPath"},
		{"internal/wslock/supervisor.go", "SupervisorMain", "lock-supervisor", "path", "payload[1:]", func(fn *guardFunc) bool {
			return hasPkgCall(fn.decl.Body, fn.f, "os/exec", "LookPath")
		}, "SupervisorMain must resolve payload[0] via exec.LookPath"},
	} {
		fn := m.fn(s.rel, s.fn)
		if fn == nil {
			continue
		}
		call := validateExec(fn, s.prog, s.args, add)
		if s.extra != nil && !s.extra(fn) {
			add("%s: %s", s.rel, s.extraMsg)
			call = nil
		}
		if call != nil {
			allow(call, s.role)
		}
	}
	if fn := m.fn("internal/wsholdergo/bootstrap.go", "launchCore"); fn != nil {
		call := validateExec(fn, "o.Executable.Path", "args", add)
		ok := call != nil
		if exprText(assignRHS(fn, "k")) != "holderKind(o.Kind)" {
			add("internal/wsholdergo/bootstrap.go: k must be holderKind(o.Kind)")
			ok = false
		}
		cl, argsOK := assignRHS(fn, "args").(*ast.CompositeLit)
		if !argsOK || len(cl.Elts) < 6 {
			add("internal/wsholdergo/bootstrap.go: launchCore args must be the holder serve argv slice")
			ok = false
		} else {
			for i, w := range []string{`"holder"`, `"serve"`, `"--kind="+string(k)`} {
				if exprText(cl.Elts[i]) != w {
					add("internal/wsholdergo/bootstrap.go: holder argv element %d must be %s", i, w)
					ok = false
				}
			}
			for i, pfx := range []string{`"--cache-dir="+`, `"--idle-grace="+`, `"--unconsumed-grace="+`} {
				if !strings.HasPrefix(exprText(cl.Elts[3+i]), pfx) {
					add("internal/wsholdergo/bootstrap.go: missing holder argv %s", pfx)
					ok = false
				}
			}
		}
		if !hasStr(fn.decl.Body, "--instance-id=") || !hasStr(fn.decl.Body, "--shard-adapter=") {
			add("internal/wsholdergo/bootstrap.go: shard argv must retain --instance-id and --shard-adapter")
			ok = false
		}
		if ok {
			allow(call, "holder-bootstrap")
		}
	}
	if fn := m.fn("internal/wssplash/launcher.go", "launchWithStarter"); fn != nil && (!hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") || !hasCallName(fn.decl.Body, "starter") || !hasIdent(fn.decl.Body, "SubcommandName")) {
		add("%s: launchWithStarter must fall back to os.Executable, starter and wssplash SubcommandName", fn.f.rel)
	}
	if fn := m.fn("internal/wslock/anchor_unix.go", "startAnchor"); fn != nil {
		calls := execCalls(fn.f, fn)
		if len(calls) != 1 || !strIs(calls[0].Args[0], "/bin/sh") || len(calls[0].Args) != 2 || exprText(calls[0].Args[1]) != "args" || !hasStr(fn.decl.Body, "ws-lock-gate") {
			add("%s: startAnchor must exec /bin/sh with the fixed ws-lock-gate argv", fn.f.rel)
		} else {
			allow(calls[0], "lock-anchor")
		}
	}
	if fn := m.fn("cmd/ws-mcp/lock_remote_prune_worker.go", "startRemotePruneWith"); fn != nil {
		calls := execCalls(fn.f, fn)
		if len(calls) != 1 || exprText(calls[0].Args[0]) != "self" || len(calls[0].Args) != 3 || !strIs(calls[0].Args[1], "lock-remote-prune") || !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") {
			add("%s: prune spawn must be exec.Command(os.Executable(), \"lock-remote-prune\", payload)", fn.f.rel)
		} else {
			allow(calls[0], "lock-remote-prune")
		}
	}
	// The macOS launchd relay's only child is the dashboard daemon on its own
	// image: exec.Command(os.Executable(), "dashboard", RelayFDFlag) + args.
	if fn := m.fn("internal/wsdashboard/spawn_relay_main_darwin.go", "startRelayDaemon"); fn != nil {
		calls := execCalls(fn.f, fn)
		argvOK := anyNode(fn.decl.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			return ok && len(as.Lhs) == 1 && exprText(as.Lhs[0]) == "cmd.Args" && exprText(as.Rhs[0]) == "append(cmd.Args, args)..."
		})
		if len(calls) != 1 || exprText(calls[0].Args[0]) != "self" || len(calls[0].Args) != 3 || !strIs(calls[0].Args[1], "dashboard") || exprText(calls[0].Args[2]) != "RelayFDFlag" || !argvOK || !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") {
			add("%s: relay spawn must be exec.Command(os.Executable(), \"dashboard\", RelayFDFlag) with args appended", fn.f.rel)
		} else {
			allow(calls[0], "dashboard-relay")
		}
	}
	if fn := m.fn("internal/wslockremote/sync_rsync.go", "pushRsync"); fn != nil {
		calls := execCalls(fn.f, fn)
		shell, shellOK := assignRHS(fn, "shell").(*ast.CallExpr)
		validShell := shellOK && pkgCall(fn.f, shell, "fmt", "Sprintf") && len(shell.Args) > 1 && hasPart(shell.Args[0], "lock-bridge") && exprText(shell.Args[1]) == "opts.BridgeExe"
		if len(calls) != 1 || len(calls[0].Args) < 2 || exprText(calls[0].Args[1]) != "opts.Rsync" || !validShell {
			add("%s: pushRsync must execute opts.Rsync with the lock-bridge command from BridgeExe", fn.f.rel)
		} else {
			allow(calls[0], "lock-bridge")
		}
	}
	if fn := m.fn("cmd/ws-mcp/exec_hosted.go", "openHostedExecWithHolders"); fn != nil {
		opts := findComposite(fn.decl.Body, fn.f, selfSpawnModule+"/internal/execjob", "HostedOptions")
		if opts == nil || !identIs(fields(opts)["LockBinary"], "binary") || !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") {
			add("cmd/ws-mcp/exec_hosted.go: HostedOptions.LockBinary must be the captured os.Executable")
		}
	}
	if fn := m.fn("cmd/ws-mcp/lock.go", "lockMain"); fn != nil && !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") {
		add("cmd/ws-mcp/lock.go: lockMain must capture os.Executable for the CLI rsync bridge")
	}
	for _, s := range []struct{ rel, fn, cmd, sub string }{{"internal/execjob/hosted_lock.go", "lockedArgv", "lock", ""}, {"internal/execjob/hosted_probe.go", "probeArgv", "lock", "probe"}} {
		if fn := m.fn(s.rel, s.fn); fn != nil {
			cl, ok := assignRHS(fn, "argv").(*ast.CompositeLit)
			if !ok || len(cl.Elts) < 2 || exprText(cl.Elts[0]) != "h.opts.LockBinary" || !strIs(cl.Elts[1], s.cmd) || (s.sub != "" && (len(cl.Elts) < 3 || !strIs(cl.Elts[2], s.sub))) {
				add("%s: %s must launch LockBinary %s %s ...", s.rel, s.fn, s.cmd, s.sub)
			}
		}
	}
	if fn := m.fn("cmd/ws-mcp/lock_remote_worker.go", "lockRemoteWorkerWithDeps"); fn != nil {
		call, ok := assignRHS(fn, "argvPayload").(*ast.CallExpr)
		cl, _ := func() (*ast.CompositeLit, bool) {
			if !ok || !identIs(call.Fun, "append") || len(call.Args) != 2 {
				return nil, false
			}
			cl, ok := call.Args[0].(*ast.CompositeLit)
			return cl, ok
		}()
		if !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") || cl == nil || len(cl.Elts) != 5 || !identIs(cl.Elts[0], "self") || !strIs(cl.Elts[1], "lock-remote-payload") || !identIs(cl.Elts[2], "work") || !identIs(cl.Elts[3], "cwd") || !strIs(cl.Elts[4], "--") {
			add("%s: argvPayload must be [os.Executable lock-remote-payload work cwd --] + payload", fn.f.rel)
		}
		opts := findComposite(fn.decl.Body, fn.f, "", "lockControllerOptions")
		if opts == nil || !identIs(fields(opts)["Executable"], "self") || !identIs(fields(opts)["Payload"], "argvPayload") {
			add("%s: lockControllerOptions must carry self and argvPayload", fn.f.rel)
		}
	}
	if fn := m.fn("cmd/ws-mcp/lock_remote_tunnel.go", "dialLockRemoteWorker"); fn != nil {
		args, ok := assignRHS(fn, "args").(*ast.CompositeLit)
		if !ok || len(args.Elts) == 0 || !strIs(args.Elts[0], "lock-remote-worker") || !hasCallName(fn.decl.Body, "buildLockRemoteWorkerSSHArgs") {
			add("%s: remote worker tunnel must launch lock-remote-worker", fn.f.rel)
		}
	}
	if fn := m.fn("cmd/ws-mcp/lock_remote_telemetry_stream.go", "attemptRemoteTelemetry"); fn != nil {
		sshArgs := false
		anyNode(fn.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return false
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "SSHArgs" && len(call.Args) >= 2 && exprText(call.Args[0]) == "opts.Remote.Binary" && strIs(call.Args[1], "lock-remote-telemetry") {
				sshArgs = true
			}
			return sshArgs
		})
		if !sshArgs {
			add("%s: telemetry must launch lock-remote-telemetry", fn.f.rel)
		}
	}
	if fn := m.fn("cmd/ws-mcp/lock_remote_controller.go", "attemptLockRemoteController"); fn != nil {
		plan := findComposite(fn.decl.Body, fn.f, selfSpawnModule+"/internal/wslockremote", "SyncPlan")
		if plan == nil || exprText(fields(plan)["BridgeExe"]) != "opts.Executable" {
			add("%s: SyncPlan.BridgeExe must carry opts.Executable", fn.f.rel)
		}
	}
	if fn := m.fn("cmd/ws-mcp/holder_lock.go", "Start"); fn != nil {
		const cond = `spec.Mode!="pipe"||len(spec.Argv)<2||spec.Argv[1]!="lock"||!s.matches(spec.Argv[0])`
		if !anyNode(fn.decl.Body, func(n ast.Node) bool {
			ifs, ok := n.(*ast.IfStmt)
			return ok && exprText(ifs.Cond) == cond && hasCallPath(ifs.Body, "s.native.Start")
		}) || !hasCallName(fn.decl.Body, "startHolderLock") {
			add("cmd/ws-mcp/holder_lock.go: Start must fall back to native.Start only for non-pipe/non-lock/hash-mismatch specs and use startHolderLock otherwise")
		}
	}
	if fn := m.fn("cmd/ws-mcp/holder_lock.go", "newHolderLockStarter"); fn != nil && !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") {
		add("cmd/ws-mcp/holder_lock.go: newHolderLockStarter must capture os.Executable")
	}
	if fn := m.fn("cmd/ws-mcp/holder.go", "holderMain"); fn != nil {
		core := anyNode(fn.decl.Body, func(n ast.Node) bool {
			cc, ok := n.(*ast.CaseClause)
			if !ok {
				return false
			}
			for _, e := range cc.List {
				if strIs(e, "core") && hasCallName(cc, "verifiedHolderLockStarter") && anyNode(cc, func(c ast.Node) bool {
					as, ok := c.(*ast.AssignStmt)
					return ok && len(as.Lhs) == 2 && len(as.Rhs) == 2 && identIs(as.Lhs[0], "starter") && identIs(as.Lhs[1], "executable") && exprText(as.Rhs[0]) == "locks" && exprText(as.Rhs[1]) == "locks.identity"
				}) {
					return true
				}
			}
			return false
		})
		if !core {
			add("cmd/ws-mcp/holder.go: holderMain must select core holder locks via verifiedHolderLockStarter")
		}
	}
	if fn := m.fn("cmd/ws-mcp/agent_mcp.go", "agentMCPCommand"); fn != nil {
		argsOK := anyNode(fn.decl.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			return ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 && exprText(as.Lhs[0]) == "cmd.Args" && exprText(as.Rhs[0]) == `append(prefix, launcher, "serve", "--stdio")`
		})
		launcher, launcherOK := assignRHS(fn, "launcher").(*ast.CallExpr)
		validLauncher := launcherOK && exprText(launcher.Fun) == "filepath.Join" && len(launcher.Args) == 3 && strIs(launcher.Args[2], "ws-mcp-launcher.py")
		if !argsOK || !validLauncher {
			add("cmd/ws-mcp/agent_mcp.go: agentMCPCommand must launch the Python launcher with serve --stdio")
		}
	}
	if fn := m.fn("cmd/ws-mcp/hosted_cli.go", "run"); fn != nil {
		found := false
		anyNode(fn.decl.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return false
			}
			for _, s := range sw.Body.List {
				cc, ok := s.(*ast.CaseClause)
				if !ok {
					continue
				}
				serve := false
				for _, e := range cc.List {
					if strIs(e, "serve") {
						serve = true
					}
				}
				if serve {
					found = true
					boolVar := anyNode(cc, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok || exprText(call.Fun) != "fs.BoolVar" || len(call.Args) < 2 {
							return false
						}
						u, ok := call.Args[0].(*ast.UnaryExpr)
						return ok && u.Op == token.AND && identIs(u.X, "stdio") && strIs(call.Args[1], "stdio")
					})
					guard := anyNode(cc, func(n ast.Node) bool {
						ifs, ok := n.(*ast.IfStmt)
						return ok && exprText(ifs.Cond) == "!stdio" && hasPart(ifs.Body, "only --stdio is supported")
					})
					if !boolVar || !guard || !hasCallPath(cc, "server.ServeStdio") || !hasCallPath(cc, "c.server") {
						add("cmd/ws-mcp/hosted_cli.go: serve must require --stdio and serve MCP over stdio")
					}
				}
			}
			return false
		})
		if !found {
			add("cmd/ws-mcp/hosted_cli.go: run must retain direct CLI serve --stdio")
		}
	}
	if fn := m.fn("internal/wsholdergo/process_windows.go", "Start"); fn != nil && (len(execCalls(fn.f, fn)) != 0 || !hasCallName(fn.decl.Body, "executableFor")) {
		add("%s: nativeStarter.Start must use executableFor and Windows process creation", fn.f.rel)
	}
}

// darwinOnlyCall reports whether every imp.name call in cc sits inside an
// `if runtime.GOOS == "darwin"` body, and at least one exists.
func darwinOnlyCall(cc *ast.CaseClause, f *guardFile, imp, name string) bool {
	var ungated, gated int
	ast.Inspect(cc, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && pkgCall(f, c, imp, name) {
			ungated++
		}
		ifs, ok := n.(*ast.IfStmt)
		if ok && exprText(ifs.Cond) == `runtime.GOOS=="darwin"` {
			ast.Inspect(ifs.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok && pkgCall(f, c, imp, name) {
					gated++
				}
				return true
			})
			return false
		}
		return true
	})
	return gated > 0 && ungated == 0
}
func (m *guardModel) inFunc(f *guardFile, name string, target ast.Node) bool {
	for _, fn := range m.funcs {
		if fn.f == f && fn.name == name && target.Pos() >= fn.decl.Body.Pos() && target.End() <= fn.decl.Body.End() {
			return true
		}
	}
	return false
}
func (m *guardModel) gatedIf(body *ast.BlockStmt, target *ast.CallExpr, cond string) bool {
	return anyNode(body, func(n ast.Node) bool {
		ifs, ok := n.(*ast.IfStmt)
		if !ok {
			return false
		}
		neg := anyNode(ifs.Cond, func(c ast.Node) bool {
			u, ok := c.(*ast.UnaryExpr)
			return ok && u.Op == token.NOT && exprText(u.X) == cond
		})
		return neg && target.Pos() >= ifs.Body.Pos() && target.End() <= ifs.Body.End()
	})
}
func pkgOrLocalCall(f *guardFile, c *ast.CallExpr, imp, dir, name string) bool {
	if id, ok := c.Fun.(*ast.Ident); ok {
		return f.dir == dir && id.Name == name
	}
	return pkgCall(f, c, imp, name)
}
func (m *guardModel) refAllowed(f *guardFile, name string, node ast.Node) bool {
	switch name {
	case "EnsureHolder":
		return f.rel == "internal/wsholdergo/ensure.go" && (m.inFunc(f, "EnsureCoreHolder", node) || m.inFunc(f, "Ensure", node))
	case "launchCore":
		return f.rel == "internal/wsholdergo/ensure.go" && m.inFunc(f, "ensureLockedResult", node)
	case "NewManager":
		return (f.rel == "cmd/ws-mcp/dashboard.go" && m.inFunc(f, "newDashboardHoldersWithCore", node)) ||
			(f.rel == "internal/wsholdergo/ensure.go" && m.inFunc(f, "ShardManagerFor", node))
	case "ShardManagerFor":
		return f.rel == "internal/wsholdergo/ensure.go" && m.inFunc(f, "ShardManager", node)
	}
	return false
}
func isFuncDeclName(f *guardFile, id *ast.Ident) bool {
	for _, d := range f.af.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name == id {
			return true
		}
	}
	return false
}
func isCoreShardLaunch(f *guardFile, c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "LaunchShard" {
		return false
	}
	inner, ok := sel.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	isel, ok := inner.Fun.(*ast.SelectorExpr)
	return ok && isel.Sel.Name == "CoreShardHost"
}
func isStandaloneLaunch(c *ast.CallExpr) bool {
	switch fun := c.Fun.(type) {
	case *ast.Ident:
		return fun.Name == "launchStandaloneShard"
	case *ast.SelectorExpr:
		return fun.Sel.Name == "launchStandaloneShard"
	}
	return false
}
func topLevelDecl(f *guardFile, target ast.Node) bool {
	for _, d := range f.af.Decls {
		gd, ok := d.(*ast.GenDecl)
		if ok && target.Pos() >= gd.Pos() && target.End() <= gd.End() {
			return true
		}
	}
	return false
}
func validateLaunchShard(fn *guardFunc, add func(string, ...any)) {
	isCore := func(c *ast.CallExpr) bool {
		return isCoreShardLaunch(fn.f, c) && len(c.Args) == 2 && exprText(c.Args[0]) == "spec" && exprText(c.Args[1]) == "key"
	}
	returnCall := func(ret *ast.ReturnStmt, want func(*ast.CallExpr) bool) bool {
		if ret == nil || len(ret.Results) != 1 {
			return false
		}
		call, ok := ret.Results[0].(*ast.CallExpr)
		return ok && want(call)
	}
	list := fn.decl.Body.List
	if len(list) == 2 {
		ifs, ok := list[0].(*ast.IfStmt)
		if ok && ifs.Init == nil && ifs.Else == nil && exprText(ifs.Cond) == "!h.opts.RequireCoreShards" && len(ifs.Body.List) == 1 {
			if ret, ok := ifs.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 2 && exprText(ret.Results[0]) == "\"\"" && !identIs(ret.Results[1], "nil") &&
				!anyNode(ifs.Body, func(n ast.Node) bool {
					c, ok := n.(*ast.CallExpr)
					return ok && (isCoreShardLaunch(fn.f, c) || isStandaloneLaunch(c))
				}) {
				list = list[1:]
			}
		}
	}
	if len(list) == 1 {
		if ret, ok := list[0].(*ast.ReturnStmt); ok && returnCall(ret, isCore) {
			return
		}
	}
	add("internal/holderhub/shards.go: LaunchShard must fail closed when Core shards are not required and return CoreShardHost().LaunchShard(spec, key) directly")
}
func (m *guardModel) validateGates(add func(string, ...any)) {
	wsholdergoImp := selfSpawnModule + "/internal/wsholdergo"
	wsdashboardImp := selfSpawnModule + "/internal/wsdashboard"
	checkRef := func(f *guardFile, name string, node ast.Node) {
		if m.refAllowed(f, name, node) {
			return
		}
		switch name {
		case "EnsureHolder", "EnsureCoreHolder":
			add("%s: %s reference bypasses the classified holder manager", f.rel, name)
		case "launchCore":
			add("%s: launchCore reference outside ensureLockedResult bypasses the bootstrap gate", f.rel)
		case "NewManager":
			add("%s: NewManager reference outside classified manager construction", f.rel)
		case "ShardManagerFor":
			add("%s: ShardManagerFor reference outside gated shard manager", f.rel)
		}
	}
	for _, f := range m.files {
		selIdents := map[*ast.Ident]bool{}
		ast.Inspect(f.af, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				selIdents[sel.Sel] = true
			}
			return true
		})
		ast.Inspect(f.af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					if sel.Sel.Name == "ShardManager" && !(f.rel == "internal/holderhub/hub.go" && m.inFunc(f, "New", x) && m.gatedIf(m.fn(f.rel, "New").decl.Body, x, "o.RequireCoreShards")) {
						add("%s: ShardManager discovery must be inside gated Hub.New", f.rel)
					}
				}
				if pkgCall(f, x, selfSpawnModule+"/internal/holderhub", "New") && !(f.rel == "cmd/ws-mcp/dashboard.go" && m.inFunc(f, "newDashboardHoldersWithCore", x)) {
					add("%s: holderhub.New outside gated newDashboardHoldersWithCore", f.rel)
				}
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "startDetached" && strings.HasPrefix(f.rel, "internal/wsholder/") {
					add("%s: legacy Python holder spawn caller is forbidden", f.rel)
				}
				if isCoreShardLaunch(f, x) && !(f.rel == "internal/holderhub/shards.go" && m.inFunc(f, "LaunchShard", x)) {
					add("%s: CoreShardHost.LaunchShard outside LaunchShard", f.rel)
				}
				if isStandaloneLaunch(x) {
					add("%s: legacy standalone shard selection is forbidden in production", f.rel)
				}
			case *ast.SelectorExpr:
				if x.Sel.Name == "ShardManagerFor" {
					checkRef(f, "ShardManagerFor", x)
				}
				if id, ok := x.X.(*ast.Ident); ok && f.imports[id.Name] == wsholdergoImp {
					switch x.Sel.Name {
					case "EnsureHolder", "EnsureCoreHolder", "launchCore", "NewManager":
						checkRef(f, x.Sel.Name, x)
					}
				}
				if id, ok := x.X.(*ast.Ident); ok && f.imports[id.Name] == wsdashboardImp {
					switch x.Sel.Name {
					case "SpawnDetached", "SpawnDetachedStrict", "SpawnDetachedContext", "SpawnDetachedContextWithExit", "PrepareDetachedSuccessor":
						allowed := (f.rel == "internal/wsdashboard/spawn.go" && (m.inFunc(f, "SpawnDetached", x) || m.inFunc(f, "SpawnDetachedStrict", x))) || (f.rel == "cmd/ws-mcp/dashboard.go" && (m.inFunc(f, "dashboardStarters", x) || topLevelDecl(f, x)))
						if !allowed {
							add("%s: wsdashboard.%s outside classified dashboard starters", f.rel, x.Sel.Name)
						}
					}
				}
			case *ast.Ident:
				if f.dir == "internal/wsholdergo" && !selIdents[x] && !isFuncDeclName(f, x) {
					switch x.Name {
					case "EnsureHolder", "EnsureCoreHolder", "launchCore", "NewManager":
						checkRef(f, x.Name, x)
					}
				}
			case *ast.CompositeLit:
				if sel, ok := x.Type.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && f.imports[id.Name] == selfSpawnModule+"/internal/holderhub" && sel.Sel.Name == "Options" && !identIs(fields(x)["RequireCoreShards"], "true") {
						add("%s: holderhub.Options must set RequireCoreShards: true", f.rel)
					}
				}
			case *ast.AssignStmt:
				for _, l := range x.Lhs {
					if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "RequireCoreShards" {
						add("%s: RequireCoreShards must not be reassigned after holderhub.Options", f.rel)
					}
				}
			case *ast.BasicLit:
				if f.rel != "cmd/ws-mcp/main.go" && x.Kind == token.STRING && strIs(x, "lock-supervisor") {
					add("%s: lock-supervisor is dispatch-only and has no production spawn caller", f.rel)
				}
			}
			return true
		})
	}
	if fn := m.fn("cmd/ws-mcp/dashboard.go", "newDashboardHolders"); fn != nil {
		ok := anyNode(fn.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || exprText(call.Fun) != "newDashboardHoldersWithCore" || len(call.Args) != 4 {
				return false
			}
			cl, ok := call.Args[3].(*ast.CompositeLit)
			if !ok {
				return false
			}
			f := fields(cl)
			join, ok := f["CacheDir"].(*ast.CallExpr)
			_, hasKind := f["Kind"]
			return ok && exprText(join.Fun) == "filepath.Join" && len(join.Args) == 2 && identIs(join.Args[0], "dir") && strIs(join.Args[1], "live") && identIs(f["Executable"], "executable") && !hasKind
		})
		if !ok {
			add("cmd/ws-mcp/dashboard.go: newDashboardHolders must use live CacheDir and captured executable")
		}
	}
	if fn := m.fn("cmd/ws-mcp/dashboard.go", "newDashboardHoldersWithCore"); fn != nil {
		validateDashboardHolders(fn, add)
	}
	if fn := m.fn("cmd/ws-mcp/dashboard.go", "dashboardStarters"); fn != nil {
		spawn, prep := false, false
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if (pkgCall(fn.f, call, selfSpawnModule+"/internal/wsdashboard", "SpawnDetachedContext") || pkgCall(fn.f, call, selfSpawnModule+"/internal/wsdashboard", "SpawnDetachedContextWithExit")) && len(call.Args) >= 5 && exprText(call.Args[1]) == "exe" && exprText(call.Args[3]) == "dir" && identIs(call.Args[4], "strict") && hasStr(call.Args[2], "--lock-wait") {
					spawn = true
				}
				if identIs(call.Fun, "prepareDashboardSuccessor") && len(call.Args) >= 5 && exprText(call.Args[1]) == "exe" && exprText(call.Args[2]) == "args" && exprText(call.Args[3]) == "dir" && identIs(call.Args[4], "strict") {
					prep = true
				}
			}
			return true
		})
		if !spawn || !prep {
			add("cmd/ws-mcp/dashboard.go: dashboardStarters must spawn/prepare exe with --lock-wait, args, dir and strict lifetime")
		}
	}
	if fn := m.fn("internal/wsdashboard/ensure.go", "DaemonArgs"); fn != nil {
		cl, ok := assignRHS(fn, "args").(*ast.CompositeLit)
		if !ok || len(cl.Elts) < 3 || !strIs(cl.Elts[0], "dashboard") || !strIs(cl.Elts[1], "--port") || !hasStr(fn.decl.Body, "--lan") || !hasStr(fn.decl.Body, "--build-time") {
			add("internal/wsdashboard/ensure.go: DaemonArgs must start with dashboard --port and retain --lan/--build-time")
		}
	}
	for _, s := range []struct{ name, field string }{{"EnsureHolder", "o.DrainOnly"}, {"Ensure", "m.opts.DrainOnly"}} {
		if fn := m.fn("internal/wsholdergo/ensure.go", s.name); fn != nil && !anyNode(fn.decl.Body, func(n ast.Node) bool {
			ifs, ok := n.(*ast.IfStmt)
			return ok && exprText(ifs.Cond) == s.field && anyNode(ifs.Body, func(c ast.Node) bool {
				ret, ok := c.(*ast.ReturnStmt)
				if !ok || len(ret.Results) != 2 || !identIs(ret.Results[0], "nil") {
					return false
				}
				call, ok := ret.Results[1].(*ast.CallExpr)
				return ok && identIs(call.Fun, "refusal") && len(call.Args) > 0 && strIs(call.Args[0], "drain_only")
			})
		}) {
			add("internal/wsholdergo/ensure.go: %s must refuse DrainOnly before any launch", s.name)
		}
	}
	if fn := m.fn("internal/wsholdergo/ensure.go", "ShardManagerFor"); fn != nil {
		kind, inst := false, false
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 {
				kind = kind || exprText(as.Lhs[0]) == "opts.Kind" && exprText(as.Rhs[0]) == "string(holderShard)"
				inst = inst || exprText(as.Lhs[0]) == "opts.InstanceID" && identIs(as.Rhs[0], "instance")
			}
			return true
		})
		if !kind || !inst {
			add("internal/wsholdergo/ensure.go: ShardManagerFor must assign shard kind and instance")
		}
	}
	if fn := m.fn("internal/holderhub/hub.go", "New"); fn != nil {
		if !anyNode(fn.decl.Body, func(n ast.Node) bool {
			cl, ok := n.(*ast.CompositeLit)
			return ok && exprText(fields(cl)["coreShards"]) == "o.RequireCoreShards"
		}) {
			add("internal/holderhub/hub.go: Hub.New must wire coreShards: o.RequireCoreShards")
		}
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ShardManager" && !m.gatedIf(fn.decl.Body, call, "o.RequireCoreShards") {
					add("internal/holderhub/hub.go: ShardManager discovery must be gated by !o.RequireCoreShards")
				}
			}
			return true
		})
	}
	if fn := m.fn("internal/holderhub/shards.go", "LaunchShard"); fn != nil {
		validateLaunchShard(fn, add)
	}
	for _, fn := range m.funcs {
		if fn.name == "launchStandaloneShard" {
			add("%s: legacy standalone shard selection is forbidden in production", fn.f.rel)
		}
	}
	for _, name := range []string{"Launch", "LaunchWith"} {
		if fn := m.fn("internal/wsholder/manager_launch.go", name); fn != nil && !anyNode(fn.decl.Body, func(n ast.Node) bool {
			ret, ok := n.(*ast.ReturnStmt)
			return ok && len(ret.Results) == 2 && strIs(ret.Results[0], "") && identIs(ret.Results[1], "ErrLegacyLaunchDisabled")
		}) {
			add("internal/wsholder/manager_launch.go: %s must refuse with ErrLegacyLaunchDisabled", name)
		}
	}
	if fn := m.fn("cmd/ws-mcp/main.go", "main"); fn != nil {
		want := map[string]string{"lock-remote-prune": "lockRemotePruneMain", "lock-remote-telemetry": "lockRemoteTelemetryMain", "lock-remote-worker": "lockRemoteWorkerMain", "lock-remote-payload": "lockRemotePayloadMain", "lock-bridge": "lockBridgeMain", "lock": "lockMain", "holder": "holderMain", "dashboard": "dashboardCommand", "daemon-start": "daemonStart"}
		found := map[string]bool{}
		sup, splash, relay := false, false, false
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			cc, ok := n.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, e := range cc.List {
				if s, ok := unquoteString(e); ok {
					if callee, ok := want[s]; ok && hasCallName(cc, callee) {
						found[s] = true
					}
					if s == "lock-supervisor" && hasPkgCall(cc, fn.f, selfSpawnModule+"/internal/wslock", "SupervisorMain") {
						sup = true
					}
				}
				if strings.HasSuffix(exprText(e), ".SubcommandName") && hasPkgCall(cc, fn.f, selfSpawnModule+"/internal/wssplash", "Main") {
					splash = true
				}
				if exprText(e) == "wsproctree.DashboardRelayCommand" {
					relay = darwinOnlyCall(cc, fn.f, selfSpawnModule+"/internal/wsdashboard", "DashboardRelayMain")
				}
			}
			return true
		})
		for lit, callee := range want {
			if !found[lit] {
				add("cmd/ws-mcp/main.go: %s dispatch must call %s", lit, callee)
			}
		}
		if !sup || !splash {
			add("cmd/ws-mcp/main.go: lock-supervisor and splash dispatch entry points must remain")
		}
		if !relay {
			add("cmd/ws-mcp/main.go: wsproctree.DashboardRelayCommand must dispatch wsdashboard.DashboardRelayMain only under runtime.GOOS == \"darwin\"")
		}
	}
	for _, s := range []struct {
		rel, fn, want string
		check         func(*guardFunc) bool
	}{
		{"cmd/ws-mcp/dashboard.go", "dashboardCommand", "run dashboardServeCommand", func(f *guardFunc) bool { return hasCallName(f.decl.Body, "dashboardServeCommand") }},
		{"cmd/ws-mcp/dashboard.go", "dashboardServeCommand", "capture os.Executable", func(f *guardFunc) bool { return hasPkgCall(f.decl.Body, f.f, "os", "Executable") }},
		{"cmd/ws-mcp/proxy.go", "applyLANChange", "restart from os.Executable through dashboardStarters", func(f *guardFunc) bool {
			return hasPkgCall(f.decl.Body, f.f, "os", "Executable") && hasCallName(f.decl.Body, "dashboardStarters")
		}},
		{"cmd/ws-mcp/proxy.go", "daemonStart", "run daemonStartWithEnsure", func(f *guardFunc) bool { return hasCallName(f.decl.Body, "daemonStartWithEnsure") }},
		{"cmd/ws-mcp/proxy.go", "daemonStartWithEnsure", "start from os.Executable through dashboardStarters", func(f *guardFunc) bool {
			return hasPkgCall(f.decl.Body, f.f, "os", "Executable") && hasCallName(f.decl.Body, "dashboardStarters")
		}},
	} {
		if fn := m.fn(s.rel, s.fn); fn != nil && !s.check(fn) {
			add("%s: %s must %s", s.rel, s.fn, s.want)
		}
	}
}
func validateDashboardHolders(fn *guardFunc, add func(string, ...any)) {
	body := fn.decl.Body
	var bases, vals []string
	var kpos []token.Pos
	ast.Inspect(body, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 {
			if sel, ok := as.Lhs[0].(*ast.SelectorExpr); ok && sel.Sel.Name == "Kind" {
				v, _ := unquoteString(as.Rhs[0])
				bases, vals, kpos = append(bases, exprText(sel.X)), append(vals, v), append(kpos, as.Pos())
			}
		}
		return true
	})
	if len(bases) != 2 || bases[0] != "ptyOpts" || vals[0] != "pty" || bases[1] != "drainOpts" || vals[1] != "pty" {
		add("cmd/ws-mcp/dashboard.go: holder kinds must be ptyOpts.Kind=\"pty\" then drainOpts.Kind=\"pty\"")
	}
	ast.Inspect(body, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if _, has := fields(cl)["Kind"]; has {
			add("cmd/ws-mcp/dashboard.go: EnsureOptions composite must not set Kind directly")
		}
		if sel, ok := cl.Type.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && fn.f.imports[id.Name] == selfSpawnModule+"/internal/holderhub" && sel.Sel.Name == "Options" {
				f := fields(cl)
				if !identIs(f["Legacy"], "holders") || !identIs(f["Core"], "coreManager") || !identIs(f["PTY"], "ptyManager") || !identIs(f["RequireCoreShards"], "true") {
					add("cmd/ws-mcp/dashboard.go: holderhub.Options must wire Legacy, Core, PTY and RequireCoreShards: true")
				}
			}
		}
		return true
	})
	var gate *ast.IfStmt
	anyNode(body, func(n ast.Node) bool {
		ifs, ok := n.(*ast.IfStmt)
		if ok && exprText(ifs.Cond) == "filepath.Clean(opts.CacheDir)!=filepath.Clean(dir)" {
			gate = ifs
		}
		return gate != nil
	})
	if gate == nil || !anyNode(gate.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 || !identIs(as.Lhs[0], "drainOpts") {
			return false
		}
		cl, ok := as.Rhs[0].(*ast.CompositeLit)
		if !ok {
			return false
		}
		f := fields(cl)
		return identIs(f["CacheDir"], "dir") && exprText(f["Executable"]) == "opts.Executable" && exprText(f["Observe"]) == "opts.Observe" && identIs(f["DrainOnly"], "true")
	}) {
		add("cmd/ws-mcp/dashboard.go: legacy drain managers must be gated by Clean(CacheDir)!=Clean(dir) and use DrainOnly options with CacheDir dir")
	}
	type nm struct {
		call     *ast.CallExpr
		arg, lhs string
		pos      token.Pos
	}
	var nms []nm
	ast.Inspect(body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Rhs) != 1 {
			return true
		}
		call, ok := as.Rhs[0].(*ast.CallExpr)
		if !ok || !pkgCall(fn.f, call, selfSpawnModule+"/internal/wsholdergo", "NewManager") || len(call.Args) != 1 {
			return true
		}
		lhs := ""
		for _, l := range as.Lhs {
			if p := exprText(l); p != "" && p != "_" && p != "err" {
				lhs = p
				break
			}
		}
		nms = append(nms, nm{call, exprText(call.Args[0]), lhs, call.Pos()})
		return true
	})
	expect := [][2]string{{"opts", "coreManager"}, {"ptyOpts", "ptyManager"}, {"drainOpts", "hubOpts.LegacyCore"}, {"drainOpts", "hubOpts.LegacyPTY"}}
	if len(nms) != 4 {
		add("cmd/ws-mcp/dashboard.go: newDashboardHoldersWithCore must have 4 wsholdergo.NewManager calls (got %d)", len(nms))
	}
	for i := 0; i < len(nms) && i < len(expect); i++ {
		if nms[i].arg != expect[i][0] || nms[i].lhs != expect[i][1] {
			add("cmd/ws-mcp/dashboard.go: NewManager #%d must be %s = NewManager(%s)", i+1, expect[i][1], expect[i][0])
		}
	}
	if len(nms) == 4 && len(kpos) == 2 {
		if !(kpos[0] < nms[1].pos) || !(nms[2].pos < kpos[1] && kpos[1] < nms[3].pos) {
			add("cmd/ws-mcp/dashboard.go: pty/drain Kind must be assigned before the corresponding manager")
		}
		if gate != nil {
			inGate := func(c *ast.CallExpr) bool { return c.Pos() >= gate.Body.Pos() && c.End() <= gate.Body.End() }
			if inGate(nms[0].call) || inGate(nms[1].call) || !inGate(nms[2].call) || !inGate(nms[3].call) {
				add("cmd/ws-mcp/dashboard.go: Core/PTY managers must be outside and legacy drain managers inside the drain gate")
			}
		}
	}
	if !identIs(assignRHS(fn, "ptyOpts"), "opts") || !hasPkgCall(body, fn.f, selfSpawnModule+"/internal/holderhub", "New") {
		add("cmd/ws-mcp/dashboard.go: newDashboardHoldersWithCore must copy opts for pty and call holderhub.New")
	}
}

func guardModelViolations(m *guardModel) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	allowed := map[ast.Node]string{}
	allow := func(n ast.Node, role string) {
		if n != nil {
			allowed[n] = role
		}
	}
	m.validateRoles(add, allow)
	m.validateGates(add)
	for _, ev := range m.detectSelfSpawns() {
		if _, ok := allowed[ev.Node]; !ok {
			add("%s: unlisted self spawn in %s (%s)", ev.File, ev.Func, ev.Sink)
		}
	}
	sort.Strings(out)
	return out
}
func guardSelfSpawns(files map[string]string) []string {
	m, err := parseGuard(files)
	if err != nil {
		return []string{err.Error()}
	}
	return guardModelViolations(m)
}
func guardReadProduction(root string) (map[string]string, error) {
	files := map[string]string{}
	for _, sub := range []string{"cmd/ws-mcp", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(sub)), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if n := d.Name(); n == "testdata" || n == "vendor" || n == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(rel)] = string(raw)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}
func guardRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if p := filepath.Dir(dir); p != dir {
			dir = p
		} else {
			t.Fatal("go.mod not found")
		}
	}
}

var requiredFiles = []string{
	"cmd/ws-mcp/dashboard.go", "cmd/ws-mcp/proxy.go", "cmd/ws-mcp/holder_lock.go", "cmd/ws-mcp/agent_mcp.go", "cmd/ws-mcp/hosted_cli.go", "cmd/ws-mcp/main.go",
	"cmd/ws-mcp/lock_remote_worker.go", "cmd/ws-mcp/lock_remote_prune_worker.go", "cmd/ws-mcp/lock_remote_tunnel.go", "cmd/ws-mcp/lock_remote_telemetry_stream.go",
	"internal/wsholdergo/bootstrap.go", "internal/wsholdergo/ensure.go", "internal/holderhub/hub.go", "internal/holderhub/shards.go",
	"internal/wsdashboard/spawn_unix.go", "internal/wsdashboard/spawn_windows.go", "internal/wsdashboard/spawn_relay_main_darwin.go",
}
var requiredFuncs = []string{
	"cmd/ws-mcp/dashboard.go:newDashboardHolders", "cmd/ws-mcp/dashboard.go:newDashboardHoldersWithCore", "cmd/ws-mcp/dashboard.go:dashboardStarters",
	"cmd/ws-mcp/dashboard.go:dashboardCommand", "cmd/ws-mcp/dashboard.go:dashboardServeCommand", "cmd/ws-mcp/proxy.go:applyLANChange",
	"cmd/ws-mcp/proxy.go:daemonStart", "cmd/ws-mcp/proxy.go:daemonStartWithEnsure", "cmd/ws-mcp/holder_lock.go:Start",
	"cmd/ws-mcp/holder_lock.go:newHolderLockStarter", "cmd/ws-mcp/holder.go:holderMain", "cmd/ws-mcp/agent_mcp.go:agentMCPCommand",
	"cmd/ws-mcp/hosted_cli.go:run", "cmd/ws-mcp/main.go:main", "internal/wsholdergo/bootstrap.go:launchCore",
	"internal/wsholdergo/ensure.go:EnsureHolder", "internal/wsholdergo/ensure.go:EnsureCoreHolder", "internal/wsholdergo/ensure.go:Ensure",
	"internal/wsholdergo/ensure.go:ensureLockedResult", "internal/wsholdergo/ensure.go:ShardManagerFor",
	"internal/holderhub/hub.go:New", "internal/holderhub/shards.go:LaunchShard",
	"internal/wsdashboard/spawn_unix.go:startDetachedWithPipes", "internal/wsdashboard/spawn_windows.go:startDetachedWithEnvironment",
	"internal/wsdashboard/spawn_relay_main_darwin.go:startRelayDaemon",
	"internal/wsdashboard/ensure.go:DaemonArgs", "internal/execjob/hosted_lock.go:lockedArgv", "internal/execjob/hosted_probe.go:probeArgv",
	"cmd/ws-mcp/lock_remote_worker.go:lockRemoteWorkerWithDeps", "cmd/ws-mcp/lock_remote_prune_worker.go:startRemotePruneWith",
	"cmd/ws-mcp/lock_remote_tunnel.go:dialLockRemoteWorker", "cmd/ws-mcp/lock_remote_telemetry_stream.go:attemptRemoteTelemetry",
	"cmd/ws-mcp/lock_remote_controller.go:attemptLockRemoteController", "internal/wslockremote/sync_rsync.go:pushRsync",
}

func TestSelfSpawnGuard(t *testing.T) {
	files, err := guardReadProduction(guardRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	var v []string
	for _, rel := range requiredFiles {
		if files[rel] == "" {
			v = append(v, "required production file missing: "+rel)
		}
	}
	m, err := parseGuard(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range requiredFuncs {
		rel, name, _ := strings.Cut(key, ":")
		if m.fn(rel, name) == nil {
			v = append(v, "required production function missing: "+key)
		}
	}
	v = append(v, guardModelViolations(m)...)
	if len(v) > 0 {
		t.Fatalf("self-spawn guard violations:\n%s", strings.Join(v, "\n"))
	}
}

func TestSelfSpawnDetectionFixtures(t *testing.T) {
	files := map[string]string{
		"cmd/ws-mcp/fixture.go": `package main; import (o "os"; x "os/exec"; "syscall"; "context"; w "github.com/kang-sw/devenv/internal/wsexec")
func aliasExe() { exe, _ := o.Executable(); _ = x.Command(exe, "serve") }
func argsZero() { self := o.Args[0]; _ = x.Command(self) }
func runPath(p string) { _ = x.Command(p) }
func namedSelf() { self, _ := o.Executable(); runPath(self) }
func selfArgv() []string { exe, _ := o.Executable(); return []string{exe, "run"} }
func argvWrapper() { argv := selfArgv(); _ = x.Command(argv[0], argv[1:]...) }
type carrier struct{ Executable string }
func structCarrier() { exe, _ := o.Executable(); c := carrier{Executable: exe}; _ = x.Command(c.Executable) }
type unrelated struct{ Executable string }
func unrelatedField() { u := unrelated{Executable: "go"}; _ = x.Command(u.Executable) }
func unrelatedParam(u unrelated) { _ = x.Command(u.Executable) }
type HostedOptions struct{ LockBinary string }
type Hosted struct{ opts HostedOptions }
func nestedCarrier(h *Hosted) { _ = x.Command(h.opts.LockBinary, "dashboard") }
type unrelatedHost struct{ opts unrelated }
func unrelatedNested(h *unrelatedHost) { _ = x.Command(h.opts.Executable) }
func literalSelf() { _ = x.Command("ws-mcp.exe", "lock") }
func arbitrary(payload []string) { _ = x.Command(payload[0], payload[1:]...) }
func shellSelf() { exe, _ := o.Executable(); _ = x.Command("/bin/sh", "-c", exe) }
func benignInspect() { exe, _ := o.Executable(); _ = x.Command("go", "version", "-m", exe) }
func copyArg() { exe, _ := o.Executable(); _ = x.Command("cp", exe, exe+".bak") }
func envSelf() { exe, _ := o.Executable(); _ = x.Command("/usr/bin/env", exe, "dashboard") }
func shadowParam(exe string) { _ = x.Command(exe) }
func shadowBlock() { exe, _ := o.Executable(); if len(exe) > 0 { exe := "go"; _ = x.Command(exe) } }
func startProc() { exe, _ := o.Executable(); _, _ = o.StartProcess(exe, []string{exe}, nil) }
func syscallExec() { exe, _ := o.Executable(); _ = syscall.Exec(exe, []string{exe}, nil) }
func syscallStart() { exe, _ := o.Executable(); _, _ = syscall.StartProcess(exe, []string{exe}, nil) }
func wsCmd() { env := []string{"A=1"}; exe, _ := o.Executable(); _ = w.Command(env, exe, "lock") }
func wsCmdCtx(ctx context.Context) { env := []string{"A=1"}; exe, _ := o.Executable(); _ = w.CommandContext(ctx, env, exe, "lock") }
func wsEnvOnly() { exe, _ := o.Executable(); _ = w.Command([]string{exe}, "git", "status") }
func wsCtxEnvOnly(ctx context.Context) { exe, _ := o.Executable(); _ = w.CommandContext(ctx, []string{exe}, "git") }`,
		"internal/wsfix/spawn_windows.go": `package wsfix; import ("os"; "os/exec")
func windowsLiteral() { exe, _ := os.Executable(); _ = &exec.Cmd{Path: exe} }`,
	}
	m, err := parseGuard(files)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, h := range m.detectSelfSpawns() {
		got[h.File+"|"+h.Func+"|"+h.Sink] = true
	}
	for _, w := range []string{
		"cmd/ws-mcp/fixture.go|aliasExe|os/exec.Command", "cmd/ws-mcp/fixture.go|argsZero|os/exec.Command",
		"cmd/ws-mcp/fixture.go|namedSelf|wrapper:runPath", "cmd/ws-mcp/fixture.go|argvWrapper|os/exec.Command",
		"cmd/ws-mcp/fixture.go|structCarrier|os/exec.Command", "cmd/ws-mcp/fixture.go|literalSelf|os/exec.Command",
		"cmd/ws-mcp/fixture.go|nestedCarrier|os/exec.Command", "cmd/ws-mcp/fixture.go|envSelf|os/exec.Command",
		"cmd/ws-mcp/fixture.go|shellSelf|os/exec.Command", "cmd/ws-mcp/fixture.go|startProc|os.StartProcess",
		"cmd/ws-mcp/fixture.go|syscallExec|syscall.Exec", "cmd/ws-mcp/fixture.go|syscallStart|syscall.StartProcess",
		"cmd/ws-mcp/fixture.go|wsCmd|wsexec.Command", "cmd/ws-mcp/fixture.go|wsCmdCtx|wsexec.CommandContext",
		"internal/wsfix/spawn_windows.go|windowsLiteral|os/exec.Cmd",
	} {
		if !got[w] {
			t.Errorf("missing detected self spawn %s (got %v)", w, got)
		}
	}
	for _, neg := range []string{
		"cmd/ws-mcp/fixture.go|arbitrary|os/exec.Command", "cmd/ws-mcp/fixture.go|unrelatedField|os/exec.Command",
		"cmd/ws-mcp/fixture.go|unrelatedParam|os/exec.Command", "cmd/ws-mcp/fixture.go|unrelatedNested|os/exec.Command",
		"cmd/ws-mcp/fixture.go|benignInspect|os/exec.Command",
		"cmd/ws-mcp/fixture.go|copyArg|os/exec.Command", "cmd/ws-mcp/fixture.go|shadowParam|os/exec.Command",
		"cmd/ws-mcp/fixture.go|shadowBlock|os/exec.Command", "cmd/ws-mcp/fixture.go|wsEnvOnly|wsexec.Command",
		"cmd/ws-mcp/fixture.go|wsCtxEnvOnly|wsexec.CommandContext",
	} {
		if got[neg] {
			t.Errorf("non-spawn treated as self spawn: %s (got %v)", neg, got)
		}
	}
}

func TestSelfSpawnRoleFixtures(t *testing.T) {
	accept := func(name string, files map[string]string) {
		t.Helper()
		if v := guardSelfSpawns(files); len(v) != 0 {
			t.Errorf("valid %s rejected: %v", name, v)
		}
	}
	reject := func(name string, files map[string]string) {
		t.Helper()
		m, err := parseGuard(files)
		if err != nil {
			t.Errorf("%s fixture does not parse: %v", name, err)
			return
		}
		if v := guardModelViolations(m); len(v) == 0 {
			t.Errorf("%s accepted", name)
		}
	}
	t.Run("new_self_spawn_and_same_site_mutations_fail_closed", func(t *testing.T) {
		reject("new self spawn", map[string]string{"cmd/ws-mcp/other.go": `package main; import ("os"; "os/exec"); func launch() { exe, _ := os.Executable(); _ = exec.Command(exe) }`})
		prune := `package main; import ("os"; "os/exec"); func startRemotePruneWith(raw []byte) { self, err := os.Executable(); if err == nil { cmd := exec.Command(self, "lock-remote-prune", string(raw)); _ = cmd } }`
		accept("prune exception", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": prune})
		reject("mutated prune", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": strings.Replace(prune, `"lock-remote-prune"`, `"other-subcommand"`, 1)})
		reject("extra prune spawn", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": strings.Replace(prune, `_ = cmd`, `_ = exec.Command(self, "again")`, 1)})
		reject("extra prune cmd literal", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": strings.Replace(prune, `_ = cmd`, `_ = cmd; extra := &exec.Cmd{Path: self, Args: []string{self, "dashboard"}}; _ = extra.Start()`, 1)})
		relay := `package wsdashboard; import ("os"; "os/exec"); const RelayFDFlag = "--relay-fd"; func startRelayDaemon(args []string) *exec.Cmd { self, err := os.Executable(); if err != nil { return nil }; cmd := exec.Command(self, "dashboard", RelayFDFlag); cmd.Args = append(cmd.Args, args...); return cmd }`
		const relayRel = "internal/wsdashboard/spawn_relay_main_darwin.go"
		accept("dashboard relay", map[string]string{relayRel: relay})
		reject("relay holder child", map[string]string{relayRel: strings.Replace(relay, `"dashboard"`, `"holder"`, 1)})
		reject("relay without fd flag", map[string]string{relayRel: strings.Replace(relay, `RelayFDFlag)`, `"--port")`, 1)})
		reject("relay argv rewrite", map[string]string{relayRel: strings.Replace(relay, `append(cmd.Args, args...)`, `append([]string{self, "holder"}, args...)`, 1)})
		reject("extra relay spawn", map[string]string{relayRel: strings.Replace(relay, `return cmd }`, `_ = exec.Command(self, "lock"); return cmd }`, 1)})
		mainGo := func(gate string) map[string]string {
			return map[string]string{"cmd/ws-mcp/main.go": `package main; import ("os"; "runtime"; "github.com/kang-sw/devenv/internal/wsdashboard"; "github.com/kang-sw/devenv/internal/wsproctree"); func main() { switch os.Args[1] { case wsproctree.DashboardRelayCommand: if ` + gate + ` { _ = wsdashboard.DashboardRelayMain(os.Args[2:]) } } }`}
		}
		relayDispatch := func(gate string) bool {
			m, err := parseGuard(mainGo(gate))
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range guardModelViolations(m) {
				if strings.Contains(v, "DashboardRelayCommand") {
					return false
				}
			}
			return true
		}
		if !relayDispatch(`runtime.GOOS == "darwin"`) || relayDispatch(`runtime.GOOS != "windows"`) || relayDispatch(`true`) {
			t.Error("relay dispatch must be accepted only under runtime.GOOS == \"darwin\"")
		}
	})
	t.Run("holder_lock_native_fallback_predicate", func(t *testing.T) {
		good := `package main; import ("os"; "context"; "os/exec")
func newHolderLockStarter() *holderLockStarter { s := &holderLockStarter{}; path, err := os.Executable(); if err == nil { s.identity.Path = path }; return s }
type holderLockStarter struct { identity struct{ Path string } }
func (s *holderLockStarter) matches(path string) bool { return true }
func (s *holderLockStarter) Start(ctx context.Context, spec Spec) error { if spec.Mode != "pipe" || len(spec.Argv) < 2 || spec.Argv[1] != "lock" || !s.matches(spec.Argv[0]) { return s.native.Start(ctx, spec) }; if spec.Cwd == "" { spec.Cwd = s.dir }; return startHolderLock(ctx, spec) }`
		accept("holder lock gate", map[string]string{"cmd/ws-mcp/holder_lock.go": good})
		for _, mut := range []string{
			strings.Replace(good, `spec.Mode != "pipe" || `, ``, 1), strings.Replace(good, ` || spec.Argv[1] != "lock"`, ``, 1),
			strings.Replace(good, `!s.matches(spec.Argv[0])`, `true`, 1), strings.Replace(good, `"lock"`, `"serve"`, 1),
		} {
			reject("mutated holder lock gate", map[string]string{"cmd/ws-mcp/holder_lock.go": mut})
		}
		reject("extra holder lock spawn", map[string]string{"cmd/ws-mcp/holder_lock.go": strings.Replace(good, `return s.native.Start(ctx, spec)`, `_ = exec.Command("ws-mcp", "dashboard"); return s.native.Start(ctx, spec)`, 1)})
	})
	t.Run("dashboard_kinds_drain_and_bootstrap_argv_mutations", func(t *testing.T) {
		gate := "filepath.Clean(opts.CacheDir) != filepath.Clean(dir)"
		dash := func(g string, rc, dOnly bool, ptyKind string, dKind bool) string {
			req, drain := "true", "true"
			if !rc {
				req = "false"
			}
			if !dOnly {
				drain = "false"
			}
			kind := ""
			if dKind {
				kind = `drainOpts.Kind = "pty";`
			}
			return `package main; import ("path/filepath"; "github.com/kang-sw/devenv/internal/holderhub"; "github.com/kang-sw/devenv/internal/wsholdergo")
func newDashboardHoldersWithCore(dir string, logw any, execLink any, opts wsholdergo.EnsureOptions) *holderhub.Hub { holders := wsholder.New(); coreManager, err := wsholdergo.NewManager(opts); _ = err; ptyOpts := opts; ptyOpts.Kind = "` + ptyKind + `"; ptyManager, err := wsholdergo.NewManager(ptyOpts); _ = err; hubOpts := holderhub.Options{Legacy: holders, Core: coreManager, PTY: ptyManager, RequireCoreShards: ` + req + `}; if ` + g + ` { drainOpts := wsholdergo.EnsureOptions{CacheDir: dir, Executable: opts.Executable, Observe: opts.Observe, DrainOnly: ` + drain + `}; hubOpts.LegacyCore, err = wsholdergo.NewManager(drainOpts); _ = err; ` + kind + ` hubOpts.LegacyPTY, err = wsholdergo.NewManager(drainOpts); _ = err }; hub := holderhub.New(hubOpts); _ = hub; return hub }`
		}
		accept("dashboard holders", map[string]string{"cmd/ws-mcp/dashboard.go": dash(gate, true, true, "pty", true)})
		for name, bad := range map[string]string{"ungated": dash("true", true, true, "pty", true), "no-require": dash(gate, false, true, "pty", true), "no-drainonly": dash(gate, true, false, "pty", true), "pty-kind": dash(gate, true, true, "core", true), "drain-kind": dash(gate, true, true, "pty", false)} {
			reject("mutated dashboard "+name, map[string]string{"cmd/ws-mcp/dashboard.go": bad})
		}
		reject("post-literal RequireCoreShards", map[string]string{"cmd/ws-mcp/dashboard.go": strings.Replace(dash(gate, true, true, "pty", true), `hub := holderhub.New(hubOpts)`, `hubOpts.RequireCoreShards = false; hub := holderhub.New(hubOpts)`, 1)})
		bootstrap := `package wsholdergo; import "os/exec"
func launchCore(ctx context.Context, dir string, o EnsureOptions) (Record, error) { k := holderKind(o.Kind); args := []string{"holder", "serve", "--kind=" + string(k), "--cache-dir=" + dir, "--idle-grace=" + idle.String(), "--unconsumed-grace=" + unconsumed.String()}; if k.isShard() { args = append(args, "--instance-id="+o.InstanceID); args = append(args, "--shard-adapter="+o.ShardAdapter) }; cmd := exec.Command(o.Executable.Path, args...); return Record{}, cmd.Err }`
		accept("holder bootstrap", map[string]string{"internal/wsholdergo/bootstrap.go": bootstrap})
		for _, mut := range []string{
			strings.Replace(bootstrap, `"serve", `, ``, 1), strings.Replace(bootstrap, `"--kind=" + string(k)`, `"--kind=core"`, 1),
			strings.Replace(bootstrap, `k := holderKind(o.Kind)`, `k := holderKind("core")`, 1),
			strings.Replace(bootstrap, `return Record{}, cmd.Err`, `extra := &exec.Cmd{Path: o.Executable.Path}; _ = extra; return Record{}, cmd.Err`, 1),
		} {
			reject("mutated bootstrap", map[string]string{"internal/wsholdergo/bootstrap.go": mut})
		}
	})
	t.Run("shared_bootstrap_and_shards_gates", func(t *testing.T) {
		reject("shared bootstrap NewManager", map[string]string{"cmd/ws-mcp/bootstrap.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func sharedBootstrap(opts wsholdergo.EnsureOptions) { _, _ = wsholdergo.NewManager(opts) }`})
		reject("direct EnsureHolder shard", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func bypass(ctx context.Context, dir string) { _, _ = wsholdergo.EnsureHolder(ctx, wsholdergo.EnsureOptions{CacheDir: dir, Kind: "shard", InstanceID: "00000000000000000000000000000001", ShardAdapter: "framed"}) }`})
		reject("direct EnsureCoreHolder", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func bypass(ctx context.Context) { _, _ = wsholdergo.EnsureCoreHolder(ctx, wsholdergo.EnsureOptions{Kind: "shard"}) }`})
		reject("package EnsureHolder", map[string]string{"internal/wsholdergo/rogue.go": `package wsholdergo; func bypass(ctx context.Context) { _, _ = EnsureHolder(ctx, EnsureOptions{Kind: "shard"}) }`})
		reject("aliased EnsureHolder shard", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func bypass(ctx context.Context, dir string) { ensure := wsholdergo.EnsureHolder; _, _ = ensure(ctx, wsholdergo.EnsureOptions{CacheDir: dir, Kind: "shard", InstanceID: "00000000000000000000000000000001", ShardAdapter: "framed"}) }`})
		reject("aliased EnsureCoreHolder", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func bypass(ctx context.Context) { ensure := wsholdergo.EnsureCoreHolder; _, _ = ensure(ctx, wsholdergo.EnsureOptions{Kind: "shard"}) }`})
		reject("internal EnsureHolder alias", map[string]string{"internal/wsholdergo/rogue.go": `package wsholdergo; func bypass(ctx context.Context, dir string) { ensure := EnsureHolder; _, _ = ensure(ctx, EnsureOptions{CacheDir: dir, Kind: "shard", InstanceID: "00000000000000000000000000000001", ShardAdapter: "framed"}) }`})
		reject("unqualified launchCore", map[string]string{"internal/wsholdergo/rogue.go": `package wsholdergo; func rogue(ctx context.Context, dir string, o EnsureOptions) { _, _ = launchCore(ctx, dir, o) }`})
		reject("internal launchCore alias", map[string]string{"internal/wsholdergo/rogue.go": `package wsholdergo; func rogue(ctx context.Context, dir string, o EnsureOptions) { launch := launchCore; _, _ = launch(ctx, dir, o) }`})
		reject("aliased NewManager", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func rogue(opts wsholdergo.EnsureOptions) { nm := wsholdergo.NewManager; _, _ = nm(opts) }`})
		reject("internal NewManager alias", map[string]string{"internal/wsholdergo/rogue.go": `package wsholdergo; func rogue(o EnsureOptions) { nm := NewManager; _, _ = nm(o) }`})
		reject("aliased ShardManagerFor", map[string]string{"cmd/ws-mcp/rogue.go": `package main; func rogue(m *Manager) { sm := m.ShardManagerFor; _, _ = sm("i", "") }`})
		reject("direct SpawnDetached", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import ws "github.com/kang-sw/devenv/internal/wsdashboard"; func rogue(exe string, args []string, dir string) { _ = ws.SpawnDetached(exe, args, dir) }`})
		reject("direct SpawnDetachedContext", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import ws "github.com/kang-sw/devenv/internal/wsdashboard"; func rogue(ctx context.Context, exe string, args []string, dir string) { _ = ws.SpawnDetachedContext(ctx, exe, args, dir, true) }`})
		reject("direct SpawnDetachedContextWithExit", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import ws "github.com/kang-sw/devenv/internal/wsdashboard"; func rogue(ctx context.Context, exe string, args []string, dir string) { _, _ = ws.SpawnDetachedContextWithExit(ctx, exe, args, dir, true) }`})
		reject("RequireCoreShards reassigned", map[string]string{"cmd/ws-mcp/rogue.go": `package main; import "github.com/kang-sw/devenv/internal/holderhub"; func rogue() { o := holderhub.Options{RequireCoreShards: true}; o.RequireCoreShards = false; _ = o }`})
		reject("launchCore in ensure.go new function", map[string]string{"internal/wsholdergo/ensure.go": `package wsholdergo; func ensureLockedResult() {}; func rogue(ctx context.Context, dir string, o EnsureOptions) { _, _ = launchCore(ctx, dir, o) }`})
		hub := `package holderhub; import "github.com/kang-sw/devenv/internal/wsholdergo"
func New(o Options) *Hub { var d *wsholdergo.Manager; if !o.RequireCoreShards && o.Core != nil { d, _ = o.Core.ShardManager("") }; h := &Hub{coreShards: o.RequireCoreShards}; _ = d; return h }`
		accept("Hub.New gate", map[string]string{"internal/holderhub/hub.go": hub})
		for _, mut := range []string{
			strings.Replace(hub, "if !o.RequireCoreShards && o.Core != nil {", "if o.Core != nil {", 1),
			strings.Replace(hub, "!o.RequireCoreShards", "o.RequireCoreShards", 1),
			strings.Replace(hub, "coreShards: o.RequireCoreShards", "coreShards: true", 1),
		} {
			reject("mutated Hub.New gate", map[string]string{"internal/holderhub/hub.go": mut})
		}
		shards := `package holderhub
func (h *Hub) LaunchShard(spec, key any) (string, error) { if h.opts.RequireCoreShards { return h.CoreShardHost().LaunchShard(spec, key) }; return h.launchStandaloneShard(spec, key) }
func (h *Hub) launchStandaloneShard(spec, key any) (string, error) { m, e := h.opts.Core.ShardManagerFor("i", ""); _ = m; return "", e }`
		phase3 := `package holderhub; func (h *Hub) LaunchShard(spec, key any) (string, error) { return h.CoreShardHost().LaunchShard(spec, key) }`
		failClosed := `package holderhub; func (h *Hub) LaunchShard(spec, key any) (string, error) { if !h.opts.RequireCoreShards { return "", errCoreShardsRequired }; return h.CoreShardHost().LaunchShard(spec, key) }`
		accept("phase-3 LaunchShard", map[string]string{"internal/holderhub/shards.go": phase3})
		accept("fail-closed LaunchShard", map[string]string{"internal/holderhub/shards.go": failClosed})
		reject("legacy gated LaunchShard", map[string]string{"internal/holderhub/shards.go": shards})
		reject("legacy LaunchShard call site", map[string]string{"internal/holderhub/shards.go": `package holderhub; func (h *Hub) LaunchShard(spec, key any) (string, error) { return h.launchStandaloneShard(spec, key) }`})
		reject("legacy standalone declaration", map[string]string{"internal/holderhub/shards.go": `package holderhub; func (h *Hub) launchStandaloneShard(spec, key any) (string, error) { return "", nil }`})
		for name, mut := range map[string]string{
			"ungated":              strings.Replace(failClosed, "if !h.opts.RequireCoreShards {", "if true {", 1),
			"negated":              strings.Replace(failClosed, "if !h.opts.RequireCoreShards {", "if h.opts.RequireCoreShards {", 1),
			"nil-fail-closed":      strings.Replace(failClosed, "errCoreShardsRequired", "nil", 1),
			"fallback-fail-closed": strings.Replace(failClosed, "return \"\", errCoreShardsRequired", "return h.launchStandaloneShard(spec, key)", 1),
			"extra-manager":        phase3 + `; func leak(h *Hub) { _, _ = h.opts.Core.ShardManagerFor("i", "") }`,
			"fallthrough":          strings.Replace(phase3, "return h.CoreShardHost().LaunchShard(spec, key)", "_, _ = h.CoreShardHost().LaunchShard(spec, key); return \"\", nil", 1),
			"err_fallback":         strings.Replace(phase3, "return h.CoreShardHost().LaunchShard(spec, key)", "id, err := h.CoreShardHost().LaunchShard(spec, key); if err == nil { return id, nil }; return \"\", err", 1),
			"standalone-caller":    phase3 + `; func leakStandalone(h *Hub) { _, _ = h.launchStandaloneShard(nil, nil) }`,
			"standalone-in-launch": `package holderhub; func (h *Hub) LaunchShard(spec, key any) (string, error) { if h.opts.RequireCoreShards { return h.CoreShardHost().LaunchShard(spec, key) }; return h.launchStandaloneShard(spec, key) }`,
			"core-caller":          phase3 + `; func leakCore(h *Hub) { _, _ = h.CoreShardHost().LaunchShard(nil, nil) }`,
			"phase3-fallthrough":   `package holderhub; func (h *Hub) LaunchShard(spec, key any) (string, error) { id, err := h.CoreShardHost().LaunchShard(spec, key); if err == nil { return id, nil }; return "", err }`,
		} {
			reject("mutated LaunchShard "+name, map[string]string{"internal/holderhub/shards.go": mut})
		}
	})
	t.Run("serve_stdio_and_remote_role_mutations", func(t *testing.T) {
		agent := `package main; import "path/filepath"
func agentMCPCommand(root, _ string) (Cmd, error) { cmd, err := hostedMCPCommand(root); launcher := filepath.Join(cmd.Plugin, "bin", "ws-mcp-launcher.py"); cmd.Command = python; cmd.Args = append(prefix, launcher, "serve", "--stdio"); return cmd, err }`
		accept("agent serve --stdio", map[string]string{"cmd/ws-mcp/agent_mcp.go": agent})
		reject("mutated serve", map[string]string{"cmd/ws-mcp/agent_mcp.go": strings.Replace(agent, `"--stdio"`, `"--hosted"`, 1)})
		hosted := `package main
func (c *hostedCLI) run() int { switch args[0] { case "doctor", "smoke", "serve": var stdio bool; if args[0] == "serve" { fs.BoolVar(&stdio, "stdio", false, "serve MCP over stdin/stdout"); if !stdio { return c.failed("serve", fmt.Errorf("only --stdio is supported")) }; server := c.server("."); server.ServeStdio(c.ctx, c.input(), c.stdout); return 0 } }; return 0 }`
		accept("hosted serve --stdio", map[string]string{"cmd/ws-mcp/hosted_cli.go": hosted})
		reject("removed serve parsing", map[string]string{"cmd/ws-mcp/hosted_cli.go": strings.Replace(hosted, `"serve"`, `"doctor"`, 1)})
		reject("mutated serve flag", map[string]string{"cmd/ws-mcp/hosted_cli.go": strings.Replace(hosted, `fs.BoolVar(&stdio, "stdio"`, `fs.BoolVar(&stdio, "mcp"`, 1)})
	})
	t.Run("extra_spawns_in_classified_roles_fail_closed", func(t *testing.T) {
		dialBase := `package main; import "os"
func dialLockRemoteWorker() { self, _ := os.Executable(); args := []string{"lock-remote-worker"}; _ = buildLockRemoteWorkerSSHArgs(args...); _ = self }`
		accept("dial role baseline", map[string]string{"cmd/ws-mcp/lock_remote_tunnel.go": dialBase})
		dialGood := `package main; import "os/exec"
func dialLockRemoteWorker() { args := []string{"lock-remote-worker"}; _ = buildLockRemoteWorkerSSHArgs(args...); cmd := exec.Command("ws-mcp", "dashboard"); _ = cmd.Start() }`
		reject("dial direct spawn", map[string]string{"cmd/ws-mcp/lock_remote_tunnel.go": dialGood})
		dialWrapper := `package main; import ("os"; "os/exec")
func helper(exe string) { _ = exec.Command(exe) }
func dialLockRemoteWorker() { self, _ := os.Executable(); args := []string{"lock-remote-worker"}; _ = buildLockRemoteWorkerSSHArgs(args...); helper(self) }`
		reject("dial wrapper spawn", map[string]string{"cmd/ws-mcp/lock_remote_tunnel.go": dialWrapper})
		workerBase := `package main; import "os"
func lockRemoteWorkerWithDeps() { self, err := os.Executable(); _ = err; work, cwd := "", ""; argvPayload := append([]string{self, "lock-remote-payload", work, cwd, "--"}, payload...); opts := lockControllerOptions{Executable: self, Payload: argvPayload}; _ = opts }`
		accept("worker role baseline", map[string]string{"cmd/ws-mcp/lock_remote_worker.go": workerBase})
		worker := `package main; import ("os"; "os/exec")
func lockRemoteWorkerWithDeps() { self, err := os.Executable(); _ = err; work, cwd := "", ""; argvPayload := append([]string{self, "lock-remote-payload", work, cwd, "--"}, payload...); opts := lockControllerOptions{Executable: self, Payload: argvPayload}; _ = opts; _ = exec.Command("ws-mcp", "dashboard") }`
		reject("worker extra spawn", map[string]string{"cmd/ws-mcp/lock_remote_worker.go": worker})
		lockBase := `package execjob; import "os/exec"
type HostedOptions struct{ LockBinary string }
type Hosted struct{ opts HostedOptions }
type HostedJobRow struct{ LockDomain, LockLane string }
func (h *Hosted) lockedArgv(row HostedJobRow, payload []string, spec *LockSpec) []string { if row.LockDomain == "" { return payload }; argv := []string{h.opts.LockBinary, "lock", "--domain", row.LockDomain, "--lane", row.LockLane}; return argv }`
		accept("hosted lock role baseline", map[string]string{"internal/execjob/hosted_lock.go": lockBase})
		reject("hosted lock extra cmd literal", map[string]string{"internal/execjob/hosted_lock.go": strings.Replace(lockBase, `return argv`, `extra := &exec.Cmd{Path: h.opts.LockBinary, Args: []string{h.opts.LockBinary, "dashboard"}}; _ = extra.Start(); return argv`, 1)})
	})
}
