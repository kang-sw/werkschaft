package wscodeindex

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter"
)

// Go: top-level functions, methods (Receiver::Name), types with interface
// methods, and const/var specs. Function bodies are not walked.
func (x *extractor) visitGo(n *gotreesitter.Node, s scope) {
	switch x.typ(n) {
	case "source_file":
		x.visitChildren(n, s)
	case "function_declaration":
		name := x.name(x.field(n, "name"))
		kind := kindFn
		if isGoTestName(name) {
			kind = kindTest
		}
		body := x.field(n, "body")
		x.emit(def{kind: kind, name: name, node: n, body: body, decl: body == nil}, s)
		x.recoverBody(n, body, s)
	case "method_declaration":
		recv := x.goReceiverType(x.field(n, "receiver"))
		body := x.field(n, "body")
		x.emit(def{kind: kindMethod, name: x.name(x.field(n, "name")), node: n, body: body, decl: body == nil}, s.member(recv, true))
		x.recoverBody(n, body, s)
	case "type_declaration":
		specs := x.namedChildren(n, "type_spec", "type_alias")
		for _, spec := range specs {
			var anchor *gotreesitter.Node
			if len(specs) == 1 {
				anchor = n
			}
			x.goTypeSpec(spec, anchor, s)
		}
	case "const_declaration", "var_declaration":
		kind, keyword := kindConst, "const "
		if x.typ(n) == "var_declaration" {
			kind, keyword = kindVar, "var "
		}
		var specs []*gotreesitter.Node
		for _, c := range x.namedChildren(n, "const_spec", "var_spec", "var_spec_list") {
			if x.typ(c) == "var_spec_list" {
				specs = append(specs, x.namedChildren(c, "var_spec")...)
			} else {
				specs = append(specs, c)
			}
		}
		for _, spec := range specs {
			var anchor *gotreesitter.Node
			if len(specs) == 1 && !x.hasToken(n, "(") {
				anchor = n
			}
			for i, count := 0, spec.ChildCount(); i < count; i++ {
				c := spec.Child(i)
				if c != nil && c.IsNamed() && spec.FieldNameForChild(i, x.language) == "name" {
					x.emit(def{kind: kind, name: x.name(c), node: spec, anchor: anchor, prefix: keyword}, s)
				}
			}
		}
	default:
		// Recovery can wrap a broken declaration in a top-level statement such
		// as a func literal; scan it like a parse gap.
		if n.HasError() {
			x.visitError(n, s)
		}
	}
}

func (x *extractor) goTypeSpec(spec, anchor *gotreesitter.Node, s scope) {
	name := x.name(x.field(spec, "name"))
	typ := x.field(spec, "type")
	d := def{kind: kindType, name: name, node: spec, anchor: anchor, prefix: "type "}
	var iface *gotreesitter.Node
	switch x.typ(typ) {
	case "struct_type":
		for i, count := 0, typ.ChildCount(); i < count; i++ {
			if c := typ.Child(i); c != nil && x.typ(c) == "field_declaration_list" {
				d.sigTo = c.StartByte()
				d.fields = x.goStructFields(c)
			}
		}
	case "interface_type":
		iface = typ
		d.fields = x.goInterfaceMembers(typ)
		for i, count := 0, typ.ChildCount(); i < count; i++ {
			if c := typ.Child(i); c != nil && !c.IsNamed() && x.typ(c) == "{" {
				d.sigTo = c.StartByte()
				break
			}
		}
	}
	qname := x.emit(d, s)
	if iface == nil || qname == "" {
		return
	}
	inner := s.member(qname, true)
	for _, m := range x.namedChildren(iface, "method_elem", "method_spec") {
		if x.enter(inner) {
			x.emit(def{kind: kindMethod, name: x.name(x.field(m, "name")), node: m, decl: true}, inner)
		}
	}
}

// goStructFields previews a field_declaration_list: "name, name Type" per
// named declaration and the type (with any "*") per embed, without tags.
func (x *extractor) goStructFields(list *gotreesitter.Node) string {
	var items []string
	for _, f := range x.namedChildren(list, "field_declaration") {
		typ := x.field(f, "type")
		if typ == nil {
			continue
		}
		var names []string
		for i, count := 0, f.ChildCount(); i < count; i++ {
			if c := f.Child(i); c != nil && c.IsNamed() && f.FieldNameForChild(i, x.language) == "name" {
				names = append(names, x.name(c))
			}
		}
		if len(names) == 0 {
			items = append(items, x.fieldText(f, typ))
			continue
		}
		items = append(items, strings.Join(names, ", ")+" "+x.fieldText(typ, nil))
	}
	return formatFieldsPreview(items)
}

