package main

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

const selfSpawnModulePath = "github.com/kang-sw/devenv"

type guardTaint struct {
	self      bool
	fields    map[string]bool
	fnReturn  *guardTaint
	fnTargets []string
}

func (t guardTaint) empty() bool {
	return !t.self && len(t.fields) == 0 && t.fnReturn == nil && len(t.fnTargets) == 0
}

const guardMaxFields = 12

func hasSelfDeep(t guardTaint) bool {
	if t.self {
		return true
	}
	for _, v := range t.fields {
		if v {
			return true
		}
	}
	return t.fnReturn != nil && hasSelfDeep(*t.fnReturn)
}

func cloneGuardTaint(t guardTaint) guardTaint {
	out := guardTaint{self: t.self}
	if len(t.fields) > 0 {
		out.fields = make(map[string]bool, len(t.fields))
		for k, v := range t.fields {
			if v {
				out.fields[k] = true
			}
		}
	}
	if t.fnReturn != nil && !t.fnReturn.empty() {
		v := cloneGuardTaint(*t.fnReturn)
		out.fnReturn = &v
	}
	if len(t.fnTargets) > 0 {
		out.fnTargets = append([]string(nil), t.fnTargets...)
	}
	return out
}

func mergeGuardTaint(a, b guardTaint) (guardTaint, bool) {
	out := cloneGuardTaint(a)
	changed := false
	if !out.self && b.self {
		out.self = true
		changed = true
	}
	if len(b.fields) > 0 {
		keys := make([]string, 0, len(b.fields))
		for k := range b.fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !b.fields[k] || out.fields[k] {
				continue
			}
			if len(out.fields) >= guardMaxFields {
				continue
			}
			if out.fields == nil {
				out.fields = map[string]bool{}
			}
			out.fields[k] = true
			changed = true
		}
	}
	if b.fnReturn != nil && !b.fnReturn.empty() {
		if out.fnReturn == nil {
			v := cloneGuardTaint(*b.fnReturn)
			out.fnReturn = &v
			changed = true
		} else {
			m, c := mergeGuardTaint(*out.fnReturn, *b.fnReturn)
			if c {
				out.fnReturn = &m
				changed = true
			}
		}
	}
	for _, t := range b.fnTargets {
		found := false
		for _, t2 := range out.fnTargets {
			if t2 == t {
				found = true
				break
			}
		}
		if !found {
			out.fnTargets = append(out.fnTargets, t)
			changed = true
		}
	}
	return out, changed
}

type guardFile struct {
	path    string
	file    *ast.File
	pkg     *guardPackage
	imports map[string]string
}

type guardPackage struct {
	path  string
	files []*guardFile
}

type guardParam struct {
	name     string
	typ      string
	variadic bool
}

type guardFunc struct {
	file         *guardFile
	decl         *ast.FuncDecl
	key          string
	display      string
	recvType     string
	params       []guardParam
	resultTypes  []string
	paramTaints  []guardTaint
	returnTaints []guardTaint
}

type guardVar struct {
	file *guardFile
	expr ast.Expr
}

type guardSinkEvent struct {
	Path        string
	Func        string
	Sink        string
	Shape       string
	ProgramSelf bool
	ArgsSelf    bool
}

type guardSelfRef struct {
	Path string
	Func string
	Kind string
}

type guardArgvShape struct {
	Path  string
	Func  string
	Shape string
}

type guardAnalyzer struct {
	pkgs       map[string]*guardPackage
	files      []*guardFile
	filesByRel map[string]*guardFile
	funcs      map[string][]*guardFunc
	methods    map[string]map[string][]*guardFunc
	allFuncs   []*guardFunc
	typeFields map[string]map[string]string
	pkgVars    map[string]map[string]*guardVar
	universe   map[string]bool

	typeFieldTaint map[string]guardTaint
	active         map[string]bool
	sinkCounts     map[guardSinkEvent]int
	selfCounts     map[guardSelfRef]int
	argvCounts     map[guardArgvShape]int
	changed        bool
}

func newGuardAnalyzer() *guardAnalyzer {
	a := &guardAnalyzer{
		pkgs:           map[string]*guardPackage{},
		filesByRel:     map[string]*guardFile{},
		funcs:          map[string][]*guardFunc{},
		methods:        map[string]map[string][]*guardFunc{},
		typeFields:     map[string]map[string]string{},
		pkgVars:        map[string]map[string]*guardVar{},
		universe:       map[string]bool{},
		typeFieldTaint: map[string]guardTaint{},
		active:         map[string]bool{},
		sinkCounts:     map[guardSinkEvent]int{},
		selfCounts:     map[guardSelfRef]int{},
		argvCounts:     map[guardArgvShape]int{},
	}
	for _, b := range []string{
		"bool", "byte", "complex64", "complex128", "error", "float32", "float64",
		"int", "int8", "int16", "int32", "int64", "rune", "string",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "any", "comparable",
	} {
		a.universe[b] = true
	}
	return a
}

func normalizeGuardPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean(p)
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	return p
}

func guardPackagePath(rel string) string {
	dir := path.Dir(rel)
	if dir == "." {
		return selfSpawnModulePath
	}
	return selfSpawnModulePath + "/" + dir
}

var guardCarrierFields = map[string]bool{
	"Executable": true,
	"LockBinary": true,
	"BridgeExe":  true,
	"Argv":       true,
	"Payload":    true,
	"Path":       true,
	"identity":   true,
}

func (a *guardAnalyzer) addFile(rel, src string) error {
	rel = normalizeGuardPath(rel)
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("parse %s: %w", rel, err)
	}
	pkgPath := guardPackagePath(rel)
	pkg := a.pkgs[pkgPath]
	if pkg == nil {
		pkg = &guardPackage{path: pkgPath}
		a.pkgs[pkgPath] = pkg
	}
	gf := &guardFile{path: rel, file: af, pkg: pkg, imports: map[string]string{}}
	for _, is := range af.Imports {
		imp, err := strconv.Unquote(is.Path.Value)
		if err != nil {
			continue
		}
		alias := path.Base(imp)
		if is.Name != nil {
			alias = is.Name.Name
		}
		if alias == "_" || alias == "." {
			continue
		}
		gf.imports[alias] = imp
	}
	pkg.files = append(pkg.files, gf)
	a.files = append(a.files, gf)
	a.filesByRel[rel] = gf

	for _, decl := range af.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if st, ok := s.Type.(*ast.StructType); ok {
						typeKey := pkgPath + "." + s.Name.Name
						fields := a.typeFields[typeKey]
						if fields == nil {
							fields = map[string]string{}
							a.typeFields[typeKey] = fields
						}
						for _, fld := range st.Fields.List {
							typ := a.parseTypeKey(gf, fld.Type)
							names := fld.Names
							if len(names) == 0 {
								if id := guardTypeName(fld.Type); id != "" {
									fields[id] = typ
								}
								continue
							}
							for _, n := range names {
								fields[n.Name] = typ
							}
						}
					}
				case *ast.ValueSpec:
					if d.Tok != token.VAR {
						continue
					}
					for i, n := range s.Names {
						if i < len(s.Values) {
							m := a.pkgVars[pkgPath]
							if m == nil {
								m = map[string]*guardVar{}
								a.pkgVars[pkgPath] = m
							}
							m[n.Name] = &guardVar{file: gf, expr: s.Values[i]}
						}
					}
				}
			}
		case *ast.FuncDecl:
			fn := a.addFunc(gf, d)
			if d.Body != nil && a.funcHasInterest(gf, d) {
				a.active[fn.key] = true
			}
		}
	}
	return nil
}

func (a *guardAnalyzer) addFunc(gf *guardFile, d *ast.FuncDecl) *guardFunc {
	fn := &guardFunc{file: gf, decl: d}
	recvName := ""
	if d.Recv != nil && len(d.Recv.List) > 0 {
		rf := d.Recv.List[0]
		fn.recvType = a.parseTypeKey(gf, rf.Type)
		if len(rf.Names) > 0 {
			recvName = rf.Names[0].Name
		}
	}
	if fn.recvType != "" {
		typeName := fn.recvType
		if idx := strings.LastIndex(typeName, "."); idx >= 0 {
			typeName = typeName[idx+1:]
		}
		fn.display = typeName + "." + d.Name.Name
		fn.key = gf.pkg.path + "." + typeName + "." + d.Name.Name
		mm := a.methods[fn.recvType]
		if mm == nil {
			mm = map[string][]*guardFunc{}
			a.methods[fn.recvType] = mm
		}
		mm[d.Name.Name] = append(mm[d.Name.Name], fn)
	} else {
		fn.display = d.Name.Name
		fn.key = gf.pkg.path + "." + d.Name.Name
	}
	if d.Recv != nil && len(d.Recv.List) > 0 {
		rf := d.Recv.List[0]
		typ := a.parseTypeKey(gf, rf.Type)
		fn.params = append(fn.params, guardParam{name: recvName, typ: typ})
	}
	if d.Type.Params != nil {
		for _, fld := range d.Type.Params.List {
			typ := a.parseTypeKey(gf, fld.Type)
			_, variadic := fld.Type.(*ast.Ellipsis)
			names := fld.Names
			if len(names) == 0 {
				fn.params = append(fn.params, guardParam{typ: typ, variadic: variadic})
				continue
			}
			for _, n := range names {
				fn.params = append(fn.params, guardParam{name: n.Name, typ: typ, variadic: variadic})
			}
		}
	}
	if d.Type.Results != nil {
		for _, fld := range d.Type.Results.List {
			typ := a.parseTypeKey(gf, fld.Type)
			count := len(fld.Names)
			if count == 0 {
				count = 1
			}
			for i := 0; i < count; i++ {
				fn.resultTypes = append(fn.resultTypes, typ)
			}
		}
	}
	fn.paramTaints = make([]guardTaint, len(fn.params))
	a.funcs[fn.key] = append(a.funcs[fn.key], fn)
	a.allFuncs = append(a.allFuncs, fn)
	return fn
}

func guardTypeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	case *ast.StarExpr:
		return guardTypeName(x.X)
	}
	return ""
}

func (a *guardAnalyzer) parseTypeKey(gf *guardFile, e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		if a.universe[x.Name] {
			return ""
		}
		return gf.pkg.path + "." + x.Name
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if imp, ok := gf.imports[id.Name]; ok {
				return imp + "." + x.Sel.Name
			}
		}
		return ""
	case *ast.StarExpr:
		return a.parseTypeKey(gf, x.X)
	case *ast.Ellipsis:
		return a.parseTypeKey(gf, x.Elt)
	case *ast.ParenExpr:
		return a.parseTypeKey(gf, x.X)
	}
	return ""
}

func (a *guardAnalyzer) funcHasInterest(gf *guardFile, d *ast.FuncDecl) bool {
	if d.Body == nil {
		return false
	}
	found := false
	ast.Inspect(d.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if guardCarrierFields[x.Sel.Name] {
				found = true
				return false
			}
			if id, ok := x.X.(*ast.Ident); ok {
				if imp := gf.imports[id.Name]; imp == "os" && (x.Sel.Name == "Executable" || x.Sel.Name == "Args") {
					found = true
				}
			}
		case *ast.KeyValueExpr:
			if id, ok := x.Key.(*ast.Ident); ok && guardCarrierFields[id.Name] {
				found = true
			}
		case *ast.CallExpr:
			if pkg, name, ok := a.qualifiedCall(gf, x); ok && isGuardSpawnSink(pkg, name) {
				found = true
			}
		case *ast.CompositeLit:
			if a.parseTypeKey(gf, x.Type) == "os/exec.Cmd" {
				found = true
			}
		}
		return !found
	})
	return found
}

func isGuardSpawnSink(pkg, name string) bool {
	switch pkg {
	case "os/exec":
		return name == "Command" || name == "CommandContext"
	case "os":
		return name == "StartProcess"
	case "syscall":
		return name == "Exec"
	case "golang.org/x/sys/unix":
		return name == "Exec"
	case "github.com/kang-sw/devenv/internal/wsexec":
		return name == "Command" || name == "CommandContext"
	}
	return false
}

func (a *guardAnalyzer) qualifiedCall(gf *guardFile, call *ast.CallExpr) (string, string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", "", false
	}
	imp, ok := gf.imports[id.Name]
	if !ok {
		return "", "", false
	}
	return imp, sel.Sel.Name, true
}

type guardEnv struct {
	a     *guardAnalyzer
	file  *guardFile
	top   *guardFunc
	vars  map[string]guardTaint
	types map[string]string
	ret   *[]guardTaint
	depth int
}

func (e *guardEnv) clone() *guardEnv {
	out := &guardEnv{
		a:     e.a,
		file:  e.file,
		top:   e.top,
		vars:  map[string]guardTaint{},
		types: map[string]string{},
		depth: e.depth + 1,
	}
	for k, v := range e.vars {
		out.vars[k] = cloneGuardTaint(v)
	}
	for k, v := range e.types {
		out.types[k] = v
	}
	return out
}

func (a *guardAnalyzer) analyzeAll() error {
	const maxSweeps = 300
	converged := false
	for sweep := 0; sweep < maxSweeps; sweep++ {
		a.sinkCounts = map[guardSinkEvent]int{}
		a.selfCounts = map[guardSelfRef]int{}
		a.argvCounts = map[guardArgvShape]int{}
		a.changed = false
		keys := make([]string, 0, len(a.active))
		for k := range a.active {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, fn := range a.funcs[k] {
				a.analyzeTop(fn)
			}
		}
		if !a.changed {
			converged = true
			break
		}
	}
	if !converged {
		return fmt.Errorf("self-spawn taint analysis did not converge")
	}
	return nil
}

func (a *guardAnalyzer) analyzeTop(fn *guardFunc) {
	env := &guardEnv{
		a:     a,
		file:  fn.file,
		top:   fn,
		vars:  map[string]guardTaint{},
		types: map[string]string{},
	}
	for i, p := range fn.params {
		if p.name == "" || p.name == "_" {
			continue
		}
		env.vars[p.name] = cloneGuardTaint(fn.paramTaints[i])
		if p.typ != "" {
			env.types[p.name] = p.typ
		}
	}
	rets := make([]guardTaint, len(fn.resultTypes))
	if len(rets) == 0 {
		rets = make([]guardTaint, 1)
	}
	env.ret = &rets
	if fn.decl.Body != nil {
		a.analyzeStmt(env, fn.decl.Body)
	}
	if len(fn.returnTaints) < len(rets) {
		fn.returnTaints = append(fn.returnTaints, make([]guardTaint, len(rets)-len(fn.returnTaints))...)
	}
	for i := range rets {
		merged, c := mergeGuardTaint(fn.returnTaints[i], rets[i])
		if c {
			fn.returnTaints[i] = merged
			a.changed = true
		}
	}
}

func (a *guardAnalyzer) recordSink(env *guardEnv, e guardSinkEvent) {
	if env.top == nil {
		return
	}
	e.Path = env.top.file.path
	e.Func = env.top.display
	a.sinkCounts[e]++
}

func (a *guardAnalyzer) recordSelf(env *guardEnv, kind string) {
	if env.top == nil {
		return
	}
	a.selfCounts[guardSelfRef{Path: env.top.file.path, Func: env.top.display, Kind: kind}]++
}

func (a *guardAnalyzer) recordArgv(env *guardEnv, shape string) {
	if env.top == nil {
		return
	}
	a.argvCounts[guardArgvShape{Path: env.top.file.path, Func: env.top.display, Shape: shape}]++
}

func (a *guardAnalyzer) analyzeStmt(env *guardEnv, s ast.Stmt) {
	if s == nil || env.depth > 16 {
		return
	}
	switch x := s.(type) {
	case *ast.BlockStmt:
		for _, st := range x.List {
			a.analyzeStmt(env, st)
		}
	case *ast.AssignStmt:
		a.analyzeAssign(env, x)
	case *ast.DeclStmt:
		gd, ok := x.Decl.(*ast.GenDecl)
		if !ok {
			return
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			if len(vs.Values) == 1 && len(vs.Names) > 1 {
				vals := a.evalCallResults(env, vs.Values[0])
				for i, n := range vs.Names {
					if i < len(vals) {
						a.assignIdent(env, n.Name, vals[i])
					}
				}
				continue
			}
			for i, n := range vs.Names {
				if i < len(vs.Values) {
					a.assignIdent(env, n.Name, a.evalExpr(env, vs.Values[i]))
				}
				if vs.Type != nil {
					env.types[n.Name] = a.parseTypeKey(env.file, vs.Type)
				} else if i < len(vs.Values) {
					a.inferAssignType(env, n.Name, vs.Values[i])
				}
			}
		}
	case *ast.ExprStmt:
		a.evalExpr(env, x.X)
	case *ast.ReturnStmt:
		if len(x.Results) == 1 {
			vals := a.evalCallResults(env, x.Results[0])
			if len(vals) > 1 {
				a.recordReturns(env, vals)
				return
			}
		}
		vals := make([]guardTaint, 0, len(x.Results))
		for _, r := range x.Results {
			vals = append(vals, a.evalExpr(env, r))
		}
		a.recordReturns(env, vals)
	case *ast.IfStmt:
		a.analyzeStmt(env, x.Init)
		a.evalExpr(env, x.Cond)
		a.analyzeStmt(env, x.Body)
		a.analyzeStmt(env, x.Else)
	case *ast.ForStmt:
		a.analyzeStmt(env, x.Init)
		a.evalExpr(env, x.Cond)
		a.analyzeStmt(env, x.Post)
		a.analyzeStmt(env, x.Body)
	case *ast.RangeStmt:
		xv := a.evalExpr(env, x.X)
		if id, ok := x.Key.(*ast.Ident); ok && id.Name != "_" {
			a.assignIdent(env, id.Name, xv)
		}
		if id, ok := x.Value.(*ast.Ident); ok && id.Name != "_" {
			a.assignIdent(env, id.Name, xv)
		}
		a.analyzeStmt(env, x.Body)
	case *ast.SwitchStmt:
		a.analyzeStmt(env, x.Init)
		a.evalExpr(env, x.Tag)
		for _, c := range x.Body.List {
			a.analyzeStmt(env, c)
		}
	case *ast.TypeSwitchStmt:
		a.analyzeStmt(env, x.Init)
		a.analyzeStmt(env, x.Assign)
		for _, c := range x.Body.List {
			a.analyzeStmt(env, c)
		}
	case *ast.SelectStmt:
		for _, c := range x.Body.List {
			a.analyzeStmt(env, c)
		}
	case *ast.CaseClause:
		for _, e := range x.List {
			a.evalExpr(env, e)
		}
		for _, st := range x.Body {
			a.analyzeStmt(env, st)
		}
	case *ast.CommClause:
		a.analyzeStmt(env, x.Comm)
		for _, st := range x.Body {
			a.analyzeStmt(env, st)
		}
	case *ast.GoStmt:
		a.evalExpr(env, x.Call)
	case *ast.DeferStmt:
		a.evalExpr(env, x.Call)
	case *ast.LabeledStmt:
		a.analyzeStmt(env, x.Stmt)
	case *ast.SendStmt:
		a.evalExpr(env, x.Chan)
		a.evalExpr(env, x.Value)
	}
}

