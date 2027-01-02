package wswhiteboard

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"html"
	"html/template"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	xhtml "golang.org/x/net/html"
)

// Reference is a display projection, never a stored representation. ID is
// normalized (decimal q, pN, a topic stem, or eN); Topic is a DOM anchor.
type Reference struct {
	Kind, ID, Label, Anchor, Topic string
	Canonical                      string
	Summary, Status                string
	Paired                         bool
	Resolved                       bool
	literal                        bool
}

// ReferenceLookup is an immutable snapshot of the already loaded board.
// A nil lookup resolves every token to non-navigating text.
type ReferenceLookup map[string]Reference

func referenceKey(kind, id string) string { return kind + ":" + id }

func panelReferenceKey(topic, panel string) string {
	return "panel:" + strconv.Quote(topic) + ":" + strconv.Quote(panel)
}

func referenceSummary(source string) string {
	return referenceSummaries.get(source)
}

func uncachedReferenceSummary(source string) string {
	source = strings.Join(strings.Fields(PlainHTML(source)), " ")
	if utf8.RuneCountInString(source) > 480 {
		return string([]rune(source)[:480]) + "…"
	}
	return source
}

func referenceTopic(name string) string { return "topic-" + hex.EncodeToString([]byte(name)) }

// newTextReferenceLookup builds the label-only subset of ReferenceLookup used
// by plain-text projection (State.TextRefs), skipping expensive PlainHTML
// summary extraction across every historical item and panel in the board.
func newTextReferenceLookup(s *State) ReferenceLookup {
	if s == nil {
		return ReferenceLookup{}
	}
	out := make(ReferenceLookup, len(s.Items)+len(s.Topics)*4)
	addTopic := func(name string) {
		if _, exists := out[referenceKey("topic", name)]; exists {
			return
		}
		label := s.Labels[name]
		if label == "" {
			label = name
		}
		anchor := referenceTopic(name)
		out[referenceKey("topic", name)] = Reference{Kind: "topic", ID: name, Label: label, Anchor: anchor, Topic: anchor, Resolved: true}
	}
	for _, item := range s.Items {
		addTopic(item.Topic)
		id := strconv.Itoa(item.ID)
		out[referenceKey("q", id)] = Reference{Kind: "q", ID: id, Label: FormatID(item.ID), Anchor: "item-" + id, Topic: referenceTopic(item.Topic), Resolved: true, Status: item.Status}
	}
	for _, topic := range s.Topics {
		anchor := referenceTopic(topic.Name)
		label := s.Labels[topic.Name]
		if label == "" {
			label = topic.Name
		}
		out[referenceKey("topic", topic.Name)] = Reference{Kind: "topic", ID: topic.Name, Label: label, Anchor: anchor, Topic: anchor, Resolved: true}
		names := make(map[string]string)
		for _, e := range topic.Entries {
			if e.PanelName != "" {
				names[e.PanelID] = e.PanelName
			}
		}
		for _, e := range topic.Entries {
			out[referenceKey("e", e.ID)] = Reference{Kind: "e", ID: e.ID, Label: e.ID, Anchor: e.ID, Topic: anchor, Resolved: true}
			if e.PanelID != "" {
				ref := Reference{Kind: "p", ID: e.PanelID, Label: e.PanelID, Anchor: e.PanelID, Topic: anchor, Resolved: true}
				out[referenceKey("p", e.PanelID)] = ref
				if name := names[e.PanelID]; name != "" {
					ref.Kind, ref.Label = "topic", label+" · "+name
					out[panelReferenceKey(topic.Name, name)] = ref
				}
			}
		}
	}
	return out
}

// NewReferenceLookup includes closed topics and every retained entry/version.
// It does no I/O and retains no mutable State data.
func NewReferenceLookup(s *State) ReferenceLookup {
	return buildReferenceLookup(s, true)
}

