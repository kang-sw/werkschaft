package wswhiteboard

import (
	"bytes"
	"html/template"
	"regexp"
	"sort"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
)

type wsViewDiffItem struct {
	Kind      string     `json:"k"`
	Locator   string     `json:"loc"`
	After     bool       `json:"after,omitempty"`
	Container string     `json:"cont,omitempty"`
	Old       string     `json:"old,omitempty"`
	Words     []wordEdit `json:"words,omitempty"`
	WordDiff  bool       `json:"wd,omitempty"`
}

type wsViewDiffPayload struct {
	Items []wsViewDiffItem `json:"items"`
}

type wsViewDiff struct {
	Items                    []wsViewDiffItem
	Added, Modified, Removed int
}

var (
	wsvMermaid      = regexp.MustCompile(`(?is)<v:mermaid(\b[^>]*)>(.*?)</v:mermaid>`)
	wsvChart        = regexp.MustCompile(`(?is)<v:chart(\b[^>]*)>(.*?)</v:chart>`)
	wsvOpaqueOpen   = regexp.MustCompile(`(?i)<(v:(?:mermaid|chart))([\s/>])`)
	wsvMermaidClose = regexp.MustCompile(`(?i)</v:mermaid\s*>`)
	wsvChartClose   = regexp.MustCompile(`(?i)</v:chart\s*>`)
	wsvTermOpen     = regexp.MustCompile(`(?i)<v:term([\s/>])`)
	wsvTermClose    = regexp.MustCompile(`(?i)</v:term\s*>`)
	wsvSelfOpen     = regexp.MustCompile(`(?i)<((?:ws|v):[a-z][a-z0-9-]*)([\s/>])`)
)

func wsvSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields(s) {
		out[name] = true
	}
	return out
}

var wsvDangerous = wsvSet("script iframe object embed style link form base meta template foreignobject")
var wsvWrappers = wsvSet("ws:view v:article v:steps v:split v:grid v:stack v:row v:compare v:tabs v:tab v:when v:drawer ul ol")
var wsvAtomic = wsvSet("v:card v:callout v:deep v:mermaid v:chart v:figure v:metric v:kv v:lead v:badge v:trigger v:popover")
var wsvLeaves = wsvSet("p h1 h2 h3 h4 h5 h6 li pre table blockquote div hr figure dl details")
var wsvWords = wsvSet("p h1 h2 h3 h4 h5 h6 li pre blockquote table v:lead")

func wsvList(tag string) bool { return tag == "ul" || tag == "ol" }

// These scanners deliberately mirror preprocessDsl in
// agents-plugin-tool/frontend/src/ws-view/dsl.ts. In particular,
// Mermaid is extracted before the quote-aware term and self-closing scans.
func wsvTagEnd(src string, start int) int {
	var quote byte
	for i := start; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
		} else if c == '"' || c == '\'' {
			quote = c
		} else if c == '>' {
			return i
		}
	}
	return -1
}

func wsvStripAttr(raw, target string) string {
	var out strings.Builder
	for i := 0; i < len(raw); {
		start := i
		for i < len(raw) && refSpace(raw[i]) {
			i++
		}
		if i == len(raw) {
			out.WriteString(raw[start:])
			break
		}
		name := i
		for i < len(raw) && !refSpace(raw[i]) && !strings.ContainsRune("=/>", rune(raw[i])) {
			i++
		}
		if i == name {
			i++
			out.WriteString(raw[start:i])
			continue
		}
		key, afterName := strings.ToLower(raw[name:i]), i
		for i < len(raw) && refSpace(raw[i]) {
			i++
		}
		if i < len(raw) && raw[i] == '=' {
			i++
			for i < len(raw) && refSpace(raw[i]) {
				i++
			}
			if i < len(raw) && (raw[i] == '"' || raw[i] == '\'') {
				q := raw[i]
				i++
				for i < len(raw) && raw[i] != q {
					i++
				}
				if i < len(raw) {
					i++
				}
			} else {
				for i < len(raw) && !refSpace(raw[i]) && raw[i] != '/' && raw[i] != '>' {
					i++
				}
			}
		} else {
			i = afterName
		}
		if key != target {
			out.WriteString(raw[start:i])
		}
	}
	return out.String()
}

