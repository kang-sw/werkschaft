package wscodeindex

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter"
)

// Group A definition kinds stored per symbol. The query kind "def" is an
// umbrella over all of them, so the extractor never stores it.
const (
	kindFn     = "fn"
	kindMethod = "method"
	kindType   = "type"
	kindConst  = "const"
	kindVar    = "var"
	kindMacro  = "macro"
	kindTest   = "test"
)

// Symbol tiers: confirmed AST definitions and possible candidates.
const (
	tierConfirmed = 1
	tierCandidate = 2
)

const (
	// maxExtractSourceBytes skips generated or minified giants; the caller
	// falls back to raw text for them.
	maxExtractSourceBytes = 2 << 20
	// extractParseMemoryBytes caps one parse's arena and scratch memory; the
	// library default grows to 512 B per source byte.
	extractParseMemoryBytes = 256 << 20
	// extractParseTimeoutMicros only stops runaway parses.
	extractParseTimeoutMicros = 60_000_000
	maxExtractDepth           = 192
	maxExtractNodes           = 1 << 20
	maxExtractSymbols         = 20_000
	maxSigBytes               = 240
	maxNameBytes              = 200
	// maxFieldsBytes caps a type's Meta["fields"] member preview.
	maxFieldsBytes = 240
	maxDocSiblings = 512
)

var (
	errExtractTooLarge = errors.New("source exceeds the extraction size limit")
	errExtractNoLang   = errors.New("no grammar language")
)

// extractSkipGrammars are data and markup grammars without definitions; they
// are not parsed at all.
var extractSkipGrammars = map[string]bool{
	"comment": true, "csv": true, "desktop": true, "diff": true, "doxygen": true,
	"dtd": true, "editorconfig": true, "gomod": true, "ini": true, "json": true,
	"json5": true, "markdown": true, "regex": true, "toml": true, "xml": true, "yaml": true,
}

// extract parses data with language and returns its Group A definitions with
// inclusive one-based line spans, ordered by start line with owners before
// members. Tier 1 rows come from error-free definition nodes; definitions
// touching a parse error, and keyword-led fragments inside ERROR gaps, are
// Tier 2 candidates. A C/C++ parse with errors is retried once with export
// and calling-convention macros blanked (cppMaskedRetry); the retry's tree
// replaces the first only when it has strictly fewer ERROR nodes. hasError
// reports a parse error in the tree used or an early parse stop. truncated
// reports that the symbol, depth, or node bound left the list incomplete,
// which is no parse error. Panics in parsing, traversal, or release become
// errors. The returned strings and maps never alias data or parser memory.
func extract(lang string, language *gotreesitter.Language, data []byte) (symbols []Symbol, hasError, truncated bool, err error) {
	if language == nil {
		return nil, false, false, fmt.Errorf("extract %s: %w", lang, errExtractNoLang)
	}
	if len(data) > maxExtractSourceBytes {
		return nil, false, false, fmt.Errorf("extract %s: %w (%d bytes)", lang, errExtractTooLarge, len(data))
	}
	if extractSkipGrammars[lang] {
		return nil, false, false, nil
	}
	var tree *gotreesitter.Tree
	defer func() {
		if r := recover(); r != nil {
			symbols, hasError, truncated, err = nil, true, false, fmt.Errorf("extract %s: panic: %v", lang, r)
		}
	}()
	// Runs before the recover above, so a release panic also becomes an error.
	defer func() {
		if tree != nil {
			tree.Release()
		}
	}()
	memory, timeout := extractParseBudget(lang, false)
	tree, err = parseWithBudget(language, data, memory, timeout)
	if err != nil {
		return nil, true, false, fmt.Errorf("extract %s: parse: %w", lang, err)
	}
	if tree == nil {
		return nil, true, false, fmt.Errorf("extract %s: parse returned no tree", lang)
	}
	root := tree.RootNode()
	if root == nil {
		return nil, true, false, fmt.Errorf("extract %s: parse returned no root", lang)
	}
	stopped := tree.ParseStoppedEarly()
	x := &extractor{lang: lang, language: language, src: data}
	if isCFamily(lang) && !stopped && (root.HasError() || root.IsError()) {
		if masked, ok := x.cppMaskedRetry(root); ok {
			tree.Release()
			tree = masked
			root = tree.RootNode()
		}
	}
	x.visit(root, scope{})
	// A gap's token candidates are emitted after its structured definitions.
	sort.SliceStable(x.out, func(i, j int) bool { return x.out[i].Start < x.out[j].Start })
	if stopped {
		for i := range x.out {
			x.out[i].Tier = tierCandidate
		}
	}
	return x.out, stopped || root.HasError() || root.IsError(), x.truncated, nil
}

