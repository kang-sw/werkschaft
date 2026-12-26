// Package frontendcontract checks authored frontend sources without a browser or Node.
package frontendcontract

import (
	"fmt"
	"path"
	"reflect"
	"sort"
	"strings"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/token"
)

// Symbols use named lexical functions/bindings and object keys, joined with dots.
// Anonymous callbacks inherit their nearest named owner; line numbers never enter keys.
type scope struct {
	parent *scope
	module string
	values map[string]ast.Expression
}
type function struct {
	node   ast.Expression
	body   ast.Node
	params []*ast.Binding
	scope  *scope
}
type site struct {
	scope  *scope
	symbol string
}

// Caller is one named function frame on the synchronous scroll path that
// reached a scroll-listener-read site, outermost (listener) first.
type Caller struct{ File, Symbol string }

type Violation struct {
	Rule, File, Symbol string
	Line, Col          int
	// Callers is set only for scroll-listener-read; Validate lets a same-file,
	// named, non-(top) caller row cover a site inside an extracted helper.
	Callers []Caller
}

func (v Violation) Key() string { return v.Rule + "\t" + v.File + "\t" + v.Symbol }
func (v Violation) String() string {
	s := fmt.Sprintf("%s:%d:%d: %s [%s]\n  %s\tdebt\t<reason>\t<retire>", v.File, v.Line, v.Col, v.Rule, v.Symbol, v.Key())
	if len(v.Callers) > 0 {
		s += "\n  via " + v.via(" > ")
	}
	return s
}
func (v Violation) via(sep string) string {
	parts := make([]string, len(v.Callers))
	for i, c := range v.Callers {
		parts[i] = c.File + ":" + c.Symbol
	}
	return strings.Join(parts, sep)
}

type model struct {
	parsed           *Parsed
	sources          map[ast.Node]*Parsed
	modules          map[string]*scope
	namespaces       map[ast.Expression]*scope
	namespaceObjects map[*scope]ast.Expression
	sites            map[ast.Node]site
	funcs            map[ast.Expression]*function
	violations       map[string]Violation
	emitted          map[ast.Node]map[string]bool
	parents          map[ast.Node]ast.Node
	declared         map[*scope]map[string]bool
	writes           map[slot][]ast.Expression
	tainted          map[slot]bool
	kinds            map[slot]string
	dynamicGlobals   bool
	callers          map[ast.Node]Caller
}
type context struct {
	scope  *scope
	args   map[string]ast.Expression
	parent *context
}

