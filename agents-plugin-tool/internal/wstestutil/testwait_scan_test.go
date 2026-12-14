package wstestutil

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/constant"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// testwaitSite is intentionally location-exact but insensitive to line moves.
// Index distinguishes identical calls within the same enclosing named function.
// Rule selects the diagnostic; it is not part of the baseline key because each
// rule's call text already names a distinct callee.
type testwaitSite struct {
	Path     string `json:"path"`
	Function string `json:"function"`
	Call     string `json:"call"`
	Index    int    `json:"index"`
	Line     int    `json:"line,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Rule     string `json:"rule,omitempty"`
}

// Rules flagged by TestTestwaitRatchet. testwaitRuleShortTimeout is inventory
// evidence only: its sites always carry a non-violation kind.
const (
	testwaitRuleSleep           = "sleep"
	testwaitRuleAfter           = "after"
	testwaitRuleTimer           = "timer"
	testwaitRuleNowAdd          = "now-add"
	testwaitRuleContextTimeout  = "context-timeout"
	testwaitRuleContextDeadline = "context-deadline"
	testwaitRulePositiveBudget  = "positive-budget"
	testwaitRuleShortTimeout    = "short-timeout"
)

var testwaitRuleAdvice = map[string]string{
	testwaitRuleSleep:           "raw time.Sleep: wait on a causal signal with wstestutil.Wait/WaitSignal/WaitContext; an irreducible negative/quiescence check needs // testwait:allow-negative <reason>",
	testwaitRuleAfter:           "time.After (any duration): use wstestutil.WaitSignal/Wait/WaitContext for positive waits, wstestutil.ShortTimeoutTimer or a fake clock for timeout-error paths, // testwait:allow-negative <reason> for irreducible negative waits",
	testwaitRuleTimer:           "raw time.NewTimer/NewTicker/Tick/AfterFunc: use wstestutil.Wait/WaitSignal/WaitContext, the sanctioned time.NewTimer(time.Until(wstestutil.WaitDeadline(t))) typed-receive form, or wstestutil.ShortTimeoutTimer/a fake clock for timeout-error paths",
	testwaitRuleNowAdd:          "time.Now().Add deadline/poll loop: poll with wstestutil.Wait, or derive the deadline from wstestutil.WaitDeadline(t)",
	testwaitRuleContextTimeout:  "context.WithTimeout: use wstestutil.WaitContext(t) for positive waits or wstestutil.ShortTimeoutContext/a fake clock for timeout-error paths",
	testwaitRuleContextDeadline: "context.WithDeadline: use wstestutil.WaitContext(t) or the sanctioned context.WithDeadline(ctx, wstestutil.WaitDeadline(t))",
	testwaitRulePositiveBudget:  "positive-budget legacy wstestutil.WaitFor/Deadline: use wstestutil.Wait/WaitSignal/WaitContext/WaitDeadline (global 1m local / 3m CI budget); budget 0 stays allowed",
}

func (s testwaitSite) key() string {
	return fmt.Sprintf("%s\t%s\t%s\t%d", s.Path, s.Function, s.Call, s.Index)
}

func (s testwaitSite) diagnostic() string {
	rule := s.Rule
	if rule == "" {
		rule = testwaitRuleSleep
	}
	return fmt.Sprintf("%s:%d: %s: %s (#%d): %s: %s; elapsed-time measurements require //go:build timing; fixture exceptions need // testwait:allow <reason>", s.Path, s.Line, s.Function, s.Call, s.Index, rule, testwaitRuleAdvice[rule])
}

type testwaitSource struct {
	path       string
	file       *ast.File
	timePkg    string
	contextPkg string
	// waitPkg is the import name of internal/wstestutil. The package's own
	// unit tests call its API unqualified to exercise legacy budgets, so the
	// positive-budget rule cannot see them; every other rule applies there
	// unchanged (no package exemption is needed).
	waitPkg string
	pkg     string
	timing  bool
	browser bool
}

type testwaitScan struct {
	sites  []testwaitSite
	errors []string
	files  int
}

func testwaitModuleRoot() (string, error) {
	_, source, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(source) {
		for dir := filepath.Dir(source); ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return dir, nil
			}
			if filepath.Dir(dir) == dir {
				return "", fmt.Errorf("testwait: no go.mod above source %s", source)
			}
		}
	}
	// -trimpath reports module-relative paths; fall back to the working tree.
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("testwait: working directory unavailable: %w", err)
	}
	for ; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
			return dir, nil
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("testwait: no go.mod above working directory")
		}
	}
}

// One source read and parse per test file, independent of cwd, GOOS and tags.
// Dependency and VCS directories are not this module's test sources.
var moduleTestwaitScan = sync.OnceValues(func() (testwaitScan, error) {
	root, err := testwaitModuleRoot()
	if err != nil {
		return testwaitScan{}, err
	}
	sources := map[string][]byte{}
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
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		sources[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return testwaitScan{}, err
	}
	return scanTestwaitSources(sources), nil
})

func scanTestwaitSources(inputs map[string][]byte) testwaitScan {
	fset, sources, result := parseTestwaitSources(inputs)
	constants := newTestwaitConstants(sources)
	for _, s := range sources {
		s.scanCalls(fset, constants, &result)
	}
	return result
}

func parseTestwaitSources(inputs map[string][]byte) (*token.FileSet, []*testwaitSource, testwaitScan) {
	fset := token.NewFileSet()
	result := testwaitScan{}
	paths := make([]string, 0, len(inputs))
	for path := range inputs {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var sources []*testwaitSource
	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, inputs[path], parser.ParseComments)
		if err != nil {
			result.errors = append(result.errors, err.Error())
			continue
		}
		result.files++
		s := &testwaitSource{path: path, file: file, pkg: filepath.Dir(path) + ":" + file.Name.Name}
		for _, imp := range file.Imports {
			var target *string
			var label, name string
			switch {
			case imp.Path.Value == `"time"`:
				target, label, name = &s.timePkg, "time", "time"
			case imp.Path.Value == `"context"`:
				target, label, name = &s.contextPkg, "context", "context"
			case strings.HasSuffix(imp.Path.Value, `/internal/wstestutil"`):
				target, label, name = &s.waitPkg, "wstestutil", "wstestutil"
			default:
				continue
			}
			if imp.Name != nil {
				name = imp.Name.Name
			}
			if name == "." {
				result.errors = append(result.errors, fmt.Sprintf("%s:%d: <imports>: dot import of %s is forbidden; use a named %s import", path, fset.Position(imp.Pos()).Line, label, label))
				continue
			}
			*target = name
		}
		var modern, legacy constraint.Expr
		for _, cg := range file.Comments {
			for _, c := range cg.List {
				if c.Pos() > file.Package || (!constraint.IsGoBuild(c.Text) && !constraint.IsPlusBuild(c.Text)) {
					continue
				}
				expr, err := constraint.Parse(c.Text)
				if err != nil {
					result.errors = append(result.errors, fmt.Sprintf("%s: %v", path, err))
				} else if constraint.IsGoBuild(c.Text) {
					modern = expr
				} else if legacy == nil {
					legacy = expr
				} else {
					legacy = &constraint.AndExpr{X: legacy, Y: expr}
				}
			}
		}
		if modern == nil {
			modern = legacy
		}
		if modern != nil {
			s.timing = requiresTag(modern, "timing")
			s.browser = requiresTag(modern, "browser")
		}
		sources = append(sources, s)
	}
	return fset, sources, result
}