type wsvOpaque struct{ attrs, body string }
type wsvTree struct {
	root      *wsvUnit
	nodes     map[string]*xhtml.Node
	locs      map[*xhtml.Node]string
	mmd       []wsvOpaque
	charts    []wsvOpaque
	terms     []string
	findClose func(*regexp.Regexp, string) []int
}
type wsvUnit struct {
	node                              *xhtml.Node
	loc, tag, key, own, residue, head string
	children                          []*wsvUnit
}

func (t *wsvTree) protect(src string) string {
	var out strings.Builder
	pos, scan := 0, 0
	findClose := t.findClose
	if findClose == nil {
		findClose = (*regexp.Regexp).FindStringIndex
	}
	mermaidClosable, chartClosable := true, true
	for scan < len(src) {
		m := wsvOpaqueOpen.FindStringSubmatchIndex(src[scan:])
		if m == nil {
			break
		}
		start := scan + m[0]
		tag := strings.ToLower(src[scan+m[2] : scan+m[3]])
		attrStart := start + 1 + len(tag)
		end := wsvTagEnd(src, attrStart)
		if end < 0 {
			break
		}
		attrs := src[attrStart:end]
		trimmed := strings.TrimRight(attrs, " \t\r\n\f")
		idxAttr := "data-wsv-mmd-idx"
		closeRE := wsvMermaidClose
		store := &t.mmd
		closable := &mermaidClosable
		if tag == "v:chart" {
			idxAttr = "data-wsv-chart-idx"
			closeRE = wsvChartClose
			store = &t.charts
			closable = &chartClosable
		}
		out.WriteString(src[pos:start])
		if strings.HasSuffix(trimmed, "/") {
			out.WriteString("<" + tag + wsvStripAttr(trimmed[:len(trimmed)-1], idxAttr) + "/>")
			pos, scan = end+1, end+1
			continue
		}
		// Once a closing tag is absent from the remainder, later openings of that
		// kind cannot match either; skip rescanning so protect stays O(N).
		var close []int
		if *closable {
			close = findClose(closeRE, src[end+1:])
			if close == nil {
				*closable = false
			}
		}
		if close == nil {
			out.WriteString("<" + tag + wsvStripAttr(attrs, idxAttr) + ">")
			pos, scan = end+1, end+1
			continue
		}
		closeStart, closeEnd := end+1+close[0], end+1+close[1]
		idx := len(*store)
		cleanAttrs := wsvStripAttr(attrs, idxAttr)
		*store = append(*store, wsvOpaque{cleanAttrs, src[end+1 : closeStart]})
		out.WriteString("<" + tag + cleanAttrs + " " + idxAttr + `="` + strconv.Itoa(idx) + `"></` + tag + ">")
		pos, scan = closeEnd, closeEnd
	}
	out.WriteString(src[pos:])
	src = out.String()
	out.Reset()
	pos, scan = 0, 0
	for scan < len(src) {
		m := wsvTermOpen.FindStringIndex(src[scan:])
		if m == nil {
			break
		}
		start := scan + m[0]
		attrStart := start + len("<v:term")
		end := wsvTagEnd(src, attrStart)
		if end < 0 {
			break
		}
		attrs := src[attrStart:end]
		trimmed := strings.TrimRight(attrs, " \t\r\n\f")
		out.WriteString(src[pos:start])
		if strings.HasSuffix(trimmed, "/") {
			out.WriteString("<v:term" + wsvStripAttr(trimmed[:len(trimmed)-1], "data-wsv-term-idx") + "/>")
			pos, scan = end+1, end+1
			continue
		}
		close := wsvTermClose.FindStringIndex(src[end+1:])
		if close == nil {
			out.WriteString("<v:term" + wsvStripAttr(attrs, "data-wsv-term-idx") + ">")
			pos, scan = end+1, end+1
			continue
		}
		closeStart, closeEnd := end+1+close[0], end+1+close[1]
		idx := len(t.terms)
		t.terms = append(t.terms, src[end+1:closeStart])
		out.WriteString("<v:term" + wsvStripAttr(attrs, "data-wsv-term-idx") + ` data-wsv-term-idx="` + strconv.Itoa(idx) + `"></v:term>`)
		pos, scan = closeEnd, closeEnd
	}
	out.WriteString(src[pos:])
	src = out.String()
	out.Reset()
	pos, scan = 0, 0
	for scan < len(src) {
		m := wsvSelfOpen.FindStringSubmatchIndex(src[scan:])
		if m == nil {
			break
		}
		start := scan + m[0]
		name := src[scan+m[2] : scan+m[3]]
		attrStart := start + 1 + len(name)
		end := wsvTagEnd(src, attrStart)
		if end < 0 {
			break
		}
		attrs := strings.TrimRight(src[attrStart:end], " \t\r\n\f")
		if strings.HasSuffix(attrs, "/") {
			out.WriteString(src[pos:start])
			out.WriteString("<" + name + attrs[:len(attrs)-1] + "></" + name + ">")
			pos = end + 1
		}
		scan = end + 1
	}
	out.WriteString(src[pos:])
	return out.String()
}

