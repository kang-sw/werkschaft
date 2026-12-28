package wscodeindex

import (
	"bytes"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"
)

// C and C++ parse budgets. Both stay strictly below the shared
// extractParseMemoryBytes and extractParseTimeoutMicros: a C/C++ file with
// ERRORs may be parsed twice (the macro-masked retry), so its backstop is
// shorter and the retry gets half the memory.
const (
	cppParseTimeoutMicros       = 30_000_000
	cppMaskedParseMemoryBytes   = 128 << 20
	cppMaskedParseTimeoutMicros = 15_000_000
)

const (
	// cppMaxDeclaratorDepth bounds declarator peeling.
	cppMaxDeclaratorDepth = 16
	// cppGuardPermille is the share of the file's content a root-level
	// conditional ERROR must wrap to count as a header guard.
	cppGuardPermille = 900
	// cppMaxMaskParenBytes bounds a masked __declspec(...) argument list.
	cppMaxMaskParenBytes = 256
	// cppGapMaxSteps bounds the tokens between a gap candidate's name and
	// its "{" or ";".
	cppGapMaxSteps = 24
	// cppMaxRecoveryDepth and cppMaxRecoveryNodes bound the search of a
	// declaration's ERROR nodes for a stray "}". Past either, the row is kept.
	cppMaxRecoveryDepth = 8
	cppMaxRecoveryNodes = 256
)

// Meta flags the C/C++ extractor sets.
const (
	cppMetaMacroMasked = "macro_masked"
	cppMetaGuarded     = "guarded"
	cppMetaTemplate    = "template"
)

func isCFamily(lang string) bool { return lang == "c" || lang == "cpp" }

type byteRange struct{ start, end uint32 }

// visitCpp extracts C and C++ definitions: functions and methods (with
// prototypes marked decl), types, namespaces, typedefs, aliases, and
// macros. Function bodies are not walked; class data members and variables
// are not definitions here.
func (x *extractor) visitCpp(n *gotreesitter.Node, s scope) {
	switch x.typ(n) {
	case "function_definition":
		x.cppFunctionDef(n, nil, s)
	case "declaration", "field_declaration":
		x.cppDeclaration(n, nil, s)
	case "template_declaration":
		x.cppTemplate(n, n, s)
	case "namespace_definition":
		x.cppNamespace(n, s)
	case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
		x.cppTypeSpec(n, nil, s)
	case "type_definition":
		x.cppTypedef(n, s)
	case "alias_declaration":
		x.cppAlias(n, nil, s)
	case "preproc_def", "preproc_function_def":
		x.cppEmit(def{kind: kindMacro, name: x.name(x.field(n, "name")), node: n, sigTo: x.genericValueEnd(n, kindMacro)}, nil, s)
	case "friend_declaration", "lambda_expression", "using_declaration", "static_assert_declaration",
		"concept_definition", "template_instantiation", "compound_statement", "comment":
		// Not definitions here, and nothing inside them is either. A
		// misparsed macro-decorated class body is walked by cppFunctionDef.
	default:
		x.visitChildren(n, s)
	}
}

// cppEmit applies the template anchor and the C/C++ meta flags, then emits d.
func (x *extractor) cppEmit(d def, tmpl *gotreesitter.Node, s scope) string {
	if tmpl != nil {
		d.anchor, d.sigFrom = tmpl, tmpl
		d.tags = append(d.tags, cppMetaTemplate)
	}
	if s.guarded {
		d.tags = append(d.tags, cppMetaGuarded)
	}
	if len(x.masks) > 0 && d.node != nil {
		start := d.node.StartByte()
		if d.anchor != nil {
			start = d.anchor.StartByte()
		}
		end := d.node.EndByte()
		if d.body != nil {
			end = d.body.StartByte()
		}
		lead := x.maskedLead(start)
		if lead < start && d.prefix == "" {
			// The masked export macro the node starts after belongs to the
			// declaration's signature.
			d.prefix = x.sig("", lead, start) + " "
		}
		if lead < start || x.maskedWithin(start, end) {
			d.tags = append(d.tags, cppMetaMacroMasked)
		}
	}
	return x.emit(d, s)
}