// Projection resolves entries by point read. Only the last version of each
// panel can supply a surviving panel reference or topic-local alias.
func newNonEntryReferenceLookup(s *State) ReferenceLookup {
	return buildReferenceLookup(s, false)
}

func buildReferenceLookup(s *State, includeEntries bool) ReferenceLookup {
	if s == nil {
		return ReferenceLookup{}
	}
	out := make(ReferenceLookup, len(s.Items)+len(s.Topics)*4)
	closed := make(map[string]bool, len(s.ClosedTopics))
	for _, name := range s.ClosedTopics {
		closed[name] = true
	}
	topicDocs := make(map[string]struct{}, len(s.Topics))
	for _, topic := range s.Topics {
		topicDocs[topic.Name] = struct{}{}
	}
	// Track only the last item title per item-only topic so referenceSummary
	// runs once per such topic rather than on every historical item.
	lastItemTitle := make(map[string]string)
	for _, item := range s.Items {
		if _, hasDoc := topicDocs[item.Topic]; !hasDoc {
			lastItemTitle[item.Topic] = item.Title
		}
		id := strconv.Itoa(item.ID)
		out[referenceKey("q", id)] = Reference{Kind: "q", ID: id, Label: FormatID(item.ID), Anchor: "item-" + id, Topic: referenceTopic(item.Topic), Resolved: true, Summary: referenceSummary(item.Title + " " + item.Rationale), Status: item.Status}
	}
	for name, title := range lastItemTitle {
		label := s.Labels[name]
		if label == "" {
			label = name
		}
		anchor := referenceTopic(name)
		status := "open"
		if closed[name] {
			status = "closed"
		}
		out[referenceKey("topic", name)] = Reference{Kind: "topic", ID: name, Label: label, Anchor: anchor, Topic: anchor, Resolved: true, Summary: referenceSummary(title), Status: status}
	}
	for _, topic := range s.Topics {
		anchor := referenceTopic(topic.Name)
		label := s.Labels[topic.Name]
		if label == "" {
			label = topic.Name
		}
		// A stored topic recap wins; the latest panel recap or log line is the
		// fallback, then the body.
		summary := topic.Recap
		if summary == "" {
			summary = topic.Body
			for _, e := range topic.Entries {
				if e.Recap != "" {
					summary = e.Recap
				} else if e.IsLog() {
					summary = e.Text
				}
			}
		}
		status := "open"
		if closed[topic.Name] {
			status = "closed"
		}
		out[referenceKey("topic", topic.Name)] = Reference{Kind: "topic", ID: topic.Name, Label: label, Anchor: anchor, Topic: anchor, Resolved: true, Summary: referenceSummary(summary), Status: status}
		type panelVersion struct {
			name string
			last int
		}
		panels := make(map[string]panelVersion)
		for i, e := range topic.Entries {
			if e.PanelID == "" {
				continue
			}
			p := panels[e.PanelID]
			if e.PanelName != "" {
				p.name = e.PanelName
			}
			p.last = i
			panels[e.PanelID] = p
		}
		// Keep traversal order even when different panels share an alias.
		for i, e := range topic.Entries {
			p, ok := panels[e.PanelID]
			finalPanel := ok && p.last == i
			if !includeEntries && !finalPanel {
				continue
			}
			sum := referenceSummary(e.Recap + " " + e.Text)
			if includeEntries {
				out[referenceKey("e", e.ID)] = Reference{Kind: "e", ID: e.ID, Label: e.ID, Anchor: e.ID, Topic: anchor, Resolved: true, Summary: sum, Status: status}
			}
			if finalPanel {
				ref := Reference{Kind: "p", ID: e.PanelID, Label: e.PanelID, Anchor: e.PanelID, Topic: anchor, Resolved: true, Summary: sum, Status: status}
				out[referenceKey("p", e.PanelID)] = ref
				if name := p.name; name != "" {
					ref.Kind, ref.Label = "topic", label+" · "+name
					out[panelReferenceKey(topic.Name, name)] = ref
				}
			}
		}
	}
	return out
}

