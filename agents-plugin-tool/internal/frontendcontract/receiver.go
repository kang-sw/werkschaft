package frontendcontract

import (
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/token"
)

// Receiver proofs narrow the receiver-agnostic mutationMethods table for the
// few method names that ECMAScript builtins share with DOMTokenList: a
// read-phase `.add(...)` on a provable Set/WeakSet or `.replace(...)` on a
// provable string is not a DOM write. Proof is fail-closed: a name is provable
// only when every write to its binding slot (declaration initializer or plain
// `=` assignment) proves the same kind. Parameters, destructuring, for-in/of,
// catch, compound/update writes, function/class names, missing initializers,
// and writes on window/globalThis/self taint the slot. Top-level bindings share
// one global slot per name across every analyzed unit because classic scripts
// share globals. Unknown receivers stay DOM mutations.

type slot struct {
	scope *scope
	name  string
}

var nonDOMMethodKind = map[string]string{"add": "set", "replace": "string"}
var setConstructors = words("Set WeakSet")
var stringMethods = words(`
 replace replaceAll toLowerCase toUpperCase toLocaleLowerCase toLocaleUpperCase
 trim trimStart trimEnd padStart padEnd slice substring substr concat repeat normalize
`)
var globalObjects = words("window globalThis self")

// indexWrites runs once after m.index so slots see every declaration.
func (m *model) indexWrites() {
	m.declared = map[*scope]map[string]bool{}
	m.writes = map[slot][]ast.Expression{}
	m.tainted = map[slot]bool{}
	m.kinds = map[slot]string{}
	declare := func(s *scope, n string) {
		if m.declared[s] == nil {
			m.declared[s] = map[string]bool{}
		}
		m.declared[s][n] = true
	}
	// Params are never indexed as Binding sites, so every Binding site is a
	// var/let/const (or for-in/of var) declaration.
	for n, st := range m.sites {
		switch x := n.(type) {
		case *ast.FunctionDeclaration:
			if x.Function.Name != nil {
				declare(st.scope, x.Function.Name.Name.String())
			}
		case *ast.Binding:
			if id, ok := x.Target.(*ast.Identifier); ok {
				declare(st.scope, id.Name.String())
			}
		}
	}
	for _, f := range m.funcs {
		for _, b := range f.params {
			for _, n := range targetNames(b.Target) {
				declare(f.scope, n)
			}
		}
	}
	taint := func(s *scope, names ...string) {
		for _, n := range names {
			m.tainted[m.slotOf(s, n)] = true
		}
	}
	for n, st := range m.sites {
		s := st.scope
		switch x := n.(type) {
		case *ast.FunctionDeclaration:
			if x.Function.Name != nil {
				taint(s, x.Function.Name.Name.String())
			}
		case *ast.FunctionLiteral:
			if x.Name != nil {
				taint(s, x.Name.Name.String())
			}
		case *ast.ClassLiteral:
			if x.Name != nil {
				taint(s, x.Name.Name.String())
			}
		case *ast.Binding:
			if id, ok := x.Target.(*ast.Identifier); ok && x.Initializer != nil {
				sl := m.slotOf(s, id.Name.String())
				m.writes[sl] = append(m.writes[sl], x.Initializer)
			} else {
				taint(s, targetNames(x.Target)...)
			}
		case *ast.AssignExpression:
			if id, ok := x.Left.(*ast.Identifier); ok && x.Operator == token.ASSIGN {
				sl := m.slotOf(s, id.Name.String())
				m.writes[sl] = append(m.writes[sl], x.Right)
			} else if dot, ok := x.Left.(*ast.DotExpression); ok {
				if g, ok := dot.Left.(*ast.Identifier); ok && globalObjects[g.Name.String()] {
					m.tainted[slot{nil, dot.Identifier.Name.String()}] = true
				}
			} else {
				taint(s, targetNames(x.Left)...)
			}
		case *ast.UnaryExpression:
			if x.Operator == token.INCREMENT || x.Operator == token.DECREMENT {
				taint(s, targetNames(x.Operand)...)
			}
		case *ast.CatchStatement:
			taint(s, targetNames(x.Parameter)...)
		case *ast.ForDeclaration:
			taint(s, targetNames(x.Target)...)
		case *ast.ForIntoExpression:
			taint(s, targetNames(x.Expression)...)
		}
	}
	// Parameter lists are not indexed: taint every name they declare and every
	// identifier their default initializers mention (including writes there).
	for _, f := range m.funcs {
		var list *ast.ParameterList
		switch x := f.node.(type) {
		case *ast.FunctionLiteral:
			list = x.ParameterList
		case *ast.ArrowFunctionLiteral:
			list = x.ParameterList
		}
		if list == nil {
			continue
		}
		var walk func(ast.Node)
		walk = func(n ast.Node) {
			if id, ok := n.(*ast.Identifier); ok {
				taint(f.scope, id.Name.String())
			}
			if p, ok := n.(*ast.PropertyShort); ok {
				taint(f.scope, p.Name.Name.String())
			}
			for _, c := range children(n) {
				walk(c)
			}
		}
		walk(list)
	}
}