// maskedLead returns the start of the masked ranges that run up to start,
// separated from it and each other only by spaces and tabs, or start when
// none does.
func (x *extractor) maskedLead(start uint32) uint32 {
	cur := start
	i := sort.Search(len(x.masks), func(i int) bool { return x.masks[i].end > cur })
	for i--; i >= 0; i-- {
		m := x.masks[i]
		for j := m.end; j < cur; j++ {
			if c := x.src[j]; c != ' ' && c != '\t' {
				return cur
			}
		}
		cur = m.start
	}
	return cur
}

// cppFunctionDef emits a function definition. A definition whose declarator
// holds no function is either a misparsed macro-decorated class
// ("class API Name { ... }" read as a function returning "class API") or
// malformed; both become candidates.
func (x *extractor) cppFunctionDef(n, tmpl *gotreesitter.Node, s scope) {
	decl := x.field(n, "declarator")
	body := x.field(n, "body")
	name := x.cppFunctionName(decl)
	if name == "" {
		name = x.cppDeclName(decl)
		if name == "" {
			return
		}
		cand := s
		cand.err = true
		if t := x.field(n, "type"); t != nil && isCppClassSpec(x.typ(t)) && x.field(t, "body") == nil && body != nil {
			qname := x.cppEmit(def{kind: kindType, name: name, node: n, body: body}, tmpl, cand)
			x.visitChildren(body, cand.member(qname, true))
			return
		}
		x.cppEmit(def{kind: x.cppFuncKind(name, s), name: name, node: n, body: body, endLine: x.cppClampedEnd(n, tmpl)}, tmpl, cand)
		return
	}
	x.cppEmit(def{kind: x.cppFuncKind(name, s), name: name, node: n, body: body, endLine: x.cppClampedEnd(n, tmpl)}, tmpl, s)
	x.recoverBody(n, body, s)
}

func (x *extractor) cppFuncKind(name string, s scope) string {
	if s.class || strings.Contains(name, "::") {
		return kindMethod
	}
	return kindFn
}

// cppDeclaration emits the function and method prototypes of a declaration
// or field declaration, and the type it defines inline ("struct S {...} s;").
// Data members, variables, function-pointer variables, and macro calls in a
// class body are skipped.
func (x *extractor) cppDeclaration(n, tmpl *gotreesitter.Node, s scope) {
	if t := x.field(n, "type"); t != nil && isCppTypeSpec(x.typ(t)) {
		x.cppTypeSpec(t, nil, s)
	}
	// The stray-brace search covers the whole declaration, so it runs at most
	// once however many declarators there are.
	var scanned, stray bool
	for i, count := 0, n.ChildCount(); i < count && !x.truncated; i++ {
		if n.FieldNameForChild(i, x.language) != "declarator" {
			continue
		}
		name := x.cppFunctionName(n.Child(i))
		if name == "" || x.cppIsMacroCall(n, n.Child(i), name, s) {
			continue
		}
		if x.cppMayBeRecoveryMacro(n, n.Child(i), name, s) {
			if !scanned {
				scanned, stray = true, x.cppHasStrayBrace(n)
			}
			if stray {
				continue
			}
		}
		x.cppEmit(def{kind: x.cppFuncKind(name, s), name: name, node: n, decl: true}, tmpl, s)
	}
}