func children(n ast.Node) []ast.Node {
	var out []ast.Node
	var fields func(reflect.Value)
	fields = func(v reflect.Value) {
		if !v.IsValid() {
			return
		}
		if v.Kind() == reflect.Interface {
			if !v.IsNil() {
				fields(v.Elem())
			}
			return
		}
		if v.Kind() == reflect.Ptr {
			if v.IsNil() {
				return
			}
			if x, ok := v.Interface().(ast.Node); ok {
				out = append(out, x)
				return
			}
			return
		}
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				fields(v.Index(i))
			}
			return
		}
		if v.Kind() == reflect.Struct {
			for i := 0; i < v.NumField(); i++ {
				name := v.Type().Field(i).Name
				if name == "DeclarationList" || name == "File" {
					continue
				}
				fields(v.Field(i))
			}
		}
	}
	v := reflect.ValueOf(n)
	if v.Kind() == reflect.Ptr && !v.IsNil() {
		v = v.Elem()
		for i := 0; i < v.NumField(); i++ {
			name := v.Type().Field(i).Name
			if name != "DeclarationList" && name != "File" {
				fields(v.Field(i))
			}
		}
	}
	return out
}
func name(e ast.Expression) string {
	switch x := e.(type) {
	case *ast.Identifier:
		return x.Name.String()
	case *ast.StringLiteral:
		return x.Value.String()
	case *ast.DotExpression:
		return name(x.Left) + "." + x.Identifier.Name.String()
	case *ast.BracketExpression:
		return name(x.Left) + "." + name(x.Member)
	case *ast.ThisExpression:
		return "this"
	}
	return ""
}
func join(a, b string) string {
	if a == "" || a == "(top)" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "." + b
}
func (m *model) index(n ast.Node, s *scope, symbol, hint string) {
	if n == nil {
		return
	}
	if _, ok := m.sites[n]; ok {
		return
	}
	m.sites[n] = site{s, symbol}
	m.sources[n] = m.parsed
	for _, child := range children(n) {
		m.parents[child] = n
	}
	switch x := n.(type) {
	case *ast.FunctionDeclaration:
		if x.Function.Name != nil {
			s.values[x.Function.Name.Name.String()] = x.Function
		}
	case *ast.Binding:
		if id, ok := x.Target.(*ast.Identifier); ok {
			s.values[id.Name.String()] = x.Initializer
		}
		if pattern, ok := x.Target.(*ast.ObjectPattern); ok {
			for _, p := range pattern.Properties {
				switch p := p.(type) {
				case *ast.PropertyShort:
					s.values[p.Name.Name.String()] = &ast.DotExpression{Left: x.Initializer, Identifier: p.Name}
				case *ast.PropertyKeyed:
					if id, ok := p.Value.(*ast.Identifier); ok {
						if key, ok := p.Key.(*ast.Identifier); ok && !p.Computed {
							s.values[id.Name.String()] = &ast.DotExpression{Left: x.Initializer, Identifier: *key}
						} else {
							s.values[id.Name.String()] = &ast.BracketExpression{Left: x.Initializer, Member: p.Key}
						}
					}
				}
			}
		}
		m.index(x.Target, s, symbol, "")
		m.index(x.Initializer, s, symbol, name(x.Target))
		return
	case *ast.AssignExpression:
		if id, ok := x.Left.(*ast.Identifier); ok {
			if _, exists := s.values[id.Name.String()]; !exists {
				s.values[id.Name.String()] = x.Right
			}
		}
		m.index(x.Left, s, symbol, "")
		m.index(x.Right, s, symbol, name(x.Left))
		return
	case *ast.PropertyKeyed:
		m.index(x.Key, s, symbol, "")
		m.index(x.Value, s, symbol, join(hint, name(x.Key)))
		return
	case *ast.ObjectLiteral:
		for _, p := range x.Value {
			m.index(p, s, symbol, hint)
		}
		return
	case *ast.ClassLiteral:
		label := hint
		if x.Name != nil {
			label = x.Name.Name.String()
		}
		owner := join(symbol, label)
		for _, entry := range x.Body {
			m.index(entry, s, owner, "")
		}
		return
	case *ast.MethodDefinition:
		m.index(x.Body, s, symbol, name(x.Key))
		return
	case *ast.FunctionLiteral:
		label := hint
		if x.Name != nil {
			label = x.Name.Name.String()
		}
		if file, _, _ := m.parsed.Location(x.Idx0()); file == "" {
			label = ""
		}
		if label != "" {
			symbol = join(symbol, label)
		}
		child := &scope{parent: s, values: map[string]ast.Expression{}}
		for _, b := range x.ParameterList.List {
			if id, ok := b.Target.(*ast.Identifier); ok {
				child.values[id.Name.String()] = nil
			}
		}
		m.funcs[x] = &function{x, x.Body, x.ParameterList.List, child}
		m.sites[x] = site{child, symbol}
		m.index(x.Body, child, symbol, "")
		return
	case *ast.ArrowFunctionLiteral:
		if file, _, _ := m.parsed.Location(x.Idx0()); file == "" {
			hint = ""
		}
		if hint != "" {
			symbol = join(symbol, hint)
		}
		child := &scope{parent: s, values: map[string]ast.Expression{}}
		for _, b := range x.ParameterList.List {
			if id, ok := b.Target.(*ast.Identifier); ok {
				child.values[id.Name.String()] = nil
			}
		}
		m.funcs[x] = &function{x, x.Body, x.ParameterList.List, child}
		m.sites[x] = site{child, symbol}
		m.index(x.Body, child, symbol, "")
		return
	}
	for _, c := range children(n) {
		m.parents[c] = n
		m.index(c, s, symbol, hint)
	}
}
func (c *context) lookup(id string) ast.Expression {
	for q := c; q != nil; q = q.parent {
		if v, ok := q.args[id]; ok {
			return v
		}
	}
	for s := c.scope; s != nil; s = s.parent {
		if v, ok := s.values[id]; ok {
			return v
		}
	}
	return nil
}
func (m *model) resolve(e ast.Expression, c *context, seen map[ast.Expression]bool) ast.Expression {
	if e == nil || seen[e] {
		return e
	}
	seen[e] = true
	defer delete(seen, e)
	switch x := e.(type) {
	case *ast.Identifier:
		if v := c.lookup(x.Name.String()); v != nil {
			return m.resolve(v, c, seen)
		}
	case *ast.SequenceExpression:
		if len(x.Sequence) > 0 {
			return m.resolve(x.Sequence[len(x.Sequence)-1], c, seen)
		}
	case *ast.DotExpression, *ast.BracketExpression:
		base := m.resolve(receiver(e), c, seen)
		if target := m.namespaces[base]; target != nil {
			if value := target.values[m.prop(e, c)]; value != nil {
				return m.resolve(value, &context{scope: target}, seen)
			}
		}
		if obj, ok := base.(*ast.ObjectLiteral); ok {
			for _, entry := range obj.Value {
				if entry, ok := entry.(*ast.PropertyKeyed); ok && name(entry.Key) == m.prop(e, c) {
					return m.resolve(entry.Value, c, seen)
				}
			}
		}
	case *ast.OptionalChain:
		return m.resolve(x.Expression, c, seen)
	case *ast.Optional:
		return m.resolve(x.Expression, c, seen)
	case *ast.CallExpression:
		if member(x.Callee) == "__toESM" && len(x.ArgumentList) > 0 {
			return m.resolve(x.ArgumentList[0], c, seen)
		}
		if member(x.Callee) == "require" && len(x.ArgumentList) == 1 {
			if spec, ok := x.ArgumentList[0].(*ast.StringLiteral); ok && strings.HasPrefix(spec.Value.String(), ".") {
				mod := ""
				origin := c.scope
				if site, ok := m.sites[e]; ok {
					origin = site.scope
				}
				for s := origin; s != nil; s = s.parent {
					if s.module != "" {
						mod = s.module
						break
					}
				}
				key := path.Clean(path.Join(path.Dir(mod), spec.Value.String()))
				target := m.modules[key]
				if target == nil {
					target = m.modules[key+".ts"]
				}
				if target != nil {
					obj := m.namespaceObjects[target]
					if obj == nil {
						obj = &ast.ObjectLiteral{}
						m.namespaceObjects[target] = obj
						m.namespaces[obj] = target
					}
					return obj
				}
			}
		}
		if member(x.Callee) == "bind" {
			if base := receiver(x.Callee); base != nil {
				return m.resolve(base, c, seen)
			}
		}
	}
	return e
}
func (m *model) resolved(e ast.Expression, c *context) ast.Expression {
	return m.resolve(e, c, map[ast.Expression]bool{})
}
func receiver(e ast.Expression) ast.Expression {
	switch x := e.(type) {
	case *ast.DotExpression:
		return x.Left
	case *ast.BracketExpression:
		return x.Left
	}
	return nil
}
func member(e ast.Expression) string {
	switch x := e.(type) {
	case *ast.Identifier:
		return x.Name.String()
	case *ast.DotExpression:
		return x.Identifier.Name.String()
	case *ast.BracketExpression:
		return name(x.Member)
	}
	return ""
}
func (m *model) constant(e ast.Expression, c *context, seen map[ast.Expression]bool) string {
	if e == nil || seen[e] {
		return ""
	}
	seen[e] = true
	defer delete(seen, e)
	switch x := e.(type) {
	case *ast.StringLiteral:
		return x.Value.String()
	case *ast.Identifier:
		return m.constant(c.lookup(x.Name.String()), c, seen)
	case *ast.BinaryExpression:
		if x.Operator == token.PLUS {
			return m.constant(x.Left, c, seen) + m.constant(x.Right, c, seen)
		}
	case *ast.TemplateLiteral:
		if len(x.Expressions) == 0 && len(x.Elements) == 1 {
			return x.Elements[0].Parsed.String()
		}
	}
	return ""
}
func (m *model) prop(e ast.Expression, c *context) string {
	if x, ok := e.(*ast.BracketExpression); ok {
		return m.constant(x.Member, c, map[ast.Expression]bool{})
	}
	return member(e)
}
func (m *model) emit(rule string, n ast.Node) { m.emitVia(rule, n, nil) }

