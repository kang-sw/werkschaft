package wscodeindex

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"
)

// usage_classify.go classifies each RE2 match of a candidate file by the
// smallest named AST node enclosing its first byte after leading spaces and
// tabs, or its final identifier for a dotted match (qualifiedFinal).
//
// usageTunedGrammars have hand-written node-type rules: go, typescript, tsx,
// javascript, and python. Every other Core98 code grammar (not in
// extractSkipGrammars) uses the generic node-type heuristics below.
//
// Group C zone: walking up from that node, the first ancestor whose type
// contains "comment" makes the match comment; a template substitution or
// interpolation (types containing "substitution", or "interpolation" but not
// "string") makes it code; a string literal (types containing "string", char
// and rune literals, heredocs; template_string included) makes it string.
// Otherwise it is code.
//
// Group B applies to identifier-like nodes, to import path strings, and to
// words inside a C preprocessor macro body. The canonical kind, by priority:
//   - possible_call: Tier 1 (meta syntactic-call) for the final callee of a
//     call: the call's function (Go, JS/TS call_expression; Python call;
//     generic call/invocation types via function, method, name, callee, or
//     constructor fields), through selector/member/attribute finals and
//     parentheses, and the constructor of new_expression. Tier 2 (meta
//     possible-call) for the indexed operand of an indexed callee
//     (handlers[k]()), a bare identifier or member final passed directly as
//     an argument (callback), a Rust macro name or a call-shaped identifier
//     inside a macro token tree, a call-shaped word in a C macro body, and a
//     syntactic call that touches ERROR or MISSING.
//   - import: inside an import construct (types containing "import",
//     use_declaration, using_directive, preproc_include; a JS export_statement
//     with a source), or the string argument of require(...) or import(...).
//   - type_ref: a type_identifier (or predefined/primitive/builtin type), or
//     an identifier in a type position (TS type annotations, type arguments,
//     generic types, extends and implements clauses; Python annotation type
//     nodes and class bases; generic type/return_type fields). A qualifier
//     (Go package of a qualified_type, object of a member) stays ref.
//   - ref: any other identifier.
//
// A definition-name site (the Group A name of a declaration: Go functions,
// methods, type specs, const/var specs, struct fields, interface methods,
// short variable declarations; JS/TS functions, classes, interfaces, type
// aliases, enums, namespaces, methods, fields, variable declarators; Python
// functions and classes; generic definition node types by their name field
// or C declarator chain) has no Group B row. Parameters are ref.
//
// Tier 2 marks a match whose node touches ERROR or MISSING: the node has an
// error (unless it is the root), the node or an ancestor is ERROR or
// MISSING, or an immediate sibling of the node or of its parent is. A parse
// that stopped early makes every row of the file Tier 2.

// usageTunedGrammars lists the grammars with hand-written rules.
var usageTunedGrammars = map[string]string{
	"go": "go", "typescript": "js", "tsx": "js", "javascript": "js", "python": "python",
}

