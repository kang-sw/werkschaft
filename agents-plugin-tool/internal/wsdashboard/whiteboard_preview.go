package wsdashboard

import (
	"bytes"
	"html"
	"html/template"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	panelPreviewMaxNonEmptyLines = 12
	panelPreviewMaxRunes         = 720
	panelPreviewMaxAltRunes      = 40
	panelPreviewMaxSrcRunes      = 120

	previewSentinelOpen  = "\uE000WSB:"
	previewSentinelClose = "\uE001"
)

type previewLabels struct {
	html, svg, image, diagram, mockup, chart, chartUpdated, diagramUpdated string
}

func loadPreviewLabels(lang string) previewLabels {
	return previewLabels{
		html:           wsi18n.T(lang, "entry.whiteboard.preview.html"),
		svg:            wsi18n.T(lang, "entry.whiteboard.preview.svg"),
		image:          wsi18n.T(lang, "entry.whiteboard.preview.image"),
		diagram:        wsi18n.T(lang, "entry.whiteboard.preview.diagram"),
		mockup:         wsi18n.T(lang, "entry.whiteboard.preview.mockup"),
		chart:          wsi18n.T(lang, "entry.whiteboard.preview.chart"),
		chartUpdated:   wsi18n.T(lang, "entry.whiteboard.preview.chart_updated"),
		diagramUpdated: wsi18n.T(lang, "entry.whiteboard.preview.diagram_updated"),
	}
}

var (
	mockupSnapshotLine = regexp.MustCompile("^Interactive HTML mockup snapshot from `([^`]+)`(?: \\(`([^`]+)`\\))?\\.?$")
	previewImageMeta   = regexp.MustCompile(`\x{E000}WSB:img:([^\x{E001}]*)\x{E001}`)

	previewVoidTags = map[string]bool{
		"area": true, "base": true, "br": true, "col": true, "embed": true,
		"hr": true, "img": true, "input": true, "link": true, "meta": true,
		"source": true, "track": true, "wbr": true,
	}
	previewRawOpaqueTags = map[string]bool{
		"script": true, "style": true, "canvas": true, "iframe": true,
		"object": true, "embed": true, "textarea": true, "xmp": true,
		"title": true, "noscript": true, "noembed": true, "template": true,
		"wb:raw": true,
	}
	previewDroppedHTMLTags = map[string]bool{
		"script": true, "style": true, "svg": true, "canvas": true, "iframe": true,
		"frame": true, "frameset": true, "object": true, "embed": true, "applet": true,
		"img": true, "picture": true, "source": true, "video": true, "audio": true,
		"track": true, "form": true, "textarea": true, "select": true, "button": true,
		"noscript": true, "template": true, "meta": true, "link": true, "base": true,
		"head": true, "xmp": true,
	}
	previewKeptHTMLTags = map[string]bool{
		"p": true, "br": true, "hr": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
		"ul": true, "ol": true, "li": true,
		"blockquote": true, "pre": true, "code": true,
		"strong": true, "em": true, "del": true, "b": true, "i": true, "s": true,
		"a": true, "span": true,
		"table": true, "thead": true, "tbody": true, "tr": true, "th": true, "td": true,
	}
)

var (
	previewParserOnce sync.Once
	previewParser     goldmark.Markdown
)

// previewIndentedParagraph matches the whiteboard prose rule: indentation
// alone never creates a code block or drops a paragraph after a blank line.
type previewIndentedParagraph struct{ parser.BlockParser }

func (previewIndentedParagraph) CanAcceptIndentedLine() bool { return true }

func getPreviewMarkdown() goldmark.Markdown {
	previewParserOnce.Do(func() {
		// Standard block & inline parsers excluding HTML blocks/inline HTML and mermaid;
		// html.WithUnsafe() is intentionally omitted as defense-in-depth.
		blocks := []util.PrioritizedValue{
			util.Prioritized(parser.NewSetextHeadingParser(), 100),
			util.Prioritized(parser.NewThematicBreakParser(), 200),
			util.Prioritized(parser.NewListParser(), 300),
			util.Prioritized(parser.NewListItemParser(), 400),
			util.Prioritized(parser.NewATXHeadingParser(), 600),
			util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
			util.Prioritized(parser.NewBlockquoteParser(), 800),
			util.Prioritized(previewIndentedParagraph{parser.NewParagraphParser()}, 1000),
		}
		inlines := []util.PrioritizedValue{
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.NewLinkParser(), 200),
			util.Prioritized(parser.NewAutoLinkParser(), 300),
			util.Prioritized(wswhiteboard.NewCJKEmphasisParser(), 500),
		}
		previewParser = goldmark.New(
			goldmark.WithParser(parser.NewParser(
				parser.WithBlockParsers(blocks...),
				parser.WithInlineParsers(inlines...),
				parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
			)),
			goldmark.WithExtensions(extension.Table, wswhiteboard.DoubleTildeStrikethrough, extension.TaskList),
			goldmark.WithRendererOptions(
				renderer.WithNodeRenderers(util.Prioritized(&panelPreviewRenderer{}, 100)),
			),
		)
	})
	return previewParser
}

func normalizePreviewInput(payload string) string {
	clean := strings.NewReplacer(
		"\r\n", "\n",
		"\r", "\n",
		previewSentinelOpen, "",
		previewSentinelClose, "",
		"\uE000", "",
		"\uE001", "",
		"\x00", "",
	).Replace(payload)
	return trimLeadingBlankLines(clean)
}