// emitVia de-duplicates per node, rule and caller chain so a helper reached
// from both an allowlisted and an unlisted caller reports both paths.
func (m *model) emitVia(rule string, n ast.Node, via []Caller) {
	v := Violation{Rule: rule, Callers: via}
	dedup := rule
	if len(via) > 0 {
		dedup += "\x00" + v.via("\x00")
	}
	if m.emitted[n] == nil {
		m.emitted[n] = map[string]bool{}
	}
	if m.emitted[n][dedup] {
		return
	}
	m.emitted[n][dedup] = true
	path, line, col := m.sources[n].Location(n.Idx0())
	if path == "" {
		return
	}
	v.Callers = append([]Caller(nil), via...)
	v.File, v.Symbol, v.Line, v.Col = path, m.sites[n].symbol, line, col
	key := fmt.Sprintf("%s:%d:%d\x00%s", v.Key(), line, col, dedup)
	m.violations[key] = v
}

// frame appends f's named lexical frame; anonymous callbacks share their
// owner's symbol, so consecutive duplicates collapse.
func (m *model) frame(via []Caller, f *function) []Caller {
	c, ok := m.callers[f.node]
	if !ok {
		if src := m.sources[f.node]; src != nil {
			path, _, _ := src.Location(f.node.Idx0())
			c = Caller{path, m.sites[f.node].symbol}
		}
		m.callers[f.node] = c
	}
	if c.File == "" || (len(via) > 0 && via[len(via)-1] == c) {
		return via
	}
	return append(via[:len(via):len(via)], c)
}
func (m *model) call(c *ast.CallExpression, ctx *context) (ast.Expression, []ast.Expression) {
	callee, bound := m.callTarget(c.Callee, ctx, map[ast.Expression]bool{})
	args := append(append([]ast.Expression(nil), bound...), c.ArgumentList...)
	if p := m.prop(callee, ctx); p == "call" || p == "apply" {
		callee = m.resolved(receiver(callee), ctx)
		if len(args) > 0 {
			args = args[1:]
		}
		if p == "apply" && len(args) > 0 {
			if a, ok := args[0].(*ast.ArrayLiteral); ok {
				args = a.Value
			}
		}
	}
	return callee, args
}
func (m *model) fn(e ast.Expression, c *context) *function { return m.funcs[m.resolved(e, c)] }
func (m *model) invocation(fn *function, args []ast.Expression, parent *context) *context {
	c := &context{scope: fn.scope, args: map[string]ast.Expression{}, parent: parent}
	for i, b := range fn.params {
		if id, ok := b.Target.(*ast.Identifier); ok && i < len(args) {
			c.args[id.Name.String()] = m.resolved(args[i], parent)
		}
	}
	return c
}