// classify parses one candidate under its slot and fills its rows: each
// line's hits deduplicated on kind (the first match by column wins, among
// those whose name fits an exact-name pass), sorted by kind, the first
// u.retain of each tier kept and all of them counted.
func (u *usageRun) classify(it *usageItem) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("classify %s: panic: %v", it.lang, r)
		}
	}()
	parser := gotreesitter.NewParser(it.language)
	parser.SetMemoryBudgetBytes(extractParseMemoryBytes)
	parser.SetTimeoutMicros(extractParseTimeoutMicros)
	tree, err := parser.Parse(it.data)
	if err != nil {
		return fmt.Errorf("classify %s: parse: %w", it.lang, err)
	}
	if tree == nil {
		return fmt.Errorf("classify %s: parse returned no tree", it.lang)
	}
	defer tree.Release()
	root := tree.RootNode()
	if root == nil {
		return fmt.Errorf("classify %s: parse returned no root", it.lang)
	}
	c := &usageClassifier{
		family: usageTunedGrammars[it.lang], cfamily: isCFamily(it.lang), language: it.language, src: it.data,
		root: root, stopped: tree.ParseStoppedEarly(),
	}
	seen := map[string]bool{}
	var line []Row
	for i, ln := range it.lines {
		if i%64 == 0 && u.ctx.Err() != nil {
			return context.Cause(u.ctx)
		}
		text := it.data[ln.off:ln.end]
		clear(seen)
		line = line[:0]
		sig := ""
		for _, p := range u.passes {
			for _, loc := range p.re.FindAllIndex(text, -1) {
				if loc[0] == loc[1] {
					continue
				}
				h := c.classify(uint32(ln.off + qualifiedFinal(text, loc[0], loc[1])))
				if sig == "" {
					sig = clipTextLine(bytes.TrimSpace(text))
				}
				if p.b && u.want.wantB(h.kind) && (p.name == nil || p.name.MatchString(h.name)) && !seen[h.kind] {
					seen[h.kind] = true
					row := Row{Path: it.rel, Symbol: Symbol{Kind: h.kind, Name: h.name, QName: h.name, Sig: sig, Start: ln.no, End: ln.no, Tier: h.tierB}}
					if h.kind == KindPossibleCall {
						meta := MetaPossibleCall
						if h.tierB == tierConfirmed {
							meta = MetaSyntacticCall
						}
						row.Meta = map[string]any{meta: true}
					}
					line = append(line, row)
				}
				if p.c && u.want.wantC(h.zone) && !seen[h.zone] {
					seen[h.zone] = true
					line = append(line, Row{Path: it.rel, Symbol: Symbol{Kind: h.zone, Sig: sig, Start: ln.no, End: ln.no, Tier: h.tierC}})
				}
			}
		}
		sort.Slice(line, func(a, b int) bool { return line[a].Kind < line[b].Kind })
		for _, row := range line {
			t := row.Tier - 1
			it.counts[t]++
			if len(it.rows[t]) < u.retain {
				it.rows[t] = append(it.rows[t], row)
			}
		}
	}
	return nil
}

// qualifiedFinal returns where a match text[start:end] is classified: the
// start of the final identifier of the qualified chain (a.b.c, a::b, a->b)
// the match begins with when that final lies inside the match, so a dotted
// pattern such as proc\.Close classifies the member, not its receiver. A
// match starting at a separator (\.Close) classifies the identifier after
// it. Any other match, including a single identifier, keeps its start. Leading
// spaces and tabs of the match are skipped first, so ^\s+Foo\( classifies Foo
// rather than the enclosing block; a blank match keeps its start.
func qualifiedFinal(text []byte, start, end int) int {
	lead := start
	for lead < end && (text[lead] == ' ' || text[lead] == '\t') {
		lead++
	}
	if lead < end {
		start = lead
	}
	i, final := start, start
	if n := qualifiedSep(text, i); n > 0 && i+n < end && identByte(text[i+n]) {
		i += n
		final = i
	} else if i >= end || !identByte(text[i]) {
		return start
	}
	for {
		for i < end && identByte(text[i]) {
			i++
		}
		// Whitespace around a separator, as in "obj . method", stays inside
		// the chain only when the match covers it.
		j := i
		for j < end && (text[j] == ' ' || text[j] == '\t') {
			j++
		}
		n := qualifiedSep(text, j)
		if n == 0 {
			return final
		}
		j += n
		for j < end && (text[j] == ' ' || text[j] == '\t') {
			j++
		}
		if j >= end || !identByte(text[j]) {
			return final
		}
		i, final = j, j
	}
}

// qualifiedSep returns the length of the member or scope separator at
// text[i] (".", "::", "->"), or 0.
func qualifiedSep(text []byte, i int) int {
	switch {
	case i >= len(text):
		return 0
	case text[i] == '.':
		return 1
	case i+1 < len(text) && (text[i] == ':' && text[i+1] == ':' || text[i] == '-' && text[i+1] == '>'):
		return 2
	}
	return 0
}

// identByte reports whether b can be part of an identifier: an ASCII
// letter, digit, '_' or '$', or any non-ASCII byte (a UTF-8 letter's).
func identByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// usageHit is one classified match: its Group B kind ("" for none) with the
// target name and tier, and its Group C zone with its tier.
type usageHit struct {
	kind  string
	name  string
	tierB int
	zone  string
	tierC int
}

