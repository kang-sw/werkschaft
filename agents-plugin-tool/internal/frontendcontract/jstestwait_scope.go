package frontendcontract

import (
	"fmt"
	"strings"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/token"
)

// --- Lexical Scope & AST Analysis ---

type jsBinding struct {
	name       string
	declKind   string // "const", "let", "var", "function", "param", "class"
	init       ast.Expression
	assigns    []ast.Expression
	reassigned bool
	funcDecl   bool // true for `function foo() {}` declarations
	moduleSpec string
	importExp  string // non-empty when destructured from a require(moduleSpec)
}

type jsScope struct {
	parent   *jsScope
	bindings map[string]*jsBinding
}

func newJSScope(parent *jsScope) *jsScope {
	return &jsScope{parent: parent, bindings: map[string]*jsBinding{}}
}

func (s *jsScope) declare(name string, b *jsBinding) {
	if name == "" {
		return
	}
	if prev, ok := s.bindings[name]; ok {
		if prev.init == b.init && prev.funcDecl == b.funcDecl {
			return
		}
		// Preserve function declaration flag or prior init if var re-declared
		// without initializer.
		if b.funcDecl {
			prev.funcDecl = true
		}
		if b.init != nil {
			if prev.init != nil && prev.init != b.init {
				prev.assigns = append(prev.assigns, b.init)
				prev.reassigned = true
			} else if prev.init == nil {
				prev.init = b.init
				prev.moduleSpec = b.moduleSpec
				prev.importExp = b.importExp
			}
		}
		return
	}
	s.bindings[name] = b
}

func (s *jsScope) lookup(name string) *jsBinding {
	for cur := s; cur != nil; cur = cur.parent {
		if b, ok := cur.bindings[name]; ok {
			return b
		}
	}
	return nil
}

type jsSiteCtx struct {
	scope  *jsScope
	symbol string
}

type jsTestwaitAnalyzer struct {
	input         JSTestwaitInput
	parsed        *Parsed
	lineShift     int
	rootScope     *jsScope
	sites         map[ast.Node]jsSiteCtx
	calls         []*ast.CallExpression
	setTimeoutMut bool // file assigns a fake function to bare `setTimeout = ...`
	markers       map[int]*jsTestwaitMarker
	markerOrder   []int
	result        *JSTestwaitScan
}

func scanParsedJSTestwait(in JSTestwaitInput, parsed *Parsed, lineShift int, result *JSTestwaitScan) {
	rawBody := in.Body
	if len(parsed.Unit.Parts) > 0 && lineShift == 0 {
		rawBody = parsed.Unit.Parts[0].Body
	}
	var (
		markers     map[int]*jsTestwaitMarker
		markerOrder []int
	)
	if strings.Contains(rawBody, "testwait:") {
		markers, markerOrder = extractJSTestwaitMarkers(rawBody)
	}
	for _, line := range markerOrder {
		m := markers[line]
		if m.reason == "" {
			result.Errors = append(result.Errors, fmt.Sprintf("%s:%d: empty %s reason", in.Path, in.mapLine(line), m.directive))
		}
	}

	rootSym := in.RootSymbol
	if rootSym == "" {
		rootSym = "(top)"
	}

	a := &jsTestwaitAnalyzer{
		input:       in,
		parsed:      parsed,
		lineShift:   lineShift,
		rootScope:   newJSScope(nil),
		sites:       map[ast.Node]jsSiteCtx{},
		markers:     markers,
		markerOrder: markerOrder,
		result:      result,
	}

	a.index(parsed.Program, a.rootScope, rootSym, "")
	for _, call := range a.calls {
		a.inspectCall(call)
	}

	for _, line := range markerOrder {
		m := markers[line]
		if !m.used && m.reason != "" {
			result.Errors = append(result.Errors, fmt.Sprintf("%s:%d: unused %s marker; each marker exempts one adjacent guarded call", in.Path, in.mapLine(line), m.directive))
		}
	}
}

