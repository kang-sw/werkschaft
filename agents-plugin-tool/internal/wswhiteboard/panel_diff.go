package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
)

// panelDiff is a render-only projection of the latest immutable version pair.
// The shared block matcher remains the authority for both topic and panel marks.
type panelDiff struct {
	Added, Modified, Removed int
	old                      string
	edits                    []blockEdit
}

func diffPanel(old, cur string) *panelDiff {
	parse := func(body string) ([]bodyUnit, []string) {
		src := []byte(body)
		units := bodyUnits(panelDiffParser.Parse(text.NewReader(src)), src)
		out := make([]string, len(units))
		for i, u := range units {
			out[i] = u.key
		}
		return units, out
	}
	oldUnits, oldKeys := parse(old)
	curUnits, curKeys := parse(cur)
	d := &panelDiff{old: old, edits: pairBlocks(oldKeys, curKeys)}
	if len(d.edits) == 0 {
		return nil
	}
	for _, e := range d.edits {
		switch e.Kind {
		case MarkNew:
			d.Added++
		case MarkMod:
			if oldView, curView := pairedWSViews(e, oldUnits, curUnits); oldView != nil {
				if vd := diffWSView(oldView.source([]byte(old)), curView.source([]byte(cur)), nil, ""); vd != nil && len(vd.Items) > 0 {
					d.Added += vd.Added
					d.Modified += vd.Modified
					d.Removed += vd.Removed
					continue
				}
			}
			d.Modified++
		case MarkDel:
			d.Removed += e.oldTo - e.oldFrom
		}
	}
	return d
}

func pairedWSViews(edit blockEdit, old, cur []bodyUnit) (*wsViewBlock, *wsViewBlock) {
	if edit.Kind != MarkMod || edit.oldTo != edit.oldFrom+1 || edit.oldFrom < 0 || edit.oldTo > len(old) || edit.Block < 0 || edit.Block >= len(cur) {
		return nil, nil
	}
	a, aok := old[edit.oldFrom].node.(*wsViewBlock)
	b, bok := cur[edit.Block].node.(*wsViewBlock)
	if aok && bok {
		return a, b
	}
	return nil, nil
}

type wordEdit struct {
	Kind string `json:"k"`
	Text string `json:"t"`
}

var diffWordPattern = regexp.MustCompile(`[\p{L}\p{N}_]+|\s+|[^\p{L}\p{N}_\s]`)

// diffWords keeps whitespace and punctuation, and bounds the quadratic LCS.
// A very large block degrades to one replacement rather than blocking render.
func diffWords(old, cur string) []wordEdit {
	a, b := diffWordPattern.FindAllString(old, -1), diffWordPattern.FindAllString(cur, -1)
	var out []wordEdit
	var run strings.Builder
	kind := ""
	flush := func() {
		if run.Len() > 0 {
			out = append(out, wordEdit{kind, run.String()})
			run.Reset()
		}
	}
	add := func(nextKind, value string) {
		if value == "" {
			return
		}
		if nextKind != kind {
			flush()
			kind = nextKind
		}
		run.WriteString(value)
	}
	if len(a)*len(b) > maxDiffCells {
		add(MarkDel, old)
		add(MarkNew, cur)
		flush()
		return out
	}
	// Flat LCS table, row width len(b)+1 (see pairBlocks).
	width := len(b) + 1
	lcs := make([]int32, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		row, next := i*width, (i+1)*width
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[row+j] = lcs[next+j+1] + 1
			} else {
				lcs[row+j] = max(lcs[next+j], lcs[row+j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			add("equal", a[i])
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || lcs[(i+1)*width+j] >= lcs[i*width+j+1]):
			add(MarkDel, a[i])
			i++
		default:
			add(MarkNew, b[j])
			j++
		}
	}
	flush()
	return out
}

type panelChange struct {
	Kind  string     `json:"k"`
	After bool       `json:"after,omitempty"`
	Old   string     `json:"old,omitempty"`
	Words []wordEdit `json:"words,omitempty"`
}

type panelDiffData struct {
	Prior   VersionRef    `json:"prior"`
	Current VersionRef    `json:"current"`
	Changes []panelChange `json:"changes"`
}

