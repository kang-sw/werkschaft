package wswhiteboard

import (
	"bytes"
	stdhtml "html"
	"html/template"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	xhtml "golang.org/x/net/html"
)

var kindWSView = ast.NewNodeKind("WSView")
var viewOpen = regexp.MustCompile(`(?i)^<ws:view(?:\s|>)`)
var viewClose = regexp.MustCompile(`(?i)</ws:view\s*>`)
var scriptClose = regexp.MustCompile(`(?i)</script`)

// wsViewBlock owns its original line segments, including blank lines. The panel and opted-in reply
// pipelines register it; Markdown never interprets its HTML fragments.
type wsViewBlock struct {
	ast.BaseBlock
	closed   bool
	diffJSON string
}

func (*wsViewBlock) Kind() ast.NodeKind           { return kindWSView }
func (*wsViewBlock) IsRaw() bool                  { return true }
func (n *wsViewBlock) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }
func (n *wsViewBlock) source(src []byte) string {
	var b bytes.Buffer
	for i := 0; i < n.Lines().Len(); i++ {
		segment := n.Lines().At(i)
		b.Write(segment.Value(src))
	}
	return b.String()
}

type wsViewParser struct{}

func (wsViewParser) Trigger() []byte             { return []byte{'<'} }
func (wsViewParser) CanInterruptParagraph() bool { return true }
func (wsViewParser) CanAcceptIndentedLine() bool { return false }
func (wsViewParser) Open(parent ast.Node, r text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, segment := r.PeekLine()
	// A colon tag is not an HTML block in CommonMark. Claim only a root at
	// physical line start; indented/fenced examples retain the code parsers.
	if segment.Start > 0 && r.Source()[segment.Start-1] != '\n' || !viewOpen.Match(line) {
		return nil, parser.NoChildren
	}
	n := &wsViewBlock{closed: viewClose.Match(line)}
	n.Lines().Append(segment)
	r.AdvanceToEOL()
	return n, parser.NoChildren
}
func (wsViewParser) Continue(n ast.Node, r text.Reader, pc parser.Context) parser.State {
	v := n.(*wsViewBlock)
	if v.closed {
		return parser.Close
	}
	line, segment := r.PeekLine()
	v.Lines().Append(segment)
	v.closed = viewClose.Match(line)
	r.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}
func (wsViewParser) Close(ast.Node, text.Reader, parser.Context) {}

type wsViewRenderer struct{ page *pageData }

func (r *wsViewRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindWSView, r.render)
}
func (r *wsViewRenderer) render(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	v := node.(*wsViewBlock)
	raw := v.source(src)
	resolved, mermaid, viewMath, viewChart, actToken := preprocessViewActions(raw, r.page)
	r.page.hasView = true
	r.page.viewMermaid = r.page.viewMermaid || mermaid
	r.page.viewMath = r.page.viewMath || viewMath
	r.page.viewChart = r.page.viewChart || viewChart
	if r.page.replyViewKey != "" {
		i := len(r.page.replyViews)
		r.page.replyViews = append(r.page.replyViews, replyView{source: resolved, mermaid: mermaid, math: viewMath, chart: viewChart, actToken: actToken})
		_, err := w.WriteString(`<div data-wbref="` + r.page.refTrustPrefix + "V" + strconv.Itoa(i) + `"></div>
`)
		return ast.WalkSkipChildren, err
	}
	_, err := w.WriteString(string(viewActionPayload(resolved, v.diffJSON, actToken)) + "\n")
	return ast.WalkSkipChildren, err
}

// viewPayload preserves authored script-closing sequences inside inert data.
func viewPayload(resolved string) template.HTML {
	return viewPayloadWithDiff(resolved, "")
}

func viewPayloadWithDiff(resolved, diffJSON string) template.HTML {
	return viewActionPayload(resolved, diffJSON, "")
}

func viewActionPayload(resolved, diffJSON, actToken string) template.HTML {
	escape := "WSVEND"
	for strings.Contains(resolved, escape) {
		escape += "X"
	}
	safe := scriptClose.ReplaceAllStringFunc(resolved, func(s string) string { return escape + s[1:] })
	attrs := ""
	if actToken != "" {
		attrs += ` data-wsv-act-token="` + template.HTMLEscapeString(actToken) + `"`
	}
	if diffJSON != "" {
		attrs += ` data-wsv-diff="` + template.HTMLEscapeString(diffJSON) + `"`
	}
	return template.HTML(`<script type="text/ws-view" data-wsv-escape="` + escape + `"` + attrs + `>` + safe + `</script>`)
}

// viewInlineTags stay inside an enclosing Markdown run (paragraph or list item)
// inside <v:article>; every other <v:*> tag acts as a Markdown run boundary.
var viewInlineTags = map[string]bool{
	"v:em":      true,
	"v:term":    true,
	"v:badge":   true,
	"v:trigger": true,
}

func isInlineViewTag(tag string) bool { return viewInlineTags[tag] }
func isBlockViewTag(tag string) bool  { return strings.HasPrefix(tag, "v:") && !viewInlineTags[tag] }