func isMockupSnapshotPayload(payload string) bool {
	clean := normalizePreviewInput(payload)
	if clean == "" {
		return false
	}
	firstLine, _, _ := strings.Cut(clean, "\n")
	return mockupSnapshotLine.MatchString(strings.TrimSpace(firstLine))
}

func previewHasVisibleText(fragment string) bool {
	z := xhtml.NewTokenizer(strings.NewReader(fragment))
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return false
		case xhtml.TextToken:
			if strings.TrimSpace(string(z.Text())) != "" {
				return true
			}
		}
	}
}

// whiteboardPanelPreview builds a bounded, sanitized HTML preview of a committed
// whiteboard panel payload for chat update cards. No heavy or unsafe elements
// (<img>, <svg>, <canvas>, <script>, <iframe>, <style>, <pre class="mermaid">)
// are ever emitted.
func whiteboardPanelPreview(payload, lang string, lookups ...wswhiteboard.ReferenceLookup) template.HTML {
	clean := normalizePreviewInput(payload)
	if strings.TrimSpace(clean) == "" {
		return ""
	}
	labels := loadPreviewLabels(lang)

	var prefixHTML strings.Builder
	firstLine, rest, hasMore := strings.Cut(clean, "\n")
	if m := mockupSnapshotLine.FindStringSubmatch(strings.TrimSpace(firstLine)); m != nil {
		src := strings.TrimSpace(m[1])
		prefixHTML.WriteString(`<p><span class="wbupdate-preview-badge">`)
		prefixHTML.WriteString(html.EscapeString(labels.mockup))
		prefixHTML.WriteString(`</span> <code>`)
		prefixHTML.WriteString(html.EscapeString(truncateRunes(src, panelPreviewMaxSrcRunes)))
		prefixHTML.WriteString(`</code></p>`)
		if !hasMore || strings.TrimSpace(rest) == "" {
			return template.HTML(prefixHTML.String())
		}
		clean = trimLeadingBlankLines(rest)
	}

	sliced := preSlicePanelPayload(replacePreviewViews(clean), panelPreviewMaxNonEmptyLines, panelPreviewMaxRunes)
	var lookup wswhiteboard.ReferenceLookup
	if len(lookups) > 0 {
		lookup = lookups[0]
	}
	acts := wswhiteboard.PrepareActionText(sliced)
	refs := wswhiteboard.PrepareReferenceText(acts.Source, lookup)
	prepared := collapseAdjacentSentinels(replacePreviewFragments(refs.Source, func(fragment string) string {
		return strings.TrimSpace(refs.RetainMarkers(fragment) + " " + acts.RetainMarkers(fragment))
	}))

	var rawBuf bytes.Buffer
	if err := getPreviewMarkdown().Convert([]byte(prepared), &rawBuf); err != nil {
		return template.HTML(prefixHTML.String())
	}

	rendered := substituteSentinels(rawBuf.String(), labels)
	if prefixHTML.Len() > 0 {
		rendered = prefixHTML.String() + "\n" + rendered
	}
	return refs.HTML(string(sanitizePreviewHTML(string(acts.HTML(rendered)))))
}