func (a *jsTestwaitAnalyzer) index(n ast.Node, s *jsScope, symbol, hint string) {
	if n == nil {
		return
	}
	if _, seen := a.sites[n]; seen {
		return
	}
	a.sites[n] = jsSiteCtx{scope: s, symbol: symbol}

	switch x := n.(type) {
	case *ast.CallExpression:
		a.calls = append(a.calls, x)
	case *ast.FunctionDeclaration:
		if x.Function != nil && x.Function.Name != nil {
			fnName := x.Function.Name.Name.String()
			s.declare(fnName, &jsBinding{
				name:     fnName,
				declKind: "function",
				init:     x.Function,
				funcDecl: true,
			})
		}
		if x.Function != nil {
			a.index(x.Function, s, symbol, "")
		}
		return
	case *ast.ClassDeclaration:
		if x.Class != nil && x.Class.Name != nil {
			clsName := x.Class.Name.Name.String()
			s.declare(clsName, &jsBinding{
				name:     clsName,
				declKind: "class",
				init:     x.Class,
			})
		}
		if x.Class != nil {
			a.index(x.Class, s, symbol, "")
		}
		return
	case *ast.VariableStatement:
		for _, b := range x.List {
			a.bindDecl(b, s, "var", symbol)
		}
		return
	case *ast.LexicalDeclaration:
		kind := "let"
		if x.Token == token.CONST {
			kind = "const"
		}
		for _, b := range x.List {
			a.bindDecl(b, s, kind, symbol)
		}
		return
	case *ast.AssignExpression:
		if id, ok := x.Left.(*ast.Identifier); ok {
			idName := id.Name.String()
			if b := s.lookup(idName); b != nil {
				b.reassigned = true
				if x.Operator == token.ASSIGN {
					b.assigns = append(b.assigns, x.Right)
				} else {
					b.assigns = append(b.assigns, x)
				}
			} else if idName == "setTimeout" && x.Operator == token.ASSIGN && isFuncOrArrow(x.Right) {
				a.setTimeoutMut = true
			}
		}
		a.index(x.Left, s, symbol, "")
		a.index(x.Right, s, symbol, safeHintName(x.Left))
		return
	case *ast.UnaryExpression:
		if x.Operator == token.INCREMENT || x.Operator == token.DECREMENT {
			if id, ok := x.Operand.(*ast.Identifier); ok {
				if b := s.lookup(id.Name.String()); b != nil {
					b.reassigned = true
					b.assigns = append(b.assigns, x)
				}
			}
		}
	case *ast.BlockStatement:
		child := newJSScope(s)
		// Hoist function declarations inside blocks.
		for _, stmt := range x.List {
			if fd, ok := stmt.(*ast.FunctionDeclaration); ok && fd.Function != nil && fd.Function.Name != nil {
				fnName := fd.Function.Name.Name.String()
				child.declare(fnName, &jsBinding{
					name:     fnName,
					declKind: "function",
					init:     fd.Function,
					funcDecl: true,
				})
			}
		}
		for _, stmt := range x.List {
			a.index(stmt, child, symbol, "")
		}
		return
	case *ast.ForStatement:
		child := newJSScope(s)
		switch init := x.Initializer.(type) {
		case *ast.ForLoopInitializerVarDeclList:
			for _, b := range init.List {
				a.bindDecl(b, s, "var", symbol)
			}
		case *ast.ForLoopInitializerLexicalDecl:
			kind := "let"
			if init.LexicalDeclaration.Token == token.CONST {
				kind = "const"
			}
			for _, b := range init.LexicalDeclaration.List {
				a.bindDecl(b, child, kind, symbol)
			}
		case *ast.ForLoopInitializerExpression:
			a.index(init.Expression, child, symbol, "")
		}
		a.index(x.Test, child, symbol, "")
		a.index(x.Update, child, symbol, "")
		a.index(x.Body, child, symbol, "")
		return
	case *ast.ForInStatement:
		child := newJSScope(s)
		switch into := x.Into.(type) {
		case *ast.ForDeclaration:
			kind := "let"
			if into.IsConst {
				kind = "const"
			}
			a.bindTarget(into.Target, nil, child, kind)
		case *ast.ForIntoVar:
			a.bindDecl(into.Binding, s, "var", symbol)
		case *ast.ForIntoExpression:
			a.index(into.Expression, child, symbol, "")
		}
		a.index(x.Source, child, symbol, "")
		a.index(x.Body, child, symbol, "")
		return
	case *ast.ForOfStatement:
		child := newJSScope(s)
		switch into := x.Into.(type) {
		case *ast.ForDeclaration:
			kind := "let"
			if into.IsConst {
				kind = "const"
			}
			a.bindTarget(into.Target, nil, child, kind)
		case *ast.ForIntoVar:
			a.bindDecl(into.Binding, s, "var", symbol)
		case *ast.ForIntoExpression:
			a.index(into.Expression, child, symbol, "")
		}
		a.index(x.Source, child, symbol, "")
		a.index(x.Body, child, symbol, "")
		return
	case *ast.CatchStatement:
		child := newJSScope(s)
		if x.Parameter != nil {
			a.bindTarget(x.Parameter, nil, child, "param")
		}
		a.index(x.Body, child, symbol, "")
		return
	case *ast.PropertyKeyed:
		a.index(x.Key, s, symbol, "")
		a.index(x.Value, s, symbol, joinSymbol(hint, safeHintName(x.Key)))
		return
	case *ast.ObjectLiteral:
		for _, p := range x.Value {
			a.index(p, s, symbol, hint)
		}
		return
	case *ast.ClassLiteral:
		label := hint
		if x.Name != nil {
			label = x.Name.Name.String()
		}
		owner := joinSymbol(symbol, label)
		if x.SuperClass != nil {
			a.index(x.SuperClass, s, owner, "")
		}
		for _, entry := range x.Body {
			a.index(entry, s, owner, "")
		}
		return
	case *ast.MethodDefinition:
		a.index(x.Key, s, symbol, "")
		a.index(x.Body, s, symbol, safeHintName(x.Key))
		return
	case *ast.FunctionLiteral:
		label := hint
		if x.Name != nil {
			label = x.Name.Name.String()
		}
		if file, _, _ := a.parsed.Location(x.Idx0()); file == "" {
			label = ""
		}
		if label != "" {
			symbol = joinSymbol(symbol, label)
		}
		child := newJSScope(s)
		if x.ParameterList != nil {
			for _, b := range x.ParameterList.List {
				a.bindParam(b, child, symbol)
			}
			if x.ParameterList.Rest != nil {
				a.bindTarget(x.ParameterList.Rest, nil, child, "param")
			}
		}
		a.sites[x] = jsSiteCtx{scope: child, symbol: symbol}
		if x.Body != nil {
			// Hoist inner function declarations in function body scope.
			for _, stmt := range x.Body.List {
				if fd, ok := stmt.(*ast.FunctionDeclaration); ok && fd.Function != nil && fd.Function.Name != nil {
					fnName := fd.Function.Name.Name.String()
					child.declare(fnName, &jsBinding{
						name:     fnName,
						declKind: "function",
						init:     fd.Function,
						funcDecl: true,
					})
				}
			}
			for _, stmt := range x.Body.List {
				a.index(stmt, child, symbol, "")
			}
		}
		return
	case *ast.ArrowFunctionLiteral:
		if file, _, _ := a.parsed.Location(x.Idx0()); file == "" {
			hint = ""
		}
		if hint != "" {
			symbol = joinSymbol(symbol, hint)
		}
		child := newJSScope(s)
		if x.ParameterList != nil {
			for _, b := range x.ParameterList.List {
				a.bindParam(b, child, symbol)
			}
			if x.ParameterList.Rest != nil {
				a.bindTarget(x.ParameterList.Rest, nil, child, "param")
			}
		}
		a.sites[x] = jsSiteCtx{scope: child, symbol: symbol}
		a.index(x.Body, child, symbol, "")
		return
	case *ast.Program:
		// Hoist top-level function declarations first so forward calls resolve.
		for _, stmt := range x.Body {
			if fd, ok := stmt.(*ast.FunctionDeclaration); ok && fd.Function != nil && fd.Function.Name != nil {
				fnName := fd.Function.Name.Name.String()
				s.declare(fnName, &jsBinding{
					name:     fnName,
					declKind: "function",
					init:     fd.Function,
					funcDecl: true,
				})
			}
		}
		for _, stmt := range x.Body {
			a.index(stmt, s, symbol, "")
		}
		return
	}

	for _, c := range children(n) {
		a.index(c, s, symbol, "")
	}
}

