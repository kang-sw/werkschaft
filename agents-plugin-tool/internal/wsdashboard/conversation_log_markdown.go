package wsdashboard

import (
	"bytes"
	"html"
	"html/template"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	conversationLogMDOnce sync.Once
	conversationLogMD     goldmark.Markdown
)

func getConversationLogMarkdown() goldmark.Markdown {
	conversationLogMDOnce.Do(func() {
		// Inline-only pipeline: ParagraphParser alone keeps list markers,
		// headings, blockquotes, fences, and raw HTML literal and escaped
		// (no RawHTMLParser, no html.WithUnsafe).
		p := parser.NewParser(
			parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
			parser.WithInlineParsers(
				util.Prioritized(parser.NewCodeSpanParser(), 100),
				util.Prioritized(parser.NewLinkParser(), 200),
				util.Prioritized(parser.NewAutoLinkParser(), 300),
				util.Prioritized(wswhiteboard.NewCJKEmphasisParser(), 500),
			),
		)
		conversationLogMD = goldmark.New(
			goldmark.WithParser(p),
			goldmark.WithExtensions(wswhiteboard.DoubleTildeStrikethrough, extension.Linkify),
			goldmark.WithRendererOptions(
				renderer.WithNodeRenderers(util.Prioritized(&conversationLogRenderer{}, 100)),
			),
		)
	})
	return conversationLogMD
}

// renderConversationLogMarkdown renders a committed .wbupdate-log string with
// safe inline Markdown (code spans, strong, emphasis, strikethrough, safe links,
// alt-text-only images) and interactive .wbref board references while escaping
// any raw HTML tags.
func renderConversationLogMarkdown(s string, lookup wswhiteboard.ReferenceLookup) template.HTML {
	if s == "" {
		return ""
	}
	md := getConversationLogMarkdown()
	refs := wswhiteboard.PrepareReferenceText(s, lookup)
	src := []byte(refs.Source)
	doc := md.Parser().Parse(text.NewReader(src))
	var buf bytes.Buffer
	if err := md.Renderer().Render(&buf, src, doc); err != nil {
		return template.HTML(template.HTMLEscapeString(s))
	}
	return refs.HTML(strings.TrimRight(buf.String(), "\n"))
}

type conversationLogRenderer struct{}

func (r *conversationLogRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindParagraph, r.renderParagraph)
	reg.Register(ast.KindLink, r.renderLink)
	reg.Register(ast.KindAutoLink, r.renderAutoLink)
	reg.Register(ast.KindImage, r.renderImage)
}

func (r *conversationLogRenderer) renderParagraph(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering && n.PreviousSibling() != nil {
		_ = w.WriteByte(' ')
	}
	return ast.WalkContinue, nil
}

func decodeLogDestination(raw []byte) string {
	v := util.UnescapePunctuations(raw)
	v = util.ResolveNumericReferences(v)
	return string(util.ResolveEntityNames(v))
}

func (r *conversationLogRenderer) renderLink(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	href, ok := safePreviewHref(decodeLogDestination(n.Destination))
	if !ok {
		return ast.WalkContinue, nil
	}
	if entering {
		_, _ = w.WriteString(`<a href="` + html.EscapeString(href) + `" target="_blank" rel="noopener noreferrer">`)
	} else {
		_, _ = w.WriteString(`</a>`)
	}
	return ast.WalkContinue, nil
}

func (r *conversationLogRenderer) renderAutoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	label := string(n.Label(source))
	rawURL := string(n.URL(source))
	if n.AutoLinkType == ast.AutoLinkEmail {
		rawURL = "mailto:" + rawURL
	}
	if href, ok := safePreviewHref(rawURL); ok {
		_, _ = w.WriteString(`<a href="` + html.EscapeString(href) + `" target="_blank" rel="noopener noreferrer">` + html.EscapeString(label) + `</a>`)
	} else {
		_, _ = w.WriteString(html.EscapeString(label))
	}
	return ast.WalkSkipChildren, nil
}

func (r *conversationLogRenderer) renderImage(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	alt := extractPlainText(source, node)
	_, _ = w.WriteString(html.EscapeString(alt))
	return ast.WalkSkipChildren, nil
}