// whiteboardPanelRevisionPreview renders an Option 1 semantic changed-block
// preview (quiet location kicker + changed content blocks) for a partial panel
// update, falling back to whiteboardPanelPreview whenever the diff does not
// qualify or sanitizes to empty text.
func whiteboardPanelRevisionPreview(effect wswhiteboard.Effect, prior wswhiteboard.PanelPriorRevision, lang string, lookups ...wswhiteboard.ReferenceLookup) template.HTML {
	if !prior.HasPrior || prior.EntryID == "" || prior.Mockup || isMockupSnapshotPayload(effect.After) {
		return whiteboardPanelPreview(effect.After, lang, lookups...)
	}
	summary, ok := wswhiteboard.SummarizePanelRevision(
		wswhiteboard.Entry{ID: prior.EntryID, Kind: wswhiteboard.EntryPanel, PanelID: effect.PanelID, Text: prior.Text},
		wswhiteboard.Entry{ID: effect.EntryID, Kind: wswhiteboard.EntryPanel, PanelID: effect.PanelID, Text: effect.After},
	)
	if !ok || summary == nil || len(summary.Blocks) == 0 {
		return whiteboardPanelPreview(effect.After, lang, lookups...)
	}
	labels := loadPreviewLabels(lang)
	var lookup wswhiteboard.ReferenceLookup
	if len(lookups) > 0 {
		lookup = lookups[0]
	}

	const blockSep = "\n\n" + previewSentinelOpen + "blksep" + previewSentinelClose + "\n\n"
	var mdInputs []string
	for _, block := range summary.Blocks {
		if block.VisualKind == wswhiteboard.PanelRevisionVisualNone {
			mdInputs = append(mdInputs, normalizePreviewInput(block.Markdown))
		}
	}
	var acts wswhiteboard.ActionText
	var refs wswhiteboard.ReferenceText
	var mdParts []string
	if len(mdInputs) > 0 {
		joined := strings.Join(mdInputs, blockSep)
		acts = wswhiteboard.PrepareActionText(joined)
		refs = wswhiteboard.PrepareReferenceText(acts.Source, lookup)
		mdParts = strings.Split(refs.Source, blockSep)
		if len(mdParts) != len(mdInputs) {
			return whiteboardPanelPreview(effect.After, lang, lookups...)
		}
	}

	var kickerHTML string
	if summary.Kicker != "" || summary.OtherChanges > 0 {
		var kb strings.Builder
		kb.WriteString(`<p class="wbupdate-preview-kicker">`)
		if summary.Kicker != "" {
			kb.WriteString(html.EscapeString(summary.Kicker))
		}
		if summary.OtherChanges > 0 {
			if summary.Kicker != "" {
				kb.WriteString(`<span class="wbupdate-preview-kicker-sep">·</span>`)
			}
			kb.WriteString(html.EscapeString(wsi18n.Plural(lang, "entry.whiteboard.preview.other_changes", summary.OtherChanges)))
		}
		kb.WriteString("</p>")
		kickerHTML = string(sanitizePreviewHTML(kb.String()))
	}

	isSingleBullet := func(s string) bool {
		if strings.Contains(s, "\n") {
			return false
		}
		trimmed := strings.TrimLeft(s, " \t")
		return strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ")
	}

	var body strings.Builder
	var mdRun []string
	hasBlock := false
	flushMD := func() {
		if len(mdRun) == 0 {
			return
		}
		var chunk strings.Builder
		for i, part := range mdRun {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if chunk.Len() > 0 {
				if isSingleBullet(strings.TrimSpace(mdRun[i-1])) && isSingleBullet(part) {
					chunk.WriteByte('\n')
				} else {
					chunk.WriteString("\n\n")
				}
			}
			chunk.WriteString(part)
		}
		mdRun = mdRun[:0]
		if chunk.Len() == 0 {
			return
		}
		sliced := preSlicePanelPayload(replacePreviewViews(chunk.String()), panelPreviewMaxNonEmptyLines, panelPreviewMaxRunes)
		prepared := collapseAdjacentSentinels(replacePreviewFragments(sliced, func(fragment string) string {
			return strings.TrimSpace(refs.RetainMarkers(fragment) + " " + acts.RetainMarkers(fragment))
		}))
		var rawBuf bytes.Buffer
		if err := getPreviewMarkdown().Convert([]byte(prepared), &rawBuf); err != nil {
			return
		}
		out := substituteSentinels(rawBuf.String(), labels)
		if strings.TrimSpace(out) == "" {
			return
		}
		rendered := string(refs.HTML(string(sanitizePreviewHTML(string(acts.HTML(out))))))
		if strings.TrimSpace(rendered) != "" {
			body.WriteString(rendered)
			body.WriteByte('\n')
			hasBlock = true
		}
	}

	mdIdx := 0
	for _, block := range summary.Blocks {
		switch block.VisualKind {
		case wswhiteboard.PanelRevisionVisualChart, wswhiteboard.PanelRevisionVisualMermaid:
			flushMD()
			badgeText := labels.chart
			statusText := labels.chartUpdated
			if block.VisualKind == wswhiteboard.PanelRevisionVisualMermaid {
				badgeText = labels.diagram
				statusText = labels.diagramUpdated
			}
			body.WriteString(`<p><span class="wbupdate-preview-badge">`)
			body.WriteString(html.EscapeString(badgeText))
			body.WriteString(`</span> <span class="wbupdate-preview-alt">`)
			if title := strings.TrimSpace(block.VisualTitle); title != "" {
				body.WriteString(html.EscapeString(title))
				body.WriteString(`</span> — `)
				body.WriteString(html.EscapeString(statusText))
			} else {
				body.WriteString(html.EscapeString(statusText))
				body.WriteString(`</span>`)
			}
			body.WriteString("</p>\n")
			hasBlock = true
		default:
			mdRun = append(mdRun, mdParts[mdIdx])
			mdIdx++
		}
	}
	flushMD()
	bodyOut := strings.TrimSpace(body.String())
	if !hasBlock || !previewHasVisibleText(bodyOut) {
		return whiteboardPanelPreview(effect.After, lang, lookups...)
	}
	if kickerHTML != "" {
		return template.HTML(kickerHTML + "\n" + bodyOut)
	}
	return template.HTML(bodyOut)
}

