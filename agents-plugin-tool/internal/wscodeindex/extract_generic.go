package wscodeindex

import (
	"strings"

	"github.com/odvcencio/gotreesitter"
)

// genericSuffixes mark node types that define something in most Tree-sitter
// grammars; the remaining stem words pick the kind.
var genericSuffixes = [...]string{"_definition", "_declaration", "_item", "_def", "_specifier"}

// genericExact are suffix-less definition node types (Ruby and similar).
var genericExact = map[string]string{
	"method": kindMethod, "singleton_method": kindMethod, "class": kindType, "module": kindType,
}

var (
	genericSkipWords = map[string]bool{
		"parameter": true, "parameters": true, "argument": true, "call": true, "import": true,
		"include": true, "use": true, "using": true, "field": true, "attribute": true,
		"label": true, "lambda": true, "anonymous": true, "variable": true, "property": true,
		"let": true, "extern": true, "forward": true, "friend": true,
	}
	// genericContainerWords mark types whose members are not methods.
	genericContainerWords = map[string]bool{"module": true, "namespace": true, "mod": true, "package": true}
	genericMethodWords    = map[string]bool{"method": true, "constructor": true, "destructor": true, "operator": true}
	genericFnWords        = map[string]bool{"function": true, "func": true, "fn": true, "fun": true, "procedure": true, "subroutine": true}
	genericTypeWords      = map[string]bool{
		"class": true, "struct": true, "interface": true, "enum": true, "trait": true, "union": true,
		"protocol": true, "record": true, "object": true, "type": true, "typedef": true, "module": true,
		"namespace": true, "mod": true, "extension": true, "actor": true, "newtype": true, "alias": true,
	}
	genericConstWords = map[string]bool{"const": true, "constant": true, "static": true}
	// genericTestAttrs name test annotations and attributes (#[test],
	// @Test, [Fact], ...).
	genericTestAttrs = map[string]bool{
		"test": true, "Test": true, "Fact": true, "Theory": true, "TestMethod": true,
		"ParameterizedTest": true, "TestCase": true,
	}
)

// genericImpl marks a Rust-style impl block: it qualifies members without
// defining a symbol itself.
const genericImpl = "impl"

// genericKind classifies a node type, or returns "" for non-definitions.
func genericKind(typ string) string {
	if kind, ok := genericExact[typ]; ok {
		return kind
	}
	stem := ""
	for _, suffix := range genericSuffixes {
		if s, ok := strings.CutSuffix(typ, suffix); ok {
			stem = s
			break
		}
	}
	if stem == "" {
		return ""
	}
	if stem == "preproc" || stem == "preproc_function" {
		return kindMacro
	}
	words := strings.Split(stem, "_")
	for _, w := range words {
		if genericSkipWords[w] {
			return ""
		}
	}
	for _, w := range words {
		if w == "macro" {
			return kindMacro
		}
	}
	for _, w := range words {
		if genericMethodWords[w] {
			return kindMethod
		}
	}
	for _, w := range words {
		if genericFnWords[w] {
			return kindFn
		}
	}
	for _, w := range words {
		if w == genericImpl {
			return genericImpl
		}
		if genericTypeWords[w] {
			return kindType
		}
	}
	for _, w := range words {
		if genericConstWords[w] {
			return kindConst
		}
	}
	return ""
}

// visitGeneric extracts definitions from any Core98 grammar by node-type
// shape: functions and methods (Owner::name inside types), types, consts, and
// macros. Function bodies are not walked.
func (x *extractor) visitGeneric(n *gotreesitter.Node, s scope) {
	typ := x.typ(n)
	kind := genericKind(typ)
	if kind == "" {
		x.visitChildren(n, s)
		return
	}
	body := x.genericBody(n)
	if kind == genericImpl {
		owner := x.genericImplOwner(n)
		if body != nil && owner != "" {
			x.visitChildren(body, s.member(qualify(s.owner, owner), true))
		}
		return
	}
	if strings.HasSuffix(typ, "_specifier") && body == nil {
		return // a type reference such as "struct point p", not a definition
	}
	name := x.genericName(n)
	switch kind {
	case kindFn, kindMethod:
		if s.class {
			kind = kindMethod
		} else if kind == kindMethod && s.owner == "" {
			kind = kindFn
		}
		if kind == kindFn && strings.Contains(name, "::") {
			kind = kindMethod // out-of-class C++ member definition
		}
		if x.genericIsTest(n, name) {
			kind = kindTest
		}
		x.emit(def{kind: kind, name: name, node: n, body: body, decl: body == nil}, s)
		x.recoverBody(n, body, s)
	case kindType:
		d := def{kind: kind, name: name, node: n, body: body}
		if x.lang == "rust" && typ == "struct_item" && x.typ(body) == "field_declaration_list" {
			d.fields = x.rustStructFields(body)
		}
		qname := x.emit(d, s)
		if body != nil {
			owner := qname
			if owner == "" {
				owner = s.owner
			}
			x.visitChildren(body, s.member(owner, !isContainerType(typ)))
		}
	default:
		x.emit(def{kind: kind, name: name, node: n, sigTo: x.genericValueEnd(n, kind)}, s)
	}
}

