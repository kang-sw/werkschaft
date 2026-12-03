package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"html"
	"html/template"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	xhtml "golang.org/x/net/html"
)

// ActionToken is a display projection of one complete authored action.
// Invalid tokens retain their label but never confer interaction authority.
type ActionToken struct {
	Name, Label, Tone, Params string
	Valid                     bool
	literal                   bool
}

var actionName = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,63}$`)
var actionParam = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
var actionReserved = setOf("class", "style", "id", "href", "src", "rel", "target")
var actionTones = setOf("default", "blue", "green", "amber", "red", "muted")

// ParseAction consumes paired or self-closing markup, decoding entities once.
// Attribute violations invalidate the whole action, preserving textual labels.
func ParseAction(source string) (ActionToken, int) {
	const open = "<ws:act"
	if !strings.HasPrefix(source, open) || len(source) == len(open) {
		return ActionToken{}, 0
	}
	if c := source[len(open)]; !refSpace(c) && c != '/' && c != '>' {
		return ActionToken{}, 0
	}
	end := refTagEnd(source)
	if end < 0 {
		return ActionToken{}, 0
	}
	attrs := strings.TrimSpace(source[len(open):end])
	self := strings.HasSuffix(attrs, "/")
	if self {
		attrs = strings.TrimSpace(strings.TrimSuffix(attrs, "/"))
	}
	t := ActionToken{Valid: true, Tone: "default"}
	seen := map[string]bool{}
	params := map[string]string{}
	var label string
	for attrs != "" {
		i := 0
		for i < len(attrs) && !refSpace(attrs[i]) && attrs[i] != '=' {
			i++
		}
		if i == 0 {
			t.Valid = false
			break
		}
		key := attrs[:i]
		attrs = strings.TrimSpace(attrs[i:])
		if !strings.HasPrefix(attrs, "=") {
			t.Valid = false
			break
		}
		attrs = strings.TrimSpace(attrs[1:])
		if len(attrs) == 0 || attrs[0] != '\'' && attrs[0] != '"' {
			t.Valid = false
			break
		}
		j := strings.IndexByte(attrs[1:], attrs[0])
		if j < 0 {
			t.Valid = false
			break
		}
		value := html.UnescapeString(attrs[1 : 1+j])
		attrs = attrs[j+2:]
		if len(attrs) > 0 && !refSpace(attrs[0]) {
			t.Valid = false
		}
		attrs = strings.TrimSpace(attrs)
		if seen[key] {
			t.Valid = false
		}
		seen[key] = true
		switch key {
		case "name":
			t.Name = value
		case "label":
			label = value
		case "tone":
			if actionTones[value] {
				t.Tone = value
			} else {
				t.Tone = "default"
			}
		default:
			if !actionParam.MatchString(key) || actionReserved[key] || strings.HasPrefix(key, "on") || strings.HasPrefix(key, "data-") || utf8.RuneCountInString(value) > 256 {
				t.Valid = false
			}
			params[key] = value
		}
	}
	used := end + 1
	if !self {
		// Consume nested action-shaped label text as part of the outer token.
		pos, depth := used, 1
		for depth > 0 {
			at := strings.IndexByte(source[pos:], '<')
			if at < 0 {
				return ActionToken{}, 0
			}
			at += pos
			if strings.HasPrefix(source[at:], "</ws:act>") {
				depth--
				if depth == 0 {
					t.Label = html.UnescapeString(source[used:at])
					used = at + len("</ws:act>")
					break
				}
				pos = at + len("</ws:act>")
			} else if strings.HasPrefix(source[at:], open) && len(source)-at > len(open) && (refSpace(source[at+len(open)]) || source[at+len(open)] == '>' || source[at+len(open)] == '/') {
				next := refTagEnd(source[at:])
				if next < 0 {
					return ActionToken{}, 0
				}
				if !strings.HasSuffix(strings.TrimSpace(source[at:at+next]), "/") {
					depth++
				}
				pos = at + next + 1
			} else {
				pos = at + 1
			}
		}
	}
	t.Label = strings.TrimSpace(t.Label)
	if t.Label == "" {
		t.Label = strings.TrimSpace(label)
	}
	if !actionName.MatchString(t.Name) {
		t.Valid = false
	} else if t.Label == "" {
		t.Label = t.Name
	}
	if utf8.RuneCountInString(t.Label) > 120 {
		t.Label = string([]rune(t.Label)[:120])
	}
	data, _ := json.Marshal(params) // encoding/json sorts string map keys.
	t.Params = string(data)
	if len(params) > 8 || len(data) > 1024 {
		t.Valid = false
	}
	return t, used
}

// ActionText shields action labels from Markdown and restores only its markers.
type ActionText struct {
	Source string
	prefix string
	acts   []ActionToken
}

// PrepareActionText preserves the same code, math and literal HTML boundaries
// as references. It does no I/O and grants no interaction authority.
func PrepareActionText(source string) ActionText { return prepareActionText(source, nil) }

func prepareActionText(source string, protected []text.Segment, refParser ...parser.Parser) ActionText {
	r := ActionText{Source: source}
	if !strings.Contains(source, "<ws:act") {
		return r
	}
	r.prefix = "WSWACTTOKEN"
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
	lastClose := strings.LastIndex(source, "</ws:act>")
	opaqueTail := false
	parseAt := func(i int) (ActionToken, int) {
		candidate := source[i:]
		// Without a later closing tag, do not rescan the remaining payload
		// for each incomplete paired opener (including inside code/pre).
		if strings.HasPrefix(candidate, "<ws:act") {
			if end := refTagEnd(candidate); end >= 0 {
				if i > lastClose {
					candidate = candidate[:end+1]
				}
			} else {
				// An unfinished quoted tag owns the remaining source. Scanning
				// it again at each nested '<' would make partial streams quadratic.
				opaqueTail = true
				return ActionToken{}, 0
			}
		}
		return ParseAction(candidate)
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
				b.WriteString(r.marker(len(r.acts)))
				if len(literals) > 0 {
					r.acts = append(r.acts, ActionToken{Label: source[i : i+n], literal: true})
				} else {
					r.acts = append(r.acts, t)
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
	r.Source = b.String()
	return r
}

func (r ActionText) marker(i int) string { return r.prefix + strconv.Itoa(i) + "END" }

// Plain projects actions without interpreting the surrounding source.
func (r ActionText) Plain() string {
	return r.replaceMarkers(r.Source, func(ref ActionToken) string { return ref.Label })
}

// Replacement scans only original text: decoded custom labels may themselves
// contain marker-shaped text and must never be interpreted a second time.
func (r ActionText) replaceMarkers(source string, render func(ActionToken) string) string {
	return r.replaceMarkersIndexed(source, func(_ int, ref ActionToken) string { return render(ref) })
}

// RetainMarkers keeps action labels when a preview collapses enclosing HTML.
// Literal code and opaque-element contents never escape their boundary.
func (r ActionText) RetainMarkers(fragment string) string {
	var b strings.Builder
	r.replaceMarkersIndexed(fragment, func(i int, ref ActionToken) string {
		if !ref.literal {
			b.WriteString(r.marker(i))
			b.WriteByte(' ')
		}
		return ""
	})
	return strings.TrimSpace(b.String())
}

func (r ActionText) replaceMarkersIndexed(source string, render func(int, ActionToken) string) string {
	if len(r.acts) == 0 {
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
			if err == nil && index >= 0 && index < len(r.acts) {
				b.WriteString(render(index, r.acts[index]))
				source = source[stop+3:]
				continue
			}
		}
		b.WriteByte(source[0])
		source = source[1:]
	}
	return b.String()
}

func (r ActionText) restoreHTML(fragment string, render func(ActionToken, bool) string) string {
	if len(r.acts) == 0 {
		return fragment
	}
	z := xhtml.NewTokenizer(strings.NewReader(fragment))
	var b bytes.Buffer
	anchors, buttons := 0, 0
	var mathTag string
	mathDepth := 0
	for {
		tt := z.Next()
		raw := string(z.Raw())
		if tt == xhtml.ErrorToken {
			if z.Err() != io.EOF {
				return fragment
			}
			break
		}
		if tt == xhtml.StartTagToken || tt == xhtml.EndTagToken {
			name, hasAttr := z.TagName()
			tag := string(name)
			if tag == "a" {
				if tt == xhtml.StartTagToken {
					anchors++
				} else if anchors > 0 {
					anchors--
				}
			}
			if tag == "button" {
				if tt == xhtml.StartTagToken {
					buttons++
				} else if buttons > 0 {
					buttons--
				}
			}
			if mathDepth == 0 {
				if tt == xhtml.StartTagToken && (tag == "span" || tag == "div") && tokenizerHasMathAttr(z, hasAttr) {
					mathTag, mathDepth = tag, 1
				}
			} else if tag == mathTag {
				if tt == xhtml.StartTagToken {
					mathDepth++
				} else {
					mathDepth--
				}
			}
		}
		if tt == xhtml.TextToken {
			if mathDepth > 0 {
				raw = r.replaceMarkers(raw, func(ref ActionToken) string { return html.EscapeString(ref.Label) })
			} else {
				raw = r.replaceMarkers(raw, func(ref ActionToken) string { return render(ref, anchors > 0 || buttons > 0) })
			}
		} else {
			raw = r.replaceMarkers(raw, func(ref ActionToken) string { return html.EscapeString(ref.Label) })
		}
		b.WriteString(raw)
	}
	return b.String()
}

func actionHTML(t ActionToken, blocked bool, trusted *[]trustedTarget, prefix, viewToken string) string {
	if blocked || !t.Valid || t.literal {
		return html.EscapeString(t.Label)
	}
	attrs := [][2]string{{"type", "button"}, {"class", "wsact wsact-" + t.Tone}, {"data-ws-act", t.Name}, {"data-ws-act-params", t.Params}}
	var b strings.Builder
	b.WriteString("<button")
	for _, a := range attrs {
		b.WriteString(` ` + a[0] + `="` + html.EscapeString(a[1]) + `"`)
	}
	if viewToken != "" {
		b.WriteString(` data-ws-act-trust="` + viewToken + `"`)
	} else if trusted != nil {
		*trusted = append(*trusted, trustedTarget{attrs: attrs, action: true})
		b.WriteString(` ` + trustAttr + `="` + prefix + strconv.Itoa(len(*trusted)-1) + `"`)
	}
	b.WriteString(`><span class="wsact-ico" aria-hidden="true"><svg viewBox="0 0 16 16" width="12" height="12" focusable="false"><path d="M3 8h10M9 4l4 4-4 4"/></svg></span><span class="wsact-lbl">` + "\u2060" + html.EscapeString(t.Label) + `</span></button>`)
	return b.String()
}

func (p *pageData) renderAction(t ActionToken, blocked bool) string {
	blocked = blocked || !p.allowActions
	if !blocked && t.Valid && !t.literal && p.actionViewToken != "" {
		p.actionViewUsed = true
	}
	return actionHTML(t, blocked, p.trusted, p.refTrustPrefix, p.actionViewToken)
}

// HTML restores escaped labels into rendered text, without interactive controls.
func (r ActionText) HTML(fragment string) template.HTML {
	return template.HTML(r.restoreHTML(fragment, func(t ActionToken, _ bool) string { return html.EscapeString(t.Label) }))
}
