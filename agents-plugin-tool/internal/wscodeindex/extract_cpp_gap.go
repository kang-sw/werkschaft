package wscodeindex

import (
	"strings"

	"github.com/odvcencio/gotreesitter"
)

// cppMetaSpanOpen flags a gap candidate whose closing "}" was not found: its
// End is the gap's last line, not the definition's.
const cppMetaSpanOpen = "span_open"

// cppGapStopWords end a declaration-shaped statement: a name that follows
// them is a call, a jump target, or no definition.
var cppGapStopWords = map[string]bool{
	"return": true, "throw": true, "new": true, "delete": true, "case": true, "goto": true,
	"sizeof": true, "alignof": true, "if": true, "else": true, "while": true, "for": true,
	"do": true, "switch": true, "typedef": true, "using": true, "co_return": true,
	"co_await": true, "co_yield": true, "break": true, "continue": true, "try": true,
	"catch": true, "friend": true, "static_assert": true, "namespace": true, "default": true,
}

// cppGapQualifiers qualify a declaration without naming it.
var cppGapQualifiers = map[string]bool{
	"const": true, "volatile": true, "static": true, "inline": true, "virtual": true,
	"extern": true, "explicit": true, "constexpr": true, "consteval": true, "constinit": true,
	"mutable": true, "register": true, "thread_local": true, "__inline": true,
	"__forceinline": true, "typename": true, "struct": true, "class": true, "union": true,
	"enum": true, "template": true,
}

// cppGapTypeKeywords introduce a type definition.
var cppGapTypeKeywords = map[string]bool{"class": true, "struct": true, "union": true, "enum": true}

type cppTok struct {
	text  string
	start uint32
	row   uint32
	name  bool // an identifier-shaped word, keywords included
	num   bool // a number literal
}

type cppGapPending struct {
	idx, depth int
	waiting    bool // its body "{" has not been seen yet
}

// cppGapCond is an open preprocessor conditional. The first branch decides
// the brace depth after "#endif", since branches may repeat a brace they
// share one partner for.
type cppGapCond struct {
	entry int             // brace depth at the "#if"
	split bool            // an "#else" or "#elif" ended the first branch
	exit  int             // brace depth at the first branch's end
	held  []cppGapPending // spans that resume at "#endif"
}

// cppGapScan recovers C/C++ definitions from the tokens of an ERROR gap as
// Tier 2 candidates: "class|struct|union|enum Name ... {" types at any brace
// depth, and C-style functions at brace depth 0 of the gap (relative to its
// start): a statement made of type words, then an identifier chain with
// optional "::", "~", or "operator", then "(...)", then "{", ":", or ";".
// A name-less leading "MACRO(name)(...)" takes the macro's last argument
// (STDMETHOD); a leading "decoration(...)" (__declspec, export macros with
// arguments) is skipped. Braces are counted through the first branch of each
// preprocessor conditional (directive).
type cppGapScan struct {
	x     *extractor
	gap   *gotreesitter.Node
	s     scope
	mark  int
	depth int

	dirRow int64 // the row of a preprocessor directive whose rest is skipped
	conds  []cppGapCond

	// statement prefix at depth 0
	stmtSet   bool
	stmtStart uint32
	stmtRow   uint32
	clean     bool
	hasType   bool
	chain     string
	chainOpen bool // ends with "::", "~", or a bare "operator"
	chainQual bool
	opTokens  int // tokens after "operator"; -1 outside an operator name

	// call shape
	phase      int // 0 statement, 1 inside "(...)", 2 after ")"
	paren      int
	name       string
	needsMacro bool
	macroDone  bool
	lastIdent  string
	steps      int
	closeRow   uint32
	afterParen int

	// type keyword
	kwActive bool
	kwStart  uint32
	kwRow    uint32
	kwName   string
	kwQual   bool
	kwBase   bool
	kwEnum   bool
	kwSteps  int
	kwAngle  int
	kwParen  int
	pending  []cppGapPending
}