// extractParseBudget returns the parser memory budget and backstop timeout
// for one parse of lang. C and C++ get a shorter backstop, and their
// macro-masked retry a smaller budget, since the retry is a second parse of
// the same bytes.
func extractParseBudget(lang string, maskedRetry bool) (memoryBytes int64, timeoutMicros uint64) {
	switch {
	case isCFamily(lang) && maskedRetry:
		return cppMaskedParseMemoryBytes, cppMaskedParseTimeoutMicros
	case isCFamily(lang):
		return extractParseMemoryBytes, cppParseTimeoutMicros
	default:
		return extractParseMemoryBytes, extractParseTimeoutMicros
	}
}

func parseWithBudget(language *gotreesitter.Language, data []byte, memoryBytes int64, timeoutMicros uint64) (*gotreesitter.Tree, error) {
	parser := gotreesitter.NewParser(language)
	parser.SetMemoryBudgetBytes(memoryBytes)
	parser.SetTimeoutMicros(timeoutMicros)
	return parser.Parse(data)
}

type extractor struct {
	lang      string
	language  *gotreesitter.Language
	src       []byte
	out       []Symbol
	visited   int
	truncated bool
	// masks are the byte ranges blanked by an accepted C/C++ macro-masked
	// retry, ascending; the tree was parsed from the masked copy while src
	// keeps the original bytes at identical offsets.
	masks []byteRange
	// content caches cppContentSpan(src) for C/C++ guard checks.
	content *byteRange
	// cppScanned charges lexical span scans against one per-file byte budget.
	cppScanned int
}

// scope is the traversal context handed to children by value.
type scope struct {
	owner  string // "::"-joined qualified owner, "" at top level
	class  bool   // direct function children are methods
	inFunc bool   // inside a function or test body: locals are skipped
	err    bool   // inside an ERROR node: every definition is a candidate
	// guarded is inside a root-level C/C++ header-guard ERROR whose error
	// alone does not demote its clean definitions.
	guarded bool
	// cleanClass is directly inside a C++ class body whose header parsed
	// without an error, so the owner's name can be trusted.
	cleanClass bool
	depth      int
}

func (s scope) child() scope {
	s.depth++
	return s
}

func (s scope) member(owner string, class bool) scope {
	s.owner, s.class, s.cleanClass = owner, class, false
	s.depth++
	return s
}

// enter charges the node and depth budgets. It returns false once either is
// exhausted, marking the result incomplete.
func (x *extractor) enter(s scope) bool {
	if x.truncated {
		return false
	}
	x.visited++
	if s.depth > maxExtractDepth || x.visited > maxExtractNodes || len(x.out) >= maxExtractSymbols {
		x.truncated = true
		return false
	}
	return true
}

func (x *extractor) visit(n *gotreesitter.Node, s scope) {
	if n == nil || !x.enter(s) {
		return
	}
	if n.IsError() {
		x.visitError(n, s)
		return
	}
	switch x.lang {
	case "go":
		x.visitGo(n, s)
	case "typescript", "tsx", "javascript":
		x.visitJS(n, s)
	case "python":
		x.visitPython(n, s)
	case "c", "cpp":
		x.visitCpp(n, s)
	default:
		x.visitGeneric(n, s)
	}
}

// visitChildren visits every named child, including ERROR nodes.
func (x *extractor) visitChildren(n *gotreesitter.Node, s scope) {
	s = s.child()
	for i, count := 0, n.ChildCount(); i < count && !x.truncated; i++ {
		if c := n.Child(i); c != nil && (c.IsNamed() || c.IsError()) {
			x.visit(c, s)
		}
	}
}

// visitError visits a parse gap's structured children as candidates, then
// scans its tokens for keyword-led definitions they missed.
func (x *extractor) visitError(n *gotreesitter.Node, s scope) {
	if isCFamily(x.lang) {
		x.cppVisitError(n, s)
		return
	}
	s.err = true
	mark := len(x.out)
	x.visitChildren(n, s)
	x.gapCandidates(n, s, mark)
}

