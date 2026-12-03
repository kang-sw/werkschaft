package wschat

import (
	"encoding/json"
	"html"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const (
	maxMarkupTags   = 64
	maxMarkupJSON   = 64 << 10
	maxMarkupToken  = 20 << 10
	markupTruncated = "\n[Message preview truncated]"
)

// Markup is the versioned display projection. Textual fields are HTML-escaped;
// consumers construct DOM nodes without raw HTML insertion. Opaque IDs and refs
// remain data and must never be used as HTML or direct browser URLs.
type Markup struct {
	Version       int          `json:"version"`
	Nodes         []MarkupNode `json:"nodes"`
	PlainFallback string       `json:"plain_fallback"`
}
type MarkupNode struct {
	Kind     string `json:"kind"`
	Text     string `json:"text,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Alt      string `json:"alt,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	User     string `json:"user,omitempty"`
	Label    string `json:"label,omitempty"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Size     *int64 `json:"size,omitempty"`
	Msg      string `json:"msg,omitempty"`
	Author   string `json:"author,omitempty"`
	Title    string `json:"title,omitempty"`
	Subtitle string `json:"subtitle,omitempty"`
	URL      string `json:"url,omitempty"`
	Body     string `json:"body,omitempty"`
}

// SafeMarkupURL validates a decoded URL. Entity decoding belongs only at the
// markup boundary; decoding twice would corrupt literal ampersand query keys.
func SafeMarkupURL(raw string) string {
	raw = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimSpace(raw)
	if len(raw) > 2048 || strings.Contains(raw, "\\") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return ""
		}
	case "mailto":
		if u.Opaque == "" {
			return ""
		}
	default:
		return ""
	}
	return raw
}

// decodeMarkupEntities recognizes only terminated references. Go's HTML
// decoder also accepts legacy bare names, which would corrupt URL query keys
// such as &region= or &section=. Each boundary decodes exactly once.
func decodeMarkupEntities(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '&' {
			j := i + 1
			for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9' || s[j] == '#') {
				j++
			}
			if j < len(s) && s[j] == ';' {
				b.WriteString(html.UnescapeString(s[i : j+1]))
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// Goldmark resolves inline, reference and autolinks before checking destinations.
// A segment with an unsafe link becomes literal Markdown. Markdown images also
// become literal: image bytes must be resolved by the daemon via blob/fetch.
func sanitizeMarkupText(raw string) string {
	raw = decodeMarkupEntities(strings.ToValidUTF8(raw, "\uFFFD"))
	source := []byte(raw)
	doc := goldmark.DefaultParser().Parse(text.NewReader(source))
	literal := false
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Image:
			literal = true
		case *ast.Link:
			dest := string(n.Destination)
			if SafeMarkupURL(dest) == "" || SafeMarkupURL(dest) != dest {
				literal = true
			}
		case *ast.AutoLink:
			dest := string(n.URL(source))
			if SafeMarkupURL(dest) == "" || SafeMarkupURL(dest) != dest {
				literal = true
			}
		}
		return ast.WalkContinue, nil
	})
	if literal {
		var b strings.Builder
		for _, r := range raw {
			if strings.ContainsRune("\\`*_{}[]()#+-.!|", r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		return html.EscapeString(b.String())
	}
	return html.EscapeString(raw)
}