func (a *jsTestwaitAnalyzer) bindDecl(b *ast.Binding, s *jsScope, declKind, symbol string) {
	if b == nil {
		return
	}
	a.sites[b] = jsSiteCtx{scope: s, symbol: symbol}
	a.bindTarget(b.Target, b.Initializer, s, declKind)
	a.index(b.Target, s, symbol, "")
	a.index(b.Initializer, s, symbol, safeHintName(b.Target))
}

func (a *jsTestwaitAnalyzer) bindParam(b *ast.Binding, s *jsScope, symbol string) {
	if b == nil {
		return
	}
	a.sites[b] = jsSiteCtx{scope: s, symbol: symbol}
	a.bindTarget(b.Target, b.Initializer, s, "param")
	a.index(b.Target, s, symbol, "")
	a.index(b.Initializer, s, symbol, safeHintName(b.Target))
}

func (a *jsTestwaitAnalyzer) bindTarget(target ast.Expression, init ast.Expression, s *jsScope, declKind string) {
	switch t := target.(type) {
	case *ast.Identifier:
		idName := t.Name.String()
		binding := &jsBinding{
			name:     idName,
			declKind: declKind,
			init:     init,
		}
		if spec := extractRequireSpec(init); spec != "" {
			binding.moduleSpec = spec
		} else if spec, exp := extractRequireMember(init); spec != "" {
			binding.moduleSpec = spec
			binding.importExp = exp
		}
		s.declare(idName, binding)
	case *ast.ObjectPattern:
		reqSpec := extractRequireSpec(init)
		for _, prop := range t.Properties {
			switch p := prop.(type) {
			case *ast.PropertyShort:
				propName := p.Name.Name.String()
				b := &jsBinding{
					name:     propName,
					declKind: declKind,
				}
				if init != nil {
					b.init = &ast.DotExpression{Left: init, Identifier: p.Name}
				}
				if reqSpec != "" {
					b.moduleSpec = reqSpec
					b.importExp = propName
				} else if p.Initializer != nil {
					b.init = p.Initializer
				}
				s.declare(propName, b)
			case *ast.PropertyKeyed:
				keyName := staticKeyName(p.Key, p.Computed)
				if id, ok := p.Value.(*ast.Identifier); ok {
					localName := id.Name.String()
					b := &jsBinding{
						name:     localName,
						declKind: declKind,
					}
					if init != nil && keyName != "" {
						if keyID, ok := p.Key.(*ast.Identifier); ok && !p.Computed {
							b.init = &ast.DotExpression{Left: init, Identifier: *keyID}
						} else {
							b.init = &ast.BracketExpression{Left: init, Member: p.Key}
						}
					}
					if reqSpec != "" && keyName != "" {
						b.moduleSpec = reqSpec
						b.importExp = keyName
					}
					s.declare(localName, b)
				} else if subBinding, ok := p.Value.(*ast.Binding); ok {
					// { prop: local = defaultVal }
					if id, ok := subBinding.Target.(*ast.Identifier); ok {
						localName := id.Name.String()
						b := &jsBinding{
							name:     localName,
							declKind: declKind,
							init:     subBinding.Initializer,
						}
						if reqSpec != "" && keyName != "" {
							b.moduleSpec = reqSpec
							b.importExp = keyName
						}
						s.declare(localName, b)
					}
				}
			}
		}
	case *ast.ArrayPattern:
		for _, elem := range t.Elements {
			if elem != nil {
				a.bindTarget(elem, nil, s, declKind)
			}
		}
		if t.Rest != nil {
			a.bindTarget(t.Rest, nil, s, declKind)
		}
	}
}