// isPhrasingBlockViewTag reports block-boundary <v:*> tags whose body renders
// inside an HTML phrasing container (<p class="wsv-beat-lead"> or <span>) and
// therefore drops a single paragraph's <p> wrapper.
func isPhrasingBlockViewTag(tag string) bool {
	switch tag {
	case "v:lead", "v:kv", "v:metric":
		return true
	}
	return false
}

// indentedParagraphParser lets 4+ space indented lines open paragraphs when
// indented code blocks are disabled (viewArticleMarkdown); Goldmark's default
// paragraph parser returns CanAcceptIndentedLine() == false and would drop
// 4+ space lines after a blank line.
type indentedParagraphParser struct{ parser.BlockParser }

func (indentedParagraphParser) CanAcceptIndentedLine() bool { return true }

// indentedRawTextHTMLBlock lets 4+ space indented HTML blocks open cleanly
// when indented code blocks are disabled, avoiding spurious <p>/<br> wrappers
// around pretty-printed HTML inside <v:article>.
type indentedRawTextHTMLBlock struct{ rawTextHTMLBlock }

func (indentedRawTextHTMLBlock) CanAcceptIndentedLine() bool { return true }

func (b indentedRawTextHTMLBlock) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	l, pos := reader.Position()
	if pc.BlockIndent() > 3 && pc.BlockOffset() > 0 {
		reader.Advance(pc.BlockOffset())
	}
	node, state := b.rawTextHTMLBlock.Open(parent, reader, pc)
	if node == nil {
		reader.SetPosition(l, pos)
	}
	return node, state
}

func isLiteralHTMLTag(tag string) bool {
	switch tag {
	case "code", "pre", "script", "style", "textarea":
		return true
	}
	return false
}

func stackHasLiteral(stack []string) bool {
	for _, tag := range stack {
		if isLiteralHTMLTag(tag) {
			return true
		}
	}
	return false
}

// stackDiagramSource reports whether the innermost v:mermaid on stack is still
// in raw diagram source (not inside a nested v:node, v:scene, or v:beat).
func stackDiagramSource(stack []string) bool {
	inDiagram := false
	for _, tag := range stack {
		switch tag {
		case "v:mermaid":
			inDiagram = true
		case "v:node", "v:scene", "v:beat":
			if inDiagram {
				inDiagram = false
			}
		}
	}
	return inDiagram
}

// stackChartSource reports whether the stack is inside an active <v:chart>
// raw JSON body. Unlike v:mermaid, <v:chart> has no nested v:* children.
func stackChartSource(stack []string) bool {
	inDiagram := false
	for _, tag := range stack {
		if isLiteralHTMLTag(tag) {
			return false
		}
		switch tag {
		case "v:mermaid":
			inDiagram = true
		case "v:node", "v:scene", "v:beat":
			inDiagram = false
		case "v:chart":
			if !inDiagram {
				return true
			}
		}
	}
	return false
}

// matchChartEndTag checks whether s starts with </v:chart\s*> (case-insensitive)
// using a zero-allocation byte scan so repeated unclosed fragments stay O(N).
func matchChartEndTag(s string) (xhtml.Token, int, bool) {
	const prefix = "</v:chart"
	if len(s) <= len(prefix) || s[0] != '<' || s[1] != '/' || !strings.EqualFold(s[:len(prefix)], prefix) {
		return xhtml.Token{}, 0, false
	}
	i := len(prefix)
	for i < len(s) && (refSpace(s[i]) || s[i] == '\f') {
		i++
	}
	if i >= len(s) || s[i] != '>' {
		return xhtml.Token{}, 0, false
	}
	return xhtml.Token{Type: xhtml.EndTagToken, Data: "v:chart"}, i + 1, true
}

func tokenizerHasNonEmptyAttr(z *xhtml.Tokenizer, hasAttr bool, want string) bool {
	for hasAttr {
		var k, v []byte
		k, v, hasAttr = z.TagAttr()
		if string(k) == want && strings.TrimSpace(string(v)) != "" {
			return true
		}
	}
	return false
}

// resolveViewReferences scans markup without serializing it. Diagram source is
// opaque except for its node/scene/beat HTML children; code/pre stay literal.
func resolveViewReferences(source string, lookup ReferenceLookup) (string, bool) {
	resolved, mermaid, _ := preprocessView(source, &pageData{View: View{References: lookup}})
	return resolved, mermaid
}

// preprocessView scans a <ws:view> block. Outside <v:article>, source stays
// byte-identical apart from resolved <ws:wref> chips, while tracking Mermaid
// diagrams and <v:term formula="..."> math. Inside <v:article>, Markdown runs
// between block <v:*> boundaries render with viewArticleMarkdown(), keeping
// <v:mermaid> diagram source and literal HTML elements intact.
func preprocessView(source string, p *pageData) (string, bool, bool) {
	resolved, mermaid, math, _, _ := preprocessViewActions(source, p)
	return resolved, mermaid, math
}

