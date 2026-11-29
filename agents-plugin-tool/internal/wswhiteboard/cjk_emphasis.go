package wswhiteboard

import (
	"unicode"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// NewCJKEmphasisParser is goldmark's emphasis parser with one relaxation for
// '*' runs: CommonMark's flanking rules treat punctuation next to a letter as
// a word boundary only for Latin-style text, so `**[a](u)**만` or
// `한글**(괄호)**조사` never close/open. Here a '*' run followed by a CJK rune
// may close (when not preceded by whitespace) and one preceded by a CJK rune
// may open (when not followed by whitespace). '_' keeps strict CommonMark
// intraword rules. Register it at priority 500 in place of
// parser.NewEmphasisParser(); every caller builds its inline list explicitly
// (never DefaultInlineParsers), so it replaces rather than duplicates it.
func NewCJKEmphasisParser() parser.InlineParser { return cjkEmphasisParser{} }

type cjkEmphasisParser struct{}

func (cjkEmphasisParser) Trigger() []byte { return []byte{'*', '_'} }

type cjkEmphasisProcessor struct{}

func (cjkEmphasisProcessor) IsDelimiter(b byte) bool { return b == '*' || b == '_' }
func (cjkEmphasisProcessor) CanOpenCloser(o, c *parser.Delimiter) bool {
	return o.Char == c.Char
}
func (cjkEmphasisProcessor) OnMatch(consumes int) ast.Node { return ast.NewEmphasis(consumes) }

func (cjkEmphasisParser) Parse(_ ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	line, segment := block.PeekLine()
	node := parser.ScanDelimiter(line, before, 1, cjkEmphasisProcessor{})
	if node == nil {
		return nil
	}
	if node.Char == '*' {
		after := ' '
		if n := node.OriginalLength; n < len(line) {
			after = util.ToRune(line, n)
		}
		if isCJKRune(after) && !util.IsSpaceRune(before) {
			node.CanClose = true
		}
		if isCJKRune(before) && !util.IsSpaceRune(after) {
			node.CanOpen = true
		}
	}
	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

// isCJKRune reports Hangul, Han, kana, and Bopomofo letters (Hangul Jamo and
// compatibility/extension blocks are covered by the unicode tables).
func isCJKRune(r rune) bool {
	return r >= 0x80 && unicode.In(r, unicode.Hangul, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo)
}