// rustStructFields previews named struct fields as "name: Type", without
// attributes or visibility.
func (x *extractor) rustStructFields(list *gotreesitter.Node) string {
	var items []string
	for _, f := range x.namedChildren(list, "field_declaration") {
		name, typ := x.name(x.field(f, "name")), x.field(f, "type")
		if name != "" && typ != nil {
			items = append(items, name+": "+x.fieldText(typ, nil))
		}
	}
	return formatFieldsPreview(items)
}

// genericName finds a definition's name through its name field or a chain of
// declarator fields (C-family function and typedef declarators).
func (x *extractor) genericName(n *gotreesitter.Node) string {
	if name := x.field(n, "name"); name != nil {
		if x.typ(name) == "qualified_identifier" || x.typ(name) == "scoped_identifier" {
			return x.name(name)
		}
		if leaf := x.nameLeaf(name); leaf != nil {
			return x.name(leaf)
		}
	}
	d := n
	for i := 0; i < 8; i++ {
		next := x.field(d, "declarator")
		if next == nil {
			break
		}
		d = next
	}
	if d != n && isNameNode(x.typ(d)) {
		return x.name(d)
	}
	return ""
}

// nameLeaf returns n when it is name-like, or its first name-like named child
// (a few grammars wrap the identifier).
func (x *extractor) nameLeaf(n *gotreesitter.Node) *gotreesitter.Node {
	if isNameNode(x.typ(n)) || n.NamedChildCount() == 0 {
		return n
	}
	for i, count := 0, n.ChildCount(); i < count; i++ {
		if c := n.Child(i); c != nil && c.IsNamed() && isNameNode(x.typ(c)) {
			return c
		}
	}
	return n
}

// genericBody returns the body field or a body-like trailing child.
func (x *extractor) genericBody(n *gotreesitter.Node) *gotreesitter.Node {
	if body := x.field(n, "body"); body != nil {
		return body
	}
	for i := n.ChildCount() - 1; i >= 0; i-- {
		c := n.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		t := x.typ(c)
		if strings.Contains(t, "body") || strings.HasSuffix(t, "block") || strings.HasSuffix(t, "declaration_list") || t == "compound_statement" {
			return c
		}
	}
	return nil
}

// genericImplOwner returns the implemented type's base name.
func (x *extractor) genericImplOwner(n *gotreesitter.Node) string {
	t := x.field(n, "type")
	if t == nil {
		return ""
	}
	if x.typ(t) == "generic_type" {
		if inner := x.field(t, "type"); inner != nil {
			t = inner
		}
	}
	return x.name(t)
}

// genericValueEnd elides long macro and constant values to their first line.
func (x *extractor) genericValueEnd(n *gotreesitter.Node, kind string) uint32 {
	if kind == kindMacro {
		if v := x.field(n, "value"); v != nil {
			return x.lineStopByte(v.StartByte(), n.EndByte())
		}
	}
	return x.lineStopByte(n.StartByte(), n.EndByte())
}

// genericIsTest reports a test annotation or attribute on n: leading
// modifier/annotation children, or attribute siblings directly above it.
func (x *extractor) genericIsTest(n *gotreesitter.Node, name string) bool {
	if name == "" {
		return false
	}
	nameStart := n.EndByte()
	if f := x.field(n, "name"); f != nil {
		nameStart = f.StartByte()
	}
	for i, count := 0, n.ChildCount(); i < count; i++ {
		c := n.Child(i)
		if c == nil || c.StartByte() >= nameStart {
			break
		}
		if c.IsNamed() && isAttributeType(x.typ(c)) && x.hasTestAttr(c) {
			return true
		}
	}
	p := n.PrevSibling()
	for i := 0; p != nil && i < 8; i++ {
		t := x.typ(p)
		if strings.Contains(t, "comment") {
			p = p.PrevSibling()
			continue
		}
		if !isAttributeType(t) {
			break
		}
		if x.hasTestAttr(p) {
			return true
		}
		p = p.PrevSibling()
	}
	return false
}

func isContainerType(typ string) bool {
	if typ == "module" {
		return true
	}
	for _, w := range strings.Split(typ, "_") {
		if genericContainerWords[w] {
			return true
		}
	}
	return false
}

func isAttributeType(t string) bool {
	return strings.Contains(t, "attribute") || strings.Contains(t, "annotation") || strings.Contains(t, "modifier") || strings.Contains(t, "decorator")
}

// hasTestAttr scans a short attribute's identifier words for a test marker.
func (x *extractor) hasTestAttr(n *gotreesitter.Node) bool {
	start, end := int(n.StartByte()), int(n.EndByte())
	if end > len(x.src) || end-start > 256 || end <= start {
		return false
	}
	words := strings.FieldsFunc(string(x.src[start:end]), func(r rune) bool {
		return !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	})
	for _, w := range words {
		if genericTestAttrs[w] {
			return true
		}
	}
	return false
}