func isFuncOrArrow(e ast.Expression) bool {
	switch unwrapExpr(e).(type) {
	case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral:
		return true
	}
	return false
}

func safeHintName(e ast.Expression) string {
	id, ok := e.(*ast.Identifier)
	if !ok {
		return ""
	}
	s := id.Name.String()
	if s == "" || strings.ContainsAny(s, "\t\r\n *?") {
		return ""
	}
	return s
}

func joinSymbol(base, leaf string) string {
	if leaf == "" {
		return base
	}
	if base == "" || base == "(top)" {
		return leaf
	}
	return base + "." + leaf
}

func unwrapExpr(e ast.Expression) ast.Expression {
	for e != nil {
		switch x := e.(type) {
		case *ast.SequenceExpression:
			if len(x.Sequence) > 0 {
				e = x.Sequence[len(x.Sequence)-1]
				continue
			}
		case *ast.OptionalChain:
			e = x.Expression
			continue
		case *ast.Optional:
			e = x.Expression
			continue
		}
		return e
	}
	return nil
}

func staticKeyName(key ast.Expression, computed bool) string {
	if key == nil {
		return ""
	}
	if !computed {
		if id, ok := key.(*ast.Identifier); ok {
			return id.Name.String()
		}
	}
	if lit, ok := key.(*ast.StringLiteral); ok {
		return lit.Value.String()
	}
	if tmpl, ok := key.(*ast.TemplateLiteral); ok && len(tmpl.Expressions) == 0 && len(tmpl.Elements) == 1 {
		return tmpl.Elements[0].Parsed.String()
	}
	return ""
}