// recoverBody walks the body of a definition that holds a parse error, so
// definitions that error recovery swallowed into it still surface as
// candidates in the definition's own scope s: ERROR descendants, and
// statements that start on a later line at or left of the definition's
// column (the source dedented out of the body). Other locals stay skipped.
func (x *extractor) recoverBody(n, body *gotreesitter.Node, s scope) {
	if n == nil || body == nil || !n.HasError() {
		return
	}
	s.err = true
	x.recoverIn(body, n.StartPoint(), s)
}

func (x *extractor) recoverIn(n *gotreesitter.Node, at gotreesitter.Point, s scope) {
	if !x.enter(s) {
		return
	}
	s = s.child()
	for i, count := 0, n.ChildCount(); i < count && !x.truncated; i++ {
		c := n.Child(i)
		switch {
		case c == nil:
		case c.IsError():
			x.visit(c, s)
		case c.IsNamed() && c.StartPoint().Row > at.Row && c.StartPoint().Column <= at.Column:
			x.visit(c, s)
		case c.HasError():
			x.recoverIn(c, at, s)
		}
	}
}

// gapKeywords maps a keyword token inside an ERROR node to the kind of the
// definition it introduces.
func gapKeywords(lang string) map[string]string {
	switch lang {
	case "go":
		return goGapKeywords
	case "python":
		return pythonGapKeywords
	case "typescript", "tsx", "javascript":
		return jsGapKeywords
	default:
		return genericGapKeywords
	}
}

var (
	goGapKeywords     = map[string]string{"func": kindFn, "type": kindType, "const": kindConst, "var": kindVar}
	pythonGapKeywords = map[string]string{"def": kindFn, "class": kindType}
	jsGapKeywords     = map[string]string{
		"function": kindFn, "class": kindType, "interface": kindType, "enum": kindType,
		"const": kindConst, "let": kindVar, "var": kindVar,
	}
	genericGapKeywords = map[string]string{
		"fn": kindFn, "func": kindFn, "function": kindFn, "def": kindFn, "fun": kindFn,
		"class": kindType, "struct": kindType, "interface": kindType, "enum": kindType,
		"trait": kindType, "union": kindType, "protocol": kindType,
	}
)

// gapCandidates scans the leaves of an ERROR node for a definition keyword
// (or an identifier spelling one, as recovery often relexes keywords) that a
// same-line identifier follows within a few tokens, and emits it as a Tier 2
// candidate unless a structured definition emitted since mark already covers
// it. A Go receiver after func makes a method. Candidates indented under an
// earlier type candidate become its members. The span runs to the gap's end.
func (x *extractor) gapCandidates(n *gotreesitter.Node, s scope, mark int) {
	keywords := gapKeywords(x.lang)
	var (
		owners       []gapOwner
		kw           *gotreesitter.Node
		kind, recv   string
		steps, depth int
		inRecv       bool
	)
	stack := []*gotreesitter.Node{n}
	for len(stack) > 0 && !x.truncated {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x.visited++; x.visited > maxExtractNodes {
			x.truncated = true
			return
		}
		if count := cur.ChildCount(); count > 0 {
			for i := count - 1; i >= 0; i-- {
				if c := cur.Child(i); c != nil {
					stack = append(stack, c)
				}
			}
			continue
		}
		typ := x.typ(cur)
		named := cur.IsNamed() && isNameNode(typ)
		tok := typ
		if named {
			tok = x.name(cur)
		} else if cur.IsNamed() {
			tok = ""
		}
		if kw != nil {
			switch {
			case cur.StartPoint().Row != kw.StartPoint().Row:
				kw = nil
			case inRecv:
				switch tok {
				case "(", "[":
					depth++
				case ")", "]":
					if depth--; depth == 0 {
						inRecv = false
					}
				default:
					if named && depth == 1 {
						recv = tok
					}
				}
				continue
			case x.lang == "go" && kind == kindFn && steps == 0 && tok == "(":
				inRecv, depth = true, 1
				continue
			case named && keywords[tok] == "":
				x.gapEmit(n, s, mark, &owners, kw, kind, recv, tok)
				kw = nil
				continue
			default:
				if steps++; steps > 3 {
					kw = nil
				}
			}
		}
		if k, ok := keywords[tok]; ok && (named || !cur.IsNamed()) {
			kw, kind, recv, steps, depth, inRecv = cur, k, "", 0, 0, false
		}
	}
}

// gapOwner is a type candidate that later, deeper-indented candidates in the
// same gap belong to.
type gapOwner struct {
	col   uint32
	qname string
}