// Analyze returns all rule sites, including debt. No allowlist suppresses analysis.
func Analyze(p *Parsed) []Violation { return AnalyzeAll([]*Parsed{p}) }

// AnalyzeAll links relative module helpers before checking any callback.
func AnalyzeAll(parsed []*Parsed) []Violation {
	m := &model{sites: map[ast.Node]site{}, funcs: map[ast.Expression]*function{}, violations: map[string]Violation{}, emitted: map[ast.Node]map[string]bool{}, parents: map[ast.Node]ast.Node{}, sources: map[ast.Node]*Parsed{}, modules: map[string]*scope{}, namespaces: map[ast.Expression]*scope{}, namespaceObjects: map[*scope]ast.Expression{}, callers: map[ast.Node]Caller{}}
	for _, p := range parsed {
		m.parsed = p
		mod := ""
		if len(p.Unit.Parts) == 1 {
			mod = p.Unit.Parts[0].File
		}
		root := &scope{values: map[string]ast.Expression{}, module: mod}
		if mod != "" {
			m.modules[mod] = root
		}
		m.index(p.Program, root, "(top)", "")
	}
	m.indexWrites()
	// esbuild's CommonJS export table retains aliases and default exports as
	// zero-argument getter arrows; link those getters to their returned bindings.
	for n, site := range m.sites {
		call, ok := n.(*ast.CallExpression)
		if !ok || member(call.Callee) != "__export" || len(call.ArgumentList) < 2 {
			continue
		}
		obj, ok := call.ArgumentList[1].(*ast.ObjectLiteral)
		if !ok {
			continue
		}
		root := site.scope
		for root.parent != nil {
			root = root.parent
		}
		for _, entry := range obj.Value {
			if p, ok := entry.(*ast.PropertyKeyed); ok {
				if fn, ok := p.Value.(*ast.ArrowFunctionLiteral); ok {
					if body, ok := fn.Body.(*ast.ExpressionBody); ok {
						if name(p.Key) != name(body.Expression) || root.values[name(p.Key)] == nil {
							root.values[name(p.Key)] = body.Expression
						}
					}
				}
			}
		}
	}

	for n, s := range m.sites {
		ctx := &context{scope: s.scope}
		switch x := n.(type) {
		case *ast.UnaryExpression:
			_ = x
		case *ast.Identifier:
			if x.Name.String() == "requestAnimationFrame" && !m.typeofOperand(n) && !m.declarationName(x) {
				m.emit("raf", n)
			}
		case *ast.DotExpression, *ast.BracketExpression:
			if m.prop(n.(ast.Expression), ctx) == "requestAnimationFrame" && !m.typeofOperand(n) {
				m.emit("raf", n)
			}
		case *ast.PropertyKeyed:
			if m.prop(x.Key, ctx) == "requestAnimationFrame" || name(x.Key) == "requestAnimationFrame" || (x.Computed && m.constant(x.Key, ctx, map[ast.Expression]bool{}) == "requestAnimationFrame") {
				if _, ok := m.parents[n].(*ast.ObjectPattern); ok {
					m.emit("raf", n)
				}
			}
		case *ast.PropertyShort:
			if x.Name.Name.String() == "requestAnimationFrame" {
				m.emit("raf", n)
			}
		case *ast.CallExpression:
			m.inspectCall(x, ctx, map[ast.Expression]bool{})
		case *ast.AssignExpression:
			if m.prop(x.Left, ctx) == "onscroll" {
				m.emit("scroll-listener", n)
				if f := m.fn(x.Right, ctx); f != nil {
					m.effect(f.body, m.invocation(f, nil, ctx), "scroll", map[ast.Expression]bool{}, m.frame(nil, f))
				}
			}
		}
	}
	out := make([]Violation, 0, len(m.violations))
	for _, v := range m.violations {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key() != out[j].Key() {
			return out[i].Key() < out[j].Key()
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		if out[i].Col != out[j].Col {
			return out[i].Col < out[j].Col
		}
		return out[i].via("\x00") < out[j].via("\x00")
	})
	return out
}
func (m *model) typeofOperand(n ast.Node) bool {
	if u, ok := m.parents[n].(*ast.UnaryExpression); ok && u.Operator == token.TYPEOF {
		return true
	}
	return false
}
func (m *model) inspectCall(call *ast.CallExpression, c *context, active map[ast.Expression]bool) {
	callee, args := m.call(call, c)
	prop := m.prop(callee, c)
	phaseAPI := m.phaseAPI(call.Callee, c, map[ast.Expression]bool{})
	if phaseAPI == "post" {
		m.emit("post-write-read", call)
	}
	if phaseAPI == "read" || phaseAPI == "post" {
		prop = "readPhase"
	}
	if fnArg, ok := m.scrollListenerHandler(prop, args, c); ok {
		m.emit("scroll-listener", call)
		if f := m.fn(fnArg, c); f != nil {
			m.effect(f.body, m.invocation(f, nil, c), "scroll", map[ast.Expression]bool{}, m.frame(nil, f))
		}
	}
	if (prop == "wsReadPhase" || prop == "readPhase") && len(args) > 0 {
		if f := m.fn(args[0], c); f != nil {
			m.effect(f.body, m.invocation(f, nil, c), "read", map[ast.Expression]bool{}, nil)
		} else {
			m.emit("read-phase-unresolved", call)
		}
	}
	if f := m.fn(callee, c); f != nil && !active[f.node] && m.hasScrollArg(args, c) {
		active[f.node] = true
		child := m.invocation(f, args, c)
		m.visitSync(f.body, func(n ast.Node) {
			if call, ok := n.(*ast.CallExpression); ok {
				m.inspectCall(call, child, active)
			}
		})
		delete(active, f.node)
	}
}
func (m *model) visitSync(n ast.Node, visit func(ast.Node)) {
	if n == nil {
		return
	}
	switch n.(type) {
	case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral:
		return
	}
	visit(n)
	for _, child := range children(n) {
		m.visitSync(child, visit)
	}
}