// cppIsMacroCall reports a class-body declarator that can only be a macro
// call, such as "DECLARE_MESSAGE_MAP();": without a type, C++ allows only a
// constructor, a destructor, or a conversion operator there. A class whose
// header holds an error is left alone, since its name, and so its
// constructors, may be misread. STDMETHOD(name)(...) is no plain name.
// Outside a class body the shape may be a C prototype returning an implicit
// int, so it is kept there, though the grammar reads most file-scope macros
// such as IMPLEMENT_DYNAMIC(...) as expressions.
func (x *extractor) cppIsMacroCall(n, declarator *gotreesitter.Node, name string, s scope) bool {
	if x.lang != "cpp" || !s.class || !s.cleanClass || x.field(n, "type") != nil ||
		x.typ(declarator) != "function_declarator" {
		return false
	}
	switch x.typ(x.field(declarator, "declarator")) {
	case "identifier", "field_identifier":
		return name != leafName(s.owner)
	}
	return false
}

// cppMayBeRecoveryMacro reports a declarator that is a macro call if its
// declaration holds a stray "}" (cppHasStrayBrace), as when a semicolon-less
// macro before an access specifier and another before the end of a class make
// the first one swallow the class's "}". The class is then an ERROR node, so
// neither s.class nor s.cleanClass can be required and the owner is empty. A
// real constructor ends at its own ";" and holds no such brace.
//
// Body-bearing macros such as DECLARE_INTERFACE_(IFoo, IUnknown) { ... } are
// function_definitions and stay as rows on purpose: their signature is often
// the only trace of the declared name, and TEST(...) blocks and constructors
// with a lost owner have the same shape.
func (x *extractor) cppMayBeRecoveryMacro(n, declarator *gotreesitter.Node, name string, s scope) bool {
	return x.lang == "cpp" && x.field(n, "type") == nil && x.typ(declarator) == "function_declarator" &&
		x.typ(x.field(declarator, "declarator")) == "identifier" && name != leafName(s.owner)
}

// cppHasStrayBrace reports a "}" that closes no "{" among a declaration's own
// tokens and those of its ERROR nodes, read in source order. Every other child,
// bodies included, pairs its own braces and is not entered. The search stops
// without a report past cppMaxRecoveryDepth nested ERRORs or
// cppMaxRecoveryNodes children.
func (x *extractor) cppHasStrayBrace(decl *gotreesitter.Node) bool {
	if !decl.HasError() {
		return false
	}
	open, budget := 0, cppMaxRecoveryNodes
	// scan returns done once the answer is known: a stray brace or a bound.
	var scan func(p *gotreesitter.Node, depth int) (stray, done bool)
	scan = func(p *gotreesitter.Node, depth int) (bool, bool) {
		for i, count := 0, p.ChildCount(); i < count; i++ {
			if budget == 0 {
				return false, true
			}
			budget--
			c := p.Child(i)
			if c == nil || c.IsMissing() {
				continue
			}
			if c.IsError() {
				if depth == cppMaxRecoveryDepth {
					return false, true
				}
				if stray, done := scan(c, depth+1); done {
					return stray, true
				}
				continue
			}
			switch x.typ(c) {
			case "{":
				open++
			case "}":
				if open == 0 {
					return true, true
				}
				open--
			}
		}
		return false, false
	}
	stray, _ := scan(decl, 0)
	return stray
}

// cppTemplate emits the templated definition anchored on the outermost
// template declaration, whose parameters lead the signature.
func (x *extractor) cppTemplate(n, anchor *gotreesitter.Node, s scope) {
	var inner *gotreesitter.Node
	for i := n.ChildCount() - 1; i >= 0; i-- {
		c := n.Child(i)
		if c != nil && c.IsNamed() && !strings.Contains(x.typ(c), "comment") && n.FieldNameForChild(i, x.language) != "parameters" {
			inner = c
			break
		}
	}
	if inner == nil || !x.enter(s) {
		return
	}
	s = s.child()
	switch x.typ(inner) {
	case "function_definition":
		x.cppFunctionDef(inner, anchor, s)
	case "declaration", "field_declaration":
		x.cppDeclaration(inner, anchor, s)
	case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
		x.cppTypeSpec(inner, anchor, s)
	case "template_declaration":
		x.cppTemplate(inner, anchor, s)
	case "alias_declaration":
		x.cppAlias(inner, anchor, s)
	default:
		if inner.IsError() {
			x.visit(inner, s)
		}
	}
}