// panelSnapshot removes active HTML before any old content reaches an overlay.
// A list item's nested lists are separate units, not part of its word diff.
func (p *pageData) panelSnapshot(n ast.Node, src []byte, salt string) (string, string) {
	if v, ok := n.(*wsViewBlock); ok {
		raw := v.source(src)
		return "<pre>" + template.HTMLEscapeString(raw) + "</pre>", raw
	}
	var buf bytes.Buffer
	// The shared renderer unwraps a document's only paragraph. A snapshot
	// needs a block element for both text mapping and deletion placement.
	wrap := n.Kind() == ast.KindParagraph && n.Parent().Kind() == ast.KindDocument && n.PreviousSibling() == nil && n.NextSibling() == nil
	if wrap {
		buf.WriteString("<p>")
	}
	if err := p.rawMarkdown().Renderer().Render(&buf, src, n); err != nil {
		return "", ""
	}
	if wrap {
		buf.WriteString("</p>")
	}
	safe := string(p.sanitizeReply(buf.String(), salt))
	doc, err := html.Parse(strings.NewReader(safe))
	if err != nil {
		return "", ""
	}
	var plain strings.Builder
	listItem := n.Kind() == ast.KindListItem
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style" || (listItem && (n.Data == "ul" || n.Data == "ol"))) {
			if n.Parent != nil {
				n.Parent.RemoveChild(n)
			}
			return
		}
		if n.Type == html.TextNode && n.Parent != nil && n.Parent.Data != "body" && n.Parent.Data != "head" {
			plain.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			walk(c)
			c = next
		}
	}
	walk(doc)
	var body *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "body" {
			body = n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	buf.Reset()
	if body != nil {
		for c := body.FirstChild; c != nil; c = c.NextSibling {
			_ = html.Render(&buf, c)
		}
	}
	return strings.TrimSpace(buf.String()), plain.String()
}

func (p *pageData) renderPanel(e EntryView) template.HTML {
	p.hasView, p.viewMermaid, p.viewMath, p.viewChart = false, false, false, false
	if e.Diff == nil {
		return p.convertWith(p.panelMarkdown(), e.Text, "entry/"+e.ID, nil)
	}
	oldSrc := []byte(e.Diff.old)
	oldUnits := bodyUnits(sharedBlockParser(p.noInlineTags, blockMarkdownOpts{rawHTML: true, panel: true, noIndentedCode: true}).Parse(text.NewReader(oldSrc)), oldSrc)
	data := panelDiffData{Prior: e.Prior, Current: e.VersionRef()}
	out := p.convertWith(p.panelMarkdown(), e.Text, "entry/"+e.ID, func(doc ast.Node, src []byte) {
		units := bodyUnits(doc, src)
		for _, edit := range e.Diff.edits {
			if edit.Block > len(units) || edit.oldTo > len(oldUnits) {
				continue // Cosmetic marks tolerate parser differences.
			}
			if oldView, curView := pairedWSViews(edit, oldUnits, units); oldView != nil {
				if vd := diffWSView(oldView.source(oldSrc), curView.source(src), p, "panel-view/"+e.ID); vd != nil && len(vd.Items) > 0 {
					raw, err := json.Marshal(wsViewDiffPayload{Items: vd.Items})
					if err == nil {
						curView.diffJSON = string(raw)
						continue
					}
				}
			}
			change := panelChange{Kind: edit.Kind, After: edit.Block == len(units)}
			var oldText strings.Builder
			for i := edit.oldFrom; i < edit.oldTo; i++ {
				h, text := p.panelSnapshot(oldUnits[i].node, oldSrc, fmt.Sprintf("panel-diff/%s/%d", e.ID, i))
				change.Old += h
				oldText.WriteString(text)
			}
			if edit.Kind == MarkMod && edit.Block < len(units) {
				if _, view := units[edit.Block].node.(*wsViewBlock); !view {
					_, current := p.panelSnapshot(units[edit.Block].node, src, "panel-current/"+e.ID)
					change.Words = diffWords(oldText.String(), current)
				}
			}
			mark := &changeNode{kind: strconv.Itoa(len(data.Changes)), panel: true}
			data.Changes = append(data.Changes, change)
			if edit.Block < len(units) {
				n := units[edit.Block].node
				n.Parent().InsertBefore(n.Parent(), n, mark)
			} else {
				doc.AppendChild(doc, mark)
			}
		}
	})
	raw, _ := json.Marshal(data)
	// json.Marshal escapes <, > and &, so authored content cannot terminate
	// this comment. Unlike an element, metadata leaves :last-child unchanged.
	return out + template.HTML(`<!--wbpdg-data:`+string(raw)+`-->`)
}