// ReferenceToken is one complete authored token. Invalid target attributes
// still produce a token so writes and surrounding content remain usable.
type ReferenceToken struct {
	Kind, ID, Label string
	Panel           string
	Paired, Valid   bool
}

// ParseReference consumes a complete <ws:wref> at the start of source. It
// decodes attribute/label entities once, treats paired labels as text, and
// never treats presentation attributes as navigation authority.
func ParseReference(source string) (ReferenceToken, int) {
	const open = "<ws:wref"
	if !strings.HasPrefix(source, open) || len(source) == len(open) {
		return ReferenceToken{}, 0
	}
	if c := source[len(open)]; !refSpace(c) && c != '/' && c != '>' {
		return ReferenceToken{}, 0
	}
	end := refTagEnd(source)
	if end < 0 {
		return ReferenceToken{}, 0
	}
	attrs := strings.TrimSpace(source[len(open):end])
	self := strings.HasSuffix(attrs, "/")
	if self {
		attrs = strings.TrimSpace(strings.TrimSuffix(attrs, "/"))
	}
	t := ReferenceToken{Valid: true}
	targets := 0
	panels := 0
	for attrs != "" {
		i := 0
		for i < len(attrs) && !refSpace(attrs[i]) && attrs[i] != '=' {
			i++
		}
		if i == 0 {
			t.Valid = false
			break
		}
		name := attrs[:i]
		attrs = strings.TrimSpace(attrs[i:])
		if !strings.HasPrefix(attrs, "=") {
			t.Valid = false
			break
		}
		attrs = strings.TrimSpace(attrs[1:])
		if len(attrs) == 0 || (attrs[0] != '\'' && attrs[0] != '"') {
			t.Valid = false
			break
		}
		quote := attrs[0]
		j := strings.IndexByte(attrs[1:], quote)
		if j < 0 {
			t.Valid = false
			break
		}
		value := strings.TrimSpace(html.UnescapeString(attrs[1 : 1+j]))
		attrs = attrs[j+2:]
		if len(attrs) > 0 && !refSpace(attrs[0]) {
			t.Valid = false
		}
		attrs = strings.TrimSpace(attrs)
		if name == "panel" {
			panels++
			t.Panel = value
			if value == "" {
				t.Valid = false
			}
		}
		if name == "q" || name == "p" || name == "topic" || name == "e" {
			targets++
			if targets == 1 {
				t.Kind, t.ID = name, value
			}
		}
	}
	used := end + 1
	if !self {
		close := strings.Index(source[used:], "</ws:wref>")
		if close < 0 {
			return ReferenceToken{}, 0
		}
		t.Paired = true
		t.Label = html.UnescapeString(source[used : used+close])
		used += close + len("</ws:wref>")
	}
	if targets != 1 || t.ID == "" || panels > 1 || panels == 1 && t.Kind != "topic" {
		t.Valid = false
	}
	if t.Kind != "topic" {
		id := t.ID
		if t.Kind == "p" || t.Kind == "e" {
			id = strings.TrimPrefix(id, t.Kind)
		}
		for _, c := range id {
			if c < '0' || c > '9' {
				t.Valid = false
			}
		}
		n, err := strconv.Atoi(id)
		if err != nil || n <= 0 {
			t.Valid = false
		}
		if t.Valid {
			t.ID = strconv.Itoa(n)
			if t.Kind != "q" {
				t.ID = t.Kind + t.ID
			}
		}
	}
	return t, used
}

func refSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func refTagEnd(s string) int {
	var quote byte
	for i := 1; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
		} else if c == '>' {
			return i
		}
	}
	return -1
}