func wsvAttr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func wsvHeaderAttrs(tag string) map[string]bool {
	switch tag {
	case "v:article":
		return wsvSet("eyebrow title subtitle")
	case "v:beat":
		return wsvSet("num title")
	case "v:step":
		return wsvSet("num title tone")
	}
	return nil
}

func wsvAttrs(n *xhtml.Node, include func(string) bool) string {
	var attrs []string
	for _, a := range n.Attr {
		if a.Key == "data-wsv-diff" || a.Key == "data-wsv-mmd-idx" || a.Key == "data-wsv-chart-idx" || a.Key == "data-wsv-term-idx" {
			continue
		}
		if include == nil || include(a.Key) {
			attrs = append(attrs, a.Namespace+":"+a.Key+"="+strconv.Quote(strings.Join(strings.Fields(a.Val), " ")))
		}
	}
	sort.Strings(attrs)
	return strings.Join(attrs, " ")
}

func parseWSView(raw string, p *pageData) *wsvTree {
	t := &wsvTree{nodes: map[string]*xhtml.Node{}, locs: map[*xhtml.Node]string{}}
	resolved, _, _ := preprocessView(raw, p)
	doc, err := xhtml.Parse(strings.NewReader(t.protect(resolved)))
	if err != nil {
		return nil
	}
	var body, root *xhtml.Node
	var find func(*xhtml.Node)
	find = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.Data == "body" {
			body = n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if body == nil {
		return nil
	}
	find = func(n *xhtml.Node) {
		if root == nil && n.Type == xhtml.ElementNode && n.Data == "ws:view" {
			root = n
			return
		}
		for c := n.FirstChild; c != nil && root == nil; c = c.NextSibling {
			find(c)
		}
	}
	find(body)
	if root == nil {
		for c := body.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == xhtml.ElementNode {
				root = c
				break
			}
		}
	}
	if root == nil {
		return nil
	}
	var assign func(*xhtml.Node, string, int)
	assign = func(n *xhtml.Node, loc string, depth int) {
		if depth > 256 {
			panic("view diff depth budget")
		}
		t.nodes[loc], t.locs[n] = n, loc
		counts := map[string]int{}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != xhtml.ElementNode {
				continue
			}
			tag := strings.ToLower(c.Data)
			childLoc := tag + "[" + strconv.Itoa(counts[tag]) + "]"
			counts[tag]++
			if loc != "" {
				childLoc = loc + "/" + childLoc
			}
			assign(c, childLoc, depth+1)
		}
	}
	assign(root, "", 0)
	t.root = t.unit(root)
	return t
}

