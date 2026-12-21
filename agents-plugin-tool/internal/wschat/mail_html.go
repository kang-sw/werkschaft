package wschat

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	xhtml "golang.org/x/net/html"
)

// SanitizeMailHTML reconstructs untrusted adapter mail HTML from an
// allowlisted parse tree. It never passes raw markup through: only listed
// tags and attributes are re-emitted (escaped), dangerous subtrees are
// dropped whole, and every external image URL is rewritten into an inert
// placeholder (no active src/srcset) plus a BlockedImage metadata entry.
// Nothing is ever fetched. Safe inline references (cid:/mid:, archived
// blob:/archive: references, and raster data: images) are preserved.
// Malformed HTML fails closed because html.Parse is forgiving and the
// reconstruction only ever emits the allowlist.
func SanitizeMailHTML(raw string) (string, []BlockedImage) {
	blocked := []BlockedImage{}
	if strings.TrimSpace(raw) == "" {
		return "", blocked
	}
	doc, err := xhtml.Parse(strings.NewReader(raw))
	if err != nil {
		return "", blocked
	}
	root := findBodyElement(doc)
	if root == nil {
		root = doc
	}
	s := &mailHTMLSanitizer{blocked: blocked}
	var b strings.Builder
	if len(raw) < 1<<20 {
		b.Grow(len(raw))
	}
	s.b = &b
	s.renderChildren(root)
	return b.String(), s.blocked
}

// maxMailHTMLNodes bounds reconstruction work for adversarial input; the
// RPC layer already bounds body size, so this only truncates pathological
// node counts instead of growing output without limit.
const maxMailHTMLNodes = 1_000_000

type mailHTMLSanitizer struct {
	b       *strings.Builder
	blocked []BlockedImage
	nodes   int
}

var mailHTMLDropTags = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true,
	"embed": true, "form": true, "svg": true, "math": true,
	"template": true, "noscript": true, "noembed": true, "noframes": true,
	"frame": true, "frameset": true, "applet": true, "video": true,
	"audio": true, "source": true, "track": true, "input": true,
	"button": true, "select": true, "textarea": true, "keygen": true,
	"link": true, "base": true, "meta": true, "title": true, "head": true,
	"canvas": true, "isindex": true, "area": true, "map": true,
}

var mailHTMLAllowedTags = map[string]bool{
	"a": true, "abbr": true, "b": true, "blockquote": true, "br": true,
	"caption": true, "code": true, "col": true, "colgroup": true,
	"dd": true, "div": true, "dl": true, "dt": true, "em": true,
	"figure": true, "figcaption": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"hr": true, "i": true, "img": true, "li": true, "ol": true, "p": true,
	"pre": true, "q": true, "s": true, "small": true, "span": true,
	"strong": true, "sub": true, "sup": true, "table": true,
	"tbody": true, "td": true, "tfoot": true, "th": true, "thead": true,
	"tr": true, "u": true, "ul": true, "article": true, "section": true,
}

var mailHTMLVoidTags = map[string]bool{"br": true, "hr": true, "img": true, "col": true}

func findBodyElement(doc *xhtml.Node) *xhtml.Node {
	stack := []*xhtml.Node{doc}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.Type == xhtml.ElementNode && strings.EqualFold(n.Data, "body") {
			return n
		}
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, c)
		}
	}
	return nil
}

type mailHTMLItem struct {
	node *xhtml.Node
	exit string
}

// renderChildren walks the tree iteratively so deeply nested adversarial
// markup cannot exhaust the goroutine stack via recursion.
func (s *mailHTMLSanitizer) renderChildren(root *xhtml.Node) {
	var stack []mailHTMLItem
	pushChildren := func(n *xhtml.Node) {
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			stack = append(stack, mailHTMLItem{node: c})
		}
	}
	pushChildren(root)
	for len(stack) > 0 {
		s.nodes++
		if s.nodes > maxMailHTMLNodes {
			return
		}
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := item.node
		if item.exit != "" {
			s.b.WriteString("</")
			s.b.WriteString(item.exit)
			s.b.WriteString(">")
			continue
		}
		switch n.Type {
		case xhtml.TextNode:
			s.b.WriteString(html.EscapeString(n.Data))
		case xhtml.ElementNode:
			tag := strings.ToLower(n.Data)
			if mailHTMLDropTags[tag] {
				continue
			}
			if !mailHTMLAllowedTags[tag] {
				// Unknown/presentational tags (font, center, picture,
				// html/body fragments, ...) unwrap: keep only the
				// sanitized children.
				pushChildren(n)
				continue
			}
			s.writeOpenTag(n, tag)
			if mailHTMLVoidTags[tag] {
				continue
			}
			stack = append(stack, mailHTMLItem{node: n, exit: tag})
			pushChildren(n)
		default:
			// Comments, doctypes and processing instructions are dropped.
			continue
		}
	}
}