// cppTypeSpec emits a class, struct, union, or enum with a body and walks its
// members. Forward declarations and type references have no body.
func (x *extractor) cppTypeSpec(n, tmpl *gotreesitter.Node, s scope) string {
	body := x.field(n, "body")
	if body == nil {
		return ""
	}
	typ := x.typ(n)
	name := x.cppTerminalName(x.field(n, "name"))
	if name == "" {
		// An anonymous type: its members belong to the enclosing scope.
		if typ != "enum_specifier" {
			x.visitChildren(body, s)
		}
		return ""
	}
	qname := x.cppEmit(def{kind: kindType, name: name, node: n, body: body, lenient: true}, tmpl, s)
	if typ != "enum_specifier" && qname != "" {
		members := s.member(qname, true)
		members.cleanClass = !x.headerHasError(n, n, body)
		x.visitChildren(body, members)
	}
	return qname
}

// cppNamespace emits a named namespace ("a::b" for a C++17 nested one) and
// walks its body under the qualified owner. Anonymous namespaces are
// transparent.
func (x *extractor) cppNamespace(n *gotreesitter.Node, s scope) {
	body := x.field(n, "body")
	name := ""
	if nameNode := x.field(n, "name"); nameNode != nil {
		name = strings.Join(strings.Fields(x.name(nameNode)), "")
	}
	if name == "" {
		if body != nil {
			x.visitChildren(body, s)
		}
		return
	}
	qname := x.cppEmit(def{kind: kindType, name: name, node: n, body: body, lenient: true}, nil, s)
	if body != nil && qname != "" {
		x.visitChildren(body, s.member(qname, false))
	}
}

// cppTypedef emits the inline type of a typedef and one type per declarator
// ("typedef struct _X {...} X, *PX;"). An inline body is elided from each
// declarator's signature.
func (x *extractor) cppTypedef(n *gotreesitter.Node, s scope) {
	var body *gotreesitter.Node
	if t := x.field(n, "type"); t != nil && isCppTypeSpec(x.typ(t)) {
		x.cppTypeSpec(t, nil, s)
		body = x.field(t, "body")
	}
	for i, count := 0, n.ChildCount(); i < count && !x.truncated; i++ {
		if n.FieldNameForChild(i, x.language) != "declarator" {
			continue
		}
		c := n.Child(i)
		d := def{kind: kindType, name: x.cppDeclName(c), node: n}
		if body != nil && c != nil {
			d.prefix = x.sig("", n.StartByte(), body.StartByte()) + " {…} "
			d.sigFrom, d.sigTo = c, n.EndByte()
		}
		x.cppEmit(d, nil, s)
	}
}

// cppAlias emits "using Name = ...;".
func (x *extractor) cppAlias(n, tmpl *gotreesitter.Node, s scope) {
	x.cppEmit(def{kind: kindType, name: x.cppTerminalName(x.field(n, "name")), node: n}, tmpl, s)
}