func (x *extractor) gapEmit(gap *gotreesitter.Node, s scope, mark int, owners *[]gapOwner, kw *gotreesitter.Node, kind, recv, name string) {
	row := int(kw.StartPoint().Row) + 1
	leaf := leafName(name)
	for _, sym := range x.out[mark:] {
		if sym.Name == leaf && sym.Start <= row && row <= sym.End {
			return
		}
	}
	col := kw.StartPoint().Column
	stack := *owners
	for len(stack) > 0 && stack[len(stack)-1].col >= col {
		stack = stack[:len(stack)-1]
	}
	owner, class := s.owner, s.class
	if len(stack) > 0 {
		owner, class = stack[len(stack)-1].qname, true
	}
	switch {
	case recv != "":
		owner, kind = qualify(s.owner, recv), kindMethod
	case kind == kindFn && class:
		kind = kindMethod
	}
	qname := qualify(owner, name)
	if kind == kindType {
		stack = append(stack, gapOwner{col: col, qname: qname})
	}
	*owners = stack
	x.add(Symbol{
		Kind: kind, Name: leaf, QName: qname,
		Sig:   x.sig("", kw.StartByte(), x.lineStopByte(kw.StartByte(), gap.EndByte())),
		Start: row, End: max(lineEnd(gap), row),
		Tier: tierCandidate,
	})
}

// lineStopByte returns the first newline or "{" at or after from, bounded by limit.
func (x *extractor) lineStopByte(from, limit uint32) uint32 {
	if int(limit) > len(x.src) {
		limit = uint32(len(x.src))
	}
	for i := from; i < limit; i++ {
		if c := x.src[i]; c == '\n' || c == '{' {
			return i
		}
	}
	return limit
}

func isNameNode(typ string) bool {
	return strings.Contains(typ, "identifier") || typ == "name" || typ == "constant" || typ == "word"
}

// def describes one definition before span, signature, tier, and metadata
// are derived from it.
type def struct {
	kind, name string
	node       *gotreesitter.Node // the definition; its end bounds the span
	anchor     *gotreesitter.Node // wrapper whose start begins the span and owns docs; nil means node
	sigFrom    *gotreesitter.Node // signature start; nil means node
	sigTo      uint32             // signature end byte; 0 means body start or node end
	body       *gotreesitter.Node // elided from the signature; nil has no body
	prefix     string             // prepended to the signature, e.g. a grouped keyword
	decl       bool               // declaration without a body
	docLines   int                // language-specific docs, e.g. a docstring; 0 scans comments
	endLine    int                // trusted inclusive end override; 0 keeps node/anchor bounds
	// lenient judges a container's tier by its header only: children before
	// body, plus a present closing delimiter, so errors inside the body (which
	// demote the members they touch) do not demote the container itself.
	lenient bool
	tags    []string // meta flags set to true
	fields  string   // bounded member preview of a type
}

// emit records d and returns its qualified name, or "" when it has no usable
// name.
func (x *extractor) emit(d def, s scope) string {
	if d.name == "" || d.node == nil {
		return ""
	}
	anchor := d.anchor
	if anchor == nil {
		anchor = d.node
	}
	from := d.sigFrom
	if from == nil {
		from = d.node
	}
	to := d.sigTo
	if to == 0 {
		to = d.node.EndByte()
		if d.body != nil {
			to = d.body.StartByte()
		}
	}
	nodeErr := d.node.HasError()
	if d.lenient && d.body != nil {
		nodeErr = x.headerHasError(anchor, d.node, d.body)
	}
	tier := tierConfirmed
	if s.err || nodeErr || d.node.IsMissing() || anchor.IsError() {
		tier = tierCandidate
	}
	var meta map[string]any
	docs := d.docLines
	if docs == 0 {
		docs = x.docComments(anchor)
	}
	if docs > 0 {
		meta = map[string]any{"doc_lines": docs}
	}
	if d.decl {
		if meta == nil {
			meta = map[string]any{}
		}
		meta["decl"] = true
	}
	for _, tag := range d.tags {
		if meta == nil {
			meta = map[string]any{}
		}
		meta[tag] = true
	}
	if d.fields != "" {
		if meta == nil {
			meta = map[string]any{}
		}
		meta["fields"] = d.fields
	}
	qname := qualify(s.owner, d.name)
	start := int(anchor.StartPoint().Row) + 1
	end := max(lineEnd(d.node), lineEnd(anchor), start)
	if d.endLine > 0 {
		end = max(d.endLine, start)
	}
	x.add(Symbol{
		Kind: d.kind, Name: leafName(d.name), QName: qname,
		Sig:   x.sig(d.prefix, from.StartByte(), to),
		Start: start, End: end,
		Tier: tier, Meta: meta,
	})
	return qname
}

