package wswhiteboard

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	stdhtml "html"
	"html/template"
	"regexp"
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Lead-authored item text renders as markdown: titles and ack-row reasons
// inline only, options, rationale, and recommendations as blocks. goldmark's
// output reaches the page template as trusted HTML. Titles and ack-row
// reasons go through the inline pipeline, which has no HTML parser, so a tag
// the lead types is escaped text unless it is one of inline_tags.go's
// allowlisted tags, which become markdown nodes with no attribute
// (html.WithUnsafe stays off as the backstop). Option, rationale, and
// recommendation text (itemField) goes through the raw pipeline and then
// sanitize.go, the same trust boundary as a finished lead reply. Every link,
// autolink, and image destination goes through resolveTarget's allow-list.
// The raw pipeline passes HTML through and serves three callers: topic
// bodies, written as is, and item block fields and a finished lead reply,
// which sanitize.go filters afterwards. Block, the escaping block pipeline,
// is RenderText's for text other authors write.

// mermaidJS is the vendored mermaid build (assets/mermaid/README.md). Pages
// never inline it: the page writer stores it once per folder under
// MermaidAsset's name and a page that holds a mermaid block loads it from
// there.
//
//go:embed assets/mermaid/mermaid.min.js
var mermaidJS []byte

// katexJS is the vendored KaTeX build (assets/katex/README.md). Pages load it
// on demand under KaTeXAsset's content-hashed name only when math is present.
//
//go:embed assets/katex/katex.min.js
var katexJS []byte

var (
	mermaidOnce sync.Once
	mermaidName string

	katexOnce sync.Once
	katexName string

	drivePath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
)

// MermaidAsset returns the shared mermaid script's file name, which carries
// a hash of the embedded bytes so a new version never overwrites an old one
// a page still loads, and the bytes to write under it.
func MermaidAsset() (name string, data []byte) {
	mermaidOnce.Do(func() {
		sum := sha256.Sum256(mermaidJS)
		mermaidName = "wb-mermaid-" + hex.EncodeToString(sum[:])[:12] + ".js"
	})
	return mermaidName, mermaidJS
}

// KaTeXAsset returns the shared KaTeX script's content-hashed file name and
// embedded bytes. Pages and frames load it on demand only when math is present.
func KaTeXAsset() (name string, data []byte) {
	katexOnce.Do(func() {
		sum := sha256.Sum256(katexJS)
		katexName = "wb-katex-" + hex.EncodeToString(sum[:])[:12] + ".js"
	})
	return katexName, katexJS
}

// markdown holds a page's goldmark pipelines; all resolve item references
// and link targets against that page.
type markdown struct {
	block, inline goldmark.Markdown
	inlineText    goldmark.Markdown
	recapInline   goldmark.Markdown
	// raw is block with raw HTML passed through, built on first use (topic
	// bodies and finished lead replies only).
	raw, panel, reply              goldmark.Markdown
	viewArticle, viewArticleInline goldmark.Markdown
}

func newMarkdown(p *pageData) *markdown {
	inlineParser := inlineParserWithTags
	if p.noInlineTags {
		inlineParser = inlineParserNoTags
	}
	inline := goldmark.New(
		goldmark.WithParser(inlineParser),
		goldmark.WithRendererOptions(
			renderer.WithNodeRenderers(util.Prioritized(&mdRenderer{page: p, inline: true}, 100)),
		),
	)
	recapInline := goldmark.New(
		goldmark.WithParser(inlineParser),
		goldmark.WithRendererOptions(
			renderer.WithNodeRenderers(util.Prioritized(&mdRenderer{page: p, inline: true, noLinks: true}, 100)),
		),
	)
	plain := goldmark.New(
		goldmark.WithParser(inlineTextParser),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(&mdRenderer{page: p, inline: true}, 100))),
	)
	return &markdown{block: blockMarkdown(p, false), inline: inline, inlineText: plain, recapInline: recapInline}
}

type blockMarkdownOpts struct {
	rawHTML        bool
	panel          bool
	noIndentedCode bool
	keepSingleP    bool
}