// effect walks one synchronous body. via carries the named scroll-path frames
// (scroll phase only) for caller-scoped scroll-listener-read allowances.
func (m *model) effect(n ast.Node, c *context, phase string, active map[ast.Expression]bool, via []Caller) {
	descend := func(f *function) []Caller {
		if phase != "scroll" {
			return nil
		}
		return m.frame(via, f)
	}
	m.visitSync(n, func(n ast.Node) {
		switch x := n.(type) {
		case *ast.Identifier:
			if phase == "scroll" && globalGeometry[x.Name.String()] && !m.declarationName(x) {
				m.emitVia("scroll-listener-read", n, via)
			}
		case *ast.Binding:
			if phase == "scroll" {
				if pattern, ok := x.Target.(*ast.ObjectPattern); ok {
					for _, prop := range pattern.Properties {
						key := ""
						switch p := prop.(type) {
						case *ast.PropertyShort:
							key = p.Name.Name.String()
						case *ast.PropertyKeyed:
							key = name(p.Key)
						}
						if geometryProperties[key] {
							m.emitVia("scroll-listener-read", n, via)
						}
					}
				}
			}
		case *ast.AssignExpression:
			if phase == "read" && m.mutatingProperty(x.Left, c) {
				m.emit("read-phase-write", n)
			}
		case *ast.UnaryExpression:
			if phase == "read" && (x.Operator == token.DELETE || x.Operator == token.INCREMENT || x.Operator == token.DECREMENT) && m.mutatingProperty(x.Operand, c) {
				m.emit("read-phase-write", n)
			}
		case *ast.DotExpression, *ast.BracketExpression:
			if phase == "scroll" && geometryProperties[m.prop(n.(ast.Expression), c)] && m.readProperty(n) {
				m.emitVia("scroll-listener-read", n, via)
			}
		case *ast.CallExpression:
			callee, args := m.call(x, c)
			prop := m.prop(callee, c)
			if phaseAPI := m.phaseAPI(x.Callee, c, map[ast.Expression]bool{}); phaseAPI != "" {
				prop = phaseAPI + "Phase"
				if phaseAPI == "post" {
					prop = "postWriteRead"
				}
			}
			if original := m.prop(x.Callee, c); deferred[original] {
				prop = original
			}
			if deferred[prop] {
				return
			}
			if phase == "read" && mutationMethods[prop] && !m.nonDOMReceiver(x, callee, prop) {
				m.emit("read-phase-write", n)
			}
			if phase == "scroll" && geometryMethods[prop] {
				m.emitVia("scroll-listener-read", n, via)
			}
			if f := m.fn(callee, c); f != nil {
				if !active[f.node] {
					active[f.node] = true
					m.effect(f.body, m.invocation(f, args, c), phase, active, descend(f))
					delete(active, f.node)
				}
			} else if phase == "read" {
				if _, free := callee.(*ast.Identifier); (free || m.importedMember(callee, c)) && !safeBuiltins[prop] {
					m.emit("read-phase-unresolved", n)
				}
			}
			if synchronousIterators[prop] {
				for _, arg := range args {
					if f := m.fn(arg, c); f != nil && !active[f.node] {
						active[f.node] = true
						m.effect(f.body, m.invocation(f, nil, c), phase, active, descend(f))
						delete(active, f.node)
					}
				}
			}
		}
	})
}
func (m *model) mutatingProperty(e ast.Expression, c *context) bool {
	p := m.prop(e, c)
	switch e.(type) {
	case *ast.DotExpression, *ast.BracketExpression:
	default:
		return false
	}
	if mutationProperties[p] {
		return true
	}
	for r := receiver(e); r != nil; r = receiver(r) {
		resolved := m.resolved(r, c)
		if q := m.prop(resolved, c); q == "style" || q == "dataset" {
			return true
		}
		if resolved != r {
			if strings.Contains(name(resolved), ".style") || strings.Contains(name(resolved), ".dataset") {
				return true
			}
		}
	}
	return false
}