// Resolve returns a safe label even for malformed or unknown targets.
func (lookup ReferenceLookup) Resolve(t ReferenceToken) Reference {
	r := Reference{Kind: t.Kind, ID: t.ID, Label: t.ID}
	if t.Valid {
		key := referenceKey(t.Kind, t.ID)
		if t.Panel != "" {
			key = panelReferenceKey(t.ID, t.Panel)
		}
		if found, ok := lookup[key]; ok {
			r = found
		}
		if !r.Resolved && t.Kind == "q" {
			n, _ := strconv.Atoi(t.ID)
			r.Label = FormatID(n)
		}
	}
	r.Canonical = r.Label
	r.Paired = t.Paired
	if t.Paired {
		r.Label = t.Label
	} else if r.Label == "" {
		r.Label = "reference"
	}
	return r
}

// ReferenceText shields complete references before Markdown/HTML parsers can
// unwrap self-closing tags or interpret custom labels. Markers are absent
// from the source, and restored only in rendered text, never in attributes.
type ReferenceText struct {
	Source string
	prefix string
	refs   []Reference
}

// PrepareReferenceText uses Markdown's own code boundaries, plus raw HTML
// code/pre and tag boundaries. The same tokens drive HTML, text and cache keys.
func PrepareReferenceText(source string, lookup ReferenceLookup) ReferenceText {
	if !strings.Contains(source, "<ws:wref") {
		return ReferenceText{Source: source}
	}
	return referencePlans.get(source).resolve(lookup)
}

func prepareReferenceText(source string, lookup ReferenceLookup, protected []text.Segment, refParser ...parser.Parser) ReferenceText {
	return buildReferencePlan(source, protected, refParser...).resolve(lookup)
}

func buildReferencePlan(source string, protected []text.Segment, refParser ...parser.Parser) referencePlan {
	r := referencePlan{source: source}
	if !strings.Contains(source, "<ws:wref") {
		return r
	}
	r.prefix = "WSWREFTOKEN"
	decodedSource := html.UnescapeString(source)
	for strings.Contains(source, r.prefix) || strings.Contains(decodedSource, r.prefix) {
		r.prefix += "X"
	}
	src := []byte(source)
	parse := docParser
	if len(refParser) > 0 && refParser[0] != nil {
		parse = refParser[0]
	}
	_ = ast.Walk(parse.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindCodeSpan:
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					protected = append(protected, t.Segment)
				}
			}
			return ast.WalkSkipChildren, nil
		case ast.KindCodeBlock, ast.KindFencedCodeBlock, kindMathBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				protected = append(protected, n.Lines().At(i))
			}
			return ast.WalkSkipChildren, nil
		case kindMathInline:
			protected = append(protected, n.(*mathInline).segments...)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	sort.Slice(protected, func(i, j int) bool { return protected[i].Start < protected[j].Start })
	var b strings.Builder
	last, pi := 0, 0
	lastClose := strings.LastIndex(source, "</ws:wref>")
	opaqueTail := false
	parseAt := func(i int) (ReferenceToken, int) {
		candidate := source[i:]
		// Without a later closing tag, do not rescan the remaining payload
		// for each incomplete paired opener (including inside code/pre).
		if strings.HasPrefix(candidate, "<ws:wref") {
			if end := refTagEnd(candidate); end >= 0 {
				if i > lastClose {
					candidate = candidate[:end+1]
				}
			} else {
				// An unfinished quoted tag owns the remaining source. Scanning
				// it again at each nested '<' would make partial streams quadratic.
				opaqueTail = true
				return ReferenceToken{}, 0
			}
		}
		return ParseReference(candidate)
	}
	var literals []string
	for i := 0; i < len(source); {
		for pi < len(protected) && protected[pi].Stop <= i {
			pi++
		}
		if pi < len(protected) && protected[pi].Start <= i {
			i = protected[pi].Stop
			continue
		}
		if source[i] != '<' {
			i++
			continue
		}
		if len(literals) > 0 {
			literal := literals[len(literals)-1]
			if literal != "code" && literal != "pre" {
				// HTML raw-text elements end at their own closing tag, even
				// when the tag-looking text is quoted in a script or stylesheet.
				close := "</" + literal
				if len(source)-i <= len(close) || !strings.EqualFold(source[i:i+len(close)], close) || (source[i+len(close)] != '>' && !refSpace(source[i+len(close)])) {
					i++
					continue
				}
			}
		}
		escaped := false
		for j := i - 1; j >= 0 && source[j] == '\\'; j-- {
			escaped = !escaped
		}
		if !escaped || len(literals) > 0 {
			if t, n := parseAt(i); n > 0 {
				b.WriteString(source[last:i])
				b.WriteString(r.prefix + strconv.Itoa(len(r.tokens)) + "END")
				if len(literals) > 0 {
					r.tokens = append(r.tokens, referencePlanToken{literal: source[i : i+n]})
				} else {
					r.tokens = append(r.tokens, referencePlanToken{token: t})
				}
				i += n
				last = i
				continue
			}
			if opaqueTail {
				break
			}
		}
		// A comparison or repeated '<' cannot begin HTML markup. Avoid a
		// tokenizer scan through the remaining text for each such character.
		if i+1 == len(source) {
			i++
			continue
		}
		next := source[i+1]
		if !(next >= 'a' && next <= 'z' || next >= 'A' && next <= 'Z' || next == '/' || next == '!' || next == '?') {
			i++
			continue
		}
		z := xhtml.NewTokenizer(strings.NewReader(source[i:]))
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			// Incomplete markup consumes the remaining stream as one opaque
			// tail; do not retry tokenization from its nested '<' characters.
			break
		}
		if tt != xhtml.StartTagToken && tt != xhtml.EndTagToken && tt != xhtml.SelfClosingTagToken && tt != xhtml.CommentToken && tt != xhtml.DoctypeToken {
			i++
			continue
		}
		rawLen := len(z.Raw())
		if tt == xhtml.StartTagToken || tt == xhtml.EndTagToken || tt == xhtml.SelfClosingTagToken {
			name, _ := z.TagName()
			s := string(name)
			// HTML ignores self-closing syntax on these nonvoid literal elements.
			if (tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken) && (s == "code" || s == "pre" || s == "script" || s == "style" || s == "textarea") {
				literals = append(literals, s)
			} else if tt == xhtml.EndTagToken {
				for j := len(literals) - 1; j >= 0; j-- {
					if literals[j] == s {
						literals = literals[:j]
						break
					}
				}
			}
		}
		i += rawLen
	}
	b.WriteString(source[last:])
	r.source = b.String()
	return r
}