// goInterfaceMembers previews an interface's embedded types and method names
// in source order.
func (x *extractor) goInterfaceMembers(iface *gotreesitter.Node) string {
	var items []string
	for _, m := range x.namedChildren(iface, "type_elem", "constraint_elem", "type_identifier", "qualified_type", "generic_type", "method_elem", "method_spec") {
		switch x.typ(m) {
		case "method_elem", "method_spec":
			items = append(items, x.name(x.field(m, "name")))
		default:
			items = append(items, x.fieldText(m, nil))
		}
	}
	return formatFieldsPreview(items)
}

// goReceiverType returns the receiver's base type name without pointer or
// type arguments.
func (x *extractor) goReceiverType(recv *gotreesitter.Node) string {
	params := x.namedChildren(recv, "parameter_declaration")
	if len(params) == 0 {
		return ""
	}
	t := x.field(params[0], "type")
	for i := 0; t != nil && i < 4; i++ {
		switch x.typ(t) {
		case "pointer_type", "parenthesized_type":
			t = firstNamed(t)
		case "generic_type":
			t = x.field(t, "type")
		default:
			return x.name(t)
		}
	}
	return ""
}

func isGoTestName(name string) bool {
	for _, prefix := range [...]string{"Test", "Benchmark", "Fuzz", "Example"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			r, _ := utf8.DecodeRuneInString(rest)
			return rest == "" || !unicode.IsLower(r)
		}
	}
	return false
}

// JavaScript, TypeScript, and TSX: functions, classes and members
// (Class::member), interfaces, type aliases, enums, namespaces, top-level
// const/let/var, and describe/it/test calls. Function bodies are walked only
// for test callbacks.
func (x *extractor) visitJS(n *gotreesitter.Node, s scope) {
	x.visitJSAnchored(n, nil, false, s)
}

func (x *extractor) visitJSAnchored(n, anchor *gotreesitter.Node, ambient bool, s scope) {
	switch typ := x.typ(n); typ {
	case "program", "class_body", "interface_body", "object_type":
		x.visitChildren(n, s)
	case "statement_block":
		if s.owner != "" {
			x.visitChildren(n, s)
		}
	case "export_statement", "ambient_declaration":
		ambient = ambient || typ == "ambient_declaration"
		if anchor == nil {
			anchor = n
		}
		inner := s.child()
		for i, count := 0, n.ChildCount(); i < count; i++ {
			if c := n.Child(i); c != nil && (c.IsNamed() || c.IsError()) && x.enter(inner) {
				x.visitJSAnchored(c, anchor, ambient, inner)
			}
		}
	case "expression_statement":
		inner := s.child()
		for i, count := 0, n.ChildCount(); i < count; i++ {
			if c := n.Child(i); c != nil && c.IsNamed() && x.enter(inner) {
				x.visitJSAnchored(c, n, ambient, inner)
			}
		}
	case "function_declaration", "generator_function_declaration", "function_signature":
		if s.inFunc {
			return
		}
		body := x.field(n, "body")
		x.emit(def{kind: kindFn, name: x.name(x.field(n, "name")), node: n, anchor: anchor, body: body, decl: body == nil}, s)
		x.recoverBody(n, body, s)
	case "class_declaration", "abstract_class_declaration", "class", "interface_declaration":
		if s.inFunc {
			return
		}
		body := x.field(n, "body")
		if qname := x.emit(def{kind: kindType, name: x.name(x.field(n, "name")), node: n, anchor: anchor, body: body, fields: x.jsFields(body)}, s); qname != "" && body != nil {
			x.visit(body, s.member(qname, true))
		}
	case "type_alias_declaration", "enum_declaration":
		if !s.inFunc {
			x.emit(def{kind: kindType, name: x.name(x.field(n, "name")), node: n, anchor: anchor, body: x.field(n, "body")}, s)
		}
	case "internal_module", "module":
		if s.inFunc {
			return
		}
		body := x.field(n, "body")
		if qname := x.emit(def{kind: kindType, name: x.name(x.field(n, "name")), node: n, anchor: anchor, body: body}, s); qname != "" && body != nil {
			x.visit(body, s.member(qname, false))
		}
	case "method_definition", "method_signature", "abstract_method_signature":
		body := x.field(n, "body")
		x.emit(def{kind: kindMethod, name: x.name(x.field(n, "name")), node: n, anchor: anchor, body: body, decl: body == nil}, s)
		x.recoverBody(n, body, s)
	case "public_field_definition", "field_definition":
		value := x.field(n, "value")
		if isJSFunction(x.typ(value)) {
			name := x.jsFieldName(n)
			x.emit(def{kind: kindMethod, name: x.name(name), node: n, anchor: anchor, body: x.field(value, "body")}, s)
		}
	case "lexical_declaration", "variable_declaration":
		if !s.inFunc {
			x.jsVariables(n, anchor, ambient, s)
		}
	case "call_expression":
		x.jsTestCall(n, anchor, s)
	}
}

