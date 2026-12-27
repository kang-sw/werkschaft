package wswhiteboard

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type replyView struct {
	source               string
	actToken             string
	mermaid, math, chart bool
}

func (p *pageData) replyMarkdown() goldmark.Markdown {
	md := p.markdown()
	if md.reply == nil {
		md.reply = blockMarkdown(p, true, true)
	}
	return md.reply
}

// frameDocument is shared by board and reply frames; ownership attributes stay
// on the host placeholder, never in authored markup.
func (p *pageData) frameDocument(key string, body template.HTML, stale, mermaid, math, chart, view bool, a *pageAssets, bodyAt string) string {
	var doc strings.Builder
	doc.WriteString(frameDocStart + `<head><meta charset="utf-8"><meta name="wb-doc-key" content="` + template.HTMLEscapeString(key) + `"><base target="_blank"><link rel="stylesheet" href="` + a.frameCSSFile.name + `">`)
	if view {
		doc.WriteString(`<link rel="stylesheet" href="` + a.viewCSSFile.name + `">`)
	}
	if bodyAt != "" {
		doc.WriteString(`<meta name="wb-body-at" data-body-at="` + template.HTMLEscapeString(bodyAt) + `">`)
	}
	doc.WriteString(`</head><body class="doc-frame"><div class="doc-body md` + staleClass(stale) + `">`)
	doc.WriteString(string(body))
	// This opaque-origin frame cannot reach the host's wsT or cookie-gated
	// assets. Its fixed public subset uses the same exemption as frameJSFile.
	lang := p.Lang
	if !wsi18n.Supported(lang) {
		lang = wsi18n.Default
	}
	doc.WriteString(`</div><script src="` + a.frameI18nFiles[lang].name + `"></script><script src="` + a.frameJSFile.name + `"></script>`)
	if mermaid {
		doc.WriteString(`<script src="` + template.HTMLEscapeString(p.MermaidFile()) + `"></script><script>` + string(a.mermaidInit) + `</script>`)
	}
	if math {
		doc.WriteString(`<script src="` + template.HTMLEscapeString(p.KaTeXFile()) + `"></script><script>` + string(a.mathInit) + `</script>`)
	}
	if chart && view && a.chartJSFile.name != "" {
		doc.WriteString(`<script src="` + a.chartJSFile.name + `"></script>`)
	}
	if view && a.viewJSFile.name != "" {
		doc.WriteString(`<script src="` + a.viewJSFile.name + `"></script>`)
	}
	doc.WriteString(`</body></html>`)
	return doc.String()
}

func (p *pageData) replyViewIndex(marker string) (int, bool) {
	if p.replyViewKey == "" || p.refTrustPrefix == "" {
		return 0, false
	}
	n, ok := strings.CutPrefix(marker, p.refTrustPrefix+"V")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(n)
	return i, err == nil && i >= 0 && i < len(p.replyViews) && strconv.Itoa(i) == n
}

func (p *pageData) expandReplyViews(fragment template.HTML) template.HTML {
	if len(p.replyViews) == 0 {
		return fragment
	}
	a := p.assets
	if a == nil {
		loaded, err := loadAssetsFor(wsdevassets.Current())
		if err != nil {
			return fragment
		}
		a = loaded
		p.assets = a
	}
	result := string(fragment)
	for i, v := range p.replyViews {
		key := fmt.Sprintf("%s:%d", p.replyViewKey, i)
		doc := p.frameDocument(key, viewActionPayload(v.source, "", v.actToken), false, v.mermaid, v.math, v.chart, true, a, "")
		esc := template.HTMLEscapeString
		frame := `<div class="doc-frame" title="` + esc(key) + `" data-doc="` + esc(key) + `" data-doc-key="` + esc(key) + `" data-sandbox="` + frameSandbox + `" data-srcdoc="` + esc(doc) + `"></div>`
		marker := `<div data-wbref="` + p.refTrustPrefix + "V" + strconv.Itoa(i) + `"></div>`
		result = strings.ReplaceAll(result, marker, frame)
	}
	return template.HTML(result)
}

func hasWSViewCandidate(s string) bool {
	return strings.Contains(strings.ToLower(s), "<ws:view")
}

// rationaleField renders an item's wb:why through the sandboxed ws:view
// pipeline while keeping ws:act disabled and leaving itemField unchanged for
// options, recommendations, and topic recaps.
func (p *pageData) rationaleField(s, salt, viewKey string) template.HTML {
	if viewKey == "" || !hasWSViewCandidate(s) {
		return p.itemField(s, salt)
	}
	prevKey, prevViews := p.replyViewKey, p.replyViews
	prevHasView, prevVM, prevVMath, prevVChart := p.hasView, p.viewMermaid, p.viewMath, p.viewChart
	prevAllow := p.allowActions
	prevRefPrefix := p.refTrustPrefix
	p.trusted = &[]trustedTarget{}
	p.replyViewKey, p.replyViews = viewKey, nil
	p.hasView, p.viewMermaid, p.viewMath, p.viewChart = false, false, false, false
	p.allowActions = false
	defer func() {
		p.trusted = nil
		p.replyViewKey, p.replyViews = prevKey, prevViews
		p.hasView, p.viewMermaid, p.viewMath, p.viewChart = prevHasView, prevVM, prevVMath, prevVChart
		p.allowActions = prevAllow
		p.refTrustPrefix = prevRefPrefix
	}()
	html := p.sanitizeReply(string(p.convertWith(p.replyMarkdown(), s, salt, nil)), salt)
	return p.expandReplyViews(html)
}

// splitRationaleViews separates column-0 <ws:view> blocks from inline prose
// using the shared block parser so fenced code blocks and indented examples
// stay prose while real view blocks render outside <label> on ack/check rows.
func splitRationaleViews(s string) (prose, views string) {
	if !hasWSViewCandidate(s) {
		return s, ""
	}
	src := []byte(s)
	doc := panelDiffParser.Parse(text.NewReader(src))
	type byteRange struct{ start, stop int }
	var ranges []byteRange
	var viewBlocks []string
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if v, ok := n.(*wsViewBlock); ok {
			if ln := v.Lines().Len(); ln > 0 {
				ranges = append(ranges, byteRange{start: v.Lines().At(0).Start, stop: v.Lines().At(ln - 1).Stop})
				viewBlocks = append(viewBlocks, v.source(src))
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	if len(ranges) == 0 {
		return s, ""
	}
	var proseBuf strings.Builder
	pos := 0
	for _, r := range ranges {
		if r.start > pos {
			proseBuf.WriteString(s[pos:r.start])
		}
		if r.stop > pos {
			pos = r.stop
		}
	}
	if pos < len(s) {
		proseBuf.WriteString(s[pos:])
	}
	var viewsBuf strings.Builder
	for i, blk := range viewBlocks {
		if i > 0 {
			viewsBuf.WriteString("\n\n")
		}
		viewsBuf.WriteString(strings.TrimRight(blk, "\n"))
	}
	return proseBuf.String(), viewsBuf.String()
}