func (a *guardAnalyzer) recordReturns(env *guardEnv, vals []guardTaint) {
	if env.ret == nil {
		return
	}
	if len(*env.ret) < len(vals) {
		*env.ret = append(*env.ret, make([]guardTaint, len(vals)-len(*env.ret))...)
	}
	for i, v := range vals {
		if i < len(*env.ret) {
			merged, c := mergeGuardTaint((*env.ret)[i], v)
			if c {
				(*env.ret)[i] = merged
			}
		}
	}
}

func (a *guardAnalyzer) analyzeAssign(env *guardEnv, as *ast.AssignStmt) {
	var vals []guardTaint
	if len(as.Rhs) == 1 && len(as.Lhs) > 1 {
		vals = a.evalCallResults(env, as.Rhs[0])
	} else {
		vals = make([]guardTaint, len(as.Rhs))
		for i, r := range as.Rhs {
			vals[i] = a.evalExpr(env, r)
		}
	}
	for i, lhs := range as.Lhs {
		if i >= len(vals) {
			break
		}
		switch l := lhs.(type) {
		case *ast.Ident:
			if l.Name == "_" {
				continue
			}
			a.assignIdent(env, l.Name, vals[i])
			a.inferAssignType(env, l.Name, as.Rhs[minInt(i, len(as.Rhs)-1)])
		case *ast.SelectorExpr:
			a.assignSelector(env, l, vals[i])
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (a *guardAnalyzer) assignIdent(env *guardEnv, name string, v guardTaint) {
	merged, c := mergeGuardTaint(env.vars[name], v)
	if c {
		env.vars[name] = merged
	}
}

func (a *guardAnalyzer) assignSelector(env *guardEnv, sel *ast.SelectorExpr, v guardTaint) {
	baseType := a.exprType(env, sel.X)
	if baseType != "" && hasSelfDeep(v) && guardCarrierFields[sel.Sel.Name] {
		key := baseType + "." + sel.Sel.Name
		merged, c := mergeGuardTaint(a.typeFieldTaint[key], guardTaint{self: true})
		if c {
			a.typeFieldTaint[key] = merged
			a.changed = true
		}
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		if !hasSelfDeep(v) || !guardCarrierFields[sel.Sel.Name] {
			return
		}
		t := env.vars[id.Name]
		if t.fields == nil {
			t.fields = map[string]bool{}
		}
		if !t.fields[sel.Sel.Name] && len(t.fields) < guardMaxFields {
			t.fields[sel.Sel.Name] = true
			env.vars[id.Name] = t
		}
	}
}

func (a *guardAnalyzer) inferAssignType(env *guardEnv, name string, rhs ast.Expr) {
	if typ := a.exprType(env, rhs); typ != "" {
		env.types[name] = typ
	}
}

func (a *guardAnalyzer) exprType(env *guardEnv, e ast.Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *ast.Ident:
		return env.types[x.Name]
	case *ast.ParenExpr:
		return a.exprType(env, x.X)
	case *ast.StarExpr:
		return a.exprType(env, x.X)
	case *ast.UnaryExpr:
		return a.exprType(env, x.X)
	case *ast.SelectorExpr:
		base := a.exprType(env, x.X)
		if base == "" {
			return ""
		}
		if f := a.typeFields[base]; f != nil {
			return f[x.Sel.Name]
		}
	case *ast.CompositeLit:
		return a.parseTypeKey(env.file, x.Type)
	case *ast.CallExpr:
		targets := a.resolveCallTargets(env, x)
		for _, fn := range targets {
			if len(fn.resultTypes) > 0 {
				return fn.resultTypes[0]
			}
		}
	}
	return ""
}

func (a *guardAnalyzer) evalCallResults(env *guardEnv, e ast.Expr) []guardTaint {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return []guardTaint{a.evalExpr(env, e)}
	}
	if pkg, name, ok := a.qualifiedCall(env.file, call); ok && pkg == "os" && name == "Executable" && len(call.Args) == 0 {
		a.recordSelf(env, "os.Executable")
		return []guardTaint{{self: true}, {}}
	}
	if id, ok := call.Fun.(*ast.Ident); ok && (id.Name == "len" || id.Name == "cap") {
		a.evalCall(env, call)
		return []guardTaint{{}}
	}
	if targets := a.resolveCallTargets(env, call); len(targets) > 0 {
		a.evalCall(env, call)
		maxRes := 0
		for _, fn := range targets {
			if len(fn.resultTypes) > maxRes {
				maxRes = len(fn.resultTypes)
			}
		}
		out := make([]guardTaint, maxRes)
		for i := range out {
			for _, fn := range targets {
				if i < len(fn.returnTaints) {
					merged, _ := mergeGuardTaint(out[i], fn.returnTaints[i])
					out[i] = merged
				}
			}
		}
		return out
	}
	return []guardTaint{a.evalCall(env, call)}
}

func (a *guardAnalyzer) evalExpr(env *guardEnv, e ast.Expr) guardTaint {
	if e == nil || env.depth > 16 {
		return guardTaint{}
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		return guardTaint{}
	case *ast.Ident:
		if v, ok := env.vars[x.Name]; ok {
			return cloneGuardTaint(v)
		}
		if x.Name == "nil" || x.Name == "true" || x.Name == "false" {
			return guardTaint{}
		}
		if vars := a.pkgVars[env.file.pkg.path]; vars != nil {
			if gv := vars[x.Name]; gv != nil {
				child := &guardEnv{a: a, file: gv.file, top: env.top, vars: map[string]guardTaint{}, types: map[string]string{}, depth: env.depth + 1}
				return a.evalExpr(child, gv.expr)
			}
		}
		if len(a.funcs[env.file.pkg.path+"."+x.Name]) > 0 {
			return guardTaint{fnTargets: []string{env.file.pkg.path + "." + x.Name}}
		}
		return guardTaint{}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if imp, ok := env.file.imports[id.Name]; ok {
				if imp == "os" && x.Sel.Name == "Executable" {
					a.recordSelf(env, "os.Executable")
					v := guardTaint{self: true}
					return guardTaint{fnReturn: &v}
				}
				key := imp + "." + x.Sel.Name
				if len(a.funcs[key]) > 0 {
					return guardTaint{fnTargets: []string{key}}
				}
				return guardTaint{}
			}
		}
		base := a.evalExpr(env, x.X)
		out := guardTaint{}
		if base.self {
			out.self = true
		}
		if base.fields[x.Sel.Name] {
			out.self = true
		}
		if typ := a.exprType(env, x.X); typ != "" {
			if v, ok := a.typeFieldTaint[typ+"."+x.Sel.Name]; ok && hasSelfDeep(v) {
				out.self = true
			}
		}
		return out
	case *ast.ParenExpr:
		return a.evalExpr(env, x.X)
	case *ast.StarExpr:
		return a.evalExpr(env, x.X)
	case *ast.UnaryExpr:
		return a.evalExpr(env, x.X)
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			l := a.evalExpr(env, x.X)
			r := a.evalExpr(env, x.Y)
			merged, _ := mergeGuardTaint(l, r)
			return merged
		}
		a.evalExpr(env, x.X)
		a.evalExpr(env, x.Y)
		return guardTaint{}
	case *ast.IndexExpr:
		if sel, ok := x.X.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && env.file.imports[id.Name] == "os" && sel.Sel.Name == "Args" {
				if lit, ok := x.Index.(*ast.BasicLit); ok && lit.Value == "0" {
					a.recordSelf(env, "os.Args[0]")
					return guardTaint{self: true}
				}
			}
		}
		a.evalExpr(env, x.Index)
		return a.evalExpr(env, x.X)
	case *ast.SliceExpr:
		a.evalExpr(env, x.Low)
		a.evalExpr(env, x.High)
		a.evalExpr(env, x.Max)
		return a.evalExpr(env, x.X)
	case *ast.TypeAssertExpr:
		return a.evalExpr(env, x.X)
	case *ast.CompositeLit:
		return a.evalComposite(env, x)
	case *ast.FuncLit:
		return a.evalFuncLit(env, x)
	case *ast.CallExpr:
		return a.evalCall(env, x)
	default:
		return guardTaint{}
	}
}

