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

var carrierFields = map[string]bool{"Executable": true, "LockBinary": true, "BridgeExe": true}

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
}
type spawnHit struct{ File, Func, Sink string }

func parseGuard(files map[string]string) (*guardModel, error) {
	m := &guardModel{files: map[string]*guardFile{}, byPkg: map[string][]*guardFunc{}, retSelf: map[*guardFunc]bool{}, sinkParams: map[*guardFunc]map[int]bool{}}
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
func hasSel(n ast.Node, w string) bool {
	return anyNode(n, func(c ast.Node) bool { s, ok := c.(*ast.SelectorExpr); return ok && s.Sel.Name == w })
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

func (m *guardModel) selfExpr(f *guardFile, env map[string]bool, e ast.Expr) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *ast.Ident:
		return env[x.Name]
	case *ast.BasicLit:
		return isSelfLiteral(x)
	case *ast.ParenExpr:
		return m.selfExpr(f, env, x.X)
	case *ast.UnaryExpr:
		return m.selfExpr(f, env, x.X)
	case *ast.StarExpr:
		return m.selfExpr(f, env, x.X)
	case *ast.TypeAssertExpr:
		return m.selfExpr(f, env, x.X)
	case *ast.SliceExpr:
		return m.selfExpr(f, env, x.X)
	case *ast.IndexExpr:
		if sel, ok := x.X.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && f.imports[id.Name] == "os" && sel.Sel.Name == "Args" && exprText(x.Index) == "0" {
				return true
			}
		}
		return m.selfExpr(f, env, x.X)
	case *ast.BinaryExpr:
		return m.selfExpr(f, env, x.X) || m.selfExpr(f, env, x.Y)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && f.imports[id.Name] == "os" && x.Sel.Name == "Executable" {
			return true
		}
		if carrierFields[x.Sel.Name] {
			return true
		}
		return m.selfExpr(f, env, x.X)
	case *ast.CompositeLit:
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if m.selfExpr(f, env, kv.Value) {
					return true
				}
			} else if m.selfExpr(f, env, elt) {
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
		for _, a := range x.Args {
			if m.selfExpr(f, env, a) {
				return true
			}
		}
	}
	return false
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
func (m *guardModel) collectEnv(fn *guardFunc, seed map[string]bool) map[string]bool {
	env := map[string]bool{}
	for k, v := range seed {
		if v {
			env[k] = true
		}
	}
	for pass := 0; pass < 4; pass++ {
		changed := false
		mark := func(ids []*ast.Ident, val ast.Expr) {
			if val == nil || !m.selfExpr(fn.f, env, val) {
				return
			}
			for _, n := range ids {
				if n != nil && n.Name != "_" && !env[n.Name] {
					env[n.Name] = true
					changed = true
				}
			}
		}
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				if len(x.Rhs) == 1 {
					var ids []*ast.Ident
					for _, l := range x.Lhs {
						if id, ok := l.(*ast.Ident); ok {
							ids = append(ids, id)
						}
					}
					mark(ids, x.Rhs[0])
				} else {
					for i, l := range x.Lhs {
						if id, ok := l.(*ast.Ident); ok && i < len(x.Rhs) {
							mark([]*ast.Ident{id}, x.Rhs[i])
						}
					}
				}
			case *ast.ValueSpec:
				if len(x.Values) == 1 {
					mark(x.Names, x.Values[0])
				} else {
					for i, n := range x.Names {
						if i < len(x.Values) {
							mark([]*ast.Ident{n}, x.Values[i])
						}
					}
				}
			}
			return true
		})
		if !changed {
			break
		}
	}
	return env
}
func directSpawn(f *guardFile, c *ast.CallExpr) (string, int, bool) {
	for i, p := range []struct{ imp, name, sink string }{
		{"os/exec", "Command", "os/exec.Command"}, {"os/exec", "CommandContext", "os/exec.CommandContext"},
		{selfSpawnModule + "/internal/wsexec", "Command", "wsexec.Command"}, {selfSpawnModule + "/internal/wsexec", "CommandContext", "wsexec.CommandContext"},
	} {
		if pkgCall(f, c, p.imp, p.name) {
			return p.sink, i % 2, true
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
func (m *guardModel) scanFunc(fn *guardFunc, env map[string]bool, wrappers bool) []spawnHit {
	var hits []spawnHit
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sink, prog, ok := directSpawn(fn.f, x); ok {
				ps := prog < len(x.Args) && m.selfExpr(fn.f, env, x.Args[prog])
				as := false
				for i, a := range x.Args {
					if i != prog && m.selfExpr(fn.f, env, a) {
						as = true
					}
				}
				if ps || as {
					hits = append(hits, spawnHit{fn.f.rel, fn.name, sink})
				}
				return true
			}
			if wrappers {
				for _, callee := range m.callees(fn.f, x) {
					for idx := range m.sinkParams[callee] {
						if idx < len(x.Args) && m.selfExpr(fn.f, env, x.Args[idx]) {
							hits = append(hits, spawnHit{fn.f.rel, fn.name, "wrapper:" + callee.name})
							break
						}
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
					if ok && (key.Name == "Path" || key.Name == "Args") && m.selfExpr(fn.f, env, kv.Value) {
						hits = append(hits, spawnHit{fn.f.rel, fn.name, "os/exec.Cmd"})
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
			env := m.collectEnv(fn, nil)
			if anyNode(fn.decl.Body, func(n ast.Node) bool {
				ret, ok := n.(*ast.ReturnStmt)
				if !ok {
					return false
				}
				for _, r := range ret.Results {
					if m.selfExpr(fn.f, env, r) {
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
		for i, name := range paramNames(fn) {
			if name == "" || name == "_" {
				continue
			}
			if len(m.scanFunc(fn, m.collectEnv(fn, map[string]bool{name: true}), false)) > 0 {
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
			out = append(out, m.scanFunc(fn, m.collectEnv(fn, nil), true)...)
		}
	}
	return out
}

func validateExec(fn *guardFunc, prog, args string, add func(string, ...any)) {
	calls := execCalls(fn.f, fn)
	if len(calls) != 1 || (prog != "" && exprText(calls[0].Args[0]) != prog) || (args != "" && (len(calls[0].Args) < 2 || exprText(calls[0].Args[1]) != args)) {
		add("%s: %s must spawn exactly once with program %q and argv %q", fn.f.rel, fn.name, prog, args)
	}
}
func (m *guardModel) role(add func(string, ...any), allow func(*guardFunc, string), rel, name, role string) *guardFunc {
	fn := m.fn(rel, name)
	if fn != nil {
		allow(fn, role)
	}
	return fn
}

func (m *guardModel) validateRoles(add func(string, ...any), allow func(*guardFunc, string)) {
	for _, s := range []struct{ rel, fn, role, prog, args string }{
		{"internal/wsdashboard/spawn_unix.go", "startDetachedWithPipes", "daemon", "exe", "args"},
		{"internal/wsdashboard/spawn_windows.go", "startDetachedWithEnvironment", "daemon", "exe", "args"},
		{"internal/wsholdergo/bootstrap.go", "launchCore", "holder-bootstrap", "o.Executable.Path", "args"},
		{"internal/wsholdergo/process_unix.go", "Start", "holder-child", "exe", "spec.Argv[1:]"},
		{"internal/wsholdergo/pty_unix.go", "startPTY", "holder-child", "exe", "spec.Argv[1:]"},
		{"internal/wssplash/launcher.go", "defaultProcessStarter", "splash", "exe", "args"},
		{"internal/wslock/anchor_windows.go", "Admit", "lock-anchor", "resolved", "spec.Argv[1:]"},
		{"internal/wslock/supervisor.go", "SupervisorMain", "lock-supervisor", "path", "payload[1:]"},
	} {
		if fn := m.role(add, allow, s.rel, s.fn, s.role); fn != nil {
			validateExec(fn, s.prog, s.args, add)
		}
	}
	if fn := m.fn("internal/wsholdergo/bootstrap.go", "launchCore"); fn != nil {
		if exprText(assignRHS(fn, "k")) != "holderKind(o.Kind)" {
			add("internal/wsholdergo/bootstrap.go: k must be holderKind(o.Kind)")
		}
		cl, ok := assignRHS(fn, "args").(*ast.CompositeLit)
		if !ok || len(cl.Elts) < 6 {
			add("internal/wsholdergo/bootstrap.go: launchCore args must be the holder serve argv slice")
		} else {
			for i, w := range []string{`"holder"`, `"serve"`, `"--kind="+string(k)`} {
				if exprText(cl.Elts[i]) != w {
					add("internal/wsholdergo/bootstrap.go: holder argv element %d must be %s", i, w)
				}
			}
			for i, pfx := range []string{`"--cache-dir="+`, `"--idle-grace="+`, `"--unconsumed-grace="+`} {
				if !strings.HasPrefix(exprText(cl.Elts[3+i]), pfx) {
					add("internal/wsholdergo/bootstrap.go: missing holder argv %s", pfx)
				}
			}
		}
		if !hasStr(fn.decl.Body, "--instance-id=") || !hasStr(fn.decl.Body, "--shard-adapter=") {
			add("internal/wsholdergo/bootstrap.go: shard argv must retain --instance-id and --shard-adapter")
		}
	}
	if fn := m.fn("internal/wsholdergo/process_unix.go", "Start"); fn != nil && (!hasCallName(fn.decl.Body, "executableFor") || !hasCallName(fn.decl.Body, "startPTY")) {
		add("%s: nativeStarter.Start must use executableFor and startPTY", fn.f.rel)
	}
	if fn := m.fn("internal/wsholdergo/pty_unix.go", "startPTY"); fn != nil && !hasCallName(fn.decl.Body, "executableFor") {
		add("%s: startPTY must use executableFor", fn.f.rel)
	}
	if fn := m.fn("internal/wssplash/launcher.go", "launchWithStarter"); fn != nil && (!hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") || !hasCallName(fn.decl.Body, "starter") || !hasIdent(fn.decl.Body, "SubcommandName")) {
		add("%s: launchWithStarter must fall back to os.Executable, starter and wssplash SubcommandName", fn.f.rel)
	}
	if fn := m.role(add, allow, "internal/wslock/anchor_unix.go", "startAnchor", "lock-anchor"); fn != nil {
		calls := execCalls(fn.f, fn)
		if len(calls) != 1 || !strIs(calls[0].Args[0], "/bin/sh") || len(calls[0].Args) != 2 || exprText(calls[0].Args[1]) != "args" || !hasStr(fn.decl.Body, "ws-lock-gate") {
			add("%s: startAnchor must exec /bin/sh with the fixed ws-lock-gate argv", fn.f.rel)
		}
	}
	if fn := m.fn("internal/wslock/anchor_windows.go", "Admit"); fn != nil && !hasCallName(fn.decl.Body, "resolveAnchorPath") {
		add("%s: windowsAnchor.Admit must resolve spec.Argv[0] via resolveAnchorPath", fn.f.rel)
	}
	if fn := m.fn("internal/wslock/supervisor.go", "SupervisorMain"); fn != nil && !hasPkgCall(fn.decl.Body, fn.f, "os/exec", "LookPath") {
		add("%s: SupervisorMain must resolve payload[0] via exec.LookPath", fn.f.rel)
	}
	if fn := m.role(add, allow, "cmd/ws-mcp/lock_remote_prune_worker.go", "startRemotePruneWith", "lock-remote-prune"); fn != nil {
		calls := execCalls(fn.f, fn)
		if len(calls) != 1 || exprText(calls[0].Args[0]) != "self" || len(calls[0].Args) != 3 || !strIs(calls[0].Args[1], "lock-remote-prune") || !hasPkgCall(fn.decl.Body, fn.f, "os", "Executable") {
			add("%s: prune spawn must be exec.Command(os.Executable(), \"lock-remote-prune\", payload)", fn.f.rel)
		}
	}
	if fn := m.role(add, allow, "internal/wslockremote/sync_rsync.go", "pushRsync", "lock-bridge"); fn != nil {
		calls := execCalls(fn.f, fn)
		if len(calls) != 1 || len(calls[0].Args) < 2 || exprText(calls[0].Args[1]) != "opts.Rsync" || !hasPart(fn.decl.Body, "lock-bridge") || !hasPkgCall(fn.decl.Body, fn.f, "fmt", "Sprintf") || !hasSel(fn.decl.Body, "BridgeExe") {
			add("%s: pushRsync must execute opts.Rsync with the lock-bridge command from BridgeExe", fn.f.rel)
		}
	}
	if fn := m.role(add, allow, "cmd/ws-mcp/exec_hosted.go", "openHostedExecWithHolders", "native-lock"); fn != nil {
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
			var argv ast.Expr
			ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
				if argv != nil {
					return false
				}
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Rhs) == 1 && len(as.Lhs) >= 1 && identIs(as.Lhs[0], "argv") {
					argv = as.Rhs[0]
				}
				return argv == nil
			})
			cl, ok := argv.(*ast.CompositeLit)
			if !ok || len(cl.Elts) < 2 || exprText(cl.Elts[0]) != "h.opts.LockBinary" || !strIs(cl.Elts[1], s.cmd) || (s.sub != "" && (len(cl.Elts) < 3 || !strIs(cl.Elts[2], s.sub))) {
				add("%s: %s must launch LockBinary %s %s ...", s.rel, s.fn, s.cmd, s.sub)
			}
		}
	}
	if fn := m.role(add, allow, "cmd/ws-mcp/lock_remote_worker.go", "lockRemoteWorkerWithDeps", "lock-remote-payload"); fn != nil {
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
	if fn := m.role(add, allow, "cmd/ws-mcp/lock_remote_tunnel.go", "dialLockRemoteWorker", "lock-remote-worker"); fn != nil && (!hasStr(fn.decl.Body, "lock-remote-worker") || !hasCallName(fn.decl.Body, "buildLockRemoteWorkerSSHArgs")) {
		add("%s: remote worker tunnel must launch lock-remote-worker", fn.f.rel)
	}
	if fn := m.role(add, allow, "cmd/ws-mcp/lock_remote_telemetry_stream.go", "attemptRemoteTelemetry", "lock-remote-telemetry"); fn != nil && !hasStr(fn.decl.Body, "lock-remote-telemetry") {
		add("%s: telemetry must launch lock-remote-telemetry", fn.f.rel)
	}
	if fn := m.role(add, allow, "cmd/ws-mcp/lock_remote_controller.go", "attemptLockRemoteController", "lock-remote-controller"); fn != nil {
		plan := findComposite(fn.decl.Body, fn.f, selfSpawnModule+"/internal/wslockremote", "SyncPlan")
		if plan == nil || exprText(fields(plan)["BridgeExe"]) != "opts.Executable" {
			add("%s: SyncPlan.BridgeExe must carry opts.Executable", fn.f.rel)
		}
	}
	if fn := m.role(add, allow, "cmd/ws-mcp/holder_lock.go", "Start", "native-lock"); fn != nil {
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
		ok := anyNode(fn.decl.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			return ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 && exprText(as.Lhs[0]) == "cmd.Args" && exprText(as.Rhs[0]) == `append(prefix, launcher, "serve", "--stdio")`
		})
		if !ok || !hasStr(fn.decl.Body, "ws-mcp-launcher.py") {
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
					if !hasStr(cc, "stdio") || !hasPart(cc, "--stdio") || !hasCallPath(cc, "server.ServeStdio") || !hasCallPath(cc, "c.server") {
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
	if fn := m.role(add, allow, "internal/wsholdergo/process_windows.go", "Start", "holder-child"); fn != nil && (len(execCalls(fn.f, fn)) != 0 || !hasCallName(fn.decl.Body, "executableFor")) {
		add("%s: nativeStarter.Start must use executableFor and Windows process creation", fn.f.rel)
	}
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
func (m *guardModel) validateGates(add func(string, ...any), allow func(*guardFunc, string)) {
	for _, f := range m.files {
		ast.Inspect(f.af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					if sel.Sel.Name == "ShardManager" && !(f.rel == "internal/holderhub/hub.go" && m.inFunc(f, "New", x) && m.gatedIf(m.fn(f.rel, "New").decl.Body, x, "o.RequireCoreShards")) {
						add("%s: ShardManager discovery must be inside gated Hub.New", f.rel)
					}
					if sel.Sel.Name == "ShardManagerFor" && !((f.rel == "internal/wsholdergo/ensure.go" && m.inFunc(f, "ShardManager", x)) || (f.rel == "internal/holderhub/shards.go" && m.inFunc(f, "launchStandaloneShard", x))) {
						add("%s: ShardManagerFor outside gated shard manager", f.rel)
					}
				}
				if pkgCall(f, x, selfSpawnModule+"/internal/wsholdergo", "NewManager") && !(f.rel == "cmd/ws-mcp/dashboard.go" && m.inFunc(f, "newDashboardHoldersWithCore", x)) {
					add("%s: wsholdergo.NewManager outside gated newDashboardHoldersWithCore", f.rel)
				}
				if pkgCall(f, x, selfSpawnModule+"/internal/holderhub", "New") && !(f.rel == "cmd/ws-mcp/dashboard.go" && m.inFunc(f, "newDashboardHoldersWithCore", x)) {
					add("%s: holderhub.New outside gated newDashboardHoldersWithCore", f.rel)
				}
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "startDetached" && strings.HasPrefix(f.rel, "internal/wsholder/") {
					add("%s: legacy Python holder spawn caller is forbidden", f.rel)
				}
			case *ast.CompositeLit:
				if sel, ok := x.Type.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && f.imports[id.Name] == selfSpawnModule+"/internal/holderhub" && sel.Sel.Name == "Options" && !identIs(fields(x)["RequireCoreShards"], "true") {
						add("%s: holderhub.Options must set RequireCoreShards: true", f.rel)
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
				if pkgCall(fn.f, call, selfSpawnModule+"/internal/wsdashboard", "SpawnDetachedContext") && len(call.Args) >= 5 && exprText(call.Args[1]) == "exe" && exprText(call.Args[3]) == "dir" && identIs(call.Args[4], "strict") && hasStr(call.Args[2], "--lock-wait") {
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
		var core, standalone int
		var gate *ast.IfStmt
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if exprText(call.Fun) == "h.CoreShardHost().LaunchShard" {
					core++
				}
				if exprText(call.Fun) == "h.launchStandaloneShard" {
					standalone++
				}
			}
			if ifs, ok := n.(*ast.IfStmt); ok && gate == nil && exprText(ifs.Cond) == "h.opts.RequireCoreShards" && hasCallPath(ifs.Body, "h.CoreShardHost().LaunchShard") {
				gate = ifs
			}
			return true
		})
		if standalone == 0 && core != 1 || standalone > 0 && (core != 1 || gate == nil || standalone != 1) {
			add("internal/holderhub/shards.go: LaunchShard must gate CoreShardHost.LaunchShard behind h.opts.RequireCoreShards and keep one standalone fallback outside the gate")
		}
	}
	if fn := m.fn("internal/holderhub/shards.go", "launchStandaloneShard"); fn != nil {
		calls := 0
		ast.Inspect(fn.decl.Body, func(node ast.Node) bool {
			if c, ok := node.(*ast.CallExpr); ok {
				if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "ShardManagerFor" {
					calls++
				}
			}
			return true
		})
		if calls != 1 {
			add("internal/holderhub/shards.go: launchStandaloneShard must call ShardManagerFor once (got %d)", calls)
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
		sup, splash := false, false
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

func guardSelfSpawns(files map[string]string) []string {
	m, err := parseGuard(files)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	allowed := map[string]bool{}
	allow := func(fn *guardFunc, _ string) { allowed[fn.f.rel+"|"+fn.name] = true }
	m.validateRoles(add, allow)
	m.validateGates(add, allow)
	seen := map[string]bool{}
	for _, ev := range m.detectSelfSpawns() {
		key := ev.File + "|" + ev.Func + "|" + ev.Sink
		if seen[key] {
			continue
		}
		seen[key] = true
		if !allowed[ev.File+"|"+ev.Func] {
			add("%s: unlisted self spawn in %s (%s)", ev.File, ev.Func, ev.Sink)
		}
	}
	sort.Strings(out)
	return out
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
	"internal/wsdashboard/spawn_unix.go", "internal/wsdashboard/spawn_windows.go",
}
var requiredFuncs = []string{
	"cmd/ws-mcp/dashboard.go:newDashboardHolders", "cmd/ws-mcp/dashboard.go:newDashboardHoldersWithCore", "cmd/ws-mcp/dashboard.go:dashboardStarters",
	"cmd/ws-mcp/dashboard.go:dashboardCommand", "cmd/ws-mcp/dashboard.go:dashboardServeCommand", "cmd/ws-mcp/proxy.go:applyLANChange",
	"cmd/ws-mcp/proxy.go:daemonStart", "cmd/ws-mcp/proxy.go:daemonStartWithEnsure", "cmd/ws-mcp/holder_lock.go:Start",
	"cmd/ws-mcp/holder_lock.go:newHolderLockStarter", "cmd/ws-mcp/holder.go:holderMain", "cmd/ws-mcp/agent_mcp.go:agentMCPCommand",
	"cmd/ws-mcp/hosted_cli.go:run", "cmd/ws-mcp/main.go:main", "internal/wsholdergo/bootstrap.go:launchCore",
	"internal/wsholdergo/ensure.go:EnsureHolder", "internal/wsholdergo/ensure.go:Ensure", "internal/wsholdergo/ensure.go:ShardManagerFor",
	"internal/holderhub/hub.go:New", "internal/holderhub/shards.go:LaunchShard", "internal/holderhub/shards.go:launchStandaloneShard",
	"internal/wsdashboard/spawn_unix.go:startDetachedWithPipes", "internal/wsdashboard/spawn_windows.go:startDetachedWithEnvironment",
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
	v = append(v, guardSelfSpawns(files)...)
	if len(v) > 0 {
		t.Fatalf("self-spawn guard violations:\n%s", strings.Join(v, "\n"))
	}
}

func TestSelfSpawnDetectionFixtures(t *testing.T) {
	files := map[string]string{
		"cmd/ws-mcp/fixture.go": `package main; import (o "os"; x "os/exec")
func aliasExe() { exe, _ := o.Executable(); _ = x.Command(exe, "serve") }
func argsZero() { self := o.Args[0]; _ = x.Command(self) }
func runPath(p string) { _ = x.Command(p) }
func namedSelf() { self, _ := o.Executable(); runPath(self) }
func selfArgv() []string { exe, _ := o.Executable(); return []string{exe, "run"} }
func argvWrapper() { argv := selfArgv(); _ = x.Command(argv[0], argv[1:]...) }
type carrier struct{ Executable string }
func structCarrier() { exe, _ := o.Executable(); c := carrier{Executable: exe}; _ = x.Command(c.Executable) }
func literalSelf() { _ = x.Command("ws-mcp.exe", "lock") }
func arbitrary(payload []string) { _ = x.Command(payload[0], payload[1:]...) }`,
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
		"internal/wsfix/spawn_windows.go|windowsLiteral|os/exec.Cmd",
	} {
		if !got[w] {
			t.Errorf("missing detected self spawn %s (got %v)", w, got)
		}
	}
	if got["cmd/ws-mcp/fixture.go|arbitrary|os/exec.Command"] {
		t.Fatal("arbitrary payload treated as self spawn")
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
		if v := guardSelfSpawns(files); len(v) == 0 {
			t.Errorf("%s accepted", name)
		}
	}
	t.Run("new_self_spawn_and_same_site_mutations_fail_closed", func(t *testing.T) {
		reject("new self spawn", map[string]string{"cmd/ws-mcp/other.go": `package main; import ("os"; "os/exec"); func launch() { exe, _ := os.Executable(); _ = exec.Command(exe) }`})
		prune := `package main; import ("os"; "os/exec"); func startRemotePruneWith(raw []byte) { self, err := os.Executable(); if err == nil { cmd := exec.Command(self, "lock-remote-prune", string(raw)); _ = cmd } }`
		accept("prune exception", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": prune})
		reject("mutated prune", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": strings.Replace(prune, `"lock-remote-prune"`, `"other-subcommand"`, 1)})
		reject("extra prune spawn", map[string]string{"cmd/ws-mcp/lock_remote_prune_worker.go": strings.Replace(prune, `_ = cmd`, `_ = exec.Command(self, "again")`, 1)})
	})
	t.Run("holder_lock_native_fallback_predicate", func(t *testing.T) {
		good := `package main; import ("os"; "context")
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
		bootstrap := `package wsholdergo; import "os/exec"
func launchCore(ctx context.Context, dir string, o EnsureOptions) (Record, error) { k := holderKind(o.Kind); args := []string{"holder", "serve", "--kind=" + string(k), "--cache-dir=" + dir, "--idle-grace=" + idle.String(), "--unconsumed-grace=" + unconsumed.String()}; if k.isShard() { args = append(args, "--instance-id="+o.InstanceID); args = append(args, "--shard-adapter="+o.ShardAdapter) }; cmd := exec.Command(o.Executable.Path, args...); return Record{}, cmd.Err }`
		accept("holder bootstrap", map[string]string{"internal/wsholdergo/bootstrap.go": bootstrap})
		for _, mut := range []string{
			strings.Replace(bootstrap, `"serve", `, ``, 1), strings.Replace(bootstrap, `"--kind=" + string(k)`, `"--kind=core"`, 1),
			strings.Replace(bootstrap, `k := holderKind(o.Kind)`, `k := holderKind("core")`, 1),
		} {
			reject("mutated bootstrap", map[string]string{"internal/wsholdergo/bootstrap.go": mut})
		}
	})
	t.Run("shared_bootstrap_and_shards_gates", func(t *testing.T) {
		reject("shared bootstrap NewManager", map[string]string{"cmd/ws-mcp/bootstrap.go": `package main; import "github.com/kang-sw/devenv/internal/wsholdergo"; func sharedBootstrap(opts wsholdergo.EnsureOptions) { _, _ = wsholdergo.NewManager(opts) }`})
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
		accept("gated LaunchShard", map[string]string{"internal/holderhub/shards.go": shards})
		accept("phase-3 LaunchShard", map[string]string{"internal/holderhub/shards.go": `package holderhub; func (h *Hub) LaunchShard(spec, key any) (string, error) { return h.CoreShardHost().LaunchShard(spec, key) }`})
		for name, mut := range map[string]string{
			"ungated":       strings.Replace(shards, "if h.opts.RequireCoreShards {", "if true {", 1),
			"negated":       strings.Replace(shards, "if h.opts.RequireCoreShards {", "if !h.opts.RequireCoreShards {", 1),
			"extra-manager": shards + `; func leak(h *Hub) { _, _ = h.opts.Core.ShardManagerFor("i", "") }`,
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
	})
}