func expandSelfClosingWSTag(raw, tag string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasSuffix(trimmed, "/>") {
		return trimmed[:len(trimmed)-2] + "></" + tag + ">"
	}
	return raw
}

func preprocessViewActions(source string, p *pageData) (string, bool, bool, bool, string) {
	if p == nil {
		p = &pageData{}
	}
	actToken := ""
	if p.allowActions && strings.Contains(source, "<ws:act") {
		actToken = "WSVACT"
		decoded := stdhtml.UnescapeString(source)
		for strings.Contains(source, actToken) || strings.Contains(decoded, actToken) {
			actToken += "X"
		}
	}
	usedAction := false
	var controls inlineRestoreContext
	lookup := p.References
	var b strings.Builder
	var stack []string
	var articleCtx *viewArticleCtx
	last, mermaid, math, chart := 0, false, false, false
	for i := 0; i < len(source); {
		if !stackHasLiteral(stack) && !stackDiagramSource(stack) && !stackChartSource(stack) {
			if i == 0 || source[i-1] == '\n' {
				if next := scanFencedCode(source, i, len(source)); next > 0 {
					i = next
					continue
				}
				if next := scanBlockMath(source, i, len(source)); next > 0 {
					i = next
					continue
				}
			}
			if source[i] == '`' {
				i = scanInlineCode(source, i, len(source))
				continue
			}
			if source[i] == '$' {
				if next := scanInlineMath(source, i, len(source)); next > 0 {
					i = next
					continue
				}
			}
		}
		if source[i] != '<' {
			i++
			continue
		}
		literal := stackHasLiteral(stack)
		inDiagramSource := stackDiagramSource(stack)
		inChartSource := stackChartSource(stack)
		if !literal && !inDiagramSource && inChartSource {
			if tok, rawLen, ok := matchChartEndTag(source[i:]); ok {
				controls.observe(tok)
				for j := len(stack) - 1; j >= 0; j-- {
					if stack[j] == "v:chart" {
						stack = stack[:j]
						break
					}
				}
				i += rawLen
				continue
			}
			i++
			continue
		}
		escaped := false
		for j := i - 1; j >= 0 && source[j] == '\\'; j-- {
			escaped = !escaped
		}
		if escaped && !literal {
			i++
			continue
		}
		if !literal && !inDiagramSource {
			if p.preserveWSTags {
				if _, n := ParseAction(source[i:]); n > 0 {
					b.WriteString(source[last:i])
					b.WriteString(expandSelfClosingWSTag(source[i:i+n], "ws:act"))
					i += n
					last = i
					continue
				}
				if _, n := ParseReference(source[i:]); n > 0 {
					b.WriteString(source[last:i])
					b.WriteString(expandSelfClosingWSTag(source[i:i+n], "ws:wref"))
					i += n
					last = i
					continue
				}
			} else {
				if token, n := ParseAction(source[i:]); n > 0 {
					b.WriteString(source[last:i])
					blocked := !p.allowActions || controls.blocked > 0
					b.WriteString(actionHTML(token, blocked, nil, "", actToken))
					usedAction = usedAction || !blocked && token.Valid
					i += n
					last = i
					continue
				}
				if token, n := ParseReference(source[i:]); n > 0 {
					b.WriteString(source[last:i])
					b.WriteString(referenceHTML(lookup.Resolve(token), controls.blocked > 0, nil, ""))
					i += n
					last = i
					continue
				}
			}
		}
		if _, n := ParseAction(source[i:]); n > 0 {
			i += n
			continue
		}
		// Skip complete literal references as a unit so their label cannot alter
		// the lexical stack (including deliberately tag-shaped custom labels).
		if _, n := ParseReference(source[i:]); n > 0 {
			i += n
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(source[i:]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken && tt != xhtml.CommentToken {
			i++
			continue
		}
		rawLen := len(z.Raw())
		if tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken || tt == xhtml.EndTagToken {
			token := z.Token()
			tag := token.Data
			controls.observe(token)
			if tt == xhtml.EndTagToken {
				for j := len(stack) - 1; j >= 0; j-- {
					if stack[j] == tag {
						stack = stack[:j]
						break
					}
				}
			} else {
				if tag == "v:mermaid" && !literal {
					mermaid = true
				}
				if tag == "v:chart" && !literal && !inDiagramSource {
					chart = true
				}
				if tag == "v:term" && !literal && !inDiagramSource {
					for _, a := range token.Attr {
						if a.Key == "formula" && strings.TrimSpace(a.Val) != "" {
							math = true
						}
					}
				}
				if tag == "v:article" && tt == xhtml.StartTagToken && !literal && !inDiagramSource {
					b.WriteString(source[last : i+rawLen])
					if articleCtx == nil {
						articleCtx = newViewArticleCtx(p)
						articleCtx.child.allowActions = p.allowActions
						articleCtx.child.actionViewToken = actToken
					}
					articleCtx.controls = &controls
					next := articleCtx.processRange(source, i+rawLen, len(source), true, &b)
					i = next
					last = i
					continue
				}
				if tt != xhtml.SelfClosingTagToken && !voidTags[tag] && (tag != "v:chart" || (!literal && !inDiagramSource)) {
					stack = append(stack, tag)
				}
			}
		}
		i += rawLen
	}
	b.WriteString(source[last:])
	if articleCtx != nil {
		mermaid = mermaid || articleCtx.mermaid || articleCtx.child.Mermaid
		math = math || articleCtx.math || articleCtx.child.hasMath
		chart = chart || articleCtx.chart
		for _, relay := range articleCtx.child.relays {
			p.recordImageRelay(relay)
		}
	}
	if articleCtx != nil {
		usedAction = usedAction || articleCtx.child.actionViewUsed
	}
	if !usedAction {
		actToken = ""
	}
	return b.String(), mermaid, math, chart, actToken
}

type viewArticleCtx struct {
	child    *pageData
	controls *inlineRestoreContext
	mermaid  bool
	math     bool
	chart    bool
	runSeq   int
}

func newViewArticleCtx(p *pageData) *viewArticleCtx {
	child := &pageData{
		View:           p.View,
		framing:        p.framing,
		inDoc:          p.inDoc,
		noMermaid:      p.noMermaid,
		noInlineTags:   true,
		preserveWSTags: p.preserveWSTags,
		attachmentSrc:  p.attachmentSrc,
		wikiLink:       p.wikiLink,
		// Keep trusted nil so reply renders never leak data-wbref markers into
		// the inert <ws:view> payload.
		trusted: nil,
	}
	return &viewArticleCtx{child: child}
}

func (c *viewArticleCtx) processFragment(s string) string {
	var out strings.Builder
	c.processRange(s, 0, len(s), false, &out)
	return out.String()
}

// processRange scans [start, end) inside <v:article> (or an inline <v:*> body
// when stopAtArticleClose is false), splitting on block <v:*> boundaries while
// preserving <v:mermaid> diagram source verbatim.
func (c *viewArticleCtx) processRange(s string, start, end int, stopAtArticleClose bool, out *strings.Builder) int {
	var vstack []string
	articleDepth := 1
	segStart := start
	flush := func(pos int) {
		if pos <= segStart {
			return
		}
		if stackDiagramSource(vstack) || stackChartSource(vstack) {
			out.WriteString(s[segStart:pos])
		} else {
			keepSingleP := stopAtArticleClose
			if len(vstack) > 0 {
				keepSingleP = !isPhrasingBlockViewTag(vstack[len(vstack)-1])
			}
			out.WriteString(c.renderMarkdownRun(s[segStart:pos], keepSingleP))
		}
	}
	for i := start; i < end; {
		if stackChartSource(vstack) {
			if s[i] == '<' {
				if _, rawLen, ok := matchChartEndTag(s[i:end]); ok {
					flush(i)
					out.WriteString(s[i : i+rawLen])
					for j := len(vstack) - 1; j >= 0; j-- {
						if vstack[j] == "v:chart" {
							vstack = vstack[:j]
							break
						}
					}
					i += rawLen
					segStart = i
					continue
				}
			}
			i++
			continue
		}
		if stackDiagramSource(vstack) {
			if s[i] != '<' {
				i++
				continue
			}
			if _, n := ParseAction(s[i:end]); n > 0 {
				i += n
				continue
			}
			if _, n := ParseReference(s[i:end]); n > 0 {
				i += n
				continue
			}
			if !startsTagLike(s, i, end) {
				i++
				continue
			}
			z := xhtml.NewTokenizer(strings.NewReader(s[i:end]))
			tt := z.Next()
			if tt == xhtml.ErrorToken {
				i++
				continue
			}
			rawLen := len(z.Raw())
			if tt == xhtml.CommentToken {
				i += rawLen
				continue
			}
			if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken {
				i++
				continue
			}
			name, _ := z.TagName()
			tag := string(name)
			if tt == xhtml.EndTagToken && tag == "v:mermaid" {
				flush(i)
				out.WriteString(s[i : i+rawLen])
				for j := len(vstack) - 1; j >= 0; j-- {
					if vstack[j] == "v:mermaid" {
						vstack = vstack[:j]
						break
					}
				}
				i += rawLen
				segStart = i
				continue
			}
			if tt == xhtml.StartTagToken && (tag == "v:node" || tag == "v:scene" || tag == "v:beat") {
				flush(i)
				out.WriteString(s[i : i+rawLen])
				vstack = append(vstack, tag)
				i += rawLen
				segStart = i
				continue
			}
			i += rawLen
			continue
		}

		// Accumulating a Markdown run.
		if i == segStart || s[i-1] == '\n' {
			if next := scanFencedCode(s, i, end); next > 0 {
				i = next
				continue
			}
			if next := scanBlockMath(s, i, end); next > 0 {
				i = next
				continue
			}
		}
		if s[i] == '`' {
			i = scanInlineCode(s, i, end)
			continue
		}
		if s[i] == '$' {
			if next := scanInlineMath(s, i, end); next > 0 {
				i = next
				continue
			}
		}
		if s[i] != '<' {
			i++
			continue
		}
		if _, n := ParseAction(s[i:end]); n > 0 {
			i += n
			continue
		}
		if _, n := ParseReference(s[i:end]); n > 0 {
			i += n
			continue
		}
		if !startsTagLike(s, i, end) {
			i++
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(s[i:end]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			i++
			continue
		}
		rawLen := len(z.Raw())
		if tt == xhtml.CommentToken {
			i += rawLen
			continue
		}
		if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken {
			i++
			continue
		}
		name, _ := z.TagName()
		tag := string(name)

		if (tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken) && isLiteralHTMLTag(tag) {
			if tt == xhtml.SelfClosingTagToken {
				i += rawLen
				continue
			}
			if elemEnd, ok := scanLiteralHTMLElement(s, i, end, tag, rawLen); ok {
				i = elemEnd
				continue
			}
			i += rawLen
			continue
		}
		if isInlineViewTag(tag) {
			if tt == xhtml.StartTagToken {
				if _, _, closeEnd, ok := scanInlineViewElement(s, i, end, tag, rawLen); ok {
					i = closeEnd
					continue
				}
			}
			i += rawLen
			continue
		}
		if stopAtArticleClose && tt == xhtml.EndTagToken && tag == "ws:view" {
			flush(i)
			return i
		}
		if isBlockViewTag(tag) {
			flush(i)
			out.WriteString(s[i : i+rawLen])
			switch tt {
			case xhtml.StartTagToken:
				if tag == "v:mermaid" {
					c.mermaid = true
				}
				if tag == "v:chart" {
					c.chart = true
				}
				if stopAtArticleClose && tag == "v:article" {
					articleDepth++
				}
				vstack = append(vstack, tag)
			case xhtml.SelfClosingTagToken:
				if tag == "v:mermaid" {
					c.mermaid = true
				}
				if tag == "v:chart" {
					c.chart = true
				}
			case xhtml.EndTagToken:
				if stopAtArticleClose && tag == "v:article" {
					articleDepth--
					if articleDepth == 0 {
						return i + rawLen
					}
				}
				for j := len(vstack) - 1; j >= 0; j-- {
					if vstack[j] == tag {
						vstack = vstack[:j]
						break
					}
				}
			}
			i += rawLen
			segStart = i
			continue
		}
		i += rawLen
	}
	flush(end)
	return end
}

type viewMaskEntry struct {
	replacement string
	comment     bool
}

func (c *viewArticleCtx) renderMarkdownRun(raw string, keepSingleP bool) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	dedented, leadNL, trailNL := dedentMarkdownRun(raw)
	prefix := "WSVMASK"
	decoded := stdhtml.UnescapeString(dedented)
	for strings.Contains(dedented, prefix) || strings.Contains(decoded, prefix) {
		prefix += "X"
	}

	var scanControls inlineRestoreContext
	if c.controls != nil {
		scanControls = c.controls.clone()
	}
	runStart := scanControls.clone()

	var masked strings.Builder
	var masks []viewMaskEntry
	last := 0
	addMask := func(from, to int, replacement string, comment bool) {
		masked.WriteString(dedented[last:from])
		idx := len(masks)
		masks = append(masks, viewMaskEntry{replacement: replacement, comment: comment})
		if comment {
			masked.WriteString("<!--" + prefix + strconv.Itoa(idx) + "END-->")
		} else {
			masked.WriteString(prefix + strconv.Itoa(idx) + "END")
		}
		last = to
	}

	for i := 0; i < len(dedented); {
		if i == 0 || dedented[i-1] == '\n' {
			if next := scanFencedCode(dedented, i, len(dedented)); next > 0 {
				i = next
				continue
			}
			if next := scanBlockMath(dedented, i, len(dedented)); next > 0 {
				i = next
				continue
			}
		}
		if dedented[i] == '`' {
			i = scanInlineCode(dedented, i, len(dedented))
			continue
		}
		if dedented[i] == '$' {
			if next := scanInlineMath(dedented, i, len(dedented)); next > 0 {
				i = next
				continue
			}
		}
		if dedented[i] != '<' {
			i++
			continue
		}
		if c.child.preserveWSTags {
			escaped := false
			for j := i - 1; j >= 0 && dedented[j] == '\\'; j-- {
				escaped = !escaped
			}
			if !escaped {
				if _, n := ParseAction(dedented[i:]); n > 0 {
					addMask(i, i+n, expandSelfClosingWSTag(dedented[i:i+n], "ws:act"), false)
					i += n
					continue
				}
				if _, n := ParseReference(dedented[i:]); n > 0 {
					addMask(i, i+n, expandSelfClosingWSTag(dedented[i:i+n], "ws:wref"), false)
					i += n
					continue
				}
			}
		}
		if _, n := ParseAction(dedented[i:]); n > 0 {
			i += n
			continue
		}
		if _, n := ParseReference(dedented[i:]); n > 0 {
			i += n
			continue
		}
		if !startsTagLike(dedented, i, len(dedented)) {
			i++
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(dedented[i:]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			i++
			continue
		}
		rawLen := len(z.Raw())
		if tt == xhtml.CommentToken {
			i += rawLen
			continue
		}
		if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken {
			i++
			continue
		}
		tok := z.Token()
		tag := tok.Data

		if (tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken) && isLiteralHTMLTag(tag) {
			comment := tag != "code"
			if tt == xhtml.SelfClosingTagToken {
				addMask(i, i+rawLen, dedented[i:i+rawLen], comment)
				i += rawLen
				continue
			}
			if elemEnd, ok := scanLiteralHTMLElement(dedented, i, len(dedented), tag, rawLen); ok {
				addMask(i, elemEnd, dedented[i:elemEnd], comment)
				i = elemEnd
				continue
			}
			i += rawLen
			continue
		}
		if isInlineViewTag(tag) {
			if (tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken) && tag == "v:term" {
				for _, attr := range tok.Attr {
					if attr.Key == "formula" && strings.TrimSpace(attr.Val) != "" {
						c.math = true
						break
					}
				}
			}
			if tt == xhtml.StartTagToken {
				if innerStart, innerEnd, closeEnd, ok := scanInlineViewElement(dedented, i, len(dedented), tag, rawLen); ok {
					savedControls := c.controls
					c.controls = &scanControls
					inner := c.processFragment(dedented[innerStart:innerEnd])
					c.controls = savedControls
					reassembled := dedented[i:innerStart] + inner + dedented[innerEnd:closeEnd]
					addMask(i, closeEnd, reassembled, false)
					i = closeEnd
					continue
				}
			}
			// Self-closing, unclosed opener, or stray closing inline <v:*> tag.
			addMask(i, i+rawLen, dedented[i:i+rawLen], false)
			i += rawLen
			continue
		}
		scanControls.observe(tok)
		i += rawLen
	}
	masked.WriteString(dedented[last:])
	mdInput := decodeViewCodeEntities(masked.String(), c.child.viewArticleMarkdown().Parser())

	c.runSeq++
	salt := "wsview-" + strconv.Itoa(c.runSeq)
	md := c.child.viewArticleInlineMarkdown()
	if keepSingleP {
		md = c.child.viewArticleMarkdown()
	}
	prevEnclosing := c.child.enclosingControls
	c.child.enclosingControls = &runStart
	rendered := string(c.child.convertWith(md, mdInput, salt, nil))
	c.child.enclosingControls = prevEnclosing
	if c.controls != nil {
		*c.controls = scanControls
	}
	restored := restoreViewMasks(rendered, prefix, masks)

	if leadNL {
		restored = "\n" + restored
	}
	if trailNL {
		restored += "\n"
	}
	return restored
}

// decodeViewCodeEntities decodes single-escaped XML entities inside Markdown
// protected spans before Goldmark HTML-escapes them, leaving prose, raw HTML
// tags, and non-entity ampersands intact.
func decodeViewCodeEntities(s string, p parser.Parser) string {
	if !strings.Contains(s, "&") {
		return s
	}
	src := []byte(s)
	doc := p.Parse(text.NewReader(src))
	var spans []text.Segment
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindCodeSpan:
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					spans = append(spans, t.Segment)
				}
			}
			return ast.WalkSkipChildren, nil
		case ast.KindFencedCodeBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				spans = append(spans, n.Lines().At(i))
			}
			return ast.WalkSkipChildren, nil
		case kindMathInline:
			spans = append(spans, n.(*mathInline).segments...)
			return ast.WalkSkipChildren, nil
		case kindMathBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				spans = append(spans, n.Lines().At(i))
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	if len(spans) == 0 {
		return s
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].Start != spans[j].Start {
			return spans[i].Start < spans[j].Start
		}
		return spans[i].Stop < spans[j].Stop
	})
	var b strings.Builder
	last := 0
	changed := false
	for _, seg := range spans {
		if seg.Start < last || seg.Stop > len(s) || seg.Start >= seg.Stop {
			continue
		}
		chunk := s[seg.Start:seg.Stop]
		decoded := decodeViewCodeXMLEntities(chunk)
		if decoded != chunk {
			if !changed {
				b.Grow(len(s))
				changed = true
			}
			b.WriteString(s[last:seg.Start])
			b.WriteString(decoded)
			last = seg.Stop
		}
	}
	if !changed {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// decodeViewCodeXMLEntities decodes &lt;, &gt;, &quot;, and &amp; in one pass
// so &amp;lt; becomes literal &lt;, bare & stays &, and raw <...> stays intact.
func decodeViewCodeXMLEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		amp := strings.IndexByte(s[i:], '&')
		if amp < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+amp])
		rest := s[i+amp:]
		switch {
		case strings.HasPrefix(rest, "&lt;"):
			b.WriteByte('<')
			i += amp + 4
		case strings.HasPrefix(rest, "&gt;"):
			b.WriteByte('>')
			i += amp + 4
		case strings.HasPrefix(rest, "&quot;"):
			b.WriteByte('"')
			i += amp + 6
		case strings.HasPrefix(rest, "&amp;"):
			b.WriteByte('&')
			i += amp + 5
		default:
			b.WriteByte('&')
			i += amp + 1
		}
	}
	return b.String()
}