func memberPropName(e ast.Expression) (recv ast.Expression, prop string, isMember bool) {
	switch x := unwrapExpr(e).(type) {
	case *ast.DotExpression:
		return x.Left, x.Identifier.Name.String(), true
	case *ast.BracketExpression:
		if p := staticKeyName(x.Member, true); p != "" {
			return x.Left, p, true
		}
	}
	return nil, "", false
}

func extractRequireSpec(e ast.Expression) string {
	call, ok := unwrapExpr(e).(*ast.CallExpression)
	if !ok {
		return ""
	}
	callee := unwrapExpr(call.Callee)
	if id, ok := callee.(*ast.Identifier); ok {
		switch id.Name.String() {
		case "__toESM":
			if len(call.ArgumentList) >= 1 {
				return extractRequireSpec(call.ArgumentList[0])
			}
		case "require":
			if len(call.ArgumentList) == 1 {
				if lit, ok := unwrapExpr(call.ArgumentList[0]).(*ast.StringLiteral); ok {
					return lit.Value.String()
				}
			}
		}
	}
	return ""
}

func extractRequireMember(e ast.Expression) (spec, exp string) {
	recv, prop, ok := memberPropName(e)
	if !ok {
		return "", ""
	}
	if req := extractRequireSpec(recv); req != "" {
		return req, prop
	}
	return "", ""
}

func normalizeNodeModule(spec string) string {
	return strings.TrimPrefix(spec, "node:")
}

// resolveModuleTarget resolves a callee expression to (normalizedModule, exportName)
// when it originates from require("node:...") or esbuild's ESM lowering.
func (a *jsTestwaitAnalyzer) resolveModuleTarget(e ast.Expression, s *jsScope, seen map[*jsBinding]bool) (mod string, exp string) {
	u := unwrapExpr(e)
	if u == nil {
		return "", ""
	}
	if spec := extractRequireSpec(u); spec != "" {
		return normalizeNodeModule(spec), "default"
	}
	if spec, prop := extractRequireMember(u); spec != "" {
		return normalizeNodeModule(spec), prop
	}
	switch x := u.(type) {
	case *ast.Identifier:
		b := s.lookup(x.Name.String())
		if b == nil || seen[b] {
			return "", ""
		}
		seen[b] = true
		if b.moduleSpec != "" {
			if b.importExp != "" {
				return normalizeNodeModule(b.moduleSpec), b.importExp
			}
			return normalizeNodeModule(b.moduleSpec), "default"
		}
		if b.init != nil && !b.reassigned {
			return a.resolveModuleTarget(b.init, s, seen)
		}
	case *ast.DotExpression, *ast.BracketExpression:
		recv, prop, ok := memberPropName(x)
		if !ok {
			return "", ""
		}
		if rMod, rExp := a.resolveModuleTarget(recv, s, seen); rMod != "" {
			if rExp == "default" {
				return rMod, prop
			}
			return rMod, rExp + "." + prop
		}
	}
	return "", ""
}

// --- Sanctioned Timeout Expressions ---

var sanctionedTimeoutHelpers = map[string]bool{
	"waitBudgetMs":   true,
	"suiteBudgetMs":  true,
	"shortTimeoutMs": true,
}

func (a *jsTestwaitAnalyzer) isSanctionedHelperCall(e ast.Expression, s *jsScope, shortOnly bool) bool {
	call, ok := unwrapExpr(e).(*ast.CallExpression)
	if !ok {
		return false
	}
	return a.isSanctionedHelperCallee(call.Callee, s, shortOnly, map[*jsBinding]bool{})
}

func (a *jsTestwaitAnalyzer) isSanctionedHelperCallee(callee ast.Expression, s *jsScope, shortOnly bool, seen map[*jsBinding]bool) bool {
	u := unwrapExpr(callee)
	var fnName string
	switch x := u.(type) {
	case *ast.Identifier:
		fnName = x.Name.String()
		if shortOnly {
			if fnName == "shortTimeoutMs" {
				return true
			}
		} else if sanctionedTimeoutHelpers[fnName] {
			return true
		}
		if b := s.lookup(fnName); b != nil && !seen[b] && !b.reassigned {
			seen[b] = true
			if shortOnly {
				if b.importExp == "shortTimeoutMs" {
					return true
				}
			} else if sanctionedTimeoutHelpers[b.importExp] {
				return true
			}
			if b.init != nil {
				return a.isSanctionedHelperCallee(b.init, s, shortOnly, seen)
			}
		}
		return false
	case *ast.DotExpression, *ast.BracketExpression:
		_, fnName, _ = memberPropName(x)
		if shortOnly {
			return fnName == "shortTimeoutMs"
		}
		return sanctionedTimeoutHelpers[fnName]
	}
	return false
}