// source restores opaque bodies without ever exposing preprocessing indices.
// Dangerous DOM subtrees and author diff attributes have no structural presence.
func (t *wsvTree) source(n *xhtml.Node, omitLists bool) string {
	var clone func(*xhtml.Node) *xhtml.Node
	clone = func(n *xhtml.Node) *xhtml.Node {
		if n.Type == xhtml.ElementNode && (wsvDangerous[n.Data] || (omitLists && (n.Data == "ul" || n.Data == "ol"))) {
			return nil
		}
		if n.Type != xhtml.ElementNode && n.Type != xhtml.TextNode {
			return nil
		}
		c := &xhtml.Node{Type: n.Type, Data: n.Data, DataAtom: n.DataAtom, Namespace: n.Namespace}
		for _, a := range n.Attr {
			if a.Key != "data-wsv-diff" && a.Key != "data-wsv-term-idx" && a.Key != "data-wsv-mmd-idx" && a.Key != "data-wsv-chart-idx" {
				c.Attr = append(c.Attr, a)
			}
		}
		if n.Type == xhtml.ElementNode && n.Data == "v:mermaid" {
			i, err := strconv.Atoi(wsvAttr(n, "data-wsv-mmd-idx"))
			if err == nil && i >= 0 && i < len(t.mmd) {
				// RawNode is only serialized into escaped <pre> or sanitized HTML.
				return &xhtml.Node{Type: xhtml.RawNode, Data: "<v:mermaid" + wsvStripAttr(t.mmd[i].attrs, "data-wsv-diff") + ">" + t.mmd[i].body + "</v:mermaid>"}
			}
		}
		if n.Type == xhtml.ElementNode && n.Data == "v:chart" {
			i, err := strconv.Atoi(wsvAttr(n, "data-wsv-chart-idx"))
			if err == nil && i >= 0 && i < len(t.charts) {
				// RawNode is only serialized into escaped <pre> or sanitized HTML.
				return &xhtml.Node{Type: xhtml.RawNode, Data: "<v:chart" + wsvStripAttr(t.charts[i].attrs, "data-wsv-diff") + ">" + t.charts[i].body + "</v:chart>"}
			}
		}
		if n.Type == xhtml.ElementNode && n.Data == "v:term" {
			i, err := strconv.Atoi(wsvAttr(n, "data-wsv-term-idx"))
			if err == nil && i >= 0 && i < len(t.terms) {
				c.AppendChild(&xhtml.Node{Type: xhtml.RawNode, Data: t.restoreTermBody(t.terms[i])})
				return c
			}
		}
		for sub := n.FirstChild; sub != nil; sub = sub.NextSibling {
			if child := clone(sub); child != nil {
				c.AppendChild(child)
			}
		}
		return c
	}
	var b bytes.Buffer
	if c := clone(n); c != nil {
		_ = xhtml.Render(&b, c)
	}
	return b.String()
}

// Mermaid and chart extraction precede term extraction, so a protected term
// definition can itself contain those placeholders. Restore them before serialization.
func (t *wsvTree) restoreTermBody(body string) string {
	body = wsvMermaid.ReplaceAllStringFunc(body, func(raw string) string {
		z := xhtml.NewTokenizer(strings.NewReader(raw))
		if z.Next() != xhtml.StartTagToken {
			return raw
		}
		n := z.Token()
		i, err := strconv.Atoi(wsvAttr(&xhtml.Node{Attr: n.Attr}, "data-wsv-mmd-idx"))
		if err != nil || i < 0 || i >= len(t.mmd) {
			return raw
		}
		return "<v:mermaid" + t.mmd[i].attrs + ">" + t.mmd[i].body + "</v:mermaid>"
	})
	return wsvChart.ReplaceAllStringFunc(body, func(raw string) string {
		z := xhtml.NewTokenizer(strings.NewReader(raw))
		if z.Next() != xhtml.StartTagToken {
			return raw
		}
		n := z.Token()
		i, err := strconv.Atoi(wsvAttr(&xhtml.Node{Attr: n.Attr}, "data-wsv-chart-idx"))
		if err != nil || i < 0 || i >= len(t.charts) {
			return raw
		}
		return "<v:chart" + t.charts[i].attrs + ">" + t.charts[i].body + "</v:chart>"
	})
}