// replacePreviewViews projects only physical-line ws:view blocks, matching the
// board parser. Code fences and multiline code spans remain literal examples.
func replacePreviewViews(s string) string {
	var out strings.Builder
	var fence byte
	var fenceLen int
	var backticks wswhiteboard.BacktickClosers
	lineStart := true
	for i := 0; i < len(s); {
		if lineStart {
			stop := strings.IndexByte(s[i:], '\n')
			if stop < 0 {
				stop = len(s) - i
			}
			line := s[i : i+stop]
			if fenceLen > 0 {
				if wswhiteboard.IsFenceClose(line, fence, fenceLen) {
					fenceLen = 0
				}
				out.WriteString(line)
				i += stop
				if i < len(s) {
					out.WriteByte('\n')
					i++
				}
				continue
			}
			if ch, n, _, ok := wswhiteboard.ParseFenceOpen(line); ok {
				fence, fenceLen = ch, n
				out.WriteString(line)
				i += stop
				if i < len(s) {
					out.WriteByte('\n')
					i++
				}
				continue
			}
			const open = "<ws:view"
			if len(s)-i >= len(open) && strings.EqualFold(s[i:i+len(open)], open) &&
				(len(s)-i == len(open) || strings.ContainsRune(" \t\n/>", rune(s[i+len(open)]))) {
				end := len(s)
				_, _, tagEnd, selfClosing, ok := parseHTMLTagAt(s, i)
				if ok {
					if selfClosing {
						end = tagEnd
					} else if closeEnd, found := findBalancedTagEnd(s, tagEnd, "ws:view"); found {
						end = closeEnd
					}
				}
				if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n\n") {
					if !strings.HasSuffix(out.String(), "\n") {
						out.WriteByte('\n')
					}
					out.WriteByte('\n')
				}
				out.WriteString(previewViewSummary(s[i:end]))
				// Keep following prose outside the block in a separate paragraph.
				out.WriteString("\n\n")
				i = end
				lineStart = i > 0 && s[i-1] == '\n'
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) && wswhiteboard.IsASCIIPunct(s[i+1]) {
			out.WriteString(s[i : i+2])
			i += 2
			lineStart = false
			continue
		}
		if s[i] == '`' {
			n := 1
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			if end, ok := backticks.Find(s, i+n, n); ok {
				out.WriteString(s[i:end])
				i = end
				lineStart = i > 0 && s[i-1] == '\n'
				continue
			}
			out.WriteString(s[i : i+n])
			i += n
			lineStart = false
			continue
		}
		lineStart = s[i] == '\n'
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

// previewViewSummary never renders a view or collects its body. The tokenizer
// decodes each metadata value once; Markdown punctuation is then escaped so a
// title cannot become a reference, link, image, HTML fragment or second entity.
func previewViewSummary(source string) string {
	const (
		eyebrowLimit  = 48
		titleLimit    = 120
		subtitleLimit = 160
		leadLimit     = 240
	)
	var eyebrow, title, subtitle, diagram string
	lead := summaryTextBuf{limit: leadLimit}
	articleSeen, leadSeen, inLead := false, false, false
	skip := ""
	acts := wswhiteboard.PrepareActionText(source)
	source = string(acts.HTML(acts.Source))
	z := xhtml.NewTokenizer(strings.NewReader(source))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		if tt == xhtml.TextToken {
			if inLead && skip == "" {
				lead.add(string(z.Text()))
			}
			continue
		}
		if tt != xhtml.StartTagToken && tt != xhtml.SelfClosingTagToken && tt != xhtml.EndTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		tag := string(name)
		if skip != "" {
			if tt == xhtml.EndTagToken && tag == skip {
				skip = ""
			}
			continue
		}
		if tt == xhtml.EndTagToken {
			if tag == "v:lead" {
				inLead = false
			}
			if inLead && previewSummaryBlock(tag) {
				lead.addSpace()
			}
			continue
		}
		if previewDroppedHTMLTags[tag] || previewRawOpaqueTags[tag] {
			if inLead {
				lead.addSpace()
			}
			if tt != xhtml.SelfClosingTagToken && !previewVoidTags[tag] {
				skip = tag
			}
			continue
		}
		isArticle := tag == "v:article" && !articleSeen
		isDiagram := (tag == "v:mermaid" || tag == "v:chart") && diagram == ""
		for hasAttr {
			key, value, more := z.TagAttr()
			hasAttr = more
			if isArticle {
				switch string(key) {
				case "eyebrow":
					eyebrow = previewSummaryText(string(value), eyebrowLimit)
				case "title":
					title = previewSummaryText(string(value), titleLimit)
				case "subtitle":
					subtitle = previewSummaryText(string(value), subtitleLimit)
				}
			}
			if isDiagram && string(key) == "title" {
				diagram = previewSummaryText(string(value), titleLimit)
			}
		}
		if (tag == "v:mermaid" || tag == "v:chart") && inLead {
			lead.addSpace()
		}
		if (tag == "v:mermaid" || tag == "v:chart") && tt != xhtml.SelfClosingTagToken {
			skip = tag
		}
		articleSeen = articleSeen || isArticle
		if tag == "v:lead" && !leadSeen {
			leadSeen = true
			inLead = tt != xhtml.SelfClosingTagToken
		} else if inLead && previewSummaryBlock(tag) {
			lead.addSpace()
		}
	}
	leadText := lead.String()
	badge := "html"
	if diagram != "" && eyebrow == "" && title == "" && subtitle == "" && leadText == "" {
		badge = "diagram"
	}
	esc := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r < 128 && wswhiteboard.IsASCIIPunct(byte(r)) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	var out strings.Builder
	out.WriteString(sentinelToken(badge))
	header, bold := "", false
	switch {
	case eyebrow != "" && title != "":
		out.WriteString(" " + esc(eyebrow) + " ·")
		header, bold = title, true
	case title != "":
		header, bold = title, true
	case eyebrow != "":
		header, bold = eyebrow, true
	case diagram != "":
		header, bold, diagram = diagram, true, ""
	case subtitle != "":
		header, subtitle = subtitle, ""
	case leadText != "":
		header, leadText = leadText, ""
	}
	if header != "" {
		out.WriteByte(' ')
		if bold {
			out.WriteString("**")
		}
		out.WriteString(esc(header))
		if bold {
			out.WriteString("**")
		}
	}
	for _, field := range []string{subtitle, leadText, diagram} {
		if field != "" {
			out.WriteString("\n\n" + esc(field))
		}
	}
	bounded := preSlicePanelPayload(out.String(), panelPreviewMaxNonEmptyLines, panelPreviewMaxRunes)
	trailing := len(bounded) - len(strings.TrimRight(bounded, "\\"))
	if trailing%2 != 0 {
		bounded = bounded[:len(bounded)-1]
	}
	return bounded
}

func previewSummaryBlock(tag string) bool {
	switch tag {
	case "br", "hr", "p", "div", "li", "tr", "td", "th", "h1", "h2", "h3", "h4", "h5", "h6":
		return true
	}
	return false
}

type summaryTextBuf struct {
	out          strings.Builder
	runes, limit int
	space, full  bool
}

func (b *summaryTextBuf) addSpace() { b.space = b.out.Len() > 0 }

func (b *summaryTextBuf) add(s string) {
	for _, r := range s {
		if b.full {
			return
		}
		if r == '\uE000' || r == '\uE001' {
			continue
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			b.addSpace()
			continue
		}
		if b.space {
			b.out.WriteByte(' ')
			b.runes++
			b.space = false
		}
		b.out.WriteRune(r)
		b.runes++
		b.full = b.runes > b.limit
	}
}

func (b *summaryTextBuf) String() string {
	if b.full {
		return truncateRunes(b.out.String(), b.limit)
	}
	return b.out.String()
}

func previewSummaryText(s string, limit int) string {
	b := summaryTextBuf{limit: limit}
	b.add(s)
	return b.String()
}

func trimLeadingBlankLines(s string) string {
	for {
		line, rest, hasLF := strings.Cut(s, "\n")
		if strings.TrimSpace(line) != "" {
			return s
		}
		if !hasLF {
			return ""
		}
		s = rest
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			if maxRunes > 1 {
				// Rewind one rune to keep total display width <= maxRunes.
				prev := idx
				for i := range s[:idx] {
					prev = i
				}
				return strings.TrimRightFunc(s[:prev], unicode.IsSpace) + "…"
			}
			return "…"
		}
		count++
	}
	return s
}