func (a *guardAnalyzer) evalComposite(env *guardEnv, cl *ast.CompositeLit) guardTaint {
	typ := a.parseTypeKey(env.file, cl.Type)
	if typ == "os/exec.Cmd" {
		var pathTaint guardTaint
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "Path" {
					pathTaint = a.evalExpr(env, kv.Value)
				} else {
					a.evalExpr(env, kv.Value)
				}
				continue
			}
			a.evalExpr(env, el)
		}
		if hasSelfDeep(pathTaint) {
			a.recordSink(env, guardSinkEvent{Sink: "os/exec.Cmd", Shape: "{Path:<self>}", ProgramSelf: true})
		}
		return guardTaint{}
	}
	if _, isArray := cl.Type.(*ast.ArrayType); isArray {
		elems := make([]guardTaint, len(cl.Elts))
		anySelf := false
		for i, el := range cl.Elts {
			elems[i] = a.evalExpr(env, el)
			if hasSelfDeep(elems[i]) {
				anySelf = true
			}
		}
		var out guardTaint
		for _, t := range elems {
			merged, _ := mergeGuardTaint(out, t)
			out = merged
		}
		if anySelf {
			tokens := guardSliceTokens(cl.Elts, elems)
			a.recordArgv(env, "["+strings.Join(tokens, " ")+"]")
		}
		return out
	}
	if _, isMap := cl.Type.(*ast.MapType); isMap {
		for _, el := range cl.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				a.evalExpr(env, kv.Key)
				a.evalExpr(env, kv.Value)
			} else {
				a.evalExpr(env, el)
			}
		}
		return guardTaint{}
	}
	out := guardTaint{}
	for _, el := range cl.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			a.evalExpr(env, el)
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			a.evalExpr(env, kv.Value)
			continue
		}
		v := a.evalExpr(env, kv.Value)
		if hasSelfDeep(v) && guardCarrierFields[key.Name] && len(out.fields) < guardMaxFields {
			if out.fields == nil {
				out.fields = map[string]bool{}
			}
			out.fields[key.Name] = true
		}
		if typ != "" && hasSelfDeep(v) && guardCarrierFields[key.Name] {
			fk := typ + "." + key.Name
			merged, c := mergeGuardTaint(a.typeFieldTaint[fk], guardTaint{self: true})
			if c {
				a.typeFieldTaint[fk] = merged
				a.changed = true
			}
		}
	}
	return out
}

func guardSliceTokens(elts []ast.Expr, taints []guardTaint) []string {
	const maxTokens = 6
	var tokens []string
	for i, el := range elts {
		if len(tokens) >= maxTokens {
			tokens = append(tokens, "...")
			break
		}
		if i < len(taints) && hasSelfDeep(taints[i]) {
			tokens = append(tokens, "<self>")
			continue
		}
		if lit, ok := el.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil {
				if len(s) > 32 {
					s = s[:32] + "..."
				}
				tokens = append(tokens, strconv.Quote(s))
				continue
			}
		}
		tokens = append(tokens, "<v>")
	}
	if len(elts) > maxTokens && len(tokens) == maxTokens {
		tokens = append(tokens, "...")
	}
	return tokens
}

func (a *guardAnalyzer) evalFuncLit(env *guardEnv, lit *ast.FuncLit) guardTaint {
	child := env.clone()
	rets := make([]guardTaint, 1)
	child.ret = &rets
	a.analyzeStmt(child, lit.Body)
	merged := rets[0]
	return guardTaint{fnReturn: &merged}
}

func (a *guardAnalyzer) evalCall(env *guardEnv, call *ast.CallExpr) guardTaint {
	results := a.evalCallFull(env, call)
	var out guardTaint
	for _, r := range results {
		merged, c := mergeGuardTaint(out, r)
		if c {
			out = merged
		}
	}
	return out
}

func (a *guardAnalyzer) evalCallFull(env *guardEnv, call *ast.CallExpr) []guardTaint {
	if pkg, name, ok := a.qualifiedCall(env.file, call); ok {
		if pkg == "os" && name == "Executable" && len(call.Args) == 0 {
			a.recordSelf(env, "os.Executable")
			return []guardTaint{{self: true}, {}}
		}
		if isGuardSpawnSink(pkg, name) {
			argTaints := make([]guardTaint, len(call.Args))
			for i, arg := range call.Args {
				argTaints[i] = a.evalExpr(env, arg)
			}
			progIdx, argsStart := -1, -1
			switch {
			case pkg == "os/exec" && name == "Command":
				progIdx, argsStart = 0, 1
			case pkg == "os/exec" && name == "CommandContext":
				progIdx, argsStart = 1, 2
			case pkg == "github.com/kang-sw/devenv/internal/wsexec" && name == "Command":
				progIdx, argsStart = 1, 2
			case pkg == "github.com/kang-sw/devenv/internal/wsexec" && name == "CommandContext":
				progIdx, argsStart = 2, 3
			case pkg == "os" && name == "StartProcess":
				progIdx, argsStart = 0, 1
			case pkg == "syscall" && name == "Exec":
				progIdx, argsStart = 0, 1
			case pkg == "golang.org/x/sys/unix" && name == "Exec":
				progIdx, argsStart = 0, 1
			}
			progSelf := progIdx >= 0 && progIdx < len(argTaints) && hasSelfDeep(argTaints[progIdx])
			argsSelf := false
			if argsStart >= 0 {
				for i := argsStart; i < len(argTaints); i++ {
					if hasSelfDeep(argTaints[i]) {
						argsSelf = true
					}
				}
			}
			if progSelf || argsSelf {
				shape := guardCallShape(call, argTaints)
				a.recordSink(env, guardSinkEvent{
					Sink: pkg + "." + name, Shape: shape,
					ProgramSelf: progSelf, ArgsSelf: argsSelf,
				})
			}
			return []guardTaint{{}}
		}
	}

	if id, ok := call.Fun.(*ast.Ident); ok {
		if id.Name == "append" && env.vars[id.Name].empty() {
			var out guardTaint
			for _, arg := range call.Args {
				merged, _ := mergeGuardTaint(out, a.evalExpr(env, arg))
				out = merged
			}
			return []guardTaint{out}
		}
		switch id.Name {
		case "len", "cap", "make", "new", "copy", "delete", "close", "panic", "recover":
			for _, arg := range call.Args {
				a.evalExpr(env, arg)
			}
			return []guardTaint{{}}
		case "string":
			if len(call.Args) == 1 {
				return []guardTaint{a.evalExpr(env, call.Args[0])}
			}
			return []guardTaint{{}}
		}
	}

	funT := a.evalExpr(env, call.Fun)
	argTaints := make([]guardTaint, len(call.Args))
	for i, arg := range call.Args {
		argTaints[i] = a.evalExpr(env, arg)
	}

	targets := a.resolveCallTargets(env, call)
	if len(targets) == 0 && len(funT.fnTargets) > 0 {
		for _, key := range funT.fnTargets {
			targets = append(targets, a.funcs[key]...)
		}
	}
	if len(targets) > 0 {
		var recvTaint guardTaint
		sel, isSel := call.Fun.(*ast.SelectorExpr)
		if isSel {
			if id, ok := sel.X.(*ast.Ident); ok {
				if _, isPkg := env.file.imports[id.Name]; isPkg {
					isSel = false
				}
			}
		}
		methodCall := false
		if isSel {
			recvTaint = a.evalExpr(env, sel.X)
			methodCall = true
		}
		for _, fn := range targets {
			a.propagateCall(fn, methodCall, recvTaint, call, argTaints)
		}
		maxRes := 0
		for _, fn := range targets {
			if len(fn.resultTypes) > maxRes {
				maxRes = len(fn.resultTypes)
			}
		}
		if maxRes == 0 {
			return []guardTaint{{}}
		}
		out := make([]guardTaint, maxRes)
		for i := range out {
			for _, fn := range targets {
				if i < len(fn.returnTaints) {
					merged, _ := mergeGuardTaint(out[i], fn.returnTaints[i])
					out[i] = merged
				}
			}
		}
		return out
	}
	if funT.fnReturn != nil && !funT.fnReturn.empty() {
		return []guardTaint{*funT.fnReturn}
	}
	if pkg, name, ok := a.qualifiedCall(env.file, call); ok {
		if guardPassthroughCall(pkg, name) {
			var out guardTaint
			for _, t := range argTaints {
				merged, _ := mergeGuardTaint(out, t)
				out = merged
			}
			return []guardTaint{out}
		}
	}
	if len(argTaints) > 0 && guardReceiverPassthrough(env, call) {
		var out guardTaint
		for _, t := range argTaints {
			merged, _ := mergeGuardTaint(out, t)
			out = merged
		}
		return []guardTaint{out}
	}
	return []guardTaint{{}}
}