func (x *extractor) add(sym Symbol) {
	if len(x.out) >= maxExtractSymbols {
		x.truncated = true
		return
	}
	x.out = append(x.out, sym)
}

func qualify(owner, name string) string {
	if owner == "" {
		return name
	}
	return owner + "::" + name
}

// leafName returns the last "::" or "." segment of a qualified name.
func leafName(name string) string {
	if i := strings.LastIndex(name, "::"); i >= 0 && i+2 < len(name) {
		name = name[i+2:]
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 && i+1 < len(name) {
		name = name[i+1:]
	}
	return name
}

// lineEnd returns the inclusive one-based last line of n. A node ending at
// column 0 ends on the previous line.
func lineEnd(n *gotreesitter.Node) int {
	start, end := n.StartPoint(), n.EndPoint()
	row := end.Row
	if end.Column == 0 && row > start.Row {
		row--
	}
	return int(row) + 1
}

// name returns n's text when it is a usable single-line name.
func (x *extractor) name(n *gotreesitter.Node) string {
	if n == nil || n.IsMissing() {
		return ""
	}
	start, end := int(n.StartByte()), int(n.EndByte())
	if end <= start || end > len(x.src) || end-start > maxNameBytes {
		return ""
	}
	b := x.src[start:end]
	for _, c := range b {
		if c == '\n' || c == '\r' {
			return ""
		}
	}
	return strings.ToValidUTF8(string(b), "�")
}

// sig returns prefix plus src[from:to] with whitespace runs collapsed, a
// trailing ";" dropped, made valid UTF-8, and cut on a rune boundary at
// maxSigBytes with an ellipsis.
func (x *extractor) sig(prefix string, from, to uint32) string {
	if int(to) > len(x.src) {
		to = uint32(len(x.src))
	}
	var sb strings.Builder
	sb.Grow(min(maxSigBytes+4, len(prefix)+int(max(to, from)-from)+1))
	sb.WriteString(prefix)
	space, cut := false, false
	for i := int(from); i < int(to); {
		r, size := utf8.DecodeRune(x.src[i:to])
		i += size
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' {
			space = sb.Len() > 0
			continue
		}
		if space {
			sb.WriteByte(' ')
			space = false
		}
		if sb.Len()+utf8.RuneLen(r) > maxSigBytes {
			cut = true
			break
		}
		sb.WriteRune(r)
	}
	out := strings.TrimSpace(sb.String())
	if cut {
		return out + "…"
	}
	return strings.TrimSpace(strings.TrimSuffix(out, ";"))
}

// formatFieldsPreview joins member entries with ", " into at most
// maxFieldsBytes of valid UTF-8, collapsing whitespace. Entries that do not
// all fit are cut on an entry boundary and counted as ", +N more"; a first
// entry that alone exceeds the budget is cut on a rune boundary with "…".
func formatFieldsPreview(items []string) string {
	clean := make([]string, 0, len(items))
	total := 0
	for _, item := range items {
		if item = strings.Join(strings.Fields(strings.ToValidUTF8(item, "�")), " "); item != "" {
			clean = append(clean, item)
			total += len(item) + 2
		}
	}
	if total-2 <= maxFieldsBytes {
		return strings.Join(clean, ", ")
	}
	more := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprintf(", +%d more", n)
	}
	used, shown := 0, 0
	for i, item := range clean {
		add := len(item)
		if i > 0 {
			add += 2
		}
		if used+add+len(more(len(clean)-i-1)) > maxFieldsBytes {
			break
		}
		used, shown = used+add, i+1
	}
	if shown > 0 {
		return strings.Join(clean[:shown], ", ") + more(len(clean)-shown)
	}
	const ellipsis = "…"
	suffix := more(len(clean) - 1)
	end := min(len(clean[0]), maxFieldsBytes-len(ellipsis)-len(suffix))
	for end > 0 && end < len(clean[0]) && !utf8.RuneStart(clean[0][end]) {
		end--
	}
	return clean[0][:end] + ellipsis + suffix
}