func (x *extractor) cppGapCandidates(gap *gotreesitter.Node, s scope, mark int) {
	st := &cppGapScan{x: x, gap: gap, s: s, mark: mark, dirRow: -1}
	st.resetStmt()
	stack := []*gotreesitter.Node{gap}
	for len(stack) > 0 && !x.truncated {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x.visited++; x.visited > maxExtractNodes {
			x.truncated = true
			return
		}
		typ := x.typ(cur)
		if count := cur.ChildCount(); count > 0 {
			switch typ {
			case "preproc_def", "preproc_function_def", "preproc_include":
				st.boundary()
				continue
			case "preproc_call":
				// Recovery reads the "#else" or "#endif" of a split conditional
				// as an unknown directive.
				st.directive(x.name(x.field(cur, "directive")), cur.StartPoint().Row)
				continue
			case "string_literal", "char_literal", "raw_string_literal", "concatenated_string", "system_lib_string":
				st.feed(cppTok{text: `"`, start: cur.StartByte(), row: cur.StartPoint().Row})
				continue
			}
			for i := count - 1; i >= 0; i-- {
				if c := cur.Child(i); c != nil {
					stack = append(stack, c)
				}
			}
			continue
		}
		if cur.IsMissing() || strings.Contains(typ, "comment") {
			continue
		}
		tok := cppTok{start: cur.StartByte(), row: cur.StartPoint().Row}
		switch {
		case !cur.IsNamed():
			tok.text = typ
			tok.name = isCIdentifier(typ)
		case typ == "preproc_directive":
			st.directive(x.name(cur), tok.row)
			continue
		case strings.HasPrefix(typ, "preproc_"):
			st.boundary()
			continue
		case typ == "number_literal":
			tok.text, tok.num = typ, true
		case isNameNode(typ) || typ == "primitive_type" || typ == "auto" || typ == "this":
			tok.text = x.name(cur)
			tok.name = isCIdentifier(tok.text)
		default:
			tok.text = typ
		}
		st.feed(tok)
	}
}

func (st *cppGapScan) feed(t cppTok) {
	if st.dirRow >= 0 && int64(t.row) == st.dirRow {
		return
	}
	st.dirRow = -1
	if strings.HasPrefix(t.text, "#") {
		st.directive(t.text, t.row)
		return
	}
	st.typeKeyword(t)
	st.function(t)
	st.braces(t)
}

// directive ends the statement in progress, skips the rest of the row, and
// tracks conditional branches. Every branch starts at the depth of its "#if".
// Later branches count braces for themselves only: they cannot close a span
// opened outside them, and "#endif" returns to the first branch's end. An
// "#else", "#elif", or "#endif" whose "#if" lies outside the gap changes
// nothing.
func (st *cppGapScan) directive(text string, row uint32) {
	st.boundary()
	st.dirRow = int64(row)
	name := strings.TrimSpace(strings.TrimPrefix(text, "#"))
	switch name {
	case "if", "ifdef", "ifndef":
		st.conds = append(st.conds, cppGapCond{entry: st.depth})
		return
	case "else", "elif", "elifdef", "elifndef", "endif":
	default:
		return
	}
	top := len(st.conds) - 1
	if top < 0 {
		return
	}
	c := &st.conds[top]
	if name != "endif" {
		st.endBranch(c)
		st.depth = c.entry
		return
	}
	if c.split {
		st.endBranch(c)
		st.depth, st.pending = c.exit, c.held
	}
	st.conds = st.conds[:top]
}

// endBranch hands the branch's pending spans over to c, leaving none for the
// next branch. The first branch keeps all of its spans. A later branch keeps
// those whose body is open below the first branch's end, so that both headers
// of a split definition close at the "}" they share; its other spans have no
// "}" left to find.
func (st *cppGapScan) endBranch(c *cppGapCond) {
	if !c.split {
		c.split, c.exit, c.held = true, st.depth, st.pending
	} else {
		for _, p := range st.pending {
			if !p.waiting && p.depth < c.exit {
				c.held = append(c.held, p)
			}
		}
	}
	st.pending = nil // c.held owns the backing array; braces filters in place
}

// boundary ends any statement and type header in progress.
func (st *cppGapScan) boundary() {
	st.resetStmt()
	st.kwActive = false
}

func (st *cppGapScan) resetStmt() {
	st.stmtSet, st.clean, st.hasType = false, true, false
	st.chain, st.chainOpen, st.chainQual, st.opTokens = "", false, false, -1
	st.phase, st.paren = 0, 0
}

func (st *cppGapScan) braces(t cppTok) {
	switch t.text {
	case "{":
		for i := range st.pending {
			if p := &st.pending[i]; p.waiting && p.depth == st.depth {
				p.waiting = false
			}
		}
		st.depth++
	case "}":
		if st.depth > 0 {
			st.depth--
		}
		kept := st.pending[:0]
		for _, p := range st.pending {
			if !p.waiting && p.depth == st.depth {
				if sym := &st.x.out[p.idx]; int(t.row)+1 >= sym.Start {
					sym.End, sym.Meta = int(t.row)+1, nil
				}
				continue
			}
			kept = append(kept, p)
		}
		st.pending = kept
	case ";":
		kept := st.pending[:0]
		for _, p := range st.pending {
			if !(p.waiting && p.depth == st.depth) {
				kept = append(kept, p)
			}
		}
		st.pending = kept
	}
}