func mailHTMLAttr(n *xhtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func (s *mailHTMLSanitizer) writeAttr(name, value string) {
	s.b.WriteString(" ")
	s.b.WriteString(name)
	s.b.WriteString(`="`)
	s.b.WriteString(html.EscapeString(value))
	s.b.WriteString(`"`)
}

func (s *mailHTMLSanitizer) writeOpenTag(n *xhtml.Node, tag string) {
	s.b.WriteString("<")
	s.b.WriteString(tag)
	if tag == "img" {
		s.writeImgAttrs(n)
	} else {
		s.writeCommonAttrs(n)
		switch tag {
		case "a":
			if href, ok := attrHref(n); ok {
				s.writeAttr("href", href)
				s.writeAttr("target", "_blank")
				s.writeAttr("rel", "noopener noreferrer")
			}
		case "td", "th":
			s.writeDimAttrs(n)
			writeSmallIntAttr(s, n, "colspan")
			writeSmallIntAttr(s, n, "rowspan")
			s.writeAlignAttrs(n)
		case "table":
			s.writeDimAttrs(n)
			writeSmallIntAttr(s, n, "border")
			writeSmallIntAttr(s, n, "cellpadding")
			writeSmallIntAttr(s, n, "cellspacing")
			s.writeAlignAttrs(n)
		case "col", "colgroup":
			s.writeDimAttrs(n)
			writeSmallIntAttr(s, n, "span")
		case "li":
			writeSignedIntAttr(s, n, "value")
		case "ol":
			writeSignedIntAttr(s, n, "start")
		case "tr":
			s.writeAlignAttrs(n)
		case "p", "div", "h1", "h2", "h3", "h4", "h5", "h6":
			if v, ok := mailHTMLAttr(n, "align"); ok {
				if enum, ok := mailEnumValue(v, "left", "right", "center", "justify"); ok {
					s.writeAttr("align", enum)
				}
			}
		}
	}
	s.b.WriteString(">")
}

// writeCommonAttrs emits the tag-independent allowlist: class, title, lang,
// dir, and a sanitized style. Everything else (on*, id, data-*, ping,
// background, poster, formaction, ...) is dropped by reconstruction.
func (s *mailHTMLSanitizer) writeCommonAttrs(n *xhtml.Node) {
	if v, ok := mailHTMLAttr(n, "class"); ok && validMailClass(v) {
		s.writeAttr("class", strings.TrimSpace(v))
	}
	if v, ok := mailHTMLAttr(n, "title"); ok && len(v) <= 1024 {
		s.writeAttr("title", v)
	}
	if v, ok := mailHTMLAttr(n, "lang"); ok && validMailLang(v) {
		s.writeAttr("lang", v)
	}
	if v, ok := mailHTMLAttr(n, "dir"); ok {
		if enum, ok := mailEnumValue(v, "ltr", "rtl", "auto"); ok {
			s.writeAttr("dir", enum)
		}
	}
	if v, ok := mailHTMLAttr(n, "style"); ok {
		if cleaned := sanitizeMailStyle(v); cleaned != "" {
			s.writeAttr("style", cleaned)
		}
	}
}

func (s *mailHTMLSanitizer) writeDimAttrs(n *xhtml.Node) {
	for _, key := range []string{"width", "height"} {
		if v, ok := mailHTMLAttr(n, key); ok && validMailDim(v) {
			s.writeAttr(key, v)
		}
	}
}

func (s *mailHTMLSanitizer) writeAlignAttrs(n *xhtml.Node) {
	if v, ok := mailHTMLAttr(n, "align"); ok {
		if enum, ok := mailEnumValue(v, "left", "right", "center", "justify", "char"); ok {
			s.writeAttr("align", enum)
		}
	}
	if v, ok := mailHTMLAttr(n, "valign"); ok {
		if enum, ok := mailEnumValue(v, "top", "middle", "bottom", "baseline"); ok {
			s.writeAttr("valign", enum)
		}
	}
	if v, ok := mailHTMLAttr(n, "bgcolor"); ok && validMailColor(v) {
		s.writeAttr("bgcolor", v)
	}
}

func writeSmallIntAttr(s *mailHTMLSanitizer, n *xhtml.Node, key string) {
	if v, ok := mailHTMLAttr(n, key); ok && validMailSmallInt(v) {
		s.writeAttr(key, v)
	}
}

func writeSignedIntAttr(s *mailHTMLSanitizer, n *xhtml.Node, key string) {
	if v, ok := mailHTMLAttr(n, key); ok && validMailSignedInt(v) {
		s.writeAttr(key, v)
	}
}

func (s *mailHTMLSanitizer) recordBlocked(originalURL, alt string) BlockedImage {
	entry := BlockedImage{
		ID:          fmt.Sprintf("img-%d", len(s.blocked)+1),
		OriginalURL: originalURL,
		Alt:         alt,
	}
	s.blocked = append(s.blocked, entry)
	return entry
}

// writeImgAttrs handles the one tag that can cause implicit network loads.
// External (http/https or protocol-relative) sources, in src or srcset,
// never produce an active attribute: the placeholder carries only
// data-blocked-src plus the blocked-image id, and the URL is recorded in
// structured metadata. Safe cid:/mid:/archived blob references and raster
// data: images keep their src.
func (s *mailHTMLSanitizer) writeImgAttrs(n *xhtml.Node) {
	alt, _ := mailHTMLAttr(n, "alt")
	seenBlocked := map[string]bool{}
	blockedID, blockedURL := "", ""
	keepSrc := ""

	if rawSrc, ok := mailHTMLAttr(n, "src"); ok {
		if cleaned, kind := classifyMailImageURL(rawSrc); kind == mailURLExternal {
			entry := s.recordBlocked(cleaned, alt)
			seenBlocked[cleaned] = true
			blockedID, blockedURL = entry.ID, cleaned
		} else if kind == mailURLInline {
			keepSrc = cleaned
		}
	}

	keepSrcset := ""
	if rawSrcset, ok := mailHTMLAttr(n, "srcset"); ok {
		candidates, valid := parseMailSrcset(rawSrcset)
		if valid && len(candidates) > 0 {
			allInline := true
			rebuilt := make([]string, 0, len(candidates))
			for _, cand := range candidates {
				cleaned, kind := classifyMailImageURL(cand.url)
				switch kind {
				case mailURLInline:
					if cand.descriptors != "" {
						rebuilt = append(rebuilt, cleaned+" "+cand.descriptors)
					} else {
						rebuilt = append(rebuilt, cleaned)
					}
				case mailURLExternal:
					allInline = false
					if !seenBlocked[cleaned] {
						seenBlocked[cleaned] = true
						entry := s.recordBlocked(cleaned, alt)
						if blockedID == "" {
							blockedID, blockedURL = entry.ID, cleaned
						}
					}
				default:
					allInline = false
				}
			}
			if allInline {
				keepSrcset = strings.Join(rebuilt, ", ")
			}
		}
	}

	if keepSrc != "" {
		s.writeAttr("src", keepSrc)
	}
	if blockedID != "" {
		s.writeAttr("data-blocked-src", blockedURL)
		s.writeAttr("data-blocked-image-id", blockedID)
	}
	if keepSrcset != "" {
		s.writeAttr("srcset", keepSrcset)
	}
	if _, ok := mailHTMLAttr(n, "alt"); ok {
		s.writeAttr("alt", alt)
	}
	s.writeDimAttrs(n)
	s.writeCommonAttrs(n)
}

type mailURLKind int

const (
	mailURLDrop mailURLKind = iota
	mailURLExternal
	mailURLInline
)

// cleanMailURL removes ASCII control characters (browsers strip tab/CR/LF
// anywhere in a URL, which is the classic scheme-obfuscation vector) and
// trims surrounding spaces. The html parser has already entity-decoded the
// attribute value, so classification below sees the decoded form.
func cleanMailURL(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func mailURLScheme(cleaned string) string {
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		switch {
		case c == ':':
			if i == 0 {
				return ""
			}
			return strings.ToLower(cleaned[:i])
		case c == '/' || c == '?' || c == '#':
			return ""
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			if i == 0 {
				continue
			}
		case c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.':
			if i == 0 {
				return ""
			}
		default:
			return ""
		}
	}
	return ""
}

// classifyMailImageURL decides whether an <img> source may stay active.
// External URLs are reported so the caller can record them as blocked;
// the returned string for inline kinds is the normalized value to emit.
func classifyMailImageURL(raw string) (string, mailURLKind) {
	cleaned := cleanMailURL(raw)
	if cleaned == "" {
		return "", mailURLDrop
	}
	if strings.HasPrefix(cleaned, "//") {
		if u, err := url.Parse("https:" + cleaned); err == nil && u.Host != "" {
			return cleaned, mailURLExternal
		}
		return "", mailURLDrop
	}
	// Browsers read backslashes as slashes in special-scheme URLs, so a
	// backslash-obfuscated https://host or //host is still external.
	// Only a parseable host counts as an external load; a bare scheme
	// ("http:") or hostless reference is dropped, never recorded.
	if strings.Contains(cleaned, "\\") {
		norm := strings.ReplaceAll(cleaned, `\`, "/")
		if u, err := url.Parse(norm); err == nil && u.Host != "" {
			switch mailURLScheme(norm) {
			case "http", "https":
				return cleaned, mailURLExternal
			}
			if strings.HasPrefix(norm, "//") {
				return cleaned, mailURLExternal
			}
		}
		return "", mailURLDrop
	}
	switch mailURLScheme(cleaned) {
	case "http", "https":
		if u, err := url.Parse(cleaned); err == nil && u.Host != "" {
			return cleaned, mailURLExternal
		}
		return "", mailURLDrop
	case "data":
		if validMailDataImage(cleaned) {
			return cleaned, mailURLInline
		}
	case "cid", "mid", "blob", "archive":
		if normalized, ok := normalizeMailInlineRef(cleaned); ok {
			return normalized, mailURLInline
		}
	}
	return "", mailURLDrop
}

// attrHref validates an anchor href. Http(s) and mailto navigation stay,
// fragment and safe inline references stay; relative references and every
// scriptable or ambiguous scheme (javascript:, vbscript:, data:, file:,
// protocol-relative, backslash tricks) lose the attribute entirely.
func attrHref(n *xhtml.Node) (string, bool) {
	raw, ok := mailHTMLAttr(n, "href")
	if !ok {
		return "", false
	}
	cleaned := cleanMailURL(raw)
	if cleaned == "" || strings.ContainsAny(cleaned, "\"<>\\ ") {
		return "", false
	}
	if strings.HasPrefix(cleaned, "#") {
		return cleaned, len(cleaned) <= 512
	}
	switch mailURLScheme(cleaned) {
	case "http", "https":
		u, err := url.Parse(cleaned)
		if err != nil || u.Host == "" {
			return "", false
		}
		return cleaned, true
	case "mailto":
		rest := cleaned[len("mailto:"):]
		if rest == "" || strings.ContainsAny(rest, "<>\"'") {
			return "", false
		}
		return cleaned, true
	case "cid", "mid", "blob", "archive":
		return normalizeMailInlineRef(cleaned)
	}
	return "", false
}

// normalizeMailInlineRef validates and normalizes a non-network reference:
// cid:/mid: tokens (no whitespace, quotes or angle brackets) and archived
// blob references (blob_<32 hex> ext-cache blob IDs or 64-hex SHA-256
// digests under blob:/archive:).
func normalizeMailInlineRef(cleaned string) (string, bool) {
	scheme := mailURLScheme(cleaned)
	rest := cleaned[len(scheme)+1:]
	if rest == "" || len(rest) > 256 {
		return "", false
	}
	switch scheme {
	case "cid", "mid":
		for _, r := range rest {
			ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
				r == '.' || r == '_' || r == '%' || r == '+' || r == '-' || r == '@' || r == '='
			if !ok {
				return "", false
			}
		}
	case "blob":
		if !((strings.HasPrefix(rest, "blob_") && len(rest) == len("blob_")+32 && isHexString(rest[len("blob_"):])) || (len(rest) == 64 && isHexString(rest))) {
			return "", false
		}
	case "archive":
		if len(rest) != 64 || !isHexString(rest) {
			return "", false
		}
	default:
		return "", false
	}
	return scheme + ":" + rest, true
}

func isHexString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// validMailDataImage accepts only raster data: images. SVG data images are
// rejected: they are scriptable XML documents, not inert rasters.
func validMailDataImage(cleaned string) bool {
	if len(cleaned) <= len("data:,") || !strings.EqualFold(cleaned[:len("data:")], "data:") {
		return false
	}
	rest := cleaned[len("data:"):]
	comma := strings.IndexByte(rest, ',')
	if comma <= 0 {
		return false
	}
	meta := strings.ToLower(rest[:comma])
	payload := rest[comma+1:]
	if payload == "" {
		return false
	}
	parts := strings.Split(meta, ";")
	switch parts[0] {
	case "image/png", "image/gif", "image/jpeg", "image/jpg", "image/webp", "image/avif", "image/bmp", "image/x-icon":
	default:
		return false
	}
	for _, param := range parts[1:] {
		if param != "base64" {
			return false
		}
	}
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '+' || c == '/' || c == '=' || c == '-' || c == '_' || c == '%'
		if !ok {
			return false
		}
	}
	return true
}

type mailSrcsetCandidate struct {
	url         string
	descriptors string
}

// parseMailSrcset tokenizes a srcset into URL/descriptor candidates. Data
// URIs contain commas but no whitespace, so collecting the URL up to the
// next whitespace (then stripping trailing commas) follows the spec's
// practical grammar for mail markup. Any malformed candidate invalidates
// the whole attribute.
func parseMailSrcset(raw string) ([]mailSrcsetCandidate, bool) {
	var candidates []mailSrcsetCandidate
	i := 0
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }
	for i < len(raw) {
		for i < len(raw) && (isSpace(raw[i]) || raw[i] == ',') {
			i++
		}
		if i >= len(raw) {
			break
		}
		start := i
		for i < len(raw) && !isSpace(raw[i]) {
			i++
		}
		token := raw[start:i]
		urlToken := strings.TrimRight(token, ",")
		descriptors := ""
		if urlToken == token {
			// Descriptors run until the next comma.
			descStart := i
			for i < len(raw) && raw[i] != ',' {
				i++
			}
			descriptors = strings.Join(strings.Fields(raw[descStart:i]), " ")
		}
		if urlToken == "" || !validMailSrcsetDescriptors(descriptors) {
			return nil, false
		}
		candidates = append(candidates, mailSrcsetCandidate{url: urlToken, descriptors: descriptors})
		if len(candidates) > 64 {
			return nil, false
		}
	}
	return candidates, true
}

func validMailSrcsetDescriptors(descriptors string) bool {
	if descriptors == "" {
		return true
	}
	for _, d := range strings.Fields(descriptors) {
		if !validMailSrcsetDescriptor(d) {
			return false
		}
	}
	return true
}

func validMailSrcsetDescriptor(d string) bool {
	if d == "" {
		return false
	}
	last := d[len(d)-1]
	switch last {
	case 'w', 'h':
		return validMailSmallInt(d[:len(d)-1])
	case 'x':
		body := d[:len(d)-1]
		if body == "" {
			return false
		}
		dot := strings.IndexByte(body, '.')
		if dot >= 0 {
			return validMailSmallInt(body[:dot]) && validMailSmallInt(body[dot+1:])
		}
		return validMailSmallInt(body)
	}
	return false
}

var mailStyleAllowedProps = map[string]bool{
	"color": true, "background-color": true,
	"font": true, "font-family": true, "font-size": true, "font-style": true, "font-weight": true,
	"line-height": true, "letter-spacing": true, "text-align": true, "text-decoration": true,
	"text-indent": true, "text-transform": true, "vertical-align": true, "white-space": true,
	"word-break": true, "overflow-wrap": true, "display": true, "visibility": true,
	"margin": true, "margin-top": true, "margin-right": true, "margin-bottom": true, "margin-left": true,
	"padding": true, "padding-top": true, "padding-right": true, "padding-bottom": true, "padding-left": true,
	"border": true, "border-top": true, "border-right": true, "border-bottom": true, "border-left": true,
	"border-color": true, "border-style": true, "border-width": true, "border-radius": true,
	"width": true, "height": true, "min-width": true, "max-width": true, "min-height": true, "max-height": true,
	"float": true, "clear": true, "opacity": true,
}

var mailStyleAllowedFuncs = map[string]bool{
	"rgb": true, "rgba": true, "hsl": true, "hsla": true, "calc": true, "min": true, "max": true, "clamp": true,
}

// sanitizeMailStyle reconstructs a style attribute declaration-by-
// declaration. url(...) in any spelling (including comment-obfuscated),
// expression(), behavior/-moz-binding, backslash escapes and markup
// characters drop the offending declaration; the background shorthand and
// positioning properties are not allowlisted at all.
func sanitizeMailStyle(raw string) string {
	if len(raw) > 8192 {
		return ""
	}
	// Strip CSS comments: joining u/**/rl( must expose url( to the checks
	// below, and the rebuilt output never contains the original comment.
	var noComments strings.Builder
	for i := 0; i < len(raw); {
		if i+1 < len(raw) && raw[i] == '/' && raw[i+1] == '*' {
			end := strings.Index(raw[i+2:], "*/")
			if end < 0 {
				return ""
			}
			noComments.WriteString(" ")
			i += 2 + end + 2
			continue
		}
		noComments.WriteByte(raw[i])
		i++
	}
	cleaned := noComments.String()
	if strings.ContainsAny(cleaned, "\\<>@") {
		return ""
	}
	var kept []string
	for _, decl := range strings.Split(cleaned, ";") {
		prop, value, found := strings.Cut(decl, ":")
		if !found {
			continue
		}
		prop = strings.ToLower(strings.TrimSpace(prop))
		value = strings.TrimSpace(value)
		if !mailStyleAllowedProps[prop] || value == "" || strings.Contains(value, ":") {
			continue
		}
		lower := strings.ToLower(value)
		if strings.Contains(lower, "url(") || strings.Contains(lower, "expression(") ||
			strings.Contains(lower, "javascript") || strings.Contains(lower, "vbscript") ||
			strings.Contains(lower, "-moz-binding") || strings.Contains(lower, "behavior") {
			continue
		}
		if !validMailStyleFunctions(lower) {
			continue
		}
		kept = append(kept, prop+": "+value)
	}
	return strings.Join(kept, "; ")
}

func validMailStyleFunctions(lowerValue string) bool {
	for i := 0; i < len(lowerValue); i++ {
		if lowerValue[i] != '(' {
			continue
		}
		// Function name is the identifier immediately before '('.
		start := i
		for start > 0 {
			c := lowerValue[start-1]
			if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
				start--
				continue
			}
			break
		}
		if !mailStyleAllowedFuncs[lowerValue[start:i]] {
			return false
		}
	}
	return true
}

func validMailClass(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 512 {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f || r == '<' || r == '>' || r == '"' || r == '\'' {
			return false
		}
	}
	return true
}

func validMailLang(v string) bool {
	if v == "" || len(v) > 32 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func validMailDim(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 8 {
		return false
	}
	if strings.HasSuffix(v, "%") {
		return validMailSmallInt(v[:len(v)-1])
	}
	if strings.HasSuffix(strings.ToLower(v), "px") {
		return validMailSmallInt(v[:len(v)-2])
	}
	return validMailSmallInt(v)
}

func validMailSmallInt(v string) bool {
	if v == "" || len(v) > 8 {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

func validMailSignedInt(v string) bool {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "-") || strings.HasPrefix(v, "+") {
		v = v[1:]
	}
	return validMailSmallInt(v)
}

func validMailColor(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 32 {
		return false
	}
	if strings.HasPrefix(v, "#") {
		return isHexString(v[1:])
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func mailEnumValue(v string, allowed ...string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(v))
	for _, a := range allowed {
		if lower == a {
			return lower, true
		}
	}
	return "", false
}
