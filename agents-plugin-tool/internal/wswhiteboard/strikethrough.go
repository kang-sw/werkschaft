package wswhiteboard

import (
	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extensionast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type doubleTildeStrikethroughDelimiterProcessor struct{}

func (p *doubleTildeStrikethroughDelimiterProcessor) IsDelimiter(b byte) bool {
	return b == '~'
}

func (p *doubleTildeStrikethroughDelimiterProcessor) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char
}

func (p *doubleTildeStrikethroughDelimiterProcessor) OnMatch(consumes int) gast.Node {
	return extensionast.NewStrikethrough()
}

var defaultDoubleTildeStrikethroughDelimiterProcessor = &doubleTildeStrikethroughDelimiterProcessor{}

type doubleTildeStrikethroughParser struct{}

var defaultDoubleTildeStrikethroughParser = &doubleTildeStrikethroughParser{}

func newDoubleTildeStrikethroughParser() parser.InlineParser {
	return defaultDoubleTildeStrikethroughParser
}

func (s *doubleTildeStrikethroughParser) Trigger() []byte {
	return []byte{'~'}
}

func (s *doubleTildeStrikethroughParser) Parse(parent gast.Node, block text.Reader, pc parser.Context) gast.Node {
	before := block.PrecendingCharacter()
	line, segment := block.PeekLine()
	node := parser.ScanDelimiter(line, before, 2, defaultDoubleTildeStrikethroughDelimiterProcessor)
	if node == nil || node.OriginalLength != 2 || before == '~' {
		return nil
	}

	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

func (s *doubleTildeStrikethroughParser) CloseBlock(parent gast.Node, pc parser.Context) {
	// nothing to do
}

// DoubleTildeStrikethrough renders only exact double-tilde expressions such
// as ~~text~~, leaving single-tilde and longer tilde runs as literal text.
var DoubleTildeStrikethrough = &doubleTildeStrikethrough{}

type doubleTildeStrikethrough struct{}

func (e *doubleTildeStrikethrough) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(newDoubleTildeStrikethroughParser(), 500),
	))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(extension.NewStrikethroughHTMLRenderer(), 500),
	))
}