func restoreViewMasks(s, prefix string, masks []viewMaskEntry) string {
	if len(masks) == 0 {
		return s
	}
	var out strings.Builder
	for {
		at := strings.Index(s, prefix)
		if at < 0 {
			out.WriteString(s)
			break
		}
		afterPrefix := at + len(prefix)
		endRel := strings.Index(s[afterPrefix:], "END")
		if endRel >= 0 {
			idx, err := strconv.Atoi(s[afterPrefix : afterPrefix+endRel])
			endStop := afterPrefix + endRel + 3
			if err == nil && idx >= 0 && idx < len(masks) {
				entry := masks[idx]
				if entry.comment && at >= 4 && s[at-4:at] == "<!--" && endStop+3 <= len(s) && s[endStop:endStop+3] == "-->" {
					out.WriteString(s[:at-4])
					out.WriteString(entry.replacement)
					s = s[endStop+3:]
					continue
				}
				if !entry.comment {
					out.WriteString(s[:at])
					out.WriteString(entry.replacement)
					s = s[endStop:]
					continue
				}
			}
		}
		out.WriteString(s[:afterPrefix])
		s = s[afterPrefix:]
	}
	return out.String()
}

func dedentMarkdownRun(raw string) (dedented string, leadNL, trailNL bool) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	first := 0
	for first < len(lines) && isBlankLineStr(lines[first]) {
		first++
	}
	leadNL = first > 0
	last := len(lines) - 1
	for last >= first && isBlankLineStr(lines[last]) {
		last--
	}
	trailNL = last < len(lines)-1
	lines = lines[first : last+1]

	indentStart := 0
	if !leadNL && len(lines) > 1 && leadingIndent(lines[0]) == "" {
		indentStart = 1
	}
	common := ""
	hasCommon := false
	for _, line := range lines[indentStart:] {
		if isBlankLineStr(line) {
			continue
		}
		ws := leadingIndent(line)
		if !hasCommon {
			common = ws
			hasCommon = true
		} else {
			common = sharedPrefix(common, ws)
			if common == "" {
				break
			}
		}
	}
	for idx := indentStart; idx < len(lines); idx++ {
		if isBlankLineStr(lines[idx]) {
			lines[idx] = ""
		} else if common != "" {
			lines[idx] = strings.TrimPrefix(lines[idx], common)
		}
	}
	return strings.Join(lines, "\n"), leadNL, trailNL
}