func (t *wsvTree) unit(n *xhtml.Node) *wsvUnit {
	u := &wsvUnit{node: n, loc: t.locs[n], tag: n.Data}
	if n.Data == "li" {
		u.own = "li " + strings.Join(strings.Fields(t.source(n, true)), " ")
		var nested func(*xhtml.Node)
		nested = func(p *xhtml.Node) {
			for sub := p.FirstChild; sub != nil; sub = sub.NextSibling {
				if sub.Type != xhtml.ElementNode || wsvDangerous[sub.Data] {
					continue
				}
				if wsvList(sub.Data) {
					u.children = append(u.children, t.unit(sub))
				} else {
					nested(sub)
				}
			}
		}
		nested(n)
		var key strings.Builder
		key.WriteString(u.own)
		for _, child := range u.children {
			key.WriteString(" " + child.key)
		}
		u.key = key.String()
		return u
	}
	if !wsvWrappers[n.Data] && n.Data != "v:beat" && n.Data != "v:step" {
		u.key = n.Data + " " + strings.Join(strings.Fields(t.source(n, false)), " ")
		if n.Data == "v:mermaid" || n.Data == "v:chart" {
			u.key = n.Data + " " + t.source(n, false)
		}
		return u
	}
	header := wsvHeaderAttrs(n.Data)
	u.head = wsvAttrs(n, func(k string) bool { return header[k] && wsvAttr(n, k) != "" })
	var residue strings.Builder
	if wsvList(n.Data) {
		residue.WriteString("kind:" + n.Data + " ")
	}
	residue.WriteString(wsvAttrs(n, func(k string) bool {
		return !header[k] && !(n.Data == "v:tab" && (k == "value" || k == "label"))
	}))
	var collect func(*xhtml.Node)
	collect = func(parent *xhtml.Node) {
		for c := parent.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == xhtml.TextNode {
				if s := strings.Join(strings.Fields(c.Data), " "); s != "" {
					residue.WriteString(" text:" + strconv.Quote(s))
				}
				continue
			}
			if c.Type != xhtml.ElementNode || wsvDangerous[c.Data] {
				continue
			}
			if wsvWrappers[c.Data] || wsvAtomic[c.Data] || wsvLeaves[c.Data] || c.Data == "v:beat" || c.Data == "v:step" {
				u.children = append(u.children, t.unit(c))
			} else {
				residue.WriteString(" unwrap:" + c.Data + " " + wsvAttrs(c, nil))
				collect(c)
			}
		}
	}
	collect(n)
	if n.Data == "v:tabs" {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == xhtml.ElementNode && c.Data == "v:tab" {
				residue.WriteString(" tab:" + strconv.Quote(wsvAttr(c, "value")) + ":" + strconv.Quote(wsvAttr(c, "label")))
			}
		}
	}
	u.residue = residue.String()
	kind := n.Data
	if wsvList(n.Data) {
		kind = "list"
	}
	var key strings.Builder
	key.WriteString(kind + " " + u.head + " " + u.residue)
	for _, child := range u.children {
		key.WriteString(" " + child.key)
	}
	u.key = key.String()
	return u
}

func wsvPlain(root *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			if wsvDangerous[n.Data] || (root.Data == "li" && n != root && (n.Data == "ul" || n.Data == "ol")) {
				return
			}
			if n.Data == "v:term" {
				label := wsvAttr(n, "label")
				if label == "" {
					label = wsvAttr(n, "title")
				}
				b.WriteString(label)
				return
			}
		}
		if n.Type == xhtml.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return b.String()
}

func (t *wsvTree) snapshot(u *wsvUnit, p *pageData, salt string, omitLists bool) string {
	raw := t.source(u.node, omitLists)
	if strings.HasPrefix(u.tag, "v:") && u.tag != "v:lead" {
		return "<pre>" + template.HTMLEscapeString(raw) + "</pre>"
	}
	if u.tag == "v:lead" {
		var b strings.Builder
		paragraphs := 0
		for c := u.node.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == xhtml.ElementNode && c.Data == "p" {
				if paragraphs > 0 {
					b.WriteString("<br>")
				}
				for sub := c.FirstChild; sub != nil; sub = sub.NextSibling {
					b.WriteString(t.source(sub, false))
				}
				paragraphs++
			} else {
				b.WriteString(t.source(c, false))
			}
		}
		raw = "<p>" + b.String() + "</p>"
	}
	return string(p.sanitizeReply(raw, salt))
}