func (r ReferenceText) marker(i int) string { return r.prefix + strconv.Itoa(i) + "END" }

// Plain projects references without interpreting the surrounding source.
func (r ReferenceText) Plain() string {
	return r.replaceMarkers(r.Source, func(ref Reference) string { return ref.Label })
}

// Replacement scans only original text: decoded custom labels may themselves
// contain marker-shaped text and must never be interpreted a second time.
func (r ReferenceText) replaceMarkers(source string, render func(Reference) string) string {
	return r.replaceMarkersIndexed(source, func(_ int, ref Reference) string { return render(ref) })
}

// RetainMarkers keeps references when a preview collapses enclosing HTML.
// Literal code and opaque-element contents never escape their boundary.
func (r ReferenceText) RetainMarkers(fragment string) string {
	var b strings.Builder
	r.replaceMarkersIndexed(fragment, func(i int, ref Reference) string {
		if !ref.literal {
			b.WriteString(r.marker(i))
			b.WriteByte(' ')
		}
		return ""
	})
	return strings.TrimSpace(b.String())
}

func (r ReferenceText) replaceMarkersIndexed(source string, render func(int, Reference) string) string {
	if len(r.refs) == 0 {
		return source
	}
	var b strings.Builder
	for {
		at := strings.Index(source, r.prefix)
		if at < 0 {
			b.WriteString(source)
			break
		}
		b.WriteString(source[:at])
		source = source[at:]
		end := strings.Index(source[len(r.prefix):], "END")
		if end >= 0 {
			stop := len(r.prefix) + end
			index, err := strconv.Atoi(source[len(r.prefix):stop])
			if err == nil && index >= 0 && index < len(r.refs) {
				b.WriteString(render(index, r.refs[index]))
				source = source[stop+3:]
				continue
			}
		}
		b.WriteByte(source[0])
		source = source[1:]
	}
	return b.String()
}

