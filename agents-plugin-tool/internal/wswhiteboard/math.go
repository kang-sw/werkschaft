package wswhiteboard

import (
	"bytes"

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
	if len(line) < 2 || line[0] != '$' || line[1] == '$' {
		return nil
	}
	if isEscapedAt(block.Source(), segment.Start) || util.IsSpace(line[1]) {
		return nil
	}

	l, pos := block.Position()
	block.Advance(1)

	node := &mathInline{}
	firstLine := true
	for {
		cur, seg := block.PeekLine()
		if cur == nil {
			block.SetPosition(l, pos)
			return nil
		}
		if !firstLine && isBlankBytes(cur) {
			block.SetPosition(l, pos)
			return nil
		}
		for i := 0; i < len(cur); i++ {
			if cur[i] == '\\' {
				i++
				continue
			}
			if cur[i] != '$' {
				continue
			}
			// Closing '$' must be preceded by a non-whitespace byte (not at the
			// start of a continuation line, where the previous byte was a newline)
			// and must not be followed by an ASCII digit.
			if i == 0 || util.IsSpace(cur[i-1]) {
				continue
			}
			if i+1 < len(cur) && cur[i+1] >= '0' && cur[i+1] <= '9' {
				continue
			}
			node.segments = append(node.segments, seg.WithStop(seg.Start+i))
			block.Advance(i + 1)
			return node
		}
		node.segments = append(node.segments, seg)
		block.AdvanceLine()
		firstLine = false
	}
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

func isEscapedAt(src []byte, pos int) bool {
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