// cppFunctionName returns the name of the function a declarator declares, or
// "" when it declares none. It peels pointer, reference, attribute, and
// parenthesis wrappers to the outermost function_declarator whose own
// declarator is a plain (possibly parenthesized) name, so "void (*fp)(int)"
// (a function-pointer variable) is no function while
// "void (*signal(int))(int)" (a function returning one) is. STDMETHOD(name)
// style macros take the last macro argument.
func (x *extractor) cppFunctionName(d *gotreesitter.Node) string {
	for depth := 0; d != nil && depth <= cppMaxDeclaratorDepth; depth++ {
		switch x.typ(d) {
		case "operator_cast":
			// A conversion operator carries its own parameter list.
			return x.cppTerminalName(d)
		case "qualified_identifier":
			if x.cppIsOperatorCast(d) {
				return x.cppTerminalName(d)
			}
			return ""
		case "function_declarator":
			inner := x.field(d, "declarator")
			if name := x.cppTerminalName(inner); name != "" {
				return name
			}
			switch x.typ(inner) {
			case "function_declarator":
				return x.cppMacroWrappedName(inner)
			case "parenthesized_declarator":
				// "T (name)(...)" declares name; "T (*name)(...)" is a
				// pointer unless a function declarator follows inside.
				for x.typ(inner) == "parenthesized_declarator" && depth < cppMaxDeclaratorDepth {
					inner = x.cppInner(inner)
					depth++
				}
				if name := x.cppTerminalName(inner); name != "" {
					return name
				}
				d = inner
			default:
				return ""
			}
		case "pointer_declarator", "reference_declarator", "attributed_declarator", "parenthesized_declarator":
			d = x.cppInner(d)
		default:
			return ""
		}
	}
	return ""
}

// cppIsOperatorCast reports a qualified conversion operator (A::operator T).
func (x *extractor) cppIsOperatorCast(n *gotreesitter.Node) bool {
	for depth := 0; n != nil && depth <= cppMaxDeclaratorDepth; depth++ {
		switch x.typ(n) {
		case "operator_cast":
			return true
		case "qualified_identifier":
			n = x.field(n, "name")
		default:
			return false
		}
	}
	return false
}

// cppMacroWrappedName returns the name inside "MACRO(..., name)" when a
// function declarator's callee is itself a macro call, as in
// STDMETHOD(QueryInterface)(...) and STDMETHOD_(ULONG, AddRef)().
func (x *extractor) cppMacroWrappedName(fd *gotreesitter.Node) string {
	callee := x.field(fd, "declarator")
	params := x.field(fd, "parameters")
	if callee == nil || params == nil || x.typ(callee) != "identifier" {
		return ""
	}
	for i := params.ChildCount() - 1; i >= 0; i-- {
		c := params.Child(i)
		if c == nil || !c.IsNamed() || strings.Contains(x.typ(c), "comment") {
			continue
		}
		if name := x.name(c); isCIdentifier(name) {
			return name
		}
		return ""
	}
	return ""
}

// cppDeclName returns the name a declarator declares, peeling every wrapper
// including function declarators (a typedef'd function pointer).
func (x *extractor) cppDeclName(d *gotreesitter.Node) string {
	for depth := 0; d != nil && depth <= cppMaxDeclaratorDepth; depth++ {
		if name := x.cppTerminalName(d); name != "" {
			return name
		}
		switch x.typ(d) {
		case "pointer_declarator", "reference_declarator", "attributed_declarator", "parenthesized_declarator",
			"array_declarator", "init_declarator", "function_declarator":
			d = x.cppInner(d)
		default:
			return ""
		}
	}
	return ""
}

// cppInner returns a wrapper declarator's inner declarator: its declarator
// field, else its last named declarator-like child (reference and
// parenthesized declarators have no field).
func (x *extractor) cppInner(d *gotreesitter.Node) *gotreesitter.Node {
	if inner := x.field(d, "declarator"); inner != nil {
		return inner
	}
	for i := d.ChildCount() - 1; i >= 0; i-- {
		c := d.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		if t := x.typ(c); strings.HasSuffix(t, "declarator") || cppTerminalTypes[t] {
			return c
		}
	}
	return nil
}

var cppTerminalTypes = map[string]bool{
	"identifier": true, "field_identifier": true, "type_identifier": true, "qualified_identifier": true,
	"destructor_name": true, "operator_name": true, "operator_cast": true, "template_function": true,
	"template_type": true,
}

// cppTerminalName returns a terminal declarator's name with template
// arguments dropped and whitespace collapsed, or "".
func (x *extractor) cppTerminalName(n *gotreesitter.Node) string {
	if n == nil || !cppTerminalTypes[x.typ(n)] {
		return ""
	}
	return x.cppQualName(n, 0)
}