// Key includes only referenced targets, including unresolved ones. Moves,
// creation/deletion and topic-title changes invalidate dependent cache rows.
func (r ReferenceText) Key() string {
	var b strings.Builder
	for _, ref := range r.refs {
		writeReferenceKey(&b, ref)
	}
	return b.String()
}

func writeReferenceKey(b *strings.Builder, ref Reference) {
	if !ref.literal {
		fmt.Fprintf(b, "\x00%s\x00%s\x00%t\x00%s\x00%s\x00%s", ref.Kind, ref.ID, ref.Resolved, ref.Label+"\x00"+ref.Canonical, ref.Anchor, ref.Topic)
	}
}

// HTML restores generated chips into Markdown output; enclosing authored
// anchors receive only label text, so interactive controls never nest.
func (r ReferenceText) HTML(fragment string) template.HTML {
	return template.HTML(r.restoreHTML(fragment, func(ref Reference, inLink bool) string { return referenceHTML(ref, inLink, nil, "") }))
}

func (r ReferenceText) restoreHTML(fragment string, render func(Reference, bool) string) string {
	return r.restoreHTMLWith(fragment, nil, render)
}

func (r ReferenceText) restoreHTMLWith(fragment string, init *inlineRestoreContext, render func(Reference, bool) string) string {
	if len(r.refs) == 0 {
		return fragment
	}
	if (init == nil || init.blocked == 0) && canFastRestoreHTML(fragment, r.prefix) {
		return r.replaceMarkers(fragment, func(ref Reference) string { return render(ref, false) })
	}
	return r.restoreHTMLTokenizer(fragment, init, render)
}

func (r ReferenceText) restoreHTMLTokenizer(fragment string, init *inlineRestoreContext, render func(Reference, bool) string) string {
	z := xhtml.NewTokenizer(strings.NewReader(fragment))
	var b bytes.Buffer
	var context inlineRestoreContext
	if init != nil {
		context = init.clone()
	}
	for {
		tt := z.Next()
		raw := string(z.Raw())
		if tt == xhtml.ErrorToken {
			if z.Err() != io.EOF {
				return fragment
			}
			break
		}
		if tt == xhtml.StartTagToken || tt == xhtml.SelfClosingTagToken || tt == xhtml.EndTagToken {
			context.observe(z.Token())
		}
		if tt == xhtml.TextToken {
			raw = r.replaceMarkers(raw, func(ref Reference) string { return render(ref, context.blocked > 0) })
		} else {
			raw = r.replaceMarkers(raw, func(ref Reference) string { return html.EscapeString(ref.Label) })
		}
		b.WriteString(raw)
	}
	return b.String()
}