// wsvPair is monotone weighted alignment. Stable section/tab identities outrank
// content similarity; equal-sized rewrites still pair by kind in source order.
func wsvPair(old, cur []*wsvUnit, budget *int) ([][2]int, bool) {
	n, m := len(old), len(cur)
	cells := (n + 1) * (m + 1)
	if cells > *budget {
		return nil, false
	}
	*budget -= cells
	scores := make([]float64, n*m)
	for i, a := range old {
		for j, b := range cur {
			if a.tag != b.tag && !(wsvList(a.tag) && wsvList(b.tag)) {
				continue
			}
			score := 0.0
			if a.key == b.key {
				score = 20
			} else if a.tag == "li" && a.own == b.own {
				score = 15
			}
			ids := []string(nil)
			if a.tag == "v:beat" || a.tag == "v:step" {
				ids = []string{"id", "num", "title"}
			}
			if a.tag == "v:tab" {
				ids = []string{"value", "label"}
			}
			for k, id := range ids {
				av, bv := wsvAttr(a.node, id), wsvAttr(b.node, id)
				if av != "" && av == bv {
					score = 100 / float64(k+1)
					break
				}
				if av != "" && bv != "" && (id == "id" || id == "value") {
					score = -1
					break
				}
			}
			if score == 0 {
				s := similarity(a.key, b.key)
				if a.tag == "li" {
					s = max(s, similarity(a.own, b.own))
				}
				if s >= pairThreshold {
					score = s
					if a.tag != b.tag {
						score *= 0.9
					}
				} else if n == m {
					score = 0.01
					if a.tag != b.tag {
						score = 0.005
					}
				}
			}
			if score > 0 {
				scores[i*m+j] = score
			}
		}
	}
	best := make([]float64, cells)
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			best[at(i, j)] = max(best[at(i+1, j)], best[at(i, j+1)])
			if s := scores[i*m+j]; s > 0 {
				best[at(i, j)] = max(best[at(i, j)], best[at(i+1, j+1)]+s)
			}
		}
	}
	var pairs [][2]int
	for i, j := 0, 0; i < n || j < m; {
		switch {
		case i < n && j < m && scores[i*m+j] > 0 && best[at(i, j)] == best[at(i+1, j+1)]+scores[i*m+j]:
			pairs = append(pairs, [2]int{i, j})
			i++
			j++
		case i < n && (j == m || best[at(i, j)] == best[at(i+1, j)]):
			pairs = append(pairs, [2]int{i, -1})
			i++
		default:
			pairs = append(pairs, [2]int{-1, j})
			j++
		}
	}
	return pairs, true
}

// diffWSView always pairs reference-neutral trees. Resolved trees only supply
// previews/text at those locators, so rendering cannot change the chip counts.
// Everything here is memory-only and cosmetic: depth/work limits or parser
// surprises return nil and leave the caller's whole-view fallback intact.
func diffWSView(oldRaw, curRaw string, p *pageData, salt string) (result *wsViewDiff) {
	defer func() {
		if recover() != nil {
			result = nil
		}
	}()
	old, cur := parseWSView(oldRaw, &pageData{}), parseWSView(curRaw, &pageData{})
	if old == nil || cur == nil {
		return nil
	}
	oldResolved, curResolved := old, cur
	snapshotPage := &pageData{}
	if p != nil {
		snapshotPage = newViewArticleCtx(p).child
		// Each pass owns mutable relay, icon, sanitizer and renderer state.
		oldResolved = parseWSView(oldRaw, newViewArticleCtx(p).child)
		curResolved = parseWSView(curRaw, newViewArticleCtx(p).child)
		if oldResolved == nil || curResolved == nil {
			return nil
		}
	}
	return diffWSViewTrees(old, cur, oldResolved, curResolved, snapshotPage, salt)
}

// diffWSViewPreservingWSTags parses both views once with preserveWSTags enabled
// so semantic summary extraction shares the exact same trees and locators as
// the diff without lowering direct-child <ws:wref>/<ws:act> tags into spans.
func diffWSViewPreservingWSTags(oldRaw, curRaw string) (result *wsViewDiff, oldTree, curTree *wsvTree) {
	defer func() {
		if recover() != nil {
			result, oldTree, curTree = nil, nil, nil
		}
	}()
	oldTree = parseWSView(oldRaw, &pageData{preserveWSTags: true})
	curTree = parseWSView(curRaw, &pageData{preserveWSTags: true})
	if oldTree == nil || curTree == nil {
		return nil, nil, nil
	}
	result = diffWSViewTrees(oldTree, curTree, oldTree, curTree, &pageData{}, "")
	if result == nil {
		return nil, nil, nil
	}
	return result, oldTree, curTree
}