func (st *cppGapScan) typeKeyword(t cppTok) {
	if st.kwActive {
		if st.kwSteps++; st.kwSteps > cppGapMaxSteps {
			st.kwActive = false
		}
		switch {
		case !st.kwActive:
		case st.kwParen > 0:
			switch t.text {
			case "(":
				st.kwParen++
			case ")":
				st.kwParen--
			case "{", "}", ";":
				st.kwActive = false
			}
			return
		case st.kwAngle > 0:
			switch t.text {
			case "<":
				st.kwAngle++
			case ">":
				st.kwAngle--
			case ">>":
				st.kwAngle -= 2
			case "{", "}", ";", "(":
				st.kwActive = false
			}
			return
		case t.text == "{":
			if st.kwName != "" {
				st.emit(kindType, st.kwName, st.kwStart, st.kwRow, t, true)
			}
			st.kwActive = false
			return
		case st.kwBase:
			// Base classes or an enum base: anything but a statement end.
			if t.text == ";" || t.text == "}" || t.text == "=" {
				st.kwActive = false
			}
			return
		case t.text == ":":
			st.kwBase = st.kwName != ""
			st.kwActive = st.kwBase
			return
		case t.text == "(":
			st.kwParen = 1
			return
		case t.text == "<" && st.kwName != "":
			st.kwAngle = 1
			return
		case t.text == "::":
			st.kwQual = true
			return
		case st.kwEnum && st.kwName == "" && (t.text == "class" || t.text == "struct"):
			return
		case t.name && t.text != "final" && !cppGapStopWords[t.text] && !cppGapTypeKeywords[t.text]:
			if st.kwQual && st.kwName != "" {
				st.kwName += "::" + t.text
			} else {
				st.kwName = t.text
			}
			st.kwQual = false
			return
		case t.text == "final":
			return
		default:
			st.kwActive = false
		}
	}
	if t.name && cppGapTypeKeywords[t.text] {
		st.kwActive, st.kwStart, st.kwRow = true, t.start, t.row
		st.kwName, st.kwQual, st.kwBase, st.kwEnum = "", false, false, t.text == "enum"
		st.kwSteps, st.kwAngle, st.kwParen = 0, 0, 0
	}
}

func (st *cppGapScan) function(t cppTok) {
	switch st.phase {
	case 1:
		switch t.text {
		case "(":
			st.paren++
		case ")":
			if st.paren--; st.paren == 0 {
				st.phase, st.steps, st.closeRow, st.afterParen = 2, 0, t.row, 0
			}
		case "{", "}", ";":
			st.resetStmt()
			st.statement(t)
		default:
			if t.name && st.paren == 1 {
				st.lastIdent = t.text
			}
		}
		return
	case 2:
		st.after(t)
		return
	}
	st.statement(t)
}

// after handles the tokens after a call shape's closing ")".
func (st *cppGapScan) after(t cppTok) {
	if st.needsMacro && !st.macroDone {
		switch {
		case t.text == "(" && st.afterParen == 0 && isCIdentifier(st.lastIdent):
			// MACRO(name)(params): the name is the macro's last argument.
			st.name, st.macroDone = st.lastIdent, true
			st.phase, st.paren, st.lastIdent = 1, 1, ""
		case t.name && !cppGapStopWords[t.text]:
			// A leading decoration such as __declspec(dllexport); a later
			// line starts a new statement.
			if t.row > st.closeRow {
				st.resetStmt()
			} else {
				st.phase, st.chain, st.chainOpen, st.chainQual, st.opTokens = 0, "", false, false, -1
			}
			st.statement(t)
		default:
			st.resetStmt()
			st.statement(t)
		}
		return
	}
	if st.afterParen > 0 {
		switch t.text {
		case "(":
			st.afterParen++
		case ")":
			st.afterParen--
		case "{", "}", ";":
			st.resetStmt()
			st.statement(t)
		}
		return
	}
	switch {
	case t.text == "{" || t.text == ";" || t.text == ":":
		// A type-less qualified prototype ("std::sort(a, b);") is a call:
		// constructor declarations are not qualified at namespace scope.
		if t.text != ";" || st.hasType || st.macroDone {
			st.emit(st.funcKind(), st.name, st.stmtStart, st.stmtRow, t, t.text != ";")
		}
		st.resetStmt()
		if t.text != ":" {
			st.statement(t)
		}
		return
	case t.text == "(":
		st.afterParen = 1
	case t.name, t.num, t.text == "::", t.text == "<", t.text == ">", t.text == "*", t.text == "&",
		t.text == "&&", t.text == "->", t.text == "=", t.text == ",", t.text == "[", t.text == "]",
		t.text == "...":
	default:
		st.resetStmt()
		st.statement(t)
		return
	}
	if st.steps++; st.steps > cppGapMaxSteps {
		st.resetStmt()
	}
}