// preSlicePanelPayload keeps at most maxLines non-empty lines and maxRunes UTF-8
// runes from s, closing any still-open fenced code block cleanly.
func preSlicePanelPayload(s string, maxLines, maxRunes int) string {
	var out strings.Builder
	nonEmpty := 0
	runes := 0
	var fenceChar byte
	fenceLen := 0

	rest := s
	for len(rest) > 0 && nonEmpty < maxLines && runes < maxRunes {
		var line string
		if idx := strings.IndexByte(rest, '\n'); idx >= 0 {
			line = rest[:idx]
			rest = rest[idx+1:]
		} else {
			line = rest
			rest = ""
		}

		isBlank := strings.TrimSpace(line) == ""
		if out.Len() > 0 {
			if runes+1 >= maxRunes {
				break
			}
			out.WriteByte('\n')
			runes++
		}

		lineRunes := utf8.RuneCountInString(line)
		rem := maxRunes - runes
		if lineRunes > rem {
			line = sliceRunes(line, rem)
			if lastOpen := strings.LastIndex(line, "\uE000"); lastOpen >= 0 && !strings.Contains(line[lastOpen:], "\uE001") {
				line = strings.TrimRight(line[:lastOpen], " \t")
			}
			lineRunes = utf8.RuneCountInString(line)
		}
		out.WriteString(line)
		runes += lineRunes
		if !isBlank {
			nonEmpty++
		}

		if fenceLen == 0 {
			if ch, n, _, ok := wswhiteboard.ParseFenceOpen(line); ok {
				fenceChar, fenceLen = ch, n
			}
		} else if wswhiteboard.IsFenceClose(line, fenceChar, fenceLen) {
			fenceChar, fenceLen = 0, 0
		}
	}

	if fenceLen > 0 {
		out.WriteByte('\n')
		out.WriteString(strings.Repeat(string(fenceChar), fenceLen))
	}
	return out.String()
}

func sliceRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}

func isMermaidInfo(info string) bool {
	fields := strings.Fields(strings.ToLower(info))
	return len(fields) > 0 && fields[0] == "mermaid"
}

func sentinelToken(kind string) string {
	return previewSentinelOpen + kind + previewSentinelClose
}

// replacePreviewFragments preserves non-mermaid fenced code blocks and inline
// backtick spans while replacing mermaid fences and HTML/SVG/script/canvas/<wb:raw>
// fragments with sentinel markers.
func replacePreviewFragments(s string, retain ...func(string) string) string {
	var out strings.Builder
	atLineStart := true
	var backticks wswhiteboard.BacktickClosers
	for i := 0; i < len(s); {
		if atLineStart {
			lineStop := i
			for lineStop < len(s) && s[lineStop] != '\n' {
				lineStop++
			}
			line := s[i:lineStop]
			if ch, n, info, ok := wswhiteboard.ParseFenceOpen(line); ok {
				next := lineStop
				if next < len(s) && s[next] == '\n' {
					next++
				}
				endPos := len(s)
				pos := next
				for pos < len(s) {
					nl := strings.IndexByte(s[pos:], '\n')
					var cur string
					var curEnd int
					if nl >= 0 {
						cur = s[pos : pos+nl]
						curEnd = pos + nl + 1
					} else {
						cur = s[pos:]
						curEnd = len(s)
					}
					if wswhiteboard.IsFenceClose(cur, ch, n) {
						endPos = curEnd
						break
					}
					pos = curEnd
				}
				if isMermaidInfo(info) {
					if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n\n") {
						if !strings.HasSuffix(out.String(), "\n") {
							out.WriteByte('\n')
						}
						out.WriteByte('\n')
					}
					out.WriteString(sentinelToken("diagram"))
					out.WriteString("\n\n")
				} else {
					out.WriteString(s[i:endPos])
				}
				i = endPos
				atLineStart = true
				continue
			}
		}

		b := s[i]
		if b == '\n' {
			out.WriteByte('\n')
			i++
			atLineStart = true
			continue
		}
		if b == '\\' && i+1 < len(s) && wswhiteboard.IsASCIIPunct(s[i+1]) {
			out.WriteString(s[i : i+2])
			i += 2
			atLineStart = false
			continue
		}
		if b == '`' {
			ticks := 0
			for i+ticks < len(s) && s[i+ticks] == '`' {
				ticks++
			}
			if closeEnd, ok := backticks.Find(s, i+ticks, ticks); ok {
				out.WriteString(s[i:closeEnd])
				atLineStart = strings.HasSuffix(s[i:closeEnd], "\n")
				i = closeEnd
				continue
			}
			out.WriteString(s[i : i+ticks])
			i += ticks
			atLineStart = false
			continue
		}
		if b == '<' {
			if kind, endIdx, isComment, ok := consumeHTMLFragment(s, i); ok {
				if !isComment {
					kept := ""
					if len(retain) > 0 {
						kept = retain[0](s[i:endIdx])
					}
					if kept != "" {
						out.WriteString(kept)
					} else {
						out.WriteString(sentinelToken(kind))
					}
				}
				atLineStart = endIdx > 0 && s[endIdx-1] == '\n'
				i = endIdx
				continue
			}
		}
		out.WriteByte(b)
		i++
		atLineStart = false
	}
	return out.String()
}