func (x *extractor) cppQualName(n *gotreesitter.Node, depth int) string {
	if n == nil || depth > cppMaxDeclaratorDepth {
		return ""
	}
	switch x.typ(n) {
	case "qualified_identifier":
		name := x.cppQualName(x.field(n, "name"), depth+1)
		if name == "" {
			return ""
		}
		if scope := x.cppQualName(x.field(n, "scope"), depth+1); scope != "" {
			return scope + "::" + name
		}
		return name
	case "template_function", "template_type", "template_method":
		return x.cppQualName(x.field(n, "name"), depth+1)
	case "operator_cast":
		t := x.field(n, "type")
		if t == nil {
			return ""
		}
		return "operator " + strings.Join(strings.Fields(x.name(t)), " ")
	case "operator_name", "destructor_name":
		return strings.Join(strings.Fields(x.name(n)), " ")
	default:
		return x.name(n)
	}
}

func isCppClassSpec(typ string) bool {
	return typ == "class_specifier" || typ == "struct_specifier" || typ == "union_specifier"
}

func isCppTypeSpec(typ string) bool { return isCppClassSpec(typ) || typ == "enum_specifier" }

func isCIdentifier(s string) bool {
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentByte(s[i]) {
			return false
		}
	}
	return true
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// headerHasError reports an error in a container's header: any child of node
// (or of a wrapping anchor) before the body, or a missing closing "}".
func (x *extractor) headerHasError(anchor, node, body *gotreesitter.Node) bool {
	bad := func(p *gotreesitter.Node, limit uint32) bool {
		for i, count := 0, p.ChildCount(); i < count; i++ {
			c := p.Child(i)
			if c == nil || c.StartByte() >= limit {
				break
			}
			if c.IsError() || c.IsMissing() || c.HasError() {
				return true
			}
		}
		return false
	}
	if bad(node, body.StartByte()) || anchor != node && bad(anchor, node.StartByte()) {
		return true
	}
	last := body.Child(body.ChildCount() - 1)
	return last == nil || last.IsMissing() || x.typ(last) != "}"
}

// cppVisitError visits a C/C++ parse gap. A root-level ERROR that opens with
// a preprocessor conditional and wraps more than 90% of the file is a broken
// header guard: its clean children stay confirmed (meta guarded). Every other
// gap demotes what it holds. Both scan their tokens for candidates.
func (x *extractor) cppVisitError(n *gotreesitter.Node, s scope) {
	mark := len(x.out)
	if s.depth <= 1 && !s.err && s.owner == "" && x.cppIsGuard(n) {
		s.guarded = true
		x.visitChildren(n, s)
	} else {
		s.err = true
		x.visitChildren(n, s)
	}
	s.err = true
	x.cppGapCandidates(n, s, mark)
}

func (x *extractor) cppIsGuard(n *gotreesitter.Node) bool {
	leaf := n
	for i := 0; i < 8 && leaf != nil && leaf.ChildCount() > 0; i++ {
		leaf = leaf.Child(0)
	}
	switch x.typ(leaf) {
	case "#ifndef", "#ifdef", "#if":
	default:
		return false
	}
	if x.content == nil {
		lo, hi := cppContentSpan(x.src)
		x.content = &byteRange{lo, hi}
	}
	lo, hi := x.content.start, x.content.end
	if hi <= lo {
		return false
	}
	start, end := max(n.StartByte(), lo), min(n.EndByte(), hi)
	return end > start && uint64(end-start)*1000 > uint64(hi-lo)*cppGuardPermille
}