// canFastRestoreHTML reports whether fragment contains only plain text and
// simple attribute-free, non-blocking, non-rawtext HTML tags so restoreHTMLWith
// can skip xhtml.NewTokenizer without changing a single output byte. It fails
// closed on any comment, declaration, attribute, quote, unclosed '<', marker
// inside a tag, blocking control, or rawtext/foreign element.
func canFastRestoreHTML(fragment, prefix string) bool {
	if !strings.ContainsRune(fragment, '<') {
		return true
	}
	for i := 0; i < len(fragment); {
		rel := strings.IndexByte(fragment[i:], '<')
		if rel < 0 {
			return true
		}
		lt := i + rel
		gtRel := strings.IndexByte(fragment[lt+1:], '>')
		if gtRel < 0 {
			return false
		}
		gt := lt + 1 + gtRel
		inner := fragment[lt+1 : gt]
		if len(inner) == 0 || inner[0] == '!' || inner[0] == '?' {
			return false
		}
		if prefix != "" && strings.Contains(inner, prefix) {
			return false
		}
		pos := 0
		closing := false
		if inner[0] == '/' {
			closing = true
			pos = 1
		}
		if pos >= len(inner) || !isASCIIAlpha(inner[pos]) {
			return false
		}
		nameStart := pos
		pos++
		for pos < len(inner) && (isASCIIAlpha(inner[pos]) || inner[pos] >= '0' && inner[pos] <= '9' || inner[pos] == '-') {
			pos++
		}
		name := inner[nameStart:pos]
		// Reject everything after the tag name except ASCII whitespace and,
		// on non-end tags, at most one optional trailing '/'.
		for pos < len(inner) && isHTMLSpace(inner[pos]) {
			pos++
		}
		if pos < len(inner) && inner[pos] == '/' {
			if closing {
				return false
			}
			pos++
			for pos < len(inner) && isHTMLSpace(inner[pos]) {
				pos++
			}
		}
		if pos != len(inner) || isFastRestoreRejectedTag(name) {
			return false
		}
		i = gt + 1
	}
	return true
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isFastRestoreRejectedTag(name string) bool {
	if len(name) > len("plaintext") {
		return false
	}
	var buf [len("plaintext")]byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	switch string(buf[:len(name)]) {
	case "a", "button",
		"script", "style", "textarea", "title", "xmp", "iframe", "noembed", "noframes", "plaintext", "noscript", "svg", "math":
		return true
	}
	return false
}

// inlineRestoreContext tracks enclosing controls and math without confusing a
// nested same-tag span with the end of its outer role=button scope.
type inlineRestoreContext struct {
	stack   []inlineRestoreElement
	blocked int
}

func (c *inlineRestoreContext) clone() inlineRestoreContext {
	if c == nil {
		return inlineRestoreContext{}
	}
	return inlineRestoreContext{
		stack:   append([]inlineRestoreElement(nil), c.stack...),
		blocked: c.blocked,
	}
}

type inlineRestoreElement struct {
	tag     string
	blocked bool
}

func (c *inlineRestoreContext) observe(token xhtml.Token) {
	tag := token.Data
	if token.Type == xhtml.EndTagToken {
		for i := len(c.stack) - 1; i >= 0; i-- {
			if c.stack[i].tag != tag {
				continue
			}
			for _, frame := range c.stack[i:] {
				if frame.blocked {
					c.blocked--
				}
			}
			c.stack = c.stack[:i]
			break
		}
		return
	}
	if voidTags[tag] {
		return
	}
	blocked := tag == "a" || tag == "button"
	for _, attr := range token.Attr {
		if attr.Namespace != "" {
			continue
		}
		if attr.Key == "role" && strings.EqualFold(strings.TrimSpace(attr.Val), "button") {
			blocked = true
		}
		if attr.Key == "data-ws-math" && (tag == "span" || tag == "div") && (attr.Val == "inline" || attr.Val == "block") {
			blocked = true
		}
	}
	c.stack = append(c.stack, inlineRestoreElement{tag: tag, blocked: blocked})
	if blocked {
		c.blocked++
	}
}

// RenderReference renders a resolver result outside the Markdown pipeline.
func RenderReference(ref Reference) template.HTML {
	return template.HTML(referenceHTML(ref, false, nil, ""))
}

func referenceHTML(ref Reference, inLink bool, trusted *[]trustedTarget, prefix string) string {
	label := html.EscapeString(ref.Label)
	if inLink || ref.literal {
		return label
	}
	// Short custom labels on numeric references retain the compact pill;
	// topics and longer prose flow with the surrounding text.
	inline := ref.Kind == "topic" || ref.Paired && utf8.RuneCountInString(ref.Label) > 12
	class := "wbref"
	if ref.Paired {
		class += " is-paired"
	}
	if inline && ref.Kind != "topic" {
		class += " is-inline"
	}
	attrs := [][2]string{{"class", class}, {"data-kind", ref.Kind}}
	tag := "span"
	if ref.Resolved {
		tag = "a"
		attrs = append(attrs, [2]string{"href", "#" + ref.Anchor}, [2]string{"data-wb-nav", ref.Anchor}, [2]string{"data-wb-topic", ref.Topic})
	} else {
		attrs = append(attrs, [2]string{"data-missing", "true"})
	}
	var b strings.Builder
	b.WriteString("<" + tag)
	for _, a := range attrs {
		b.WriteString(` ` + a[0] + `="` + html.EscapeString(a[1]) + `"`)
	}
	if trusted != nil {
		*trusted = append(*trusted, trustedTarget{attrs: attrs, reference: true})
		b.WriteString(` ` + trustAttr + `="` + prefix + strconv.Itoa(len(*trusted)-1) + `"`)
	}
	if inline {
		label = "⁠" + label
	}
	b.WriteString(`><span class="wbref-ico" aria-hidden="true"><svg viewBox="0 0 16 16">` + referenceIcon(ref.Kind) + `</svg></span><span class="wbref-lbl">` + label + `</span></` + tag + `>`)
	return b.String()
}

func referenceIcon(kind string) string {
	switch kind {
	case "q":
		return `<circle cx="8" cy="8" r="6"/><path d="M6.2 6.1a1.9 1.9 0 0 1 3.6.7c0 1.1-1.3 1.3-1.8 2v.6"/><circle cx="8" cy="11.7" r=".55" fill="currentColor" stroke="none"/>`
	case "p":
		return `<rect x="2.3" y="2.5" width="11.4" height="11" rx="2"/><path d="M2.3 6.3h11.4M7.2 6.3v7.2"/>`
	case "topic":
		return `<path d="M2.7 8.4V3.7a1 1 0 0 1 1-1h4.7l4.9 4.9-4.7 4.7-5.9-3.9z"/><circle cx="5.7" cy="5.7" r=".85" fill="currentColor" stroke="none"/>`
	case "e":
		return `<circle cx="8" cy="8" r="5.8"/><path d="M8 4.6v3.6l2.3 1.4"/>`
	}
	return `<circle cx="8" cy="8" r="5.8"/><path d="M4.6 11.4l6.8-6.8"/>`
}

// EntryReferenceSource interprets only known attributed producer forms.
// Prefix matchers and persisted source retain their legacy bytes.
func EntryReferenceSource(e Entry) string {
	if e.Kind != EntrySystem {
		return e.Text
	}
	if e.ItemID > 0 {
		prefix := fmt.Sprintf("Item {{%d}} ", e.ItemID)
		if strings.HasPrefix(e.Text, prefix) {
			rest := strings.TrimPrefix(e.Text, prefix)
			for _, verb := range []string{"added [", "withdrawn [", "answered [", "user commented [", "assumed [", "patched ["} {
				if strings.HasPrefix(rest, verb) {
					return fmt.Sprintf(`Item <ws:wref q="%d"/> `, e.ItemID) + rest
				}
			}
		}
	}
	if e.ItemID == 0 && strings.HasPrefix(e.Text, "Items added: ") && strings.HasSuffix(e.Text, ".") {
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(e.Text, "Items added: "), "."), ", ")
		for i, part := range parts {
			class, id, ok := strings.Cut(part, " {{")
			if !ok || !strings.HasSuffix(id, "}}") || !setOf(ClassPolicy, ClassTechnical, ClassAnnounced, ClassCheck)[class] {
				return e.Text
			}
			n, err := strconv.Atoi(strings.TrimSuffix(id, "}}"))
			if err != nil || n <= 0 {
				return e.Text
			}
			parts[i] = fmt.Sprintf(`%s <ws:wref q="%d"/>`, class, n)
		}
		return "Items added: " + strings.Join(parts, ", ") + "."
	}
	return e.Text
}