// targetNames lists identifiers a binding or assignment target writes.
func targetNames(n ast.Node) []string {
	var out []string
	var walk func(ast.Node)
	walk = func(n ast.Node) {
		switch x := n.(type) {
		case *ast.Identifier:
			out = append(out, x.Name.String())
		case *ast.Binding:
			walk(x.Target)
		case *ast.AssignExpression:
			walk(x.Left)
		case *ast.ObjectPattern:
			for _, p := range x.Properties {
				walk(p)
			}
			if x.Rest != nil {
				walk(x.Rest)
			}
		case *ast.ArrayPattern:
			for _, e := range x.Elements {
				if e != nil {
					walk(e)
				}
			}
			if x.Rest != nil {
				walk(x.Rest)
			}
		case *ast.ObjectLiteral:
			for _, p := range x.Value {
				walk(p)
			}
		case *ast.ArrayLiteral:
			for _, e := range x.Value {
				if e != nil {
					walk(e)
				}
			}
		case *ast.PropertyShort:
			out = append(out, x.Name.Name.String())
		case *ast.PropertyKeyed:
			walk(x.Value)
		case *ast.SpreadElement:
			walk(x.Expression)
		}
	}
	if n != nil {
		walk(n)
	}
	return out
}

// slotOf resolves a name from scope s; top-level and undeclared names share
// the global slot.
func (m *model) slotOf(s *scope, name string) slot {
	for q := s; q != nil; q = q.parent {
		if m.declared[q][name] {
			if q.parent == nil {
				break
			}
			return slot{q, name}
		}
	}
	return slot{nil, name}
}

func (m *model) slotAt(id *ast.Identifier) (slot, bool) {
	st, ok := m.sites[id]
	if !ok {
		return slot{}, false
	}
	return m.slotOf(st.scope, id.Name.String()), true
}

func (m *model) builtin(id *ast.Identifier) bool {
	sl, ok := m.slotAt(id)
	return ok && sl.scope == nil && len(m.writes[sl]) == 0 && !m.tainted[sl]
}

func (m *model) slotKind(sl slot, seen map[slot]bool) string {
	if k, ok := m.kinds[sl]; ok {
		return k
	}
	if seen[sl] {
		return ""
	}
	seen[sl] = true
	defer delete(seen, sl)
	kind := ""
	if !m.tainted[sl] {
		for i, w := range m.writes[sl] {
			k := m.valueKind(w, seen)
			if k == "" || (i > 0 && k != kind) {
				kind = ""
				break
			}
			kind = k
		}
	}
	m.kinds[sl] = kind
	return kind
}

// valueKind proves "set" or "string" for an expression, or returns "".
func (m *model) valueKind(e ast.Expression, seen map[slot]bool) string {
	switch x := e.(type) {
	case *ast.Identifier:
		if sl, ok := m.slotAt(x); ok {
			return m.slotKind(sl, seen)
		}
	case *ast.NewExpression:
		if id, ok := x.Callee.(*ast.Identifier); ok && setConstructors[id.Name.String()] && m.builtin(id) {
			return "set"
		}
	case *ast.StringLiteral:
		return "string"
	case *ast.TemplateLiteral:
		if x.Tag == nil {
			return "string"
		}
	case *ast.BinaryExpression:
		if x.Operator == token.PLUS && (m.valueKind(x.Left, seen) == "string" || m.valueKind(x.Right, seen) == "string") {
			return "string"
		}
	case *ast.CallExpression:
		if id, ok := x.Callee.(*ast.Identifier); ok && id.Name.String() == "String" && m.builtin(id) {
			return "string"
		}
		if dot, ok := x.Callee.(*ast.DotExpression); ok && stringMethods[dot.Identifier.Name.String()] && m.valueKind(dot.Left, seen) == "string" {
			return "string"
		}
	}
	return ""
}

// nonDOMReceiver reports a direct `recv.add(...)`/`recv.replace(...)` call whose
// receiver is provably a Set/WeakSet or string. Aliased, bound, call/apply and
// computed callees never qualify.
func (m *model) nonDOMReceiver(call *ast.CallExpression, callee ast.Expression, prop string) bool {
	want := nonDOMMethodKind[prop]
	dot, ok := call.Callee.(*ast.DotExpression)
	if want == "" || !ok || callee != call.Callee {
		return false
	}
	return m.valueKind(dot.Left, map[slot]bool{}) == want
}