type usageClassifier struct {
	family   string // "go", "js", "python", or "" for the generic rules
	cfamily  bool   // the C or C++ grammar, whose Group A reachability definition mirrors
	language *gotreesitter.Language
	src      []byte
	root     *gotreesitter.Node
	stopped  bool
}

func (c *usageClassifier) classify(at uint32) usageHit {
	n := c.root.NamedDescendantForByteRange(at, at)
	if n == nil {
		n = c.root
	}
	tier := tierConfirmed
	if c.stopped || c.touchesError(n) {
		tier = tierCandidate
	}
	h := usageHit{zone: c.zone(n), tierC: tier, tierB: tier}
	switch h.zone {
	case KindComment:
	case KindString:
		if lit := c.stringLiteral(n); lit != nil && c.importString(lit) {
			h.kind, h.name = KindImport, c.literalText(lit)
		}
	default:
		c.groupB(n, at, &h)
	}
	return h
}

func (c *usageClassifier) groupB(n *gotreesitter.Node, at uint32, h *usageHit) {
	t := c.typ(n)
	if t == "preproc_arg" {
		// An unparsed C macro body: a word followed by "(" may be a call.
		word, call := c.wordAt(at)
		if word == "" {
			return
		}
		h.name, h.kind, h.tierB = word, KindRef, tierCandidate
		if call {
			h.kind = KindPossibleCall
		}
		return
	}
	if !usageIdentLike(t) {
		return
	}
	name := c.text(n)
	if name == "" {
		return
	}
	h.name = name
	if call, direct := c.calleeRole(n); call != nil {
		h.kind = KindPossibleCall
		if !direct || h.tierB == tierCandidate || call.HasError() || c.touchesError(call) {
			h.tierB = tierCandidate
		}
		return
	}
	if c.callbackArg(n) || c.macroCall(n) {
		h.kind, h.tierB = KindPossibleCall, tierCandidate
		return
	}
	switch {
	case c.inImport(n):
		h.kind = KindImport
	case c.definition(n):
		h.kind, h.name = "", ""
	case c.typeRef(n):
		h.kind = KindTypeRef
	default:
		h.kind = KindRef
	}
}

func (c *usageClassifier) typ(n *gotreesitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Type(c.language)
}

// text returns n's text when it is a usable single-line name.
func (c *usageClassifier) text(n *gotreesitter.Node) string {
	if n == nil || n.IsMissing() {
		return ""
	}
	start, end := int(n.StartByte()), int(n.EndByte())
	if end <= start || end > len(c.src) || end-start > maxNameBytes {
		return ""
	}
	b := c.src[start:end]
	if bytes.ContainsAny(b, "\r\n") {
		return ""
	}
	return strings.ToValidUTF8(string(b), "�")
}

func sameNode(a, b *gotreesitter.Node) bool {
	return a != nil && b != nil && a.StartByte() == b.StartByte() && a.EndByte() == b.EndByte() && a.Symbol() == b.Symbol()
}

// field returns the field name of child n within its parent p.
func (c *usageClassifier) field(p, n *gotreesitter.Node) string {
	if p == nil || n == nil {
		return ""
	}
	for i, count := 0, p.ChildCount(); i < count; i++ {
		ch := p.Child(i)
		if ch == nil {
			continue
		}
		if ch.StartByte() > n.StartByte() {
			break
		}
		if sameNode(ch, n) {
			return p.FieldNameForChild(i, c.language)
		}
	}
	return ""
}

func lastNamed(p *gotreesitter.Node) *gotreesitter.Node {
	if p == nil {
		return nil
	}
	if k := p.NamedChildCount(); k > 0 {
		return p.NamedChild(k - 1)
	}
	return nil
}

func errOrMissing(n *gotreesitter.Node) bool { return n != nil && (n.IsError() || n.IsMissing()) }