// blockMarkdown is the block pipeline with hard-wrapped lines. Without
// rawHTML it has goldmark's default block parsers minus the HTML block parser,
// which would also let a line starting with a tag swallow the markdown after
// it up to the next blank line, and reads the allowlisted inline tags unless
// the page sets noInlineTags. With rawHTML that parser, the raw HTML inline
// parser, and html.WithUnsafe are on, so typed HTML is written as is (but for
// a framed body's raw <img> paths, rawHTMLRenderer).
func blockMarkdown(p *pageData, rawHTML bool, panel ...bool) goldmark.Markdown {
	return blockMarkdownWith(p, blockMarkdownOpts{
		rawHTML:        rawHTML,
		noIndentedCode: true,
		panel:          len(panel) > 0 && panel[0],
	})
}

func blockMarkdownWith(p *pageData, opts blockMarkdownOpts) goldmark.Markdown {
	// Attach only renderer-side extension options to per-page Markdown:
	// passing goldmark.WithExtensions alongside a shared parser.Parser would
	// call ext.Extend(m), mutating the parser's options and racing under -race.
	// Parser-side options for Table, DoubleTildeStrikethrough, TaskList, and
	// Footnote are already baked into the immutable sharedBlockParser singleton.
	options := []renderer.Option{
		html.WithHardWraps(),
		renderer.WithNodeRenderers(
			util.Prioritized(&mdRenderer{page: p, keepSingleP: opts.keepSingleP}, 100),
			util.Prioritized(extension.NewTableHTMLRenderer(), 500),
			util.Prioritized(extension.NewStrikethroughHTMLRenderer(), 500),
			util.Prioritized(extension.NewTaskCheckBoxHTMLRenderer(), 500),
			util.Prioritized(extension.NewFootnoteHTMLRenderer(extension.WithFootnoteIDPrefixFunction(func(ast.Node) []byte {
				return []byte(p.footnotePrefix)
			})), 500),
		),
	}
	if opts.rawHTML {
		options = append(options, html.WithUnsafe(), renderer.WithNodeRenderers(util.Prioritized(&rawHTMLRenderer{page: p}, 100)))
	}
	if opts.panel {
		options = append(options, renderer.WithNodeRenderers(util.Prioritized(&wsViewRenderer{page: p}, 50)))
	}
	return goldmark.New(
		goldmark.WithParser(sharedBlockParser(p.noInlineTags, opts)),
		goldmark.WithRendererOptions(options...),
	)
}

// blockMarkdownExtensionsWithFootnote are the extensions every block pipeline
// shares: tables, strikethrough, task lists, and footnotes. Only the immutable
// shared parser singletons call Extend with these; per-page blockMarkdownWith
// attaches only their renderer-side node renderers.
func blockMarkdownExtensionsWithFootnote(footnote goldmark.Extender) []goldmark.Extender {
	return []goldmark.Extender{
		extension.Table, DoubleTildeStrikethrough, extension.TaskList,
		footnote,
	}
}