func (a *jsTestwaitAnalyzer) isSanctionedTimeoutExpr(e ast.Expression, s *jsScope, shortOnly bool, seen map[*jsBinding]bool) bool {
	u := unwrapExpr(e)
	if u == nil {
		return false
	}
	if a.isSanctionedHelperCall(u, s, shortOnly) {
		return true
	}
	if id, ok := u.(*ast.Identifier); ok {
		b := s.lookup(id.Name.String())
		if b == nil || seen[b] || b.init == nil || b.declKind == "param" {
			return false
		}
		seen[b] = true
		if !a.isSanctionedTimeoutExpr(b.init, s, shortOnly, seen) {
			return false
		}
		for _, assign := range b.assigns {
			if !a.isSanctionedTimeoutExpr(assign, s, shortOnly, seen) {
				return false
			}
		}
		return true
	}
	return false
}

func isUndefinedExpr(e ast.Expression, s *jsScope) bool {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		return x.Name.String() == "undefined" && s.lookup("undefined") == nil
	case *ast.UnaryExpression:
		return x.Operator == token.VOID
	}
	return false
}

func (a *jsTestwaitAnalyzer) isAllowedTimeoutOption(e ast.Expression, s *jsScope) bool {
	return isUndefinedExpr(e, s) || a.isSanctionedTimeoutExpr(e, s, false, map[*jsBinding]bool{})
}

func isZeroNumberLiteral(e ast.Expression) bool {
	num, ok := unwrapExpr(e).(*ast.NumberLiteral)
	if !ok {
		return false
	}
	switch v := num.Value.(type) {
	case int64:
		return v == 0
	case float64:
		return v == 0
	}
	return num.Literal == "0"
}

func isNamedConstantExpr(e ast.Expression) bool {
	u := unwrapExpr(e)
	switch x := u.(type) {
	case *ast.Identifier:
		n := x.Name.String()
		return n != "" && n != "undefined" && n != "NaN" && n != "Infinity"
	case *ast.DotExpression:
		return isNamedConstantExpr(x.Left)
	case *ast.BracketExpression:
		return staticKeyName(x.Member, true) != "" && isNamedConstantExpr(x.Left)
	}
	return false
}

// --- Options Object Inspection ---

type timeoutPropHit struct {
	propNode ast.Node
	valExpr  ast.Expression
}

func (a *jsTestwaitAnalyzer) resolveObjectLiteral(e ast.Expression, s *jsScope, seen map[*jsBinding]bool) *ast.ObjectLiteral {
	u := unwrapExpr(e)
	if obj, ok := u.(*ast.ObjectLiteral); ok {
		return obj
	}
	if id, ok := u.(*ast.Identifier); ok {
		b := s.lookup(id.Name.String())
		if b == nil || seen[b] || b.init == nil || b.reassigned || b.declKind == "param" {
			return nil
		}
		seen[b] = true
		return a.resolveObjectLiteral(b.init, s, seen)
	}
	return nil
}

func (a *jsTestwaitAnalyzer) findTimeoutProperty(e ast.Expression, s *jsScope, seen map[*ast.ObjectLiteral]bool) (timeoutPropHit, bool) {
	obj := a.resolveObjectLiteral(e, s, map[*jsBinding]bool{})
	if obj == nil || seen[obj] {
		return timeoutPropHit{}, false
	}
	seen[obj] = true

	var hit timeoutPropHit
	found := false
	for _, prop := range obj.Value {
		switch p := prop.(type) {
		case *ast.PropertyKeyed:
			if staticKeyName(p.Key, p.Computed) == "timeout" {
				hit = timeoutPropHit{propNode: p, valExpr: p.Value}
				found = true
			}
		case *ast.PropertyShort:
			if p.Name.Name.String() == "timeout" {
				hit = timeoutPropHit{propNode: p, valExpr: &p.Name}
				found = true
			}
		case *ast.SpreadElement:
			if subHit, ok := a.findTimeoutProperty(p.Expression, s, seen); ok {
				hit = subHit
				found = true
			}
		}
	}
	return hit, found
}