func (x *extractor) jsVariables(n, anchor *gotreesitter.Node, ambient bool, s scope) {
	keyword := ""
	if first := n.Child(0); first != nil && !first.IsNamed() {
		keyword = x.typ(first)
	}
	decls := x.namedChildren(n, "variable_declarator")
	for _, d := range decls {
		nameNode := x.field(d, "name")
		if x.typ(nameNode) != "identifier" {
			continue
		}
		name := x.name(nameNode)
		a, prefix := anchor, ""
		if len(decls) == 1 {
			if a == nil {
				a = n
			}
		} else {
			a, prefix = nil, keyword+" "
		}
		sigFrom := n
		if prefix != "" {
			sigFrom = d
		}
		value := x.field(d, "value")
		switch vt := x.typ(value); {
		case isJSFunction(vt):
			body := x.field(value, "body")
			x.emit(def{kind: kindFn, name: name, node: d, anchor: a, sigFrom: sigFrom, body: body, prefix: prefix}, s)
			x.recoverBody(n, body, s)
		case vt == "class":
			body := x.field(value, "body")
			if qname := x.emit(def{kind: kindType, name: name, node: d, anchor: a, sigFrom: sigFrom, body: body, prefix: prefix, fields: x.jsFields(body)}, s); qname != "" && body != nil {
				x.visit(body, s.member(qname, true))
			}
		default:
			kind := kindVar
			if keyword == "const" {
				kind = kindConst
			}
			x.emit(def{kind: kind, name: name, node: d, anchor: a, sigFrom: sigFrom, prefix: prefix, decl: ambient}, s)
		}
	}
}

// jsFields previews a class or interface body's data members as name, "?"
// and type annotation. Initializers are omitted, and function-valued fields
// are left out since they are methods.
func (x *extractor) jsFields(body *gotreesitter.Node) string {
	var items []string
	for _, f := range x.namedChildren(body, "property_signature", "public_field_definition", "field_definition") {
		if isJSFunction(x.typ(x.field(f, "value"))) {
			continue
		}
		item := x.fieldText(x.jsFieldName(f), nil)
		if item == "" {
			continue
		}
		if x.hasToken(f, "?") {
			item += "?"
		}
		items = append(items, item+x.fieldText(x.field(f, "type"), nil))
	}
	return formatFieldsPreview(items)
}

// jsFieldName returns a field's name node; JavaScript calls it "property".
func (x *extractor) jsFieldName(n *gotreesitter.Node) *gotreesitter.Node {
	if name := x.field(n, "name"); name != nil {
		return name
	}
	return x.field(n, "property")
}

func isJSFunction(typ string) bool {
	switch typ {
	case "arrow_function", "function_expression", "function", "generator_function", "generator_function_expression":
		return true
	}
	return false
}

var jsTestCallees = map[string]bool{"describe": true, "it": true, "test": true, "suite": true, "context": true, "specify": true}

// jsTestCall records describe/it/test(name, callback) as a test named by its
// string label and walks the callback for nested tests.
func (x *extractor) jsTestCall(n, anchor *gotreesitter.Node, s scope) {
	callee := x.field(n, "function")
	if x.typ(callee) == "member_expression" {
		callee = x.field(callee, "object")
	}
	if x.typ(callee) != "identifier" || !jsTestCallees[x.name(callee)] {
		return
	}
	args := x.field(n, "arguments")
	var label, callback *gotreesitter.Node
	for i, count := 0, args.ChildCount(); i < count; i++ {
		c := args.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		if label == nil {
			label = c
			continue
		}
		if isJSFunction(x.typ(c)) {
			callback = c
			break
		}
	}
	name := x.jsStringLabel(label)
	if name == "" {
		return
	}
	body := x.field(callback, "body")
	if anchor == nil || anchor.StartPoint().Row != n.StartPoint().Row {
		anchor = n
	}
	qname := x.emit(def{kind: kindTest, name: name, node: n, anchor: anchor, body: body}, s)
	if qname != "" && x.typ(body) == "statement_block" {
		inner := s.member(qname, false)
		inner.inFunc = true
		x.visitChildren(body, inner)
	}
}