// consumeHTMLFragment matches raw HTML / SVG / <wb:raw> / comments starting at s[pos] == '<',
// excluding CommonMark autolinks and literal "<" comparisons.
func consumeHTMLFragment(s string, pos int) (kind string, end int, isComment, ok bool) {
	if strings.HasPrefix(s[pos:], "<!--") {
		if closeIdx := strings.Index(s[pos+4:], "-->"); closeIdx >= 0 {
			return "", pos + 4 + closeIdx + 3, true, true
		}
		return "", len(s), true, true
	}
	if strings.HasPrefix(s[pos:], "<!") && pos+2 < len(s) && isASCIILetter(s[pos+2]) {
		tagEnd, closed := findTagEnd(s, pos+2)
		if !closed {
			return "", 0, false, false
		}
		return "html", tagEnd, false, true
	}
	if isAutolinkAt(s, pos) {
		return "", 0, false, false
	}
	closing, tagName, tagEnd, selfClosing, matched := parseHTMLTagAt(s, pos)
	if !matched {
		return "", 0, false, false
	}
	lower := strings.ToLower(tagName)
	kind = "html"
	if lower == "svg" {
		kind = "svg"
	}
	if closing || selfClosing || previewVoidTags[lower] {
		return kind, tagEnd, false, true
	}
	if previewRawOpaqueTags[lower] {
		closeIdx, found := findClosingRawTag(s, tagEnd, lower)
		if !found {
			return kind, len(s), false, true
		}
		if lower == "wb:raw" {
			innerStart := tagEnd
			// Extract inner before </wb:raw> to detect wrapped <svg>.
			inner := s[innerStart:closeIdx]
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(inner)), "<svg") {
				kind = "svg"
			}
		}
		closeEnd, _ := findTagEnd(s, closeIdx+2+len(lower))
		return kind, closeEnd, false, true
	}
	if lower == "svg" {
		endIdx, found := findBalancedTagEnd(s, tagEnd, "svg")
		if !found {
			return "svg", len(s), false, true
		}
		return "svg", endIdx, false, true
	}
	if endIdx, found := findBalancedTagEnd(s, tagEnd, lower); found {
		return "html", endIdx, false, true
	}
	return "html", tagEnd, false, true
}

func isAutolinkAt(s string, pos int) bool {
	if pos+1 >= len(s) || s[pos] != '<' {
		return false
	}
	gt := strings.IndexAny(s[pos+1:], "<>\r\n \t")
	if gt <= 0 || s[pos+1+gt] != '>' {
		return false
	}
	inner := s[pos+1 : pos+1+gt]
	lower := strings.ToLower(inner)
	if strings.HasPrefix(lower, "wb:") {
		return false
	}
	for _, scheme := range []string{"http://", "https://", "mailto:", "ftp://", "ws://", "wss://"} {
		if strings.HasPrefix(lower, scheme) {
			return true
		}
	}
	if at := strings.IndexByte(inner, '@'); at > 0 && at < len(inner)-1 && strings.Contains(inner[at+1:], ".") && !strings.Contains(inner, ":") {
		return true
	}
	return false
}

func parseHTMLTagAt(s string, pos int) (closing bool, name string, end int, selfClosing, ok bool) {
	i := pos + 1
	if i < len(s) && s[i] == '/' {
		closing = true
		i++
	}
	if i >= len(s) || !isASCIILetter(s[i]) {
		return false, "", 0, false, false
	}
	nameStart := i
	for i < len(s) && isTagNameChar(s[i]) {
		i++
	}
	name = s[nameStart:i]
	if closing {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
			i++
		}
		if i < len(s) && s[i] == '>' {
			return true, name, i + 1, false, true
		}
		if i == len(s) {
			return true, name, len(s), false, true
		}
		return false, "", 0, false, false
	}
	if i < len(s) && s[i] != '>' && s[i] != '/' && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' {
		return false, "", 0, false, false
	}
	lower := strings.ToLower(name)
	tagEnd, closed := findTagEnd(s, i)
	if !closed && !previewRawOpaqueTags[lower] && !previewDroppedHTMLTags[lower] {
		return false, "", 0, false, false
	}
	// Self-closing check: character immediately before '>' is '/'.
	if closed && tagEnd >= pos+2 && tagEnd <= len(s) && s[tagEnd-1] == '>' && s[tagEnd-2] == '/' {
		selfClosing = true
	}
	return false, name, tagEnd, selfClosing, true
}

func findTagEnd(s string, i int) (int, bool) {
	var quote byte
	for i < len(s) {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if ch == '>' {
			return i + 1, true
		}
		i++
	}
	return len(s), false
}