func isBlankLineStr(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' && s[i] != '\r' {
			return false
		}
	}
	return true
}

func leadingIndent(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

func sharedPrefix(a, b string) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return a[:i]
}

func startsTagLike(s string, i, end int) bool {
	if i+1 >= end {
		return false
	}
	c := s[i+1]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '/' || c == '!' || c == '?'
}

func lineEnd(s string, i, end int) int {
	for i < end && s[i] != '\n' {
		i++
	}
	return i
}

func scanFencedCode(s string, i, end int) int {
	p := i
	for p < end && (s[p] == ' ' || s[p] == '\t') {
		p++
	}
	if p >= end || (s[p] != '`' && s[p] != '~') {
		return 0
	}
	ch := s[p]
	n := 0
	for p+n < end && s[p+n] == ch {
		n++
	}
	if n < 3 {
		return 0
	}
	eol := lineEnd(s, p+n, end)
	if ch == '`' && strings.IndexByte(s[p+n:eol], '`') >= 0 {
		return 0
	}
	pos := eol
	if pos < end {
		pos++ // consume '\n'
	}
	for pos < end {
		le := lineEnd(s, pos, end)
		q := pos
		for q < le && (s[q] == ' ' || s[q] == '\t') {
			q++
		}
		m := 0
		for q+m < le && s[q+m] == ch {
			m++
		}
		if m >= n && isBlankLineStr(s[q+m:le]) {
			if le < end {
				return le + 1
			}
			return le
		}
		pos = le
		if pos < end {
			pos++
		}
	}
	return 0
}