// jsStringLabel returns a string or template literal's content without quotes.
func (x *extractor) jsStringLabel(n *gotreesitter.Node) string {
	switch x.typ(n) {
	case "string", "template_string":
		text := x.name(n)
		if len(text) >= 2 {
			return text[1 : len(text)-1]
		}
	}
	return ""
}

// Python: functions, classes with nested members (Outer::Inner::method),
// test_* functions, module and class assignments (UPPER_CASE is const), and
// type aliases. Function bodies are not walked.
func (x *extractor) visitPython(n *gotreesitter.Node, s scope) {
	x.visitPythonAnchored(n, nil, s)
}

func (x *extractor) visitPythonAnchored(n, anchor *gotreesitter.Node, s scope) {
	switch x.typ(n) {
	case "module", "block":
		x.visitChildren(n, s)
	case "decorated_definition":
		if def := x.field(n, "definition"); def != nil && x.enter(s.child()) {
			x.visitPythonAnchored(def, n, s.child())
		}
	case "function_definition":
		name := x.name(x.field(n, "name"))
		kind := kindFn
		if s.class {
			kind = kindMethod
		}
		if strings.HasPrefix(name, "test") {
			kind = kindTest
		}
		body := x.field(n, "body")
		x.emit(def{kind: kind, name: name, node: n, anchor: anchor, body: body, sigTo: x.pythonHeaderEnd(n, body), docLines: x.pythonDocstring(body)}, s)
		x.recoverBody(n, body, s)
	case "class_definition":
		body := x.field(n, "body")
		qname := x.emit(def{kind: kindType, name: x.name(x.field(n, "name")), node: n, anchor: anchor, body: body, sigTo: x.pythonHeaderEnd(n, body), docLines: x.pythonDocstring(body)}, s)
		if qname != "" && body != nil {
			x.visit(body, s.member(qname, true))
		}
	case "expression_statement":
		for _, c := range x.namedChildren(n, "assignment") {
			x.pythonAssignment(c, n, s)
		}
	case "assignment":
		x.pythonAssignment(n, nil, s)
	case "type_alias_statement":
		x.emit(def{kind: kindType, name: x.name(firstNamed(x.field(n, "left"))), node: n}, s)
	}
}

func (x *extractor) pythonAssignment(n, anchor *gotreesitter.Node, s scope) {
	left := x.field(n, "left")
	if x.typ(left) != "identifier" {
		return
	}
	name := x.name(left)
	kind := kindVar
	if isUpperSnake(name) {
		kind = kindConst
	}
	x.emit(def{kind: kind, name: name, node: n, anchor: anchor}, s)
}

// pythonHeaderEnd returns the byte of the ":" that ends a def or class
// header, so trailing comments stay out of the signature.
func (x *extractor) pythonHeaderEnd(n, body *gotreesitter.Node) uint32 {
	limit := n.EndByte()
	if body != nil {
		limit = body.StartByte()
	}
	return x.lastTokenBefore(n, ":", limit)
}

// pythonDocstring returns the line count of a body's leading string literal.
func (x *extractor) pythonDocstring(body *gotreesitter.Node) int {
	first := firstNamed(body)
	if x.typ(first) == "expression_statement" {
		first = firstNamed(first)
	}
	if x.typ(first) != "string" {
		return 0
	}
	return lineEnd(first) - int(first.StartPoint().Row)
}

func isUpperSnake(name string) bool {
	letter := false
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
			letter = true
		case r == '_' || (r >= '0' && r <= '9'):
		default:
			return false
		}
	}
	return letter
}

// namedChildren returns n's direct named children whose type is in types.
func (x *extractor) namedChildren(n *gotreesitter.Node, types ...string) []*gotreesitter.Node {
	if n == nil {
		return nil
	}
	var out []*gotreesitter.Node
	for i, count := 0, n.ChildCount(); i < count; i++ {
		c := n.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		t := x.typ(c)
		for _, want := range types {
			if t == want {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func (x *extractor) hasToken(n *gotreesitter.Node, tok string) bool {
	for i, count := 0, n.ChildCount(); i < count; i++ {
		if c := n.Child(i); c != nil && !c.IsNamed() && x.typ(c) == tok {
			return true
		}
	}
	return false
}

func firstNamed(n *gotreesitter.Node) *gotreesitter.Node {
	if n == nil {
		return nil
	}
	for i, count := 0, n.ChildCount(); i < count; i++ {
		if c := n.Child(i); c != nil && c.IsNamed() {
			return c
		}
	}
	return nil
}