// blockParserFor builds the block pipeline's parser: opts' block parsers
// (plus the raw HTML block and the ws:view block when set) and inline
// parsers, with the default paragraph transformers. It is the parser half
// of blockMarkdownWith, shared with the parse-only panel-diff parser so the
// two can never drift apart.
func blockParserFor(noInlineTags bool, opts blockMarkdownOpts) parser.Parser {
	paragraph := parser.NewParagraphParser()
	if opts.noIndentedCode {
		paragraph = indentedParagraphParser{paragraph}
	}
	blocks := []util.PrioritizedValue{
		util.Prioritized(parser.NewSetextHeadingParser(), 100),
		util.Prioritized(parser.NewThematicBreakParser(), 200),
		util.Prioritized(parser.NewListParser(), 300),
		util.Prioritized(parser.NewListItemParser(), 400),
		util.Prioritized(parser.NewATXHeadingParser(), 600),
		util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
		util.Prioritized(mathBlockParser{}, 750),
		util.Prioritized(parser.NewBlockquoteParser(), 800),
		util.Prioritized(paragraph, 1000),
	}
	if !opts.noIndentedCode {
		blocks = append(blocks, util.Prioritized(parser.NewCodeBlockParser(), 500))
	}
	inlineTags := !opts.rawHTML && !noInlineTags
	parserOptions := []parser.Option{
		parser.WithInlineParsers(inlineParsers(opts.rawHTML, inlineTags, true)...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	}
	if opts.rawHTML {
		htmlBlock := newRawTextHTMLBlockParser()
		if opts.noIndentedCode {
			htmlBlock = indentedRawTextHTMLBlock{rawTextHTMLBlock{parser.NewHTMLBlockParser()}}
		}
		blocks = append(blocks, util.Prioritized(htmlBlock, 900))
	}
	if opts.panel {
		blocks = append(blocks, util.Prioritized(wsViewParser{}, 50))
	}
	if inlineTags {
		parserOptions = append(parserOptions, parser.WithASTTransformers(util.Prioritized(inlineTagTransformer{}, 100)))
	}
	return parser.NewParser(append(parserOptions, parser.WithBlockParsers(blocks...))...)
}

type blockParserKey struct {
	inlineTags     bool
	rawHTML        bool
	panel          bool
	noIndentedCode bool
}

// newInlineParser builds an immutable inline-only parser singleton: the
// paragraph is the one block parser, so list markers, headings, fences, and
// quotes stay literal text, and no paragraph transformer turns a "[x]: y"
// title into a link definition.
func newInlineParser(noInlineTags bool) parser.Parser {
	inlineOptions := []parser.Option{
		parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
		parser.WithInlineParsers(inlineParsers(false, !noInlineTags, true)...),
	}
	if !noInlineTags {
		inlineOptions = append(inlineOptions, parser.WithASTTransformers(util.Prioritized(inlineTagTransformer{}, 100)))
	}
	return parser.NewParser(inlineOptions...)
}

// newSharedBlockParser builds an immutable, page-independent block parser
// singleton with all extension parser options baked in. Only the Parser() is
// retained and published - the temporary goldmark.Markdown and its renderer
// are discarded at construction, never shared, and no pageData is captured.
// The footnote extender is the default extension.Footnote because the prefix
// option is renderer-only, so the parser grammar is identical across pages.
// goldmark's Parse initializes lazily via sync.Once and creates a fresh parser
// context per call, so concurrent use shares no mutable state.
func newSharedBlockParser(key blockParserKey) parser.Parser {
	md := goldmark.New(
		goldmark.WithParser(blockParserFor(!key.inlineTags, blockMarkdownOpts{
			rawHTML:        key.rawHTML,
			panel:          key.panel,
			noIndentedCode: key.noIndentedCode,
		})),
		goldmark.WithExtensions(blockMarkdownExtensionsWithFootnote(extension.Footnote)...),
	)
	return md.Parser()
}

var (
	inlineParserWithTags = newInlineParser(false)
	inlineParserNoTags   = newInlineParser(true)
	inlineTextParser     = parser.NewParser(
		parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
		// No emphasis parser: link fields and readings are paths and
		// identifiers, so * and _ stay literal.
		parser.WithInlineParsers(inlineParsers(false, false, false)...),
	)

	// panelDiffParser is the page-independent, parse-only twin of the panel
	// pipeline (blockMarkdown(p, true, true)); diffPanel consumes only the AST,
	// so it shares this immutable parser singleton instead of building a
	// page-bound Markdown per call.
	panelDiffParser = newSharedBlockParser(blockParserKey{rawHTML: true, panel: true, noIndentedCode: true})

	sharedBlockParsers = map[blockParserKey]parser.Parser{
		{inlineTags: true, noIndentedCode: true}:           newSharedBlockParser(blockParserKey{inlineTags: true, noIndentedCode: true}),
		{inlineTags: false, noIndentedCode: true}:          newSharedBlockParser(blockParserKey{inlineTags: false, noIndentedCode: true}),
		{rawHTML: true, noIndentedCode: true}:              newSharedBlockParser(blockParserKey{rawHTML: true, noIndentedCode: true}),
		{rawHTML: true, panel: true, noIndentedCode: true}: panelDiffParser,
	}
)

func sharedBlockParser(noInlineTags bool, opts blockMarkdownOpts) parser.Parser {
	key := blockParserKey{
		inlineTags:     !opts.rawHTML && !noInlineTags,
		rawHTML:        opts.rawHTML,
		panel:          opts.panel,
		noIndentedCode: opts.noIndentedCode,
	}
	if bp, ok := sharedBlockParsers[key]; ok {
		return bp
	}
	panic(fmt.Sprintf("wswhiteboard: missing shared block parser for %+v", key))
}

// inlineParsers is goldmark's default inline set, its code span parser
// linking a whole-path span (codePathParser), plus refs and the bare URL
// and path parsers (bare_links.go), with the raw
// HTML parser when rawHTML, the allowlisted inline tags (inline_tags.go)
// when inlineTags, and the emphasis parser only when emphasis.
func inlineParsers(rawHTML, inlineTags, emphasis bool) []util.PrioritizedValue {
	list := []util.PrioritizedValue{
		util.Prioritized(codePathParser{parser.NewCodeSpanParser()}, 100),
		util.Prioritized(parser.NewLinkParser(), 200),
		util.Prioritized(parser.NewAutoLinkParser(), 300),
	}
	if emphasis {
		list = append(list,
			util.Prioritized(mathInlineParser{}, 150),
			util.Prioritized(NewCJKEmphasisParser(), 500),
		)
	}
	list = append(list, bareLinkParsers()...)
	if rawHTML {
		list = append(list, util.Prioritized(parser.NewRawHTMLParser(), 400))
	}
	if inlineTags {
		list = append(list, util.Prioritized(inlineTagParser{}, 400))
	}
	return list
}

func (p *pageData) markdown() *markdown {
	if p.md == nil {
		p.md = newMarkdown(p)
	}
	return p.md
}

// rawMarkdown is the page's raw HTML pipeline.
func (p *pageData) rawMarkdown() goldmark.Markdown {
	md := p.markdown()
	if md.raw == nil {
		md.raw = blockMarkdown(p, true)
	}
	return md.raw
}

func (p *pageData) panelMarkdown() goldmark.Markdown {
	md := p.markdown()
	if md.panel == nil {
		md.panel = blockMarkdown(p, true, true)
	}
	return md.panel
}

// viewArticleMarkdown is rawMarkdown without indented code blocks, so
// pretty-printed prose or HTML inside <v:article> never turns into <pre><code>.
// Single-paragraph runs keep <p> so flex-column <v:*> containers stay inline.
func (p *pageData) viewArticleMarkdown() goldmark.Markdown {
	md := p.markdown()
	if md.viewArticle == nil {
		md.viewArticle = blockMarkdownWith(p, blockMarkdownOpts{rawHTML: true, noIndentedCode: true, keepSingleP: true})
	}
	return md.viewArticle
}

// viewArticleInlineMarkdown drops single-paragraph <p> wrappers inside
// phrasing-only <v:*> tags (<v:lead>, <v:em>, <v:term>, <v:badge>, <v:trigger>,
// <v:kv>, <v:metric>).
func (p *pageData) viewArticleInlineMarkdown() goldmark.Markdown {
	md := p.markdown()
	if md.viewArticleInline == nil {
		md.viewArticleInline = blockMarkdownWith(p, blockMarkdownOpts{rawHTML: true, noIndentedCode: true})
	}
	return md.viewArticleInline
}

// renderDoc renders a topic body: block markdown with raw HTML written as
// is, neither balanced nor filtered, so an inline script still runs. Item
// references resolve in its markdown text, never inside its HTML. marks are
// the body's change marks, written into the HTML as comments (applyMarks).
func (p *pageData) renderDoc(s string, marks []BlockMark) template.HTML {
	if len(marks) == 0 {
		return p.convert(p.rawMarkdown(), s)
	}
	return p.convertWith(p.rawMarkdown(), s, "", func(doc ast.Node, src []byte) { applyMarks(doc, src, marks) })
}

// Inline renders s as inline markdown: emphasis, code, links, and item
// references; an image shows its alt text.
func (p *pageData) Inline(s string) template.HTML {
	return p.convert(p.markdown().inline, s)
}

// RecapInline renders panel header recaps inside <button class="entry-panel-head">:
// inline emphasis and code spans stay formatted while links, references, and
// inline actions flatten to plain text so no interactive control nests inside
// the header button.
func (p *pageData) RecapInline(s string) template.HTML {
	return p.convert(p.markdown().recapInline, s)
}

// TextInline renders item links and readings: every HTML tag and all emphasis
// (asterisks, underscores) stay literal, while code spans, authored item/panel
// references, bare URLs and bare paths still render.
func (p *pageData) TextInline(s string) template.HTML {
	return p.convert(p.markdown().inlineText, s)
}

// Block renders s as block markdown with hard-wrapped lines, every tag the
// author types escaped. Text that is one paragraph renders without the <p>
// wrapper, so it sits inline beside an option letter or a recommendation
// star.
func (p *pageData) Block(s string) template.HTML {
	return p.convert(p.markdown().block, s)
}

// itemField renders an item's option, rationale, or recommendation text:
// block markdown with raw HTML, filtered by the reply sanitizer, unwrapped
// as Block is when it is one paragraph. salt names the field on the page
// (item, field kind, option letter), so two identical texts on one page get
// distinct footnote and SVG id prefixes.
func (p *pageData) itemField(s, salt string) template.HTML {
	p.trusted = &[]trustedTarget{}
	// trusted must not outlive this field: a link written while it is set
	// carries a data-wbref mark only the sanitizer strips.
	defer func() { p.trusted = nil }()
	return p.sanitizeReply(string(p.convertWith(p.rawMarkdown(), s, salt, nil)), salt)
}

// FirstLine renders the first non-blank line of s as inline markdown, the
// way a settled row's picked-option chip shows a long option.
func (p *pageData) FirstLine(s string) template.HTML {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return p.Inline(line)
		}
	}
	return ""
}