func findClosingRawTag(s string, pos int, lowerTag string) (int, bool) {
	for i := pos; i < len(s); i++ {
		if s[i] == '<' && i+2+len(lowerTag) <= len(s) && s[i+1] == '/' {
			if strings.EqualFold(s[i+2:i+2+len(lowerTag)], lowerTag) {
				after := i + 2 + len(lowerTag)
				if after == len(s) || s[after] == '>' || s[after] == ' ' || s[after] == '\t' || s[after] == '\n' {
					return i, true
				}
			}
		}
	}
	return 0, false
}

func findBalancedTagEnd(s string, pos int, lowerTarget string) (int, bool) {
	depth := 1
	for i := pos; i < len(s); {
		if strings.HasPrefix(s[i:], "<!--") {
			if closeIdx := strings.Index(s[i+4:], "-->"); closeIdx >= 0 {
				i += 4 + closeIdx + 3
				continue
			}
			return 0, false
		}
		if s[i] == '<' {
			closing, name, tagEnd, selfClosing, matched := parseHTMLTagAt(s, i)
			if matched {
				lower := strings.ToLower(name)
				if lower == lowerTarget {
					if closing {
						depth--
						if depth == 0 {
							return tagEnd, true
						}
					} else if !selfClosing {
						depth++
					}
					i = tagEnd
					continue
				}
				if !closing && !selfClosing && previewRawOpaqueTags[lower] {
					if closeIdx, found := findClosingRawTag(s, tagEnd, lower); found {
						i, _ = findTagEnd(s, closeIdx+2+len(lower))
						continue
					}
					return 0, false
				}
				i = tagEnd
				continue
			}
		}
		i++
	}
	return 0, false
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isTagNameChar(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9') || b == '-' || b == ':'
}

// collapseAdjacentSentinels collapses runs of identical HTML or SVG sentinels
// separated solely by whitespace into a single badge token.
func collapseAdjacentSentinels(s string) string {
	for _, kind := range []string{"html", "svg"} {
		tok := sentinelToken(kind)
		for {
			changed := false
			var out strings.Builder
			pos := 0
			for pos < len(s) {
				idx := strings.Index(s[pos:], tok)
				if idx < 0 {
					out.WriteString(s[pos:])
					break
				}
				out.WriteString(s[pos : pos+idx])
				out.WriteString(tok)
				after := pos + idx + len(tok)
				for {
					ws := after
					for ws < len(s) && (s[ws] == ' ' || s[ws] == '\t' || s[ws] == '\n') {
						ws++
					}
					if strings.HasPrefix(s[ws:], tok) {
						after = ws + len(tok)
						changed = true
						continue
					}
					break
				}
				pos = after
			}
			s = out.String()
			if !changed {
				break
			}
		}
	}
	return s
}

func substituteSentinels(rendered string, labels previewLabels) string {
	badge := func(label string) string {
		return `<span class="wbupdate-preview-badge">` + html.EscapeString(label) + `</span>`
	}
	out := strings.NewReplacer(
		sentinelToken("html"), badge(labels.html),
		sentinelToken("svg"), badge(labels.svg),
		sentinelToken("diagram"), badge(labels.diagram),
	).Replace(rendered)

	return previewImageMeta.ReplaceAllStringFunc(out, func(match string) string {
		alt := strings.TrimPrefix(match, previewSentinelOpen+"img:")
		alt = strings.TrimSuffix(alt, previewSentinelClose)
		res := badge(labels.image)
		if alt != "" {
			res += ` <span class="wbupdate-preview-alt">` + html.EscapeString(alt) + `</span>`
		}
		return res
	})
}

// panelPreviewRenderer overrides image, fenced mermaid, and link rendering
// so heavy/unsafe elements become clean sentinel markers or plain text.
type panelPreviewRenderer struct{}

func (r *panelPreviewRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, r.renderImage)
	reg.Register(ast.KindFencedCodeBlock, r.renderFencedCode)
	reg.Register(ast.KindLink, r.renderLink)
	reg.Register(ast.KindAutoLink, r.renderAutoLink)
}

func (r *panelPreviewRenderer) renderImage(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	alt := extractPlainText(source, n)
	alt = strings.Join(strings.Fields(alt), " ")
	alt = truncateRunes(alt, panelPreviewMaxAltRunes)
	alt = strings.NewReplacer(previewSentinelOpen, "", previewSentinelClose, "", "\uE000", "", "\uE001", "").Replace(alt)
	_, _ = w.WriteString(previewSentinelOpen + "img:" + alt + previewSentinelClose)
	return ast.WalkSkipChildren, nil
}

func (r *panelPreviewRenderer) renderFencedCode(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.FencedCodeBlock)
	lang := ""
	if n.Language(source) != nil {
		lang = strings.ToLower(string(n.Language(source)))
	}
	if lang == "mermaid" {
		_, _ = w.WriteString("<p>" + sentinelToken("diagram") + "</p>\n")
		return ast.WalkSkipChildren, nil
	}
	_, _ = w.WriteString("<pre><code")
	if lang != "" {
		safeLang := sanitizeCodeLang(lang)
		if safeLang != "" {
			_, _ = w.WriteString(` class="language-` + html.EscapeString(safeLang) + `"`)
		}
	}
	_ = w.WriteByte('>')
	for i := 0; i < n.Lines().Len(); i++ {
		line := n.Lines().At(i)
		_, _ = w.Write(util.EscapeHTML(line.Value(source)))
	}
	_, _ = w.WriteString("</code></pre>\n")
	return ast.WalkSkipChildren, nil
}

func (r *panelPreviewRenderer) renderLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	href, ok := safePreviewHref(string(n.Destination))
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

