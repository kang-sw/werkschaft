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
// share globals. Block-nested let/const bindings taint their slot because
// the model has function scopes only. Unknown receivers stay DOM mutations.
// The method/constructor/global tables live in classification.go.

type slot struct {
	scope *scope
	name  string
}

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
	// mentions taints every name a region that m.index never visits mentions
	// (parameter lists, class heritage, computed method keys), so writes hidden
	// there still fail closed.
	var mentions func(s *scope, n ast.Node)
	mentions = func(s *scope, n ast.Node) {
		if n == nil {
			return
		}
		if id, ok := n.(*ast.Identifier); ok {
			taint(s, id.Name.String())
		}
		if p, ok := n.(*ast.PropertyShort); ok {
			taint(s, p.Name.Name.String())
		}
		for _, c := range children(n) {
			mentions(s, c)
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
			if x.SuperClass != nil {
				mentions(s, x.SuperClass)
			}
		case *ast.MethodDefinition:
			if x.Computed {
				mentions(s, x.Key)
			}
		case *ast.Binding:
			if id, ok := x.Target.(*ast.Identifier); ok && x.Initializer != nil && !m.blockLexical(x) {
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
			} else if br, ok := x.Left.(*ast.BracketExpression); ok {
				if g, ok := br.Left.(*ast.Identifier); ok && globalObjects[g.Name.String()] {
					if key, ok := br.Member.(*ast.StringLiteral); ok {
						m.tainted[slot{nil, key.Value.String()}] = true
					} else {
						m.dynamicGlobals = true
					}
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
		if list != nil {
			mentions(f.scope, list)
		}
	}
}

// blockLexical reports a let/const binding nested in a block, loop or switch
// rather than a function body or program statement list, or any binding inside
// a class static block. Such a binding is declared at the enclosing function
// scope by this model, so uses outside its block (which really see an outer
// binding) would otherwise share its slot.
func (m *model) blockLexical(b *ast.Binding) bool {
	switch decl := m.parents[b].(type) {
	case *ast.ForLoopInitializerLexicalDecl:
		return true
	case *ast.LexicalDeclaration:
		switch container := m.parents[decl].(type) {
		case *ast.Program:
			return false
		case *ast.BlockStatement:
			switch m.parents[container].(type) {
			case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral:
				return false
			}
		}
		return true
	}
	// A var inside a class static block is scoped to that block at runtime but
	// declared at the enclosing function or program scope by this model.
	for n := m.parents[b]; n != nil; n = m.parents[n] {
		switch n.(type) {
		case *ast.ClassStaticBlock:
			return true
		case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.Program:
			return false
		}
	}
	return false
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
	if !m.tainted[sl] && (sl.scope != nil || !m.dynamicGlobals) {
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
