package wswhiteboard

import (
	"bytes"
	"html/template"
	"regexp"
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
	closed bool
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
	raw := node.(*wsViewBlock).source(src)
	resolved, mermaid := resolveViewReferences(raw, r.page.References)
	r.page.hasView = true
	r.page.viewMermaid = r.page.viewMermaid || mermaid
	if r.page.replyViewKey != "" {
		i := len(r.page.replyViews)
		r.page.replyViews = append(r.page.replyViews, replyView{source: resolved, mermaid: mermaid, math: false})
		_, err := w.WriteString(`<div data-wbref="` + r.page.refTrustPrefix + "V" + strconv.Itoa(i) + `"></div>
`)
		return ast.WalkSkipChildren, err
	}
	_, err := w.WriteString(string(viewPayload(resolved)) + "\n")
	return ast.WalkSkipChildren, err
}

// viewPayload preserves authored script-closing sequences inside inert data.
func viewPayload(resolved string) template.HTML {
	escape := "WSVEND"
	for strings.Contains(resolved, escape) {
		escape += "X"
	}
	safe := scriptClose.ReplaceAllStringFunc(resolved, func(s string) string { return escape + s[1:] })
	return template.HTML(`<script type="text/ws-view" data-wsv-escape="` + escape + `">` + safe + `</script>`)
}

// resolveViewReferences scans markup without serializing it. Diagram source is
// opaque except for its node/scene/beat HTML children; code/pre stay literal.
func resolveViewReferences(source string, lookup ReferenceLookup) (string, bool) {
	var b strings.Builder
	var stack []string
	last, mermaid := 0, false
	for i := 0; i < len(source); {
		if source[i] != '<' {
			i++
			continue
		}
		literal, inDiagram, inDetail := false, false, false
		for _, tag := range stack {
			switch tag {
			case "code", "pre", "script", "style", "textarea":
				literal = true
			case "v:mermaid":
				inDiagram = true
			case "v:node", "v:scene", "v:beat":
				inDetail = true
			}
		}
		if !literal && (!inDiagram || inDetail) {
			if token, n := ParseReference(source[i:]); n > 0 {
				b.WriteString(source[last:i])
				b.WriteString(string(RenderReference(lookup.Resolve(token))))
				i += n
				last = i
				continue
			}
		}
		// Skip complete literal references as a unit so their label cannot alter
		// the lexical stack (including deliberately tag-shaped custom labels).
		if token, n := ParseReference(source[i:]); n > 0 {
			_ = token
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
		raw := z.Raw()
		if tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken || tt == xhtml.EndTagToken {
			name, _ := z.TagName()
			tag := string(name)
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
				if tt != xhtml.SelfClosingTagToken && !voidTags[tag] {
					stack = append(stack, tag)
				}
			}
		}
		i += len(raw)
	}
	b.WriteString(source[last:])
	return b.String(), mermaid
}
