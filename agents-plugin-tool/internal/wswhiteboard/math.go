package wswhiteboard

import (
	"bytes"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	kindMathInline = ast.NewNodeKind("MathInline")
	kindMathBlock  = ast.NewNodeKind("MathBlock")
)

// mathInline holds inline LaTeX TeX segments parsed from $...$ spans.
type mathInline struct {
	ast.BaseInline
	segments []text.Segment
}

func (*mathInline) Kind() ast.NodeKind           { return kindMathInline }
func (n *mathInline) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

func (n *mathInline) tex(src []byte) []byte {
	if len(n.segments) == 1 {
		return n.segments[0].Value(src)
	}
	var b bytes.Buffer
	for _, seg := range n.segments {
		b.Write(seg.Value(src))
	}
	return b.Bytes()
}

// mathBlock holds display LaTeX TeX lines parsed from $$...$$ blocks.
type mathBlock struct {
	ast.BaseBlock
	closed bool
}

func (*mathBlock) Kind() ast.NodeKind           { return kindMathBlock }
func (*mathBlock) IsRaw() bool                  { return true }
func (n *mathBlock) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

func (n *mathBlock) tex(src []byte) []byte {
	var b bytes.Buffer
	for i := 0; i < n.Lines().Len(); i++ {
		seg := n.Lines().At(i)
		b.Write(seg.Value(src))
	}
	return bytes.TrimSpace(b.Bytes())
}

// mathInlineParser parses Pandoc-style inline $...$ LaTeX spans while keeping
// currency strings ($5, $100, $5 and $10, ($5) and ($10)) literal.
type mathInlineParser struct{}

func (mathInlineParser) Trigger() []byte { return []byte{'$'} }

func (mathInlineParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, segment := block.PeekLine()
	if isEscapedAt(block.Source(), segment.Start) {
		return nil
	}
	n := inlineMathSpan(line)
	if n == 0 {
		return nil
	}
	inner := text.NewSegment(segment.Start+1, segment.Start+n-1)
	block.Advance(n)
	return &mathInline{segments: []text.Segment{inner}}
}

// inlineMathSpan returns the length of a single-line span starting at an
// unescaped opener. The first unescaped dollar ends the attempt even when
// invalid, so adjacent failed attempts never rescan the same suffix.
func inlineMathSpan[S string | []byte](s S) int {
	if len(s) < 3 || s[0] != '$' || s[1] == '$' || util.IsSpace(s[1]) {
		return 0
	}
	i := 1
	numeric := util.IsNumeric(s[i])
	if numeric {
		for i < len(s) && (util.IsNumeric(s[i]) || s[i] == '.' || s[i] == ',') {
			i++
		}
		if i == len(s) {
			return 0
		}
		// Keep currency units such as $5원 literal.
		j := i
		if s[j] == '/' {
			j++
		}
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if startsCJKRune(s[j:]) {
			return 0
		}
	}
	for ; i < len(s); i++ {
		switch s[i] {
		case '\n', '\r':
			return 0
		case '<':
			if i+1 < len(s) && (s[i+1] == '/' || mathASCIILetter(s[i+1])) {
				return 0
			}
		case 'W':
			if mathTagMarker(s[i:]) {
				return 0
			}
		case '$':
			if isEscapedAt(s, i) {
				continue
			}
			if util.IsSpace(s[i-1]) || s[i-1] == '"' || i+1 < len(s) && util.IsNumeric(s[i+1]) {
				return 0
			}
			if numeric && currencyBoundaryPunct(s[i-1]) {
				return 0
			}
			return i + 1
		}
	}
	return 0
}

func mathASCIILetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// currencyBoundaryPunct reports whether a numeric candidate ending in c may be
// a price immediately before a later formula opener, such as $1.26,$x$.
func currencyBoundaryPunct(c byte) bool {
	switch c {
	case '.', ',', ':', ';', '(', '[', '{':
		return true
	}
	return false
}

func startsCJKRune[S string | []byte](s S) bool {
	if len(s) == 0 || s[0] < utf8.RuneSelf {
		return false
	}
	r, _ := utf8.DecodeRuneInString(string(s[:min(utf8.UTFMax, len(s))]))
	return isCJKRune(r)
}