// touchesError reports whether n touches a parse error: n has one (unless n
// is the root, whose flag covers the whole file), n or an ancestor is ERROR
// or MISSING, or an immediate sibling of n or of its parent is.
func (c *usageClassifier) touchesError(n *gotreesitter.Node) bool {
	if n == nil {
		return false
	}
	p := n.Parent()
	if p != nil && n.HasError() {
		return true
	}
	for cur, level := n, 0; cur != nil && level < 2; cur, level = cur.Parent(), level+1 {
		if errOrMissing(cur.PrevSibling()) || errOrMissing(cur.NextSibling()) {
			return true
		}
	}
	for cur, d := n, 0; cur != nil && d < maxExtractDepth; cur, d = cur.Parent(), d+1 {
		if errOrMissing(cur) {
			return true
		}
	}
	return false
}

// zone is n's Group C zone.
func (c *usageClassifier) zone(n *gotreesitter.Node) string {
	for cur, d := n, 0; cur != nil && d < maxExtractDepth; cur, d = cur.Parent(), d+1 {
		t := c.typ(cur)
		switch {
		case strings.Contains(t, "comment"):
			return KindComment
		case strings.Contains(t, "substitution") || (strings.Contains(t, "interpolation") && !strings.Contains(t, "string")):
			return KindCode
		case usageStringType(t):
			return KindString
		}
	}
	return KindCode
}

func usageStringType(t string) bool {
	return strings.Contains(t, "string") || strings.Contains(t, "char_literal") ||
		strings.Contains(t, "character_literal") || t == "rune_literal" || strings.Contains(t, "heredoc")
}

// usageIdentLike reports whether a node type names something.
func usageIdentLike(t string) bool {
	switch t {
	case "name", "constant", "word", "predefined_type", "primitive_type", "builtin_type":
		return true
	}
	return strings.Contains(t, "identifier")
}

// stringLiteral returns the outermost string node of the chain from n up.
func (c *usageClassifier) stringLiteral(n *gotreesitter.Node) *gotreesitter.Node {
	var lit *gotreesitter.Node
	for cur, d := n, 0; cur != nil && d < 8; cur, d = cur.Parent(), d+1 {
		if !usageStringType(c.typ(cur)) {
			if lit != nil {
				break
			}
			continue
		}
		lit = cur
	}
	return lit
}

func (c *usageClassifier) literalText(lit *gotreesitter.Node) string {
	return strings.Trim(c.text(lit), "\"'`<>")
}

// importString reports whether a string literal names an import: it lies in
// an import construct or is an argument of require(...) or import(...).
func (c *usageClassifier) importString(lit *gotreesitter.Node) bool {
	if c.inImport(lit) {
		return true
	}
	args := lit.Parent()
	if !c.isArgList(c.typ(args)) {
		return false
	}
	call := args.Parent()
	if !c.isCall(c.typ(call)) {
		return false
	}
	callee := call.ChildByFieldName("function", c.language)
	if callee == nil {
		callee = firstNamed(call)
	}
	return c.typ(callee) == "import" || c.text(callee) == "require"
}

// inImport reports whether n lies inside an import construct.
func (c *usageClassifier) inImport(n *gotreesitter.Node) bool {
	for cur, d := n, 0; cur != nil && d < maxExtractDepth; cur, d = cur.Parent(), d+1 {
		t := c.typ(cur)
		if t == "export_statement" {
			if cur.ChildByFieldName("source", c.language) != nil {
				return true
			}
			continue
		}
		if strings.Contains(t, "import") || strings.Contains(t, "use_declaration") ||
			strings.Contains(t, "using_directive") || t == "preproc_include" {
			return true
		}
	}
	return false
}

func (c *usageClassifier) isCall(t string) bool {
	switch c.family {
	case "go":
		return t == "call_expression"
	case "js":
		return t == "call_expression" || t == "new_expression"
	case "python":
		return t == "call"
	}
	if t == "new_expression" || t == "object_creation_expression" {
		return true
	}
	if strings.Contains(t, "signature") || strings.Contains(t, "callable") || strings.Contains(t, "macro") ||
		strings.HasSuffix(t, "_type") {
		return false
	}
	return strings.Contains(t, "call") || strings.Contains(t, "invocation")
}