// cppContentSpan returns the byte span of src without leading and trailing
// whitespace and comments, which a header guard need not wrap.
func cppContentSpan(src []byte) (uint32, uint32) {
	lo, hi := 0, len(src)
	for lo < hi {
		switch {
		case isSpaceByte(src[lo]):
			lo++
		case bytes.HasPrefix(src[lo:hi], []byte("//")):
			for lo < hi && src[lo] != '\n' {
				lo++
			}
		case bytes.HasPrefix(src[lo:hi], []byte("/*")):
			end := bytes.Index(src[lo+2:hi], []byte("*/"))
			if end < 0 {
				return uint32(lo), uint32(lo)
			}
			lo += 2 + end + 2
		default:
			goto tail
		}
	}
tail:
	for hi > lo {
		switch {
		case isSpaceByte(src[hi-1]):
			hi--
		case bytes.HasSuffix(src[lo:hi], []byte("*/")):
			open := bytes.LastIndex(src[lo:hi-2], []byte("/*"))
			if open < 0 {
				return uint32(lo), uint32(hi)
			}
			hi = lo + open
		default:
			// A trailing line comment, as in "#endif // GUARD".
			line := bytes.LastIndexByte(src[lo:hi], '\n') + 1 + lo
			if c := bytes.Index(src[line:hi], []byte("//")); c >= 0 && line+c > lo {
				if c == 0 || len(bytes.TrimSpace(src[line:line+c])) == 0 {
					hi = line
				} else {
					hi = line + c
				}
				continue
			}
			return uint32(lo), uint32(hi)
		}
	}
	return uint32(lo), uint32(hi)
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func (x *extractor) maskedWithin(lo, hi uint32) bool {
	i := sort.Search(len(x.masks), func(i int) bool { return x.masks[i].end > lo })
	return i < len(x.masks) && x.masks[i].start < hi
}

// cppMaskedRetry reparses a C/C++ source whose first parse has errors after
// blanking export and calling-convention macros (cppMask), and returns the
// retry's tree only when it has strictly fewer error nodes. Masking is
// length preserving, so x.src still names the retry tree's spans.
func (x *extractor) cppMaskedRetry(root *gotreesitter.Node) (*gotreesitter.Tree, bool) {
	masked, ranges := cppMask(x.src)
	if len(ranges) == 0 {
		return nil, false
	}
	before, ok := countErrorNodes(root, maxExtractNodes)
	if !ok || before == 0 {
		return nil, false
	}
	memory, timeout := extractParseBudget(x.lang, true)
	tree, err := parseWithBudget(x.language, masked, memory, timeout)
	if err != nil || tree == nil {
		return nil, false
	}
	accepted := false
	defer func() {
		if !accepted {
			tree.Release()
		}
	}()
	if tree.ParseStoppedEarly() {
		return nil, false
	}
	retry := tree.RootNode()
	if retry == nil {
		return nil, false
	}
	after, ok := countErrorNodes(retry, before)
	if !ok || after >= before {
		return nil, false
	}
	accepted = true
	x.masks = ranges
	return tree, true
}

// countErrorNodes counts ERROR and MISSING nodes under n, stopping once the
// count reaches limit. ok is false when the walk exceeds the node budget.
func countErrorNodes(n *gotreesitter.Node, limit int) (count int, ok bool) {
	stack := []*gotreesitter.Node{n}
	for visited := 0; len(stack) > 0; visited++ {
		if visited > maxExtractNodes {
			return count, false
		}
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.IsError() || cur.IsMissing() {
			if count++; count >= limit {
				return count, true
			}
		}
		if !cur.HasError() && !cur.IsError() {
			continue
		}
		for i := cur.ChildCount() - 1; i >= 0; i-- {
			if c := cur.Child(i); c != nil {
				stack = append(stack, c)
			}
		}
	}
	return count, true
}

// cppCallingConventions are blanked by cppMask.
var cppCallingConventions = map[string]bool{
	"__cdecl": true, "__stdcall": true, "__fastcall": true, "__thiscall": true, "__vectorcall": true,
	"__clrcall": true, "__pascal": true, "_cdecl": true, "_stdcall": true, "_fastcall": true,
	"WINAPI": true, "WINAPIV": true, "APIENTRY": true, "CALLBACK": true, "NTAPI": true,
	"STDMETHODCALLTYPE": true, "STDAPICALLTYPE": true, "CDECL": true, "PASCAL": true,
}

// cppMask returns a copy of src with __declspec(...) (balanced parentheses),
// calling conventions, and upper-case *_API, *_EXPORT, and *_DLL macros
// replaced by spaces (newlines kept), and the blanked ranges in order. It
// returns nil when nothing matched. Preprocessor lines, comments, and
// literals are left alone, so a macro's own #define survives. STDMETHOD is
// not masked: its argument is the method name.
func cppMask(src []byte) ([]byte, []byteRange) {
	var (
		out    []byte
		ranges []byteRange
	)
	lineStart := true
	for i, n := 0, len(src); i < n; {
		c := src[i]
		switch {
		case c == '\n':
			lineStart = true
			i++
		case isSpaceByte(c):
			i++
		case c == '#' && lineStart:
			i = skipDirective(src, i)
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				i = n
			} else {
				i += 2 + end + 2
			}
			lineStart = false
		case c == '"' || c == '\'':
			i = skipQuoted(src, i)
			lineStart = false
		case c >= '0' && c <= '9':
			for i < n && (isIdentByte(src[i]) || src[i] == '.' || src[i] == '\'') {
				i++
			}
			lineStart = false
		case isIdentByte(c):
			j := i
			for j < n && isIdentByte(src[j]) {
				j++
			}
			tok := string(src[i:j])
			end, mask := j, false
			switch {
			case tok == "__declspec":
				mask = true
				k := j
				for k < n && isSpaceByte(src[k]) {
					k++
				}
				if k < n && src[k] == '(' {
					if e, ok := balancedParen(src, k); ok {
						end = e
					}
				}
			case cppCallingConventions[tok] || isExportMacro(tok):
				mask = true
			}
			if mask {
				if out == nil {
					out = append([]byte(nil), src...)
				}
				for k := i; k < end; k++ {
					if out[k] != '\n' && out[k] != '\r' {
						out[k] = ' '
					}
				}
				ranges = append(ranges, byteRange{uint32(i), uint32(end)})
			}
			i = end
			lineStart = false
		default:
			i++
			lineStart = false
		}
	}
	if out == nil {
		return nil, nil
	}
	return out, ranges
}