// convertWith and renderMarkdownRun replace tags before reparsing Markdown.
// Their collision-free markers still represent boundaries on that pass.
func mathTagMarker[S string | []byte](s S) bool {
	for _, prefix := range [...]string{"WSWREFTOKEN", "WSWACTTOKEN", "WSVMASK"} {
		if len(s) < len(prefix) || string(s[:len(prefix)]) != prefix {
			continue
		}
		i := len(prefix)
		for i < len(s) && s[i] == 'X' {
			i++
		}
		start := i
		for i < len(s) && util.IsNumeric(s[i]) {
			i++
		}
		return i > start && i+3 <= len(s) && string(s[i:i+3]) == "END"
	}
	return false
}

// mathBlockParser parses $$...$$ display math blocks (single-line or multi-line).
type mathBlockParser struct{}

func (mathBlockParser) Trigger() []byte             { return []byte{'$'} }
func (mathBlockParser) CanInterruptParagraph() bool { return true }
func (mathBlockParser) CanAcceptIndentedLine() bool { return false }

func (mathBlockParser) Open(_ ast.Node, reader text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, segment := reader.PeekLine()
	w, pos := util.IndentWidth(line, reader.LineOffset())
	if w > 3 || pos+2 > len(line) || line[pos] != '$' || line[pos+1] != '$' {
		return nil, parser.NoChildren
	}
	restStart := pos + 2
	end := len(line)
	for end > restStart && isMathTrimSpace(line[end-1]) {
		end--
	}
	trimmed := line[restStart:end]
	if len(trimmed) == 0 {
		// Opening delimiter on its own line: multi-line block math.
		n := &mathBlock{}
		reader.AdvanceToEOL()
		return n, parser.NoChildren
	}
	// Single-line block math: trimmed remainder must end with an unescaped $$
	// and contain non-empty inner TeX.
	if len(trimmed) >= 2 && trimmed[len(trimmed)-1] == '$' && trimmed[len(trimmed)-2] == '$' && !isEscapedAt(trimmed, len(trimmed)-2) {
		innerEnd := end - 2
		if len(bytes.TrimSpace(line[restStart:innerEnd])) > 0 {
			n := &mathBlock{closed: true}
			n.Lines().Append(text.NewSegment(segment.Start+restStart, segment.Start+innerEnd))
			reader.AdvanceToEOL()
			return n, parser.NoChildren
		}
	}
	return nil, parser.NoChildren
}

func (mathBlockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	n := node.(*mathBlock)
	if n.closed {
		return parser.Close
	}
	line, segment := reader.PeekLine()
	w, pos := util.IndentWidth(line, reader.LineOffset())
	if w <= 3 && pos+2 <= len(line) && line[pos] == '$' && line[pos+1] == '$' && isBlankBytes(line[pos+2:]) {
		n.closed = true
		reader.AdvanceToEOL()
		return parser.Continue | parser.NoChildren
	}
	n.Lines().Append(segment)
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

func (mathBlockParser) Close(ast.Node, text.Reader, parser.Context) {}

func isEscapedAt[S string | []byte](src S, pos int) bool {
	n := 0
	for i := pos - 1; i >= 0 && src[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func isBlankBytes(b []byte) bool {
	for _, c := range b {
		if !util.IsSpace(c) {
			return false
		}
	}
	return true
}

func isMathTrimSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func (r *mdRenderer) mathInline(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	r.page.hasMath = true
	_, _ = w.WriteString(`<span class="ws-math ws-math-inline" data-ws-math="inline">`)
	_, _ = w.Write(util.EscapeHTML(node.(*mathInline).tex(source)))
	_, _ = w.WriteString(`</span>`)
	return ast.WalkSkipChildren, nil
}

func (r *mdRenderer) mathBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	r.page.hasMath = true
	_, _ = w.WriteString(`<div class="ws-math ws-math-block" data-ws-math="block">`)
	_, _ = w.Write(util.EscapeHTML(node.(*mathBlock).tex(source)))
	_, _ = w.WriteString("</div>\n")
	return ast.WalkSkipChildren, nil
}