// fieldText returns the source of n from its start to the end of through
// (nil means n), with comments removed, inline Go struct and interface
// bodies collapsed, and whitespace runs collapsed. Output stops shortly past
// maxFieldsBytes, which formatFieldsPreview then marks as cut.
func (x *extractor) fieldText(n, through *gotreesitter.Node) string {
	if n == nil {
		return ""
	}
	if through == nil {
		through = n
	}
	w := fieldWriter{src: x.src, pos: n.StartByte()}
	x.fieldWalk(&w, n, 0)
	w.copyTo(through.EndByte())
	return w.out.String()
}

func (x *extractor) fieldWalk(w *fieldWriter, n *gotreesitter.Node, depth int) {
	if w.full() || n.StartByte() < w.pos {
		return
	}
	typ := x.typ(n)
	switch {
	case strings.Contains(typ, "comment"):
		w.replace(n, " ")
		return
	case x.lang == "go" && (typ == "struct_type" || typ == "interface_type"):
		open := "struct"
		if typ == "interface_type" {
			open = "interface"
		}
		// An empty body such as struct{} stays as written.
		if x.hasMembers(n) {
			w.replace(n, open+"{...}")
			return
		}
	}
	// Past the depth bound the node is elided, since copying it raw could
	// carry comments.
	if depth >= maxExtractDepth {
		w.replace(n, "…")
		return
	}
	for i, count := 0, n.ChildCount(); i < count && !w.full(); i++ {
		if c := n.Child(i); c != nil {
			x.fieldWalk(w, c, depth+1)
		}
	}
}

// hasMembers reports a Go struct or interface type with at least one member.
func (x *extractor) hasMembers(n *gotreesitter.Node) bool {
	for i, count := 0, n.ChildCount(); i < count; i++ {
		c := n.Child(i)
		if c == nil || !c.IsNamed() || x.typ(c) == "comment" {
			continue
		}
		if x.typ(c) != "field_declaration_list" {
			return true
		}
		return len(x.namedChildren(c, "field_declaration")) > 0
	}
	return false
}

// fieldWriter copies source ranges with whitespace runs collapsed.
type fieldWriter struct {
	src   []byte
	pos   uint32 // first source byte not yet consumed
	out   strings.Builder
	space bool
}

func (w *fieldWriter) full() bool { return w.out.Len() > maxFieldsBytes }

func (w *fieldWriter) copyTo(end uint32) {
	if int(end) > len(w.src) {
		end = uint32(len(w.src))
	}
	if end <= w.pos {
		return
	}
	w.write(string(w.src[w.pos:end]))
	w.pos = end
}

func (w *fieldWriter) replace(n *gotreesitter.Node, with string) {
	w.copyTo(n.StartByte())
	w.write(with)
	w.pos = n.EndByte()
}

func (w *fieldWriter) write(s string) {
	for _, r := range s {
		if w.full() {
			return
		}
		if unicode.IsSpace(r) {
			w.space = w.out.Len() > 0
			continue
		}
		if w.space {
			w.out.WriteByte(' ')
			w.space = false
		}
		w.out.WriteRune(r)
	}
}

// docComments counts the lines of contiguous comments directly above anchor.
// A comment trailing code on its own line is not documentation.
func (x *extractor) docComments(anchor *gotreesitter.Node) int {
	next := int(anchor.StartPoint().Row)
	lines := 0
	p := anchor.PrevSibling()
	for i := 0; p != nil && i < maxDocSiblings; i++ {
		if !strings.Contains(p.Type(x.language), "comment") {
			break
		}
		if lineEnd(p) < next {
			break
		}
		start := int(p.StartPoint().Row)
		prev := p.PrevSibling()
		if prev != nil && !strings.Contains(prev.Type(x.language), "comment") && lineEnd(prev)-1 == start {
			break
		}
		lines += lineEnd(p) - start
		next = start
		p = prev
	}
	return lines
}

// field returns n's child for a grammar field name.
func (x *extractor) field(n *gotreesitter.Node, name string) *gotreesitter.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(name, x.language)
}

func (x *extractor) typ(n *gotreesitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Type(x.language)
}

// lastTokenBefore returns the start of the last anonymous child of type tok
// that precedes limit, or 0.
func (x *extractor) lastTokenBefore(n *gotreesitter.Node, tok string, limit uint32) uint32 {
	var at uint32
	for i, count := 0, n.ChildCount(); i < count; i++ {
		c := n.Child(i)
		if c == nil || c.StartByte() >= limit {
			break
		}
		if !c.IsNamed() && x.typ(c) == tok {
			at = c.StartByte()
		}
	}
	return at
}