func (st *cppGapScan) funcKind() string {
	if st.s.class || strings.Contains(st.name, "::") {
		return kindMethod
	}
	return kindFn
}

// statement feeds a token to the depth-0 statement prefix.
func (st *cppGapScan) statement(t cppTok) {
	if st.depth != 0 {
		return
	}
	switch t.text {
	case ";", "{", "}", ":":
		st.resetStmt()
		return
	}
	if !st.stmtSet {
		st.stmtSet, st.stmtStart, st.stmtRow = true, t.start, t.row
	}
	if !st.clean {
		return
	}
	if st.paren == -1 {
		// Inside "operator()": only its ")" may follow.
		st.paren = 0
		st.clean = t.text == ")"
		return
	}
	if st.opTokens >= 0 && t.text != "(" {
		// The operator symbol: "operator==", "operator new", "operator bool".
		if st.opTokens++; st.opTokens > 3 {
			st.clean = false
			return
		}
		if t.name {
			st.chain += " "
		}
		st.chain += t.text
		st.chainOpen = false
		return
	}
	switch {
	case t.name && cppGapStopWords[t.text]:
		st.clean = false
	case t.name && cppGapQualifiers[t.text]:
		st.pushType()
	case t.text == "operator":
		if st.chain != "" && !st.chainOpen {
			st.pushType()
		}
		st.chain += "operator"
		st.chainOpen, st.opTokens = true, 0
	case t.name:
		if st.chain != "" && !st.chainOpen {
			st.pushType()
		}
		st.chain += t.text
		st.chainOpen = false
	case t.text == "::":
		st.chain += "::"
		st.chainOpen, st.chainQual = true, true
	case t.text == "~":
		if st.chain != "" && !st.chainOpen {
			st.clean = false
			return
		}
		st.chain += "~"
		st.chainOpen, st.chainQual = true, true
	case t.num, t.text == "*", t.text == "&", t.text == "&&", t.text == ",", t.text == "<", t.text == ">", t.text == ">>":
		st.pushType()
	case t.text == "(":
		if st.opTokens == 0 {
			// "operator()": the call operator's own parentheses.
			st.chain += "()"
			st.chainOpen, st.opTokens, st.paren = false, 1, -1
			return
		}
		if st.chain == "" || st.chainOpen {
			st.clean = false
			return
		}
		st.name = st.chain
		st.needsMacro = !st.hasType && !st.chainQual
		st.phase, st.paren, st.lastIdent, st.macroDone = 1, 1, "", false
		st.opTokens = -1
	default:
		st.clean = false
	}
}

// pushType moves the chain so far into the declaration's type.
func (st *cppGapScan) pushType() {
	if st.chain != "" && !st.chainOpen {
		st.hasType = true
	}
	st.chain, st.chainOpen, st.chainQual, st.opTokens = "", false, false, -1
}

// emit records a candidate unless a structured definition emitted since mark
// already covers it. An open span is flagged cppMetaSpanOpen and runs to the
// gap's end until its matching "}" clears both.
func (st *cppGapScan) emit(kind, name string, from, row uint32, end cppTok, open bool) {
	x := st.x
	if name == "" || strings.HasSuffix(name, "::") || strings.HasSuffix(name, "~") {
		return
	}
	leaf := leafName(name)
	line := int(row) + 1
	for _, sym := range x.out[st.mark:] {
		if sym.Name == leaf && sym.Start <= line && line <= sym.End {
			return
		}
	}
	last := int(end.row) + 1
	var meta map[string]any
	if open {
		last = max(lineEnd(st.gap), line)
		meta = map[string]any{cppMetaSpanOpen: true}
	}
	idx := len(x.out)
	x.add(Symbol{
		Kind: kind, Name: leaf, QName: qualify(st.s.owner, name),
		Sig:   x.sig("", from, end.start),
		Start: line, End: max(last, line),
		Tier: tierCandidate, Meta: meta,
	})
	if open && len(x.out) > idx {
		st.pending = append(st.pending, cppGapPending{idx: idx, depth: st.depth, waiting: end.text == ":"})
	}
}