// IsBlock reports whether s, read as an item field (itemField), holds block
// content: anything but one paragraph, or one paragraph that shows an image
// or holds a raw HTML tag outside phrasingTags. An item whose options hold
// any block stacks them as cards, so a table or an image never lands inside
// an option's native <button>.
func (p *pageData) IsBlock(s string) bool {
	source := []byte(s)
	doc := p.rawMarkdown().Parser().Parse(text.NewReader(source))
	first := doc.FirstChild()
	if first == nil {
		return false
	}
	if first.NextSibling() != nil || first.Kind() != ast.KindParagraph {
		return true
	}
	block := false
	_ = ast.Walk(first, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindImage:
			block = true
		case ast.KindRawHTML:
			segments := n.(*ast.RawHTML).Segments
			if segments.Len() > 0 {
				seg := segments.At(0)
				m := rawTagName.FindSubmatch(seg.Value(source))
				block = m != nil && !phrasingTags[strings.ToLower(string(m[1]))]
			}
		}
		if block {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return block
}

// rawTagName is the element name a raw HTML inline node opens or closes; a
// comment or declaration has none.
var rawTagName = regexp.MustCompile(`^</?([A-Za-z][A-Za-z0-9-]*)`)

// phrasingTags are the elements an inline option may hold inside its
// <button> and stay inline.
var phrasingTags = setOf("a", "abbr", "b", "bdi", "bdo", "br", "cite", "code", "data", "del", "dfn", "em",
	"i", "ins", "kbd", "mark", "q", "s", "samp", "small", "span", "strong", "sub", "sup", "time", "u", "var", "wbr")

// footnoteIDPrefix is the id prefix of the footnotes in one text: a hash of
// salt and that text, so two texts on one page that each define [^1] link to
// their own note. Identical texts with the same salt share it, and their
// links meet the first copy; item fields salt it with their place on the
// page (itemField), and other texts pass an empty salt.
func footnoteIDPrefix(salt, s string) string {
	h := fnv.New32a()
	if salt != "" {
		h.Write([]byte(salt))
		h.Write([]byte{0})
	}
	h.Write([]byte(s))
	return fmt.Sprintf("%s%08x-", footnoteIDPrefixBase, h.Sum32())
}

// convert renders s through md, one of the page's pipelines.
func (p *pageData) convert(md goldmark.Markdown, s string) template.HTML {
	return p.convertWith(md, s, "", nil)
}

// convertWith is convert with a footnote prefix salt (footnoteIDPrefix) and
// a step between parsing and rendering: prepare may edit the parsed
// document.
func (p *pageData) convertWith(md goldmark.Markdown, s, salt string, prepare func(doc ast.Node, src []byte)) template.HTML {
	// Rendering is sequential per page; the footnote renderer reads the prefix
	// through its closure (blockMarkdown).
	p.footnotePrefix = footnoteIDPrefix(salt, s)
	viewSegments := func(source string) []text.Segment {
		var protected []text.Segment
		if md == p.markdown().panel || md == p.markdown().reply {
			src := []byte(source)
			doc := md.Parser().Parse(text.NewReader(src))
			_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
				if v, ok := n.(*wsViewBlock); ok && entering {
					for i := 0; i < v.Lines().Len(); i++ {
						protected = append(protected, v.Lines().At(i))
					}
					return ast.WalkSkipChildren, nil
				}
				return ast.WalkContinue, nil
			})
		}
		return protected
	}
	var refParser parser.Parser
	if md == p.markdown().viewArticle || md == p.markdown().viewArticleInline {
		refParser = md.Parser()
	}
	refs := prepareReferenceText(s, p.References, viewSegments(s), refParser)
	// Reparse view segments after reference masking: marker lengths change offsets.
	var actionProtected []text.Segment
	if strings.Contains(refs.Source, "<ws:act") {
		actionProtected = viewSegments(refs.Source)
	}
	acts := prepareActionText(refs.Source, actionProtected, refParser)
	prefix := ""
	if refs.prefix != "" || acts.prefix != "" || p.replyViewKey != "" {
		prefix = "WSWREFTOKEN"
		decoded := stdhtml.UnescapeString(s)
		for strings.Contains(s, prefix) || strings.Contains(decoded, prefix) {
			prefix += "X"
		}
		prefix += "TRUST"
	}
	p.refTrustPrefix = prefix
	s = acts.Source
	var buf bytes.Buffer
	var err error
	if prepare == nil {
		err = md.Convert([]byte(s), &buf)
	} else {
		src := []byte(s)
		doc := md.Parser().Parse(text.NewReader(src))
		prepare(doc, src)
		err = md.Renderer().Render(&buf, src, doc)
	}
	if err != nil {
		// Convert fails only on a writer error, which a bytes.Buffer never
		// returns; escaped text is the safe fallback all the same.
		return template.HTML(template.HTMLEscapeString(s))
	}
	if md == p.markdown().recapInline {
		fragment := acts.restoreHTMLWith(strings.TrimRight(buf.String(), "\n"), p.enclosingControls, func(t ActionToken, _ bool) string {
			return stdhtml.EscapeString(t.Label)
		})
		return template.HTML(refs.restoreHTMLWith(fragment, p.enclosingControls, func(ref Reference, _ bool) string {
			return stdhtml.EscapeString(ref.Label)
		}))
	}
	fragment := acts.restoreHTMLWith(strings.TrimRight(buf.String(), "\n"), p.enclosingControls, p.renderAction)
	return template.HTML(refs.restoreHTMLWith(fragment, p.enclosingControls, func(ref Reference, inLink bool) string {
		return referenceHTML(ref, inLink, p.trusted, p.refTrustPrefix)
	}))
}