func diffWSViewTrees(old, cur, oldResolved, curResolved *wsvTree, snapshotPage *pageData, salt string) *wsViewDiff {
	d := &wsViewDiff{}
	budget := maxDiffCells
	resolved := func(t *wsvTree, u *wsvUnit) *wsvUnit {
		if n := t.nodes[u.loc]; n != nil && n.Data == u.tag {
			copy := *u
			copy.node = n
			return &copy
		}
		return u
	}
	oldHTML := func(u *wsvUnit, omitLists bool) string {
		return oldResolved.snapshot(resolved(oldResolved, u), snapshotPage, salt+"/"+u.loc, omitLists)
	}
	emit := func(item wsViewDiffItem) {
		// Siblings removed at one anchor share a preview, but retain their
		// individual contribution to the summary.
		if len(d.Items) > 0 && item.Kind == MarkDel {
			last := &d.Items[len(d.Items)-1]
			if last.Kind == MarkDel && last.Locator == item.Locator && last.Container == item.Container && last.After == item.After {
				last.Old += item.Old
				d.Removed++
				return
			}
		}
		d.Items = append(d.Items, item)
		switch item.Kind {
		case MarkNew:
			d.Added++
		case MarkMod:
			d.Modified++
		case MarkDel:
			d.Removed++
		}
	}
	var diff func(*wsvUnit, *wsvUnit) bool
	var children func([]*wsvUnit, []*wsvUnit, string) bool
	children = func(a, b []*wsvUnit, container string) bool {
		pairs, ok := wsvPair(a, b, &budget)
		if !ok {
			return false
		}
		current := 0
		for _, pair := range pairs {
			oi, ci := pair[0], pair[1]
			if ci >= 0 {
				current = ci
			}
			switch {
			case oi >= 0 && ci >= 0:
				if !diff(a[oi], b[ci]) {
					return false
				}
				current = ci + 1
			case oi < 0:
				if b[ci].tag == "v:tab" {
					if !children(nil, b[ci].children, b[ci].loc) {
						return false
					}
				} else {
					emit(wsViewDiffItem{Kind: MarkNew, Locator: b[ci].loc})
					if b[ci].tag == "li" && len(b[ci].children) > 0 {
						if !children(nil, b[ci].children, b[ci].loc) {
							return false
						}
					}
				}
				current = ci + 1
			default:
				u := a[oi]
				if u.tag == "v:tab" {
					// Removed tab content has no current panel. Its units share
					// the surrounding tabs' next-child or end anchor.
					for _, sub := range u.children {
						item := wsViewDiffItem{Kind: MarkDel, Old: oldHTML(sub, false)}
						if current < len(b) {
							item.Locator = b[current].loc
						} else {
							item.Container = container
							item.After = true
						}
						emit(item)
					}
					continue
				}
				item := wsViewDiffItem{Kind: MarkDel, Old: oldHTML(u, false)}
				if current < len(b) {
					item.Locator = b[current].loc
				} else if len(b) > 0 {
					item.Locator = b[len(b)-1].loc
					item.After = true
				} else {
					item.Container = container
					item.After = true
				}

				emit(item)
			}
		}
		return true
	}
	diff = func(a, b *wsvUnit) bool {
		if a.key == b.key {
			return true
		}
		if b.tag == "li" {
			if a.own != b.own {
				item := wsViewDiffItem{
					Kind:     MarkMod,
					Locator:  b.loc,
					Old:      oldHTML(a, true),
					WordDiff: true,
					Words:    diffWords(wsvPlain(resolved(oldResolved, a).node), wsvPlain(resolved(curResolved, b).node)),
				}
				emit(item)
			}
			return children(a.children, b.children, b.loc)
		}
		container := wsvWrappers[b.tag] || b.tag == "v:beat" || b.tag == "v:step"
		if !container {
			item := wsViewDiffItem{Kind: MarkMod, Locator: b.loc, Old: oldHTML(a, false)}
			if wsvWords[b.tag] {
				item.WordDiff = true
				item.Words = diffWords(wsvPlain(resolved(oldResolved, a).node), wsvPlain(resolved(curResolved, b).node))
			}
			emit(item)
			return true
		}
		if a.head != b.head {
			kind := MarkMod
			if a.head == "" {
				kind = MarkNew
			} else if b.head == "" {
				kind = MarkDel
			}
			item := wsViewDiffItem{Kind: kind, Locator: b.loc + "/@head", Old: oldHTML(a, false)}
			if kind == MarkDel {
				item.Locator = b.loc
				if len(b.children) > 0 {
					item.Locator = b.children[0].loc
				}
			}
			emit(item)
		}
		if a.residue != b.residue {
			loc := b.loc
			if b.tag == "v:tabs" || b.tag == "v:drawer" {
				loc += "/@head"
			}
			emit(wsViewDiffItem{Kind: MarkMod, Locator: loc, Old: oldHTML(a, false)})
		}
		return children(a.children, b.children, b.loc)
	}
	if !diff(old.root, cur.root) {
		return nil
	}
	return d
}