func scanBlockMath(s string, i, end int) int {
	p := i
	for p < end && (s[p] == ' ' || s[p] == '\t') {
		p++
	}
	if p+2 > end || s[p] != '$' || s[p+1] != '$' {
		return 0
	}
	eol := lineEnd(s, p+2, end)
	rest := strings.TrimRight(s[p+2:eol], " \t\r")
	if len(rest) > 0 {
		if len(rest) >= 2 && rest[len(rest)-1] == '$' && rest[len(rest)-2] == '$' && !isEscapedAt([]byte(rest), len(rest)-2) && strings.TrimSpace(rest[:len(rest)-2]) != "" {
			if eol < end {
				return eol + 1
			}
			return eol
		}
		return 0
	}
	pos := eol
	if pos < end {
		pos++
	}
	for pos < end {
		le := lineEnd(s, pos, end)
		q := pos
		for q < le && (s[q] == ' ' || s[q] == '\t') {
			q++
		}
		if q+2 <= le && s[q] == '$' && s[q+1] == '$' && isBlankLineStr(s[q+2:le]) {
			if le < end {
				return le + 1
			}
			return le
		}
		pos = le
		if pos < end {
			pos++
		}
	}
	return 0
}

func scanInlineCode(s string, i, end int) int {
	n := 0
	for i+n < end && s[i+n] == '`' {
		n++
	}
	j := i + n
	for j < end {
		if s[j] == '\n' {
			nextEOL := lineEnd(s, j+1, end)
			if nextEOL < end && isBlankLineStr(s[j+1:nextEOL]) {
				return i + n
			}
			j++
			continue
		}
		if s[j] == '`' {
			m := 0
			for j+m < end && s[j+m] == '`' {
				m++
			}
			if m == n {
				return j + m
			}
			j += m
			continue
		}
		j++
	}
	return i + n
}