// Search assignments with tag=false. Exemption requires that none satisfy the
// parsed expression, so heavy||timing and !timing cannot hide new debt.
func requiresTag(expr constraint.Expr, tag string) bool {
	tags := map[string]bool{}
	var collect func(constraint.Expr)
	collect = func(e constraint.Expr) {
		switch e := e.(type) {
		case *constraint.TagExpr:
			if e.Tag != tag {
				tags[e.Tag] = true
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
	names := make([]string, 0, len(tags))
	for name := range tags {
		names = append(names, name)
	}
	values := map[string]bool{}
	var satisfiable func(int) bool
	satisfiable = func(i int) bool {
		if i == len(names) {
			return expr.Eval(func(tag string) bool { return values[tag] })
		}
		values[names[i]] = false
		if satisfiable(i + 1) {
			return true
		}
		values[names[i]] = true
		return satisfiable(i + 1)
	}
	return !satisfiable(0)
}

// normalizedTestwaitCall renders the time.Sleep/time.After keys. Its output is
// the key of every pre-261214 baseline row and must stay byte-identical.
func normalizedTestwaitCall(fset *token.FileSet, node ast.Node) string {
	var b bytes.Buffer
	_ = format.Node(&b, fset, node)
	return strings.Join(strings.Fields(b.String()), " ")
}

// compactTestwaitCall renders keys for the 261214 rules. Arguments from index
// keep onward collapse to one "..." and any argument containing a function
// literal is abbreviated, so no key embeds a predicate or callback body.
// keep < 0 keeps every argument.
func compactTestwaitCall(fset *token.FileSet, call *ast.CallExpr, keep int) string {
	short := &ast.CallExpr{Fun: call.Fun}
	for i, arg := range call.Args {
		if keep >= 0 && i >= keep {
			short.Args = append(short.Args, ast.NewIdent("..."))
			break
		}
		hasFunc := false
		ast.Inspect(arg, func(n ast.Node) bool {
			if _, ok := n.(*ast.FuncLit); ok {
				hasFunc = true
			}
			return !hasFunc
		})
		switch {
		case !hasFunc:
			short.Args = append(short.Args, arg)
		case isTestwaitFuncLit(arg):
			short.Args = append(short.Args, ast.NewIdent("func(...) {...}"))
		default:
			short.Args = append(short.Args, ast.NewIdent("..."))
		}
	}
	return normalizedTestwaitCall(fset, short)
}

func isTestwaitFuncLit(e ast.Expr) bool {
	_, ok := e.(*ast.FuncLit)
	return ok
}

// pkgCall reports the selector name when call is pkg.Name(...) for an
// unshadowed package identifier named pkg.
func pkgCall(call *ast.CallExpr, pkg string) string {
	if pkg == "" {
		return ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != pkg || id.Obj != nil {
		return ""
	}
	return sel.Sel.Name
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// constAtMost reports whether expr is a test-source constant <= limit.
func (s *testwaitSource) constAtMost(constants *testwaitConstants, expr ast.Expr, limit int64) bool {
	v := constants.eval(s, expr, 0, map[string]bool{})
	if v.Kind() == constant.Unknown {
		return false
	}
	return constant.Compare(v, token.LEQ, constant.MakeInt64(limit))
}

// sanctionedDeadline matches the (3955) forms wstestutil.WaitDeadline(x) and
// wstestutil.Deadline(x, 0).
func (s *testwaitSource) sanctionedDeadline(constants *testwaitConstants, expr ast.Expr) bool {
	call, ok := unparen(expr).(*ast.CallExpr)
	if !ok {
		return false
	}
	switch pkgCall(call, s.waitPkg) {
	case "WaitDeadline":
		return len(call.Args) == 1
	case "Deadline":
		if len(call.Args) != 2 {
			return false
		}
		v := constants.eval(s, call.Args[1], 0, map[string]bool{})
		return v.Kind() != constant.Unknown && constant.Compare(v, token.EQL, constant.MakeInt64(0))
	}
	return false
}

// testwaitTimeComparisons are time.Time methods that make a time.Now().Add
// value a poll deadline when its other operand is a fresh time.Now(); against
// any other time they are data assertions (e.g. got.After(now.Add(budget))).
var testwaitTimeComparisons = map[string]bool{"Before": true, "After": true, "Sub": true}

var testwaitSetDeadlines = map[string]bool{"SetDeadline": true, "SetReadDeadline": true, "SetWriteDeadline": true}

func (s *testwaitSource) isTimeNow(e ast.Expr) bool {
	call, ok := unparen(e).(*ast.CallExpr)
	return ok && len(call.Args) == 0 && pkgCall(call, s.timePkg) == "Now"
}

// negativeTestwaitExpr reports a syntactically negative duration: unary minus,
// or a product/quotient with exactly one negative factor (-2 * window).
func negativeTestwaitExpr(e ast.Expr) bool {
	switch e := unparen(e).(type) {
	case *ast.UnaryExpr:
		return e.Op == token.SUB && !negativeTestwaitExpr(e.X)
	case *ast.BinaryExpr:
		if e.Op == token.MUL || e.Op == token.QUO {
			return negativeTestwaitExpr(e.X) != negativeTestwaitExpr(e.Y)
		}
	}
	return false
}

// waitUse reports whether e (a time value) is consumed as a wait deadline:
// compared with a fresh time.Now() through Before/After/Sub (either side), or
// passed to time.Until, context.WithDeadline(Cause) or a SetDeadline-family
// method.
func (s *testwaitSource) waitUse(e ast.Node, parents map[ast.Node]ast.Node) bool {
	child := e
	parent := parents[child]
	for {
		p, ok := parent.(*ast.ParenExpr)
		if !ok {
			break
		}
		child, parent = p, parents[p]
	}
	switch p := parent.(type) {
	case *ast.SelectorExpr:
		if p.X != child || !testwaitTimeComparisons[p.Sel.Name] {
			return false
		}
		call, ok := parents[p].(*ast.CallExpr)
		return ok && call.Fun == p && len(call.Args) == 1 && s.isTimeNow(call.Args[0])
	case *ast.CallExpr:
		if p.Fun == child {
			return false
		}
		if name := pkgCall(p, s.timePkg); name != "" {
			return name == "Until"
		}
		if name := pkgCall(p, s.contextPkg); name != "" {
			return name == "WithDeadline" || name == "WithDeadlineCause"
		}
		sel, ok := p.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if testwaitTimeComparisons[sel.Sel.Name] {
			return s.isTimeNow(sel.X)
		}
		return testwaitSetDeadlines[sel.Sel.Name]
	}
	return false
}

// nowAddDeadline reports whether call is time.Now().Add(d) with d not provably
// negative/zero whose result flows into a wait use, directly or through a
// local variable assigned in the same function. Fixture timestamps (negative
// offsets), struct/map/composite data and values handed to other calls as
// data are deliberately not flagged.
func (s *testwaitSource) nowAddDeadline(constants *testwaitConstants, call *ast.CallExpr, parents map[ast.Node]ast.Node, uses map[*ast.Object][]*ast.Ident) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Add" || len(call.Args) != 1 {
		return false
	}
	if !s.isTimeNow(sel.X) || negativeTestwaitExpr(call.Args[0]) || s.constAtMost(constants, call.Args[0], 0) {
		return false
	}
	if s.waitUse(call, parents) {
		return true
	}
	var node ast.Node = call
	parent := parents[node]
	for {
		p, ok := parent.(*ast.ParenExpr)
		if !ok {
			break
		}
		node, parent = p, parents[p]
	}
	var target *ast.Ident
	switch p := parent.(type) {
	case *ast.AssignStmt:
		if len(p.Lhs) != len(p.Rhs) || (p.Tok != token.DEFINE && p.Tok != token.ASSIGN) {
			return false
		}
		for i, rhs := range p.Rhs {
			if rhs == node {
				target, _ = p.Lhs[i].(*ast.Ident)
			}
		}
	case *ast.ValueSpec:
		if len(p.Names) != len(p.Values) {
			return false
		}
		for i, value := range p.Values {
			if value == node {
				target = p.Names[i]
			}
		}
	}
	if target == nil || target.Obj == nil || target.Obj.Kind != ast.Var {
		return false
	}
	for _, use := range uses[target.Obj] {
		if use != target && s.waitUse(use, parents) {
			return true
		}
	}
	return false
}

// classify returns the rule, initial kind and key text of a guarded call, or
// an empty rule for calls outside the guard.
func (s *testwaitSource) classify(fset *token.FileSet, constants *testwaitConstants, call *ast.CallExpr, parents map[ast.Node]ast.Node, uses map[*ast.Object][]*ast.Ident) (rule, kind, text string) {
	kind = "violation"
	switch name := pkgCall(call, s.timePkg); name {
	case "Sleep":
		return testwaitRuleSleep, kind, normalizedTestwaitCall(fset, call)
	case "After":
		return testwaitRuleAfter, kind, normalizedTestwaitCall(fset, call)
	case "NewTimer", "NewTicker", "Tick", "AfterFunc":
		if name == "NewTimer" && len(call.Args) == 1 {
			if until, ok := unparen(call.Args[0]).(*ast.CallExpr); ok && pkgCall(until, s.timePkg) == "Until" && len(until.Args) == 1 && s.sanctionedDeadline(constants, until.Args[0]) {
				kind = "sanctioned"
			}
		}
		return testwaitRuleTimer, kind, compactTestwaitCall(fset, call, -1)
	}
	switch name := pkgCall(call, s.contextPkg); name {
	case "WithTimeout", "WithTimeoutCause":
		return testwaitRuleContextTimeout, kind, compactTestwaitCall(fset, call, -1)
	case "WithDeadline", "WithDeadlineCause":
		if len(call.Args) >= 2 && s.sanctionedDeadline(constants, call.Args[1]) {
			kind = "sanctioned"
		}
		return testwaitRuleContextDeadline, kind, compactTestwaitCall(fset, call, -1)
	}
	switch pkgCall(call, s.waitPkg) {
	case "WaitFor":
		if len(call.Args) >= 2 && !s.constAtMost(constants, call.Args[1], 0) {
			return testwaitRulePositiveBudget, kind, compactTestwaitCall(fset, call, 2)
		}
		return "", "", ""
	case "Deadline":
		if len(call.Args) == 2 && !s.constAtMost(constants, call.Args[1], 0) {
			return testwaitRulePositiveBudget, kind, compactTestwaitCall(fset, call, 2)
		}
		return "", "", ""
	case "ShortTimeoutContext", "ShortTimeoutTimer":
		return testwaitRuleShortTimeout, "short-timeout", compactTestwaitCall(fset, call, -1)
	}
	if s.nowAddDeadline(constants, call, parents, uses) {
		return testwaitRuleNowAdd, kind, compactTestwaitCall(fset, call, -1)
	}
	return "", "", ""
}

func (s *testwaitSource) scanCalls(fset *token.FileSet, constants *testwaitConstants, result *testwaitScan) {
	type marker struct {
		prefix, kind, reason string
		used                 bool
	}
	markers := map[int]*marker{}
	for _, cg := range s.file.Comments {
		for _, c := range cg.List {
			var m *marker
			for _, candidate := range []marker{{prefix: "// testwait:allow-negative", kind: "allowed-negative"}, {prefix: "// testwait:allow", kind: "allowed"}} {
				if c.Text == candidate.prefix || strings.HasPrefix(c.Text, candidate.prefix+" ") {
					m = &candidate
					break
				}
			}
			if m == nil {
				continue
			}
			line := fset.Position(c.Pos()).Line
			m.reason = strings.TrimSpace(strings.TrimPrefix(c.Text, m.prefix))
			if m.reason == "" {
				result.errors = append(result.errors, fmt.Sprintf("%s:%d: empty %s reason", s.path, line, strings.TrimPrefix(m.prefix, "// ")))
			}
			markers[line] = m
		}
	}
	ownerCounts := map[string]map[string]int{}
	for _, decl := range s.file.Decls {
		name := "<package>"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			name = fn.Name.Name
			if fn.Recv != nil {
				name = "(" + normalizedTestwaitCall(fset, fn.Recv.List[0].Type) + ")." + name
			}
		}
		counts := ownerCounts[name]
		if counts == nil {
			counts = map[string]int{}
			ownerCounts[name] = counts
		}
		// Parent links and same-declaration identifier uses feed the
		// time.Now().Add flow rule.
		parents := map[ast.Node]ast.Node{}
		uses := map[*ast.Object][]*ast.Ident{}
		var stack []ast.Node
		ast.Inspect(decl, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			if len(stack) > 0 {
				parents[n] = stack[len(stack)-1]
			}
			if id, ok := n.(*ast.Ident); ok && id.Obj != nil {
				uses[id.Obj] = append(uses[id.Obj], id)
			}
			stack = append(stack, n)
			return true
		})
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			rule, kind, expr := s.classify(fset, constants, call, parents, uses)
			if rule == "" {
				return true
			}
			counts[expr]++
			site := testwaitSite{Path: s.path, Function: name, Call: expr, Index: counts[expr], Line: fset.Position(call.Pos()).Line, Kind: kind, Rule: rule}
			if kind == "violation" {
				switch {
				case s.timing:
					site.Kind = "timing"
				case s.browser && (rule == testwaitRuleContextTimeout || rule == testwaitRuleContextDeadline):
					// Browser E2E subprocess timeouts belong to the JS/TS
					// unified-timeout child; every other rule still applies.
					site.Kind = "browser"
				}
			}
			if site.Kind == "violation" || site.Kind == "timing" {
				m := markers[site.Line]
				if m == nil || m.used {
					m = markers[site.Line-1]
				}
				if m != nil && !m.used && m.reason != "" {
					m.used = true
					site.Kind = m.kind
				}
			}
			result.sites = append(result.sites, site)
			return true
		})
	}
	lines := make([]int, 0, len(markers))
	for line := range markers {
		lines = append(lines, line)
	}
	sort.Ints(lines)
	for _, line := range lines {
		if m := markers[line]; !m.used && m.reason != "" {
			result.errors = append(result.errors, fmt.Sprintf("%s:%d: unused %s marker; each marker exempts one adjacent raw timer call", s.path, line, strings.TrimPrefix(m.prefix, "// ")))
		}
	}
}