func (m *model) scrollListenerHandler(prop string, args []ast.Expression, c *context) (ast.Expression, bool) {
	eventIdx, fnIdx := -1, -1
	switch prop {
	case "addEventListener":
		eventIdx, fnIdx = 0, 1
	case "addListener":
		eventIdx, fnIdx = 1, 2
	default:
		return nil, false
	}
	if len(args) <= fnIdx || m.constant(args[eventIdx], c, map[ast.Expression]bool{}) != "scroll" {
		return nil, false
	}
	return args[fnIdx], true
}

func (m *model) hasScrollArg(args []ast.Expression, c *context) bool {
	for _, a := range args {
		if m.constant(a, c, map[ast.Expression]bool{}) == "scroll" {
			return true
		}
	}
	return false
}

func (m *model) declarationName(id *ast.Identifier) bool {
	switch p := m.parents[id].(type) {
	case *ast.Binding:
		return p.Target == id
	case *ast.PropertyKeyed:
		return p.Key == id && !p.Computed
	}
	return false
}

func (m *model) readProperty(n ast.Node) bool {
	if p, ok := m.parents[n].(*ast.AssignExpression); ok && p.Left == n && p.Operator == token.ASSIGN {
		return false
	}
	return true
}

func (m *model) importedMember(e ast.Expression, c *context) bool {
	base := receiver(e)
	if base == nil {
		return false
	}
	base = m.resolved(base, c)
	if call, ok := base.(*ast.CallExpression); ok {
		return member(call.Callee) == "require" || member(call.Callee) == "__toESM"
	}
	return false
}