func scanInlineMath(s string, i, end int) int {
	if i >= end || isEscapedAt(s, i) {
		return 0
	}
	if n := inlineMathSpan(s[i:end]); n > 0 {
		return i + n
	}
	return 0
}

func scanLiteralHTMLElement(s string, i, end int, tag string, openLen int) (int, bool) {
	if tag == "script" || tag == "style" || tag == "textarea" {
		closePrefix := "</" + tag
		for j := i + openLen; j+len(closePrefix) < end; j++ {
			if s[j] != '<' || s[j+1] != '/' {
				continue
			}
			if !strings.EqualFold(s[j:j+len(closePrefix)], closePrefix) {
				continue
			}
			next := s[j+len(closePrefix)]
			if next != '>' && next != '/' && !refSpace(next) {
				continue
			}
			gt := strings.IndexByte(s[j+len(closePrefix):end], '>')
			if gt >= 0 {
				return j + len(closePrefix) + gt + 1, true
			}
			return 0, false
		}
		return 0, false
	}
	depth := 1
	for j := i + openLen; j < end; {
		if s[j] != '<' {
			j++
			continue
		}
		if _, n := ParseReference(s[j:end]); n > 0 {
			j += n
			continue
		}
		if !startsTagLike(s, j, end) {
			j++
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(s[j:end]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			j++
			continue
		}
		rawLen := len(z.Raw())
		if tt == xhtml.StartTagToken || tt == xhtml.EndTagToken {
			name, _ := z.TagName()
			if string(name) == tag {
				if tt == xhtml.StartTagToken {
					depth++
				} else {
					depth--
					if depth == 0 {
						return j + rawLen, true
					}
				}
			}
		}
		if tt == xhtml.StartTagToken || tt == xhtml.EndTagToken || tt == xhtml.SelfClosingTagToken || tt == xhtml.CommentToken {
			j += rawLen
		} else {
			j++
		}
	}
	return 0, false
}

func scanInlineViewElement(s string, i, end int, tag string, openLen int) (innerStart, innerEnd, closeEnd int, ok bool) {
	innerStart = i + openLen
	depth := 1
	var openBlocks []string
	for j := innerStart; j < end; {
		if j == innerStart || s[j-1] == '\n' {
			if next := scanFencedCode(s, j, end); next > 0 {
				j = next
				continue
			}
			if next := scanBlockMath(s, j, end); next > 0 {
				j = next
				continue
			}
		}
		if s[j] == '`' {
			j = scanInlineCode(s, j, end)
			continue
		}
		if s[j] == '$' {
			if next := scanInlineMath(s, j, end); next > 0 {
				j = next
				continue
			}
		}
		if s[j] != '<' {
			j++
			continue
		}
		if _, n := ParseReference(s[j:end]); n > 0 {
			j += n
			continue
		}
		if !startsTagLike(s, j, end) {
			j++
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(s[j:end]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			j++
			continue
		}
		rawLen := len(z.Raw())
		if tt == xhtml.CommentToken {
			j += rawLen
			continue
		}
		if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken {
			j++
			continue
		}
		name, _ := z.TagName()
		tname := string(name)
		if tt == xhtml.StartTagToken && isLiteralHTMLTag(tname) {
			if elemEnd, ok := scanLiteralHTMLElement(s, j, end, tname, rawLen); ok {
				j = elemEnd
				continue
			}
		}
		if tname == tag {
			if tt == xhtml.StartTagToken {
				depth++
			} else if tt == xhtml.EndTagToken {
				depth--
				if depth == 0 {
					return innerStart, j, j + rawLen, true
				}
			}
			j += rawLen
			continue
		}
		if isBlockViewTag(tname) || tname == "ws:view" {
			if tt == xhtml.StartTagToken {
				openBlocks = append(openBlocks, tname)
			} else if tt == xhtml.EndTagToken {
				found := -1
				for k := len(openBlocks) - 1; k >= 0; k-- {
					if openBlocks[k] == tname {
						found = k
						break
					}
				}
				if found < 0 {
					return 0, 0, 0, false
				}
				openBlocks = openBlocks[:found]
			}
		}
		j += rawLen
	}
	return 0, 0, 0, false
}