// calleeField reports whether cur, the child of call p under field f, is
// the callee.
func (c *usageClassifier) calleeField(p, cur *gotreesitter.Node, t, f string) bool {
	switch c.family {
	case "go", "python":
		return f == "function"
	case "js":
		return f == "function" || (t == "new_expression" && f == "constructor")
	}
	switch f {
	case "function", "method", "name", "callee", "constructor":
		return true
	case "type":
		return t == "object_creation_expression"
	case "":
		for _, field := range [...]string{"function", "method", "name", "callee", "constructor"} {
			if p.ChildByFieldName(field, c.language) != nil {
				return false
			}
		}
		return sameNode(firstNamed(p), cur)
	}
	return false
}

func (c *usageClassifier) isMember(t string) bool {
	switch c.family {
	case "go":
		return t == "selector_expression"
	case "js":
		return t == "member_expression"
	case "python":
		return t == "attribute"
	}
	if t == "attribute" {
		return true
	}
	for _, s := range [...]string{
		"member_expression", "member_access", "selector_expression", "field_expression", "field_access",
		"navigation_expression", "scoped_identifier", "qualified_identifier", "scope_resolution", "dot_index_expression",
	} {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

// memberFinal reports whether cur is the accessed member of member p rather
// than its object.
func (c *usageClassifier) memberFinal(p, cur *gotreesitter.Node, f string) bool {
	switch f {
	case "field", "property", "attribute", "name":
		return true
	case "":
		return c.family == "" && sameNode(lastNamed(p), cur) && !sameNode(firstNamed(p), cur)
	}
	return false
}

func (c *usageClassifier) isIndex(t string) bool {
	switch c.family {
	case "go":
		return t == "index_expression"
	case "js":
		return t == "subscript_expression"
	case "python":
		return t == "subscript"
	}
	return strings.Contains(t, "index_expression") || strings.Contains(t, "subscript") ||
		strings.Contains(t, "element_access") || strings.Contains(t, "index_access")
}

// indexedPart reports whether cur is the indexed value of index node p.
func (c *usageClassifier) indexedPart(p, cur *gotreesitter.Node, f string) bool {
	switch f {
	case "operand", "object", "value", "array", "expression":
		return true
	case "":
		return c.family == "" && sameNode(firstNamed(p), cur)
	}
	return false
}

// calleeRole returns the call n is the callee of, and whether n is its
// final, direct callee (Tier 1) rather than the indexed operand of an
// indexed callee (Tier 2). It returns nil when n is not in callee position.
func (c *usageClassifier) calleeRole(n *gotreesitter.Node) (*gotreesitter.Node, bool) {
	cur, direct := n, true
	for hop := 0; hop < 32; hop++ {
		p := cur.Parent()
		if p == nil {
			return nil, false
		}
		t := c.typ(p)
		f := c.field(p, cur)
		switch {
		case c.isCall(t):
			if c.calleeField(p, cur, t, f) {
				return p, direct
			}
			return nil, false
		case c.isMember(t):
			if !c.memberFinal(p, cur, f) {
				return nil, false
			}
		case c.isIndex(t):
			if !c.indexedPart(p, cur, f) {
				return nil, false
			}
			direct = false
		case t == "parenthesized_expression" || t == "non_null_expression":
		default:
			return nil, false
		}
		cur = p
	}
	return nil, false
}

func (c *usageClassifier) isArgList(t string) bool {
	switch t {
	case "arguments", "argument_list", "value_arguments":
		return true
	}
	return c.family == "" && strings.HasSuffix(t, "_arguments") && !strings.Contains(t, "type")
}

// callbackArg reports whether n, a bare identifier or a member final, is
// passed directly as a call argument.
func (c *usageClassifier) callbackArg(n *gotreesitter.Node) bool {
	target, p := n, n.Parent()
	if c.isMember(c.typ(p)) {
		if !c.memberFinal(p, target, c.field(p, target)) {
			return false
		}
		target, p = p, p.Parent()
	}
	switch c.typ(p) {
	case "keyword_argument", "named_argument", "value_argument", "argument":
		if f := c.field(p, target); f == "value" || (f == "" && p.NamedChildCount() == 1) {
			target, p = p, p.Parent()
		}
	}
	return p != nil && c.isArgList(c.typ(p)) && c.isCall(c.typ(p.Parent()))
}

// macroCall reports a Rust macro name, or an identifier inside a macro token
// tree that a parenthesized token tree follows.
func (c *usageClassifier) macroCall(n *gotreesitter.Node) bool {
	p := n.Parent()
	switch c.typ(p) {
	case "macro_invocation":
		return c.field(p, n) == "macro"
	case "token_tree":
		next := n.NextSibling()
		return c.typ(next) == "token_tree" && int(next.StartByte()) < len(c.src) && c.src[next.StartByte()] == '('
	}
	return false
}

// wordAt returns the identifier word around at and whether "(" follows it.
func (c *usageClassifier) wordAt(at uint32) (string, bool) {
	isWord := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	start, end := int(at), int(at)
	for start > 0 && isWord(c.src[start-1]) {
		start--
	}
	for end < len(c.src) && isWord(c.src[end]) {
		end++
	}
	if start == end || end-start > maxNameBytes {
		return "", false
	}
	rest := end
	for rest < len(c.src) && (c.src[rest] == ' ' || c.src[rest] == '\t') {
		rest++
	}
	return string(c.src[start:end]), rest < len(c.src) && c.src[rest] == '('
}

// usageGoDefs and usageJSDefs are the parents whose name field defines a
// Group A symbol.
var (
	usageGoDefs = map[string]bool{
		"function_declaration": true, "method_declaration": true, "type_spec": true, "type_alias": true,
		"const_spec": true, "var_spec": true, "field_declaration": true, "method_elem": true, "method_spec": true,
	}
	usageJSDefs = map[string]bool{
		"function_declaration": true, "generator_function_declaration": true, "function_signature": true,
		"class_declaration": true, "abstract_class_declaration": true, "class": true,
		"interface_declaration": true, "type_alias_declaration": true, "enum_declaration": true,
		"internal_module": true, "module": true, "method_definition": true, "method_signature": true,
		"abstract_method_signature": true, "public_field_definition": true, "field_definition": true,
		"variable_declarator": true,
	}
	usagePythonDefs = map[string]bool{"function_definition": true, "class_definition": true}
)

// definition reports whether n is a definition-name site.
func (c *usageClassifier) definition(n *gotreesitter.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	t, f := c.typ(p), c.field(p, n)
	switch c.family {
	case "go":
		if usageGoDefs[t] {
			return f == "name"
		}
		if t == "expression_list" {
			gp := p.Parent()
			return c.typ(gp) == "short_var_declaration" && c.field(gp, p) == "left"
		}
		return false
	case "js":
		return usageJSDefs[t] && f == "name"
	case "python":
		if usagePythonDefs[t] && f == "name" {
			return true
		}
		return c.pythonAssignmentDefinition(n) || c.pythonTypeAliasDefinition(n)
	}
	if c.cfamily {
		if isDef, ok := c.cppDefinition(n); ok {
			return isDef
		}
	}
	// A C declarator chain: function_definition > function_declarator >
	// identifier, through pointer and other declarators.
	for f == "declarator" && strings.Contains(t, "declarator") {
		cur := p
		if p = p.Parent(); p == nil {
			return false
		}
		t, f = c.typ(p), c.field(p, cur)
	}
	if f != "name" && f != "declarator" {
		return false
	}
	kind := genericKind(t)
	return kind != "" && kind != genericImpl
}

// cppDefinition mirrors the Group A reachability of extract_cpp.go for C and
// C++ so a definition-name site is never also a Group B row. It reports
// ok=false when n is no function-declarator name, leaving the generic rules
// to decide. The name climbs through qualified_identifier / template names
// (as their name, never their scope) and destructor_name; a declaration or
// field_declaration then counts only when the climb crossed the function
// declarator that cppFunctionName accepts (plain or parenthesized name), so
// variables, fields, and function-pointer variables stay usages.
func (c *usageClassifier) cppDefinition(n *gotreesitter.Node) (isDef, ok bool) {
	cur := n
	p := cur.Parent()
	for depth := 0; p != nil && depth <= cppMaxDeclaratorDepth; depth++ {
		t, f := c.typ(p), c.field(p, cur)
		switch {
		case t == "destructor_name" && f == "":
		case (t == "qualified_identifier" || t == "template_function" || t == "template_type" || t == "template_method") && f == "name":
		default:
			goto declarators
		}
		cur, p = p, p.Parent()
	}
declarators:
	if p == nil {
		return false, false
	}
	if ct := c.typ(cur); ct == "qualified_identifier" || ct == "destructor_name" {
		// A qualified or destructor name is a definition site only as a
		// declarator.
		if c.field(p, cur) != "declarator" {
			return false, false
		}
	}
	// Only parentheses may sit between the name and its function declarator.
	for depth := 0; c.typ(p) == "parenthesized_declarator" && depth <= cppMaxDeclaratorDepth; depth++ {
		cur, p = p, p.Parent()
		if p == nil {
			return false, false
		}
	}
	if c.typ(p) != "function_declarator" || c.field(p, cur) != "declarator" {
		return false, false
	}
	// Peel the remaining declarator wrappers (pointer, reference, nested
	// function declarators of a function returning a function pointer).
	for depth := 0; depth <= cppMaxDeclaratorDepth; depth++ {
		cur, p = p, p.Parent()
		if p == nil {
			return false, false
		}
		t, f := c.typ(p), c.field(p, cur)
		if !strings.HasSuffix(t, "declarator") || (f != "declarator" && f != "") {
			// Anything else is left to the generic rules.
			if (t == "declaration" || t == "field_declaration" || t == "function_definition") && f == "declarator" {
				return true, true
			}
			return false, false
		}
	}
	return false, false
}

func (c *usageClassifier) pythonClassBody(n *gotreesitter.Node) bool {
	return c.typ(n) == "block" && c.typ(n.Parent()) == "class_definition" && c.field(n.Parent(), n) == "body"
}

func (c *usageClassifier) pythonBodyScope(n *gotreesitter.Node, expression bool) bool {
	p := n.Parent()
	if expression && c.typ(p) == "expression_statement" {
		p = p.Parent()
	}
	return c.typ(p) == "module" || c.pythonClassBody(p)
}

// Mirrors extract_lang.go pythonAssignment; function bodies are intentionally not walked.
func (c *usageClassifier) pythonAssignmentDefinition(n *gotreesitter.Node) bool {
	p := n.Parent()
	if c.typ(p) != "assignment" || c.field(p, n) != "left" || c.typ(n) != "identifier" {
		return false
	}
	return c.pythonBodyScope(p, true)
}

func (c *usageClassifier) pythonTypeAliasDefinition(n *gotreesitter.Node) bool {
	alias, child := n, n
	for alias != nil && c.typ(alias) != "type_alias_statement" {
		child = alias
		alias = alias.Parent()
	}
	if alias == nil || c.field(alias, child) != "left" {
		return false
	}
	return c.pythonBodyScope(alias, false)
}

// typeRef reports whether n is in a type position.
func (c *usageClassifier) typeRef(n *gotreesitter.Node) bool {
	switch c.typ(n) {
	case "type_identifier", "predefined_type", "primitive_type", "builtin_type":
		return true
	}
	target, p := n, n.Parent()
	if p == nil {
		return false
	}
	if c.isMember(c.typ(p)) {
		if !c.memberFinal(p, target, c.field(p, target)) {
			return false // a qualifier is a plain reference
		}
		target, p = p, p.Parent()
	}
	t, f := c.typ(p), c.field(p, target)
	switch c.family {
	case "go":
		return false // named types are type_identifier nodes
	case "js":
		switch t {
		case "extends_clause", "implements_clause", "extends_type_clause", "type_annotation", "type_arguments", "generic_type":
			return true
		}
		return false
	case "python":
		if t == "argument_list" && c.field(p.Parent(), p) == "superclasses" {
			return true
		}
		for cur, d := p, 0; cur != nil && d < 8; cur, d = cur.Parent(), d+1 {
			switch ct := c.typ(cur); {
			case ct == "type":
				return true
			case ct == "block" || ct == "module" || ct == "call" || strings.Contains(ct, "statement") || strings.Contains(ct, "definition"):
				return false
			}
		}
		return false
	}
	return f == "type" || f == "return_type" || strings.Contains(t, "type_arguments") || t == "generic_type"
}