func guardReceiverPassthrough(env *guardEnv, call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	typ := env.a.exprType(env, sel.X)
	return typ == "strings.Builder" || typ == "bytes.Buffer"
}

func guardPassthroughCall(pkg, name string) bool {
	switch pkg {
	case "fmt":
		return name == "Sprintf" || name == "Sprint" || name == "Sprintln" || name == "Errorf"
	case "strings":
		switch name {
		case "TrimSpace", "Trim", "TrimPrefix", "TrimSuffix", "TrimLeft", "TrimRight", "ToLower", "ToUpper", "Replace", "ReplaceAll", "Join":
			return true
		}
	case "path/filepath":
		switch name {
		case "Join", "Dir", "Base", "Clean", "Ext", "Abs", "FromSlash", "ToSlash", "EvalSymlinks":
			return true
		}
	case "path":
		return name == "Join" || name == "Dir" || name == "Base" || name == "Clean"
	case "github.com/kang-sw/devenv/internal/wsexec":
		return name == "HideWindow" || name == "LookPath"
	}
	return false
}

func (a *guardAnalyzer) propagateCall(fn *guardFunc, isMethod bool, recvTaint guardTaint, call *ast.CallExpr, argTaints []guardTaint) {
	base := 0
	if isMethod {
		if len(fn.paramTaints) > 0 {
			merged, c := mergeGuardTaint(fn.paramTaints[0], recvTaint)
			if c {
				fn.paramTaints[0] = merged
				a.changed = true
				a.activate(fn.key)
			}
		}
		base = 1
	}
	for i, t := range argTaints {
		if i >= len(call.Args) {
			break
		}
		idx := base + i
		if idx >= len(fn.params) {
			last := len(fn.params) - 1
			if last >= base && fn.params[last].variadic {
				idx = last
			} else {
				continue
			}
		}
		merged, c := mergeGuardTaint(fn.paramTaints[idx], t)
		if c {
			fn.paramTaints[idx] = merged
			a.changed = true
			a.activate(fn.key)
		}
	}
}

func (a *guardAnalyzer) activate(key string) {
	if !a.active[key] {
		a.active[key] = true
		a.changed = true
	}
}

func (a *guardAnalyzer) resolveCallTargets(env *guardEnv, call *ast.CallExpr) []*guardFunc {
	var out []*guardFunc
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if v, ok := env.vars[fun.Name]; ok && len(v.fnTargets) > 0 {
			for _, k := range v.fnTargets {
				out = append(out, a.funcs[k]...)
			}
			return out
		}
		out = append(out, a.funcs[env.file.pkg.path+"."+fun.Name]...)
	case *ast.SelectorExpr:
		if id, ok := fun.X.(*ast.Ident); ok {
			if imp, ok := env.file.imports[id.Name]; ok {
				out = append(out, a.funcs[imp+"."+fun.Sel.Name]...)
				return out
			}
		}
		baseType := a.exprType(env, fun.X)
		if baseType != "" {
			if mm := a.methods[baseType]; mm != nil {
				out = append(out, mm[fun.Sel.Name]...)
			}
		}
	}
	return out
}

func guardCallShape(call *ast.CallExpr, taints []guardTaint) string {
	const maxArgs = 5
	var tokens []string
	for i, arg := range call.Args {
		if i >= maxArgs {
			tokens = append(tokens, "...")
			break
		}
		tok := "<v>"
		if i < len(taints) && hasSelfDeep(taints[i]) {
			tok = "<self>"
		} else if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil {
				if len(s) > 40 {
					s = s[:40] + "..."
				}
				tok = strconv.Quote(s)
			}
		} else if id, ok := arg.(*ast.Ident); ok {
			tok = id.Name
		} else if sel, ok := arg.(*ast.SelectorExpr); ok {
			tok = guardExprText(sel)
		}
		if i == len(call.Args)-1 && call.Ellipsis != token.NoPos {
			tok += "..."
		}
		tokens = append(tokens, tok)
	}
	return strings.Join(tokens, " ")
}

func guardExprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return guardExprText(x.X) + "." + x.Sel.Name
	case *ast.CallExpr:
		return guardExprText(x.Fun) + "(...)"
	case *ast.StarExpr:
		return "*" + guardExprText(x.X)
	case *ast.UnaryExpr:
		return x.Op.String() + guardExprText(x.X)
	case *ast.IndexExpr:
		return guardExprText(x.X) + "[" + guardExprText(x.Index) + "]"
	case *ast.SliceExpr:
		return guardExprText(x.X) + "[...]"
	case *ast.BasicLit:
		return x.Value
	case *ast.Ellipsis:
		return "..." + guardExprText(x.Elt)
	}
	return "<expr>"
}

func scanGuardDisk(root string) (*guardAnalyzer, error) {
	a := newGuardAnalyzer()
	for _, sub := range []string{"cmd/ws-mcp", "internal"} {
		base := filepath.Join(root, filepath.FromSlash(sub))
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if name == "testdata" || name == "vendor" || name == ".git" {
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
			return a.addFile(rel, string(raw))
		})
		if err != nil {
			return nil, err
		}
	}
	return a, nil
}

func scanGuardSources(files map[string]string) (*guardAnalyzer, error) {
	a := newGuardAnalyzer()
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := a.addFile(k, files[k]); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func guardModuleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above package directory")
		}
		dir = parent
	}
}

type guardExpectedSink struct {
	Event guardSinkEvent
	Role  string
}

var selfSpawnExpectedSinks = []guardExpectedSink{
	{guardSinkEvent{Path: "cmd/ws-mcp/lock_remote_probe_worker.go", Func: "runRemoteProbe", Sink: "os/exec.Command", Shape: `<self> <self>...`, ProgramSelf: true, ArgsSelf: true}, "remote lock probe payload worker (dispatch-only re-exec of lock-remote-payload argv)"},
	{guardSinkEvent{Path: "cmd/ws-mcp/lock_remote_prune_worker.go", Func: "startRemotePruneWith", Sink: "os/exec.Command", Shape: `<self> "lock-remote-prune" <v>`, ProgramSelf: true, ArgsSelf: false}, "remote lock prune payload (dispatch-only re-exec)"},
	{guardSinkEvent{Path: "internal/wsdashboard/spawn_unix.go", Func: "startDetachedWithPipes", Sink: "os/exec.Command", Shape: "<self> args...", ProgramSelf: true, ArgsSelf: false}, "dashboard detached successor/daemon exec"},
	{guardSinkEvent{Path: "internal/wsdashboard/spawn_windows.go", Func: "startDetachedWithEnvironment", Sink: "os/exec.Command", Shape: "<self> args...", ProgramSelf: true, ArgsSelf: false}, "dashboard detached successor/daemon exec (Windows)"},
	{guardSinkEvent{Path: "internal/wsholdergo/bootstrap.go", Func: "launchCore", Sink: "os/exec.Command", Shape: "<self> args...", ProgramSelf: true, ArgsSelf: false}, "holder bootstrap (production managers selected only under gated newDashboardHoldersWithCore)"},
	{guardSinkEvent{Path: "internal/wsholdergo/process_unix.go", Func: "nativeStarter.Start", Sink: "os/exec.Command", Shape: "<self> <self>...", ProgramSelf: true, ArgsSelf: true}, "holder process spawn from spec.Argv"},
	{guardSinkEvent{Path: "internal/wsholdergo/pty_unix.go", Func: "startPTY", Sink: "os/exec.Command", Shape: "<self> <self>...", ProgramSelf: true, ArgsSelf: true}, "PTY holder process spawn from spec.Argv"},
	{guardSinkEvent{Path: "internal/wslock/anchor_unix.go", Func: "startAnchor", Sink: "os/exec.Command", Shape: `"/bin/sh" <self>...`, ProgramSelf: false, ArgsSelf: true}, "lock anchor shell dispatch (transient)"},
	{guardSinkEvent{Path: "internal/wslock/anchor_windows.go", Func: "windowsAnchor.Admit", Sink: "os/exec.Command", Shape: "<self> <self>...", ProgramSelf: true, ArgsSelf: true}, "lock anchor dispatch on Windows (transient)"},
	{guardSinkEvent{Path: "internal/wslockremote/serve.go", Func: "serveRsync", Sink: "os/exec.CommandContext", Shape: "ctx <v> <self>...", ProgramSelf: false, ArgsSelf: true}, "lock-bridge rsync server argv carrying bridge executable"},
	{guardSinkEvent{Path: "internal/wslockremote/sync_direct.go", Func: "directRsyncDriver.Push", Sink: "os/exec.CommandContext", Shape: "ctx p.LocalRsync <self>...", ProgramSelf: false, ArgsSelf: true}, "lock-bridge rsync transport argv carrying bridge executable"},
	{guardSinkEvent{Path: "internal/wslockremote/sync_rsync.go", Func: "pushRsync", Sink: "os/exec.CommandContext", Shape: "ctx opts.Rsync <self>...", ProgramSelf: false, ArgsSelf: true}, "lock-bridge rsync transport argv carrying bridge executable"},
	{guardSinkEvent{Path: "internal/wssplash/launcher.go", Func: "defaultProcessStarter", Sink: "os/exec.Command", Shape: "<self> args...", ProgramSelf: true, ArgsSelf: false}, "splash non-resident helper"},
}