// ParseWsextMarkup degrades bad syntax to escaped text without rejecting a
// record. The display projection is bounded; ext_records retains the source.
func ParseWsextMarkup(source, suppliedFallback string) Markup {
	if len(source) > maxMarkupJSON {
		source = markupPrefix(source, maxMarkupJSON-len(markupTruncated)) + markupTruncated
	} else {
		source = strings.ToValidUTF8(source, "\uFFFD")
	}
	result := Markup{Version: 1, Nodes: []MarkupNode{}}
	var fallback strings.Builder
	appendText := func(raw string) {
		if raw == "" {
			return
		}
		escaped := sanitizeMarkupText(raw)
		result.Nodes = append(result.Nodes, MarkupNode{Kind: "text", Text: escaped})
		fallback.WriteString(escaped)
	}
	count, pos := 0, 0
	for pos < len(source) {
		rel := strings.Index(source[pos:], "<wsext:")
		if rel < 0 || count >= maxMarkupTags {
			appendText(source[pos:])
			break
		}
		start := pos + rel
		appendText(source[pos:start])
		end, name, attrs, paired, ok := scanMarkupTag(source, start)
		count++
		raw, body := source[start:end], ""
		if paired && name == "card" {
			closeAt := strings.Index(source[end:], "</wsext:card>")
			if closeAt < 0 {
				appendText(source[start:])
				break
			}
			body = source[end : end+closeAt]
			end += closeAt + len("</wsext:card>")
			raw = source[start:end]
		} else if paired {
			ok = false
		}
		node, plain, valid := markupTagNode(name, attrs, body)
		if !ok || !valid {
			appendText(raw)
		} else {
			result.Nodes = append(result.Nodes, node)
			fallback.WriteString(plain)
		}
		pos = end
	}
	result.PlainFallback = fallback.String()
	if suppliedFallback != "" {
		result.PlainFallback = sanitizeMarkupText(markupPrefix(suppliedFallback, maxMarkupJSON))
	}
	if len(result.JSON()) <= maxMarkupJSON {
		return result
	}
	// JSON escaping and duplicated fallback can expand a small input. Reduce to
	// a text-only preview using the serialized size as the actual budget.
	preview := sanitizeMarkupText(source)
	lo, hi := 0, len(preview)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		s := markupPrefix(preview, mid) + markupTruncated
		m := Markup{Version: 1, Nodes: []MarkupNode{{Kind: "text", Text: s}}, PlainFallback: s}
		if len(m.JSON()) <= maxMarkupJSON {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	preview = markupPrefix(preview, lo) + markupTruncated
	return Markup{Version: 1, Nodes: []MarkupNode{{Kind: "text", Text: preview}}, PlainFallback: preview}
}
func (m Markup) JSON() string { b, _ := json.Marshal(m); return string(b) }
func markupPrefix(s string, limit int) string {
	if len(s) <= limit {
		return strings.ToValidUTF8(s, "\uFFFD")
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return strings.ToValidUTF8(s[:limit], "\uFFFD")
}
func markupSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }
func markupName(b byte) bool  { return b >= 'a' && b <= 'z' || b == '_' }
func scanMarkupTag(s string, start int) (end int, name string, attrs map[string]string, paired, ok bool) {
	attrs = map[string]string{}
	limit := min(len(s), start+maxMarkupToken)
	quote := byte(0)
	end = start
	for i := start; i < limit; i++ {
		b := s[i]
		if quote != 0 {
			if b == quote {
				quote = 0
			}
			continue
		}
		if b == '"' || b == '\'' {
			quote = b
			continue
		}
		if b == '>' {
			end = i + 1
			break
		}
	}
	if end == start {
		return limit, "", attrs, false, false
	}
	i := start + len("<wsext:")
	begin := i
	for i < end && markupName(s[i]) {
		i++
	}
	name = s[begin:i]
	attrCount := 0
	for i < end-1 {
		if s[i] == '/' && i == end-2 {
			return end, name, attrs, false, true
		}
		if !markupSpace(s[i]) {
			return end, name, attrs, false, false
		}
		for i < end-1 && markupSpace(s[i]) {
			i++
		}
		if i == end-1 {
			break
		}
		if s[i] == '/' && i == end-2 {
			return end, name, attrs, false, true
		}
		begin = i
		for i < end && markupName(s[i]) {
			i++
		}
		key := s[begin:i]
		for i < end-1 && markupSpace(s[i]) {
			i++
		}
		if key == "" || i >= end-1 || s[i] != '=' {
			return end, name, attrs, false, false
		}
		i++
		for i < end-1 && markupSpace(s[i]) {
			i++
		}
		if i >= end-1 || s[i] != '"' && s[i] != '\'' {
			return end, name, attrs, false, false
		}
		q := s[i]
		i++
		begin = i
		for i < end-1 && s[i] != q {
			i++
		}
		if i >= end-1 || i-begin > 2048 {
			return end, name, attrs, false, false
		}
		value := decodeMarkupEntities(s[begin:i])
		i++
		attrCount++
		if _, exists := attrs[key]; exists || attrCount > 8 || !utf8.ValidString(value) {
			return end, name, attrs, false, false
		}
		attrs[key] = value
	}
	return end, name, attrs, true, name == "card"
}
func markupTagNode(kind string, a map[string]string, body string) (MarkupNode, string, bool) {
	n := MarkupNode{Kind: kind}
	allowed := map[string]int{}
	required := []string{}
	switch kind {
	case "image":
		allowed = map[string]int{"ref": 512, "alt": 256, "width": 4, "height": 4}
		required = []string{"ref"}
	case "mention":
		allowed = map[string]int{"user": 128, "label": 128}
		required = []string{"user"}
	case "channel":
		allowed = map[string]int{"id": 128, "label": 128}
		required = []string{"id"}
	case "file":
		allowed = map[string]int{"ref": 512, "name": 256, "mime": 128, "size": 19}
		required = []string{"ref", "name"}
	case "quote":
		allowed = map[string]int{"msg": 128, "author": 128}
		required = []string{"msg"}
	case "card":
		allowed = map[string]int{"title": 256, "subtitle": 512, "url": 2048}
		required = []string{"title"}
	default:
		return n, "", false
	}
	for k, v := range a {
		bound, exists := allowed[k]
		if !exists || utf8.RuneCountInString(v) > bound || k == "ref" && len(v) > 512 {
			return n, "", false
		}
	}
	for _, k := range required {
		if strings.TrimSpace(a[k]) == "" {
			return n, "", false
		}
	}
	if utf8.RuneCountInString(body) > 2048 {
		return n, "", false
	}
	esc := html.EscapeString
	label := a["label"]
	if label == "" {
		label = a["user"]
		if kind == "channel" {
			label = a["id"]
		}
	}
	switch kind {
	case "image":
		n.Ref = a["ref"]
		n.Alt = esc(a["alt"])
		for key, dst := range map[string]*int{"width": &n.Width, "height": &n.Height} {
			if v, exists := a[key]; exists {
				x, err := strconv.Atoi(v)
				if err != nil || x < 1 || x > 4096 {
					return n, "", false
				}
				*dst = x
			}
		}
		if n.Alt != "" {
			return n, "[Image: " + n.Alt + "]", true
		}
		return n, "[Image]", true
	case "mention":
		n.User = a["user"]
		n.Label = esc(a["label"])
		return n, "@" + esc(label), true
	case "channel":
		n.ID = a["id"]
		n.Label = esc(a["label"])
		return n, "#" + esc(label), true
	case "file":
		n.Ref = a["ref"]
		n.Name = esc(a["name"])
		n.MIME = esc(a["mime"])
		if v, exists := a["size"]; exists {
			size, err := strconv.ParseInt(v, 10, 64)
			if err != nil || size < 0 {
				return n, "", false
			}
			n.Size = &size
		}
		return n, "[File: " + n.Name + "]", true
	case "quote":
		n.Msg = a["msg"]
		n.Author = esc(a["author"])
		if n.Author != "" {
			return n, "> [Quote: " + n.Author + "]", true
		}
		return n, "> [Quoted message]", true
	case "card":
		n.Title = esc(a["title"])
		n.Subtitle = esc(a["subtitle"])
		n.URL = SafeMarkupURL(a["url"])
		n.Body = esc(body)
		plain := n.Title
		if n.Subtitle != "" {
			plain += " — " + n.Subtitle
		}
		if n.URL != "" {
			plain += " (" + esc(n.URL) + ")"
		} else if a["url"] != "" {
			n.Body = esc(a["url"]) + "\n" + n.Body
		}
		if n.Body != "" {
			plain += "\n" + n.Body
		}
		return n, plain, true
	}
	return n, "", false
}