func (m *model) callTarget(e ast.Expression, c *context, seen map[ast.Expression]bool) (ast.Expression, []ast.Expression) {
	if e == nil || seen[e] {
		return e, nil
	}
	seen[e] = true
	defer delete(seen, e)
	switch x := e.(type) {
	case *ast.Identifier:
		if value := c.lookup(x.Name.String()); value != nil {
			return m.callTarget(value, c, seen)
		}
	case *ast.SequenceExpression:
		if len(x.Sequence) > 0 {
			return m.callTarget(x.Sequence[len(x.Sequence)-1], c, seen)
		}
	case *ast.CallExpression:
		if m.prop(x.Callee, c) == "bind" {
			callee, args := m.callTarget(receiver(x.Callee), c, seen)
			if len(x.ArgumentList) > 1 {
				args = append(args, x.ArgumentList[1:]...)
			}
			return callee, args
		}
	}
	return m.resolved(e, c), nil
}

func (m *model) phaseAPI(e ast.Expression, c *context, seen map[ast.Expression]bool) string {
	if e == nil || seen[e] {
		return ""
	}
	seen[e] = true
	switch m.prop(e, c) {
	case "wsPostWriteRead", "postWriteRead":
		return "post"
	case "wsReadPhase", "readPhase":
		return "read"
	case "wsWritePhase", "writePhase":
		return "write"
	}
	switch x := e.(type) {
	case *ast.Identifier:
		return m.phaseAPI(c.lookup(x.Name.String()), c, seen)
	case *ast.CallExpression:
		if m.prop(x.Callee, c) == "bind" {
			return m.phaseAPI(receiver(x.Callee), c, seen)
		}
	case *ast.DotExpression, *ast.BracketExpression:
		if p := m.prop(e, c); p == "call" || p == "apply" {
			return m.phaseAPI(receiver(e), c, seen)
		}
	}
	return ""
}