func TestSelfSpawnGuard(t *testing.T) {
	root := guardModuleRoot(t)
	a, err := scanGuardDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.analyzeAll(); err != nil {
		t.Fatal(err)
	}
	actual := map[guardSinkEvent]int{}
	for ev, n := range a.sinkCounts {
		actual[ev] = n
	}
	expected := map[guardSinkEvent]int{}
	for _, s := range selfSpawnExpectedSinks {
		expected[s.Event] += 1
	}
	missing := []string{}
	for ev, n := range expected {
		if actual[ev] < n {
			missing = append(missing, fmt.Sprintf("missing sink %s | %s | %s | %q prog=%v args=%v (want %d got %d)", ev.Path, ev.Func, ev.Sink, ev.Shape, ev.ProgramSelf, ev.ArgsSelf, n, actual[ev]))
		}
	}
	extra := []string{}
	for ev, n := range actual {
		want := expected[ev]
		if n > want {
			extra = append(extra, fmt.Sprintf("unlisted self-spawn sink %s | %s | %s | %q prog=%v args=%v (got %d want %d)", ev.Path, ev.Func, ev.Sink, ev.Shape, ev.ProgramSelf, ev.ArgsSelf, n, want))
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("self-spawn sink set drifted:\nmissing: %v\nunlisted: %v", missing, extra)
	}

	files, err := guardReadDiskSources(root)
	if err != nil {
		t.Fatal(err)
	}
	if v := guardGateViolations(files); len(v) > 0 {
		t.Fatalf("production process gate violations: %v", v)
	}
}

func guardReadDiskSources(root string) (map[string]string, error) {
	files := map[string]string{}
	for _, sub := range []string{"cmd/ws-mcp", "internal"} {
		base := filepath.Join(root, filepath.FromSlash(sub))
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if name == "testdata" || name == "vendor" || name == ".git" {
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
			files[normalizeGuardPath(rel)] = string(raw)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// gate sources and checks

type guardParsedFile struct {
	rel     string
	af      *ast.File
	imports map[string]string
}

func guardParseGateFiles(files map[string]string) (map[string]*guardParsedFile, error) {
	out := map[string]*guardParsedFile{}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, rel := range keys {
		af, err := parser.ParseFile(token.NewFileSet(), rel, files[rel], parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse gate %s: %w", rel, err)
		}
		imports := map[string]string{}
		for _, is := range af.Imports {
			imp, err := strconv.Unquote(is.Path.Value)
			if err != nil {
				continue
			}
			alias := path.Base(imp)
			if is.Name != nil {
				alias = is.Name.Name
			}
			if alias != "_" && alias != "." {
				imports[alias] = imp
			}
		}
		out[rel] = &guardParsedFile{rel: rel, af: af, imports: imports}
	}
	return out, nil
}

const (
	guardWsholdergoPkg = "github.com/kang-sw/devenv/internal/wsholdergo"
	guardHolderhubPkg  = "github.com/kang-sw/devenv/internal/holderhub"
)

func (f *guardParsedFile) callPackage(call *ast.CallExpr, pkg, name string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	return f.imports[id.Name] == pkg
}

func (f *guardParsedFile) funcsNamed(name string) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, d := range f.af.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if ok && fd.Name.Name == name && fd.Body != nil {
			out = append(out, fd)
		}
	}
	return out
}

func guardWalkGatedCalls(body *ast.BlockStmt, isGate func(ast.Expr) bool) map[*ast.CallExpr]bool {
	calls := map[*ast.CallExpr]bool{}
	var walk func(ast.Node, bool)
	walk = func(n ast.Node, gate bool) {
		if n == nil {
			return
		}
		ast.Inspect(n, func(c ast.Node) bool {
			if c == nil {
				return true
			}
			switch x := c.(type) {
			case *ast.IfStmt:
				walk(x.Init, gate)
				walk(x.Cond, gate)
				walk(x.Body, gate || isGate(x.Cond))
				if x.Else != nil {
					walk(x.Else, gate)
				}
				return false
			case *ast.CallExpr:
				calls[x] = gate
			}
			return true
		})
	}
	walk(body, false)
	return calls
}

func guardIsDrainDirGate(f *guardParsedFile, expr ast.Expr) bool {
	bin, ok := expr.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return false
	}
	left, right := guardCleanArg(f, bin.X), guardCleanArg(f, bin.Y)
	return (left == "opts.CacheDir" && right == "dir") || (left == "dir" && right == "opts.CacheDir")
}

func guardCleanArg(f *guardParsedFile, e ast.Expr) string {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Clean" {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || f.imports[id.Name] != "path/filepath" {
		return ""
	}
	switch a := call.Args[0].(type) {
	case *ast.Ident:
		return a.Name
	case *ast.SelectorExpr:
		if base, ok := a.X.(*ast.Ident); ok {
			return base.Name + "." + a.Sel.Name
		}
	}
	return ""
}

func guardContainsRequireCoreCond(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "RequireCoreShards" {
			found = true
			return false
		}
		return true
	})
	return found
}