func (r *panelPreviewRenderer) renderAutoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	label := string(n.Label(source))
	url := string(n.URL(source))
	if n.AutoLinkType == ast.AutoLinkEmail {
		url = "mailto:" + url
	}
	if href, ok := safePreviewHref(url); ok {
		_, _ = w.WriteString(`<a href="` + html.EscapeString(href) + `" target="_blank" rel="noopener noreferrer">` + html.EscapeString(label) + `</a>`)
	} else {
		_, _ = w.WriteString(html.EscapeString(label))
	}
	return ast.WalkSkipChildren, nil
}

func extractPlainText(source []byte, root ast.Node) string {
	var b strings.Builder
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := n.(type) {
		case *ast.Text:
			_, _ = b.Write(t.Segment.Value(source))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			_, _ = b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

func sanitizeCodeLang(lang string) string {
	var b strings.Builder
	for _, r := range lang {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "mermaid" {
		return ""
	}
	return out
}

func safePreviewHref(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	for _, scheme := range []string{"https://", "http://", "mailto:"} {
		if strings.HasPrefix(lower, scheme) {
			return s, true
		}
	}
	return "", false
}

// sanitizePreviewHTML runs a final strict allow-list pass over the rendered HTML
// fragment so no unexpected tags or attributes can survive.
func sanitizePreviewHTML(fragment string) template.HTML {
	ctx := &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := xhtml.ParseFragment(strings.NewReader(fragment), ctx)
	if err != nil {
		return template.HTML(template.HTMLEscapeString(fragment))
	}
	root := &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	sanitizePreviewChildren(root)
	var buf bytes.Buffer
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if err := xhtml.Render(&buf, c); err != nil {
			return template.HTML(template.HTMLEscapeString(fragment))
		}
	}
	return template.HTML(strings.TrimSpace(buf.String()))
}

func sanitizePreviewChildren(parent *xhtml.Node) {
	for c := parent.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case xhtml.TextNode:
		case xhtml.ElementNode:
			sanitizePreviewElement(c)
		default:
			parent.RemoveChild(c)
		}
		c = next
	}
}

func sanitizePreviewElement(n *xhtml.Node) {
	name := strings.ToLower(n.Data)
	parent := n.Parent
	if n.Namespace != "" || previewDroppedHTMLTags[name] {
		parent.RemoveChild(n)
		return
	}
	if name == "input" {
		if !isSafeTaskCheckbox(n) {
			parent.RemoveChild(n)
			return
		}
		keepTaskCheckboxAttrs(n)
		sanitizePreviewChildren(n)
		return
	}
	if !previewKeptHTMLTags[name] {
		sanitizePreviewChildren(n)
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			n.RemoveChild(c)
			parent.InsertBefore(c, n)
			c = next
		}
		parent.RemoveChild(n)
		return
	}
	sanitizePreviewChildren(n)
	keepPreviewAttrs(n, name)
}

func isSafeTaskCheckbox(n *xhtml.Node) bool {
	isCB, disabled := false, false
	for _, a := range n.Attr {
		k := strings.ToLower(a.Key)
		if k == "type" && strings.EqualFold(a.Val, "checkbox") {
			isCB = true
		}
		if k == "disabled" {
			disabled = true
		}
	}
	return isCB && disabled
}

func keepTaskCheckboxAttrs(n *xhtml.Node) {
	attrs := []xhtml.Attribute{
		{Key: "type", Val: "checkbox"},
		{Key: "disabled", Val: ""},
	}
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, "checked") {
			attrs = append(attrs, xhtml.Attribute{Key: "checked", Val: ""})
			break
		}
	}
	n.Attr = attrs
}

func keepPreviewAttrs(n *xhtml.Node, name string) {
	var kept []xhtml.Attribute
	switch name {
	case "p":
		for _, a := range n.Attr {
			if a.Namespace == "" && strings.EqualFold(a.Key, "class") && a.Val == "wbupdate-preview-kicker" {
				kept = append(kept, xhtml.Attribute{Key: "class", Val: a.Val})
			}
		}
	case "span":
		for _, a := range n.Attr {
			if a.Namespace == "" && strings.EqualFold(a.Key, "class") {
				if a.Val == "wbupdate-preview-badge" || a.Val == "wbupdate-preview-alt" || a.Val == "wbupdate-preview-kicker-sep" {
					kept = append(kept, xhtml.Attribute{Key: "class", Val: a.Val})
				}
			}
		}
	case "a":
		var href string
		for _, a := range n.Attr {
			if a.Namespace == "" && strings.EqualFold(a.Key, "href") {
				if safe, ok := safePreviewHref(a.Val); ok {
					href = safe
				}
			}
		}
		if href != "" {
			kept = append(kept,
				xhtml.Attribute{Key: "href", Val: href},
				xhtml.Attribute{Key: "target", Val: "_blank"},
				xhtml.Attribute{Key: "rel", Val: "noopener noreferrer"},
			)
		}
	case "code":
		for _, a := range n.Attr {
			if a.Namespace == "" && strings.EqualFold(a.Key, "class") && strings.HasPrefix(a.Val, "language-") {
				if lang := sanitizeCodeLang(strings.TrimPrefix(a.Val, "language-")); lang != "" {
					kept = append(kept, xhtml.Attribute{Key: "class", Val: "language-" + lang})
				}
			}
		}
	case "th", "td":
		for _, a := range n.Attr {
			if a.Namespace == "" && strings.EqualFold(a.Key, "align") {
				v := strings.ToLower(a.Val)
				if v == "left" || v == "center" || v == "right" {
					kept = append(kept, xhtml.Attribute{Key: "align", Val: v})
				}
			}
		}
	}
	n.Attr = kept
}