// isExportMacro reports an upper-case export macro: FOO_API, FOO_EXPORT,
// FOO_DLL.
func isExportMacro(tok string) bool {
	suffix := ""
	for _, s := range [...]string{"_API", "_EXPORT", "_DLL"} {
		if strings.HasSuffix(tok, s) && len(tok) > len(s) {
			suffix = s
			break
		}
	}
	if suffix == "" || tok[0] >= '0' && tok[0] <= '9' {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if c := tok[i]; !(c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// skipDirective returns the end of the preprocessor line at i, following
// backslash continuations; the newline itself is not consumed.
func skipDirective(src []byte, i int) int {
	for i < len(src) {
		if src[i] == '\n' {
			if j := i - 1; j >= 0 && (src[j] == '\\' || src[j] == '\r' && j > 0 && src[j-1] == '\\') {
				i++
				continue
			}
			return i
		}
		i++
	}
	return i
}

// skipQuoted returns the index after the string or character literal at i,
// or the end of its line when unterminated.
func skipQuoted(src []byte, i int) int {
	q := src[i]
	for i++; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case q:
			return i + 1
		case '\n':
			return i
		}
	}
	return i
}

// balancedParen returns the index after the ")" matching the "(" at i,
// within cppMaxMaskParenBytes.
func balancedParen(src []byte, i int) (int, bool) {
	depth := 0
	for j := i; j < len(src) && j-i <= cppMaxMaskParenBytes; j++ {
		switch src[j] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return j + 1, true
			}
		}
	}
	return 0, false
}