func guardHasNotRequireCoreCond(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		if u, ok := n.(*ast.UnaryExpr); ok && u.Op == token.NOT {
			if sel, ok := u.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "RequireCoreShards" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func guardHasCoreShardHostLaunch(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(c ast.Node) bool {
		if found {
			return false
		}
		call, ok := c.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "LaunchShard" {
			return true
		}
		inner, ok := sel.X.(*ast.CallExpr)
		if !ok {
			return true
		}
		is, ok := inner.Fun.(*ast.SelectorExpr)
		if ok && is.Sel.Name == "CoreShardHost" {
			found = true
			return false
		}
		return true
	})
	return found
}

func guardHasDrainOnlyTrue(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(c ast.Node) bool {
		if found {
			return false
		}
		cl, ok := c.(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, el := range cl.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == "DrainOnly" {
				if v, ok := kv.Value.(*ast.Ident); ok && v.Name == "true" {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func guardGateViolations(files map[string]string) []string {
	parsed, err := guardParseGateFiles(files)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }

	// Every production wsholdergo.NewManager call must live at a pinned gated site.
	for rel, f := range parsed {
		if strings.HasPrefix(rel, "internal/wsholdergo/") {
			continue
		}
		ast.Inspect(f.af, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !f.callPackage(call, guardWsholdergoPkg, "NewManager") {
				return true
			}
			found := false
			if df := parsed["cmd/ws-mcp/dashboard.go"]; df != nil && rel == "cmd/ws-mcp/dashboard.go" {
				for _, fd := range df.funcsNamed("newDashboardHoldersWithCore") {
					ast.Inspect(fd.Body, func(c ast.Node) bool {
						if c == call {
							found = true
							return false
						}
						return true
					})
				}
			}
			if !found {
				add("%s: wsholdergo.NewManager outside gated newDashboardHoldersWithCore", rel)
			}
			return true
		})
	}

	// Dashboard manager selection and RequireCoreShards wiring.
	if df := parsed["cmd/ws-mcp/dashboard.go"]; df != nil {
		funcs := df.funcsNamed("newDashboardHoldersWithCore")
		if len(funcs) != 1 {
			add("cmd/ws-mcp/dashboard.go: newDashboardHoldersWithCore must exist once (got %d)", len(funcs))
		} else {
			fd := funcs[0]
			calls := guardWalkGatedCalls(fd.Body, func(e ast.Expr) bool { return guardIsDrainDirGate(df, e) })
			nonDrain, drain := 0, 0
			for call, gated := range calls {
				if !df.callPackage(call, guardWsholdergoPkg, "NewManager") {
					continue
				}
				if gated {
					drain++
				} else {
					nonDrain++
				}
			}
			if nonDrain != 2 {
				add("cmd/ws-mcp/dashboard.go: newDashboardHoldersWithCore must have 2 production NewManager calls outside the legacy drain gate (got %d)", nonDrain)
			}
			if drain != 2 {
				add("cmd/ws-mcp/dashboard.go: newDashboardHoldersWithCore must have 2 NewManager calls inside the CacheDir!=dir drain gate (got %d)", drain)
			}
			// Drain-only managers stay guarded and carry DrainOnly: true.
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				ifs, ok := n.(*ast.IfStmt)
				if !ok || !guardIsDrainDirGate(df, ifs.Cond) {
					return true
				}
				if !guardHasDrainOnlyTrue(ifs.Body) {
					add("cmd/ws-mcp/dashboard.go: legacy drain gate must construct DrainOnly options")
				}
				return true
			})
			// Every holderhub.Options composite in production selects RequireCoreShards.
			for rel, f := range parsed {
				ast.Inspect(f.af, func(n ast.Node) bool {
					cl, ok := n.(*ast.CompositeLit)
					if !ok {
						return true
					}
					sel, ok := cl.Type.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Options" {
						return true
					}
					id, ok := sel.X.(*ast.Ident)
					if !ok || f.imports[id.Name] != guardHolderhubPkg {
						return true
					}
					okField := false
					for _, el := range cl.Elts {
						kv, ok := el.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "RequireCoreShards" {
							if v, ok := kv.Value.(*ast.Ident); ok && v.Name == "true" {
								okField = true
							}
						}
					}
					if !okField || rel != "cmd/ws-mcp/dashboard.go" {
						if !okField {
							add("%s: holderhub.Options must set RequireCoreShards: true", rel)
						}
					}
					return true
				})
			}
			// holderhub.New only in this function.
			for rel, f := range parsed {
				ast.Inspect(f.af, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || !f.callPackage(call, guardHolderhubPkg, "New") {
						return true
					}
					inFunc := false
					if rel == "cmd/ws-mcp/dashboard.go" {
						ast.Inspect(fd.Body, func(c ast.Node) bool {
							if c == call {
								inFunc = true
								return false
							}
							return true
						})
					}
					if !inFunc {
						add("%s: holderhub.New outside gated newDashboardHoldersWithCore", rel)
					}
					return true
				})
			}
		}
	}

	// Shared bootstrap cannot select arbitrary standalone managers.
	for rel, f := range parsed {
		if rel == "cmd/ws-mcp/dashboard.go" {
			continue
		}
		if strings.HasPrefix(rel, "internal/wsholdergo/") {
			continue
		}
		// already reported above for NewManager

		// Only launchStandaloneShard may call ShardManagerFor.
		ast.Inspect(f.af, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "ShardManagerFor" {
				return true
			}
			allowed := false
			for _, fd := range f.funcsNamed("launchStandaloneShard") {
				ast.Inspect(fd.Body, func(c ast.Node) bool {
					if c == call {
						allowed = true
						return false
					}
					return true
				})
			}
			if !allowed {
				add("%s: ShardManagerFor outside gated launchStandaloneShard", rel)
			}
			return true
		})
	}

	// Hub.New discovery sharing is gated by !RequireCoreShards.
	if hf := parsed["internal/holderhub/hub.go"]; hf != nil {
		funcs := hf.funcsNamed("New")
		if len(funcs) != 1 {
			add("internal/holderhub/hub.go: New must exist once (got %d)", len(funcs))
		} else {
			fd := funcs[0]
			// coreShards field wiring
			wired := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				cl, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				for _, el := range cl.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "coreShards" {
						if sel, ok := kv.Value.(*ast.SelectorExpr); ok && sel.Sel.Name == "RequireCoreShards" {
							wired = true
						}
					}
				}
				return true
			})
			if !wired {
				add("internal/holderhub/hub.go: Hub.New must wire coreShards: o.RequireCoreShards")
			}
			calls := guardWalkGatedCalls(fd.Body, guardHasNotRequireCoreCond)
			for call, gated := range calls {
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "ShardManager" {
					continue
				}
				if !gated {
					add("internal/holderhub/hub.go: ShardManager discovery call must be gated by !RequireCoreShards")
				}
			}
			// Reject any ShardManager call in other holderhub functions.
			for _, d := range hf.af.Decls {
				fd2, ok := d.(*ast.FuncDecl)
				if !ok || fd2.Body == nil || (fd2.Name.Name == "New" && fd2.Recv == nil) {
					continue
				}
				ast.Inspect(fd2.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "ShardManager" {
						add("internal/holderhub/hub.go: ShardManager discovery outside gated Hub.New")
					}
					return true
				})
			}
		}
	}

	// Hub.LaunchShard gating + phase-3 compatibility.
	if sf := parsed["internal/holderhub/shards.go"]; sf != nil {
		launch := sf.funcsNamed("LaunchShard")
		standalone := sf.funcsNamed("launchStandaloneShard")
		if len(launch) != 1 {
			add("internal/holderhub/shards.go: LaunchShard must exist once (got %d)", len(launch))
		}
		if len(launch) == 1 {
			fd := launch[0]
			gatePresent := false
			standaloneCalls := 0
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				ifs, ok := n.(*ast.IfStmt)
				if ok && guardContainsRequireCoreCond(ifs.Cond) && guardHasCoreShardHostLaunch(ifs.Body) {
					gatePresent = true
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "launchStandaloneShard" {
					standaloneCalls++
				}
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "launchStandaloneShard" {
					standaloneCalls++
				}
				return true
			})
			phase3 := len(standalone) == 0
			if phase3 {
				if !guardHasCoreShardHostLaunch(fd.Body) || standaloneCalls != 0 {
					add("internal/holderhub/shards.go: phase-3 LaunchShard must delegate directly to CoreShardHost.LaunchShard")
				}
			} else {
				if !gatePresent {
					add("internal/holderhub/shards.go: LaunchShard must gate standalone fallback behind RequireCoreShards")
				}
				if standaloneCalls == 0 {
					add("internal/holderhub/shards.go: standalone fallback must be reachable only through gated LaunchShard")
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func guardFixtureSinkCounts(t *testing.T, files map[string]string) map[guardSinkEvent]int {
	t.Helper()
	a, err := scanGuardSources(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.analyzeAll(); err != nil {
		t.Fatal(err)
	}
	out := map[guardSinkEvent]int{}
	for ev, n := range a.sinkCounts {
		ev.Shape = ""
		out[ev] += n
	}
	return out
}

func guardCompareFixtureSinks(t *testing.T, actual map[guardSinkEvent]int, want ...guardSinkEvent) {
	t.Helper()
	expected := map[guardSinkEvent]int{}
	for _, ev := range want {
		ev.Shape = ""
		expected[ev]++
	}
	for ev, n := range expected {
		if actual[ev] != n {
			t.Errorf("missing/incorrect sink %s | %s | %s prog=%v args=%v: got %d want %d", ev.Path, ev.Func, ev.Sink, ev.ProgramSelf, ev.ArgsSelf, actual[ev], n)
		}
	}
	for ev, n := range actual {
		if expected[ev] == 0 {
			t.Errorf("unlisted sink %s | %s | %s prog=%v args=%v x%d", ev.Path, ev.Func, ev.Sink, ev.ProgramSelf, ev.ArgsSelf, n)
		}
	}
}

func TestSelfSpawnGuardFixtures(t *testing.T) {
	t.Run("positive_alias_named_self_windows_and_wrappers", func(t *testing.T) {
		files := map[string]string{
			"cmd/ws-mcp/fixture.go": `package main
import (
	o "os"
	x "os/exec"
)
func aliasExe() {
	exe, _ := o.Executable()
	_ = x.Command(exe, "serve")
}
func argsZero() {
	self := o.Args[0]
	_ = x.Command(self)
}
func runPath(p string) {
	_ = x.Command(p)
}
func namedSelf() {
	self, _ := o.Executable()
	runPath(self)
}
func selfArgv() []string {
	exe, _ := o.Executable()
	return []string{exe, "run"}
}
func argvWrapper() {
	argv := selfArgv()
	_ = x.Command(argv[0], argv[1:]...)
}
type carrier struct{ Executable string }
func structCarrier() {
	exe, _ := o.Executable()
	c := carrier{Executable: exe}
	_ = x.Command(c.Executable)
}
`,
			"internal/wsfix/spawn_windows.go": `package wsfix
import (
	"os"
	"os/exec"
)
func windowsLiteral() {
	exe, _ := os.Executable()
	_ = &exec.Cmd{Path: exe}
}
`,
		}
		got := guardFixtureSinkCounts(t, files)
		guardCompareFixtureSinks(t, got,
			guardSinkEvent{Path: "cmd/ws-mcp/fixture.go", Func: "aliasExe", Sink: "os/exec.Command", ProgramSelf: true},
			guardSinkEvent{Path: "cmd/ws-mcp/fixture.go", Func: "argsZero", Sink: "os/exec.Command", ProgramSelf: true},
			guardSinkEvent{Path: "cmd/ws-mcp/fixture.go", Func: "runPath", Sink: "os/exec.Command", ProgramSelf: true},
			guardSinkEvent{Path: "cmd/ws-mcp/fixture.go", Func: "argvWrapper", Sink: "os/exec.Command", ProgramSelf: true, ArgsSelf: true},
			guardSinkEvent{Path: "cmd/ws-mcp/fixture.go", Func: "structCarrier", Sink: "os/exec.Command", ProgramSelf: true},
			guardSinkEvent{Path: "internal/wsfix/spawn_windows.go", Func: "windowsLiteral", Sink: "os/exec.Cmd", Shape: "{Path:<self>}", ProgramSelf: true},
		)
	})

	t.Run("negative_unknown_sink_and_same_function_addition", func(t *testing.T) {
		base := `package main
import (
	"os"
	"os/exec"
)
func launch() {
	exe, _ := os.Executable()
	_ = exec.Command(exe)
}
`
		allowed := []guardSinkEvent{{Path: "cmd/ws-mcp/fixture.go", Func: "launch", Sink: "os/exec.Command", ProgramSelf: true}}
		got := guardFixtureSinkCounts(t, map[string]string{"cmd/ws-mcp/fixture.go": base})
		guardCompareFixtureSinks(t, got, allowed...)

		// Same-function addition: a second self spawn in launch must appear and be rejected.
		sameFunc := `package main
import (
	"os"
	"os/exec"
)
func launch() {
	exe, _ := os.Executable()
	_ = exec.Command(exe)
	_ = exec.Command(exe, "again")
}
`
		gotSame := guardFixtureSinkCounts(t, map[string]string{"cmd/ws-mcp/fixture.go": sameFunc})
		sameTotal := 0
		for _, n := range gotSame {
			sameTotal += n
		}
		if sameTotal != 2 {
			t.Fatalf("same-function additional spawn not counted separately: got %v", gotSame)
		}

		unknown := `package main
import (
	"os"
	"os/exec"
)
func other() {
	self := os.Args[0]
	_ = exec.Command(self)
}
`
		gotUnknown := guardFixtureSinkCounts(t, map[string]string{"cmd/ws-mcp/fixture.go": unknown})
		if len(gotUnknown) != 1 {
			t.Fatalf("unknown self spawn not detected: %v", gotUnknown)
		}
		for ev := range gotUnknown {
			if ev.Func != "other" {
				t.Fatalf("unknown self spawn attributed to wrong function: %v", ev)
			}
		}
	})

	t.Run("gate_fixtures", func(t *testing.T) {
		dashboard := func(guardCond string, requireCore bool, drainOnly bool) string {
			req := "true"
			if !requireCore {
				req = "false"
			}
			drainFlag := "true"
			if !drainOnly {
				drainFlag = "false"
			}
			return `package main
import (
	"io"
	"path/filepath"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)
func newDashboardHoldersWithCore(dir string, logw io.Writer, execLink *hostedExecLink, opts wsholdergo.EnsureOptions) *holderhub.Hub {
	coreManager, err := wsholdergo.NewManager(opts)
	_ = err
	ptyOpts := opts
	ptyOpts.Kind = "pty"
	ptyManager, err := wsholdergo.NewManager(ptyOpts)
	_ = err
	hubOpts := holderhub.Options{Core: coreManager, PTY: ptyManager, RequireCoreShards: ` + req + `}
	if ` + guardCond + ` {
		drainOpts := wsholdergo.EnsureOptions{CacheDir: dir, DrainOnly: ` + drainFlag + `}
		hubOpts.LegacyCore, err = wsholdergo.NewManager(drainOpts)
		_ = err
		drainOpts.Kind = "pty"
		hubOpts.LegacyPTY, err = wsholdergo.NewManager(drainOpts)
		_ = err
	}
	hub := holderhub.New(hubOpts)
	hub.AddSink(execLink)
	return hub
}
`
		}
		validDash := dashboard("filepath.Clean(opts.CacheDir) != filepath.Clean(dir)", true, true)
		if v := guardGateViolations(map[string]string{"cmd/ws-mcp/dashboard.go": validDash}); len(v) != 0 {
			t.Fatalf("valid dashboard rejected: %v", v)
		}
		ungated := dashboard("true", true, true)
		if v := guardGateViolations(map[string]string{"cmd/ws-mcp/dashboard.go": ungated}); len(v) == 0 {
			t.Fatal("ungated legacy drain manager accepted")
		}
		noCore := dashboard("filepath.Clean(opts.CacheDir) != filepath.Clean(dir)", false, true)
		if v := guardGateViolations(map[string]string{"cmd/ws-mcp/dashboard.go": noCore}); len(v) == 0 {
			t.Fatal("RequireCoreShards: false accepted")
		}
		noDrain := dashboard("filepath.Clean(opts.CacheDir) != filepath.Clean(dir)", true, false)
		if v := guardGateViolations(map[string]string{"cmd/ws-mcp/dashboard.go": noDrain}); len(v) == 0 {
			t.Fatal("drain manager without DrainOnly: true accepted")
		}
		// shared bootstrap must not construct standalone managers
		sharedBootstrap := `package main
import "github.com/kang-sw/devenv/internal/wsholdergo"
func sharedBootstrap(opts wsholdergo.EnsureOptions) {
	_, _ = wsholdergo.NewManager(opts)
}
`
		if v := guardGateViolations(map[string]string{"cmd/ws-mcp/bootstrap.go": sharedBootstrap}); len(v) == 0 {
			t.Fatal("shared bootstrap arbitrary NewManager accepted")
		}

		hubGood := `package holderhub
import "github.com/kang-sw/devenv/internal/wsholdergo"
func New(o Options) *Hub {
	var shardDiscovery *wsholdergo.Manager
	if !o.RequireCoreShards && o.Core != nil {
		shardDiscovery, _ = o.Core.ShardManager("")
	}
	h := &Hub{coreShards: o.RequireCoreShards}
	_ = shardDiscovery
	return h
}
`
		if v := guardGateViolations(map[string]string{"internal/holderhub/hub.go": hubGood}); len(v) != 0 {
			t.Fatalf("valid Hub.New rejected: %v", v)
		}
		hubUngated := `package holderhub
import "github.com/kang-sw/devenv/internal/wsholdergo"
func New(o Options) *Hub {
	var shardDiscovery *wsholdergo.Manager
	if o.Core != nil {
		shardDiscovery, _ = o.Core.ShardManager("")
	}
	h := &Hub{coreShards: o.RequireCoreShards}
	_ = shardDiscovery
	return h
}
`
		if v := guardGateViolations(map[string]string{"internal/holderhub/hub.go": hubUngated}); len(v) == 0 {
			t.Fatal("ungated Hub.New ShardManager accepted")
		}

		shardsCurrent := `package holderhub
func (h *Hub) LaunchShard(spec, key any) (string, error) {
	if h.opts.RequireCoreShards {
		return h.CoreShardHost().LaunchShard(spec, key)
	}
	return h.launchStandaloneShard(spec, key)
}
func (h *Hub) launchStandaloneShard(spec, key any) (string, error) {
	mgr, err := h.opts.Core.ShardManagerFor("i", "")
	_ = mgr
	return "", err
}
`
		if v := guardGateViolations(map[string]string{"internal/holderhub/shards.go": shardsCurrent}); len(v) != 0 {
			t.Fatalf("current gated LaunchShard rejected: %v", v)
		}
		shardsPhase3 := `package holderhub
func (h *Hub) LaunchShard(spec, key any) (string, error) {
	return h.CoreShardHost().LaunchShard(spec, key)
}
`
		if v := guardGateViolations(map[string]string{"internal/holderhub/shards.go": shardsPhase3}); len(v) != 0 {
			t.Fatalf("phase-3 direct LaunchShard rejected: %v", v)
		}
		shardsUngated := `package holderhub
func (h *Hub) LaunchShard(spec, key any) (string, error) {
	return h.launchStandaloneShard(spec, key)
}
func (h *Hub) launchStandaloneShard(spec, key any) (string, error) {
	mgr, err := h.opts.Core.ShardManagerFor("i", "")
	_ = mgr
	return "", err
}
`
		if v := guardGateViolations(map[string]string{"internal/holderhub/shards.go": shardsUngated}); len(v) == 0 {
			t.Fatal("ungated LaunchShard standalone fallback accepted")
		}
		shardsExtraManager := `package holderhub
func (h *Hub) LaunchShard(spec, key any) (string, error) {
	mgr, err := h.opts.Core.ShardManagerFor("i", "")
	_ = mgr
	if h.opts.RequireCoreShards {
		return h.CoreShardHost().LaunchShard(spec, key)
	}
	_ = err
	return h.launchStandaloneShard(spec, key)
}
func (h *Hub) launchStandaloneShard(spec, key any) (string, error) { return "", nil }
`
		if v := guardGateViolations(map[string]string{"internal/holderhub/shards.go": shardsExtraManager}); len(v) == 0 {
			t.Fatal("ShardManagerFor at existing site accepted")
		}
	})
}
