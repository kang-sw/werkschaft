package wswhiteboard

import (
	"bytes"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wssyntax"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// target is a resolved link or image destination: an href (an image's src),
// a file target's path text, or a file target's action link.
type target struct {
	// href is the anchor's href or the image's src; empty for path text and
	// for an action link, which carries its own.
	href string
	// text is a file target's path text (FileText); empty otherwise.
	text string
	// action is a file target's link actions on a page with FileActions;
	// zero when the target has none.
	action FileAction
	// wikiName and wikiPage are set for a wiki:<name>/<path> link, the
	// anchor's data-wiki and data-page.
	wikiName, wikiPage string
	// relay is, for an image in a framed topic body that OutsideImage
	// serves, the image route URL the frame asks its host to fetch in its
	// path text's place (relayImage); empty otherwise.
	relay string
}

// isAction reports whether the target renders as an action link.
func (t target) isAction() bool { return t.action.Href != "" || t.action.Abs != "" }

// resolveTarget maps a link or image destination to the target it renders
// with, or reports false when it must render as text. Links accept relative
// paths, file: URLs, http(s) URLs, and fragment-only in-page anchors; images
// accept relative paths and file: URLs only, so a page never fetches from the
// network. A relative path resolves against the session root and a bare
// absolute path is a file path. On a page with FileText a file target comes
// back as path text, with an empty href, and on a page with FileActions also
// as an action link. An
// image file target on a page with ImageSrc comes back as the src ImageSrc
// returns, unless it returns empty (see fileTarget). An attachment:<oid>
// image comes back as the src attachmentSrc returns, when that is a daemon
// path; every other attachment: destination renders as text. A
// wiki:<name>/<path> link comes back as the href wikiLink returns, when that
// is a fragment or a daemon path, with the name and path for its marks;
// every other wiki: destination renders as text.
func (p *pageData) resolveTarget(dest string, image bool) (target, bool) {
	if strings.HasPrefix(dest, "/s/") && strings.Contains(dest, "/attachment/") {
		if _, _, ok := ParseAttachmentURL(dest); !ok {
			return target{}, false
		}
		if image && p.framing {
			return target{text: dest, relay: p.recordImageRelay(dest)}, true
		}
		return target{href: dest}, true
	}
	dest = strings.TrimSpace(dest)
	switch {
	case dest == "":
		return target{}, false
	case strings.HasPrefix(dest, "#"):
		return target{href: dest}, !image
	case drivePath.MatchString(dest):
		return p.fileTarget(dest, "", image), true
	}
	u, err := url.Parse(dest)
	if err != nil {
		return target{}, false
	}
	suffix := ""
	if u.RawQuery != "" {
		suffix += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		suffix += "#" + u.EscapedFragment()
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return target{href: dest}, !image
	case "attachment":
		// Only an image, only through attachmentSrc, and only to a path on
		// the serving daemon; the oid is the opaque part (attachment:<oid>).
		if !image || p.attachmentSrc == nil || u.Opaque == "" || suffix != "" {
			return target{}, false
		}
		if src := p.attachmentSrc(u.Opaque); daemonPath(src) {
			return target{href: src}, true
		}
		return target{}, false
	case "wiki":
		// Only a link, only through wikiLink, and only to a fragment or a
		// path on the serving daemon; the opaque part is <name>/<path>.
		if image || p.wikiLink == nil || suffix != "" {
			return target{}, false
		}
		name, path, found := strings.Cut(u.Opaque, "/")
		if !found || name == "" || path == "" {
			return target{}, false
		}
		if href := p.wikiLink(name, path); href != "" && (strings.HasPrefix(href, "#") || daemonPath(href)) {
			return target{href: href, wikiName: name, wikiPage: path}, true
		}
		return target{}, false
	case "file":
		if u.Host != "" && u.Host != "localhost" {
			return target{}, false
		}
		path := u.Path
		if path == "" {
			path = u.Opaque
		}
		if len(path) > 2 && path[0] == '/' && drivePath.MatchString(path[1:]) {
			path = path[1:] // file:///C:/x names the drive path C:/x
		}
		if path == "" {
			return target{}, false
		}
		return p.fileTarget(path, suffix, image), true
	case "":
		// "//host/x" is a network reference, not a file path.
		if u.Host != "" || u.Path == "" {
			return target{}, false
		}
		return p.fileTarget(u.Path, suffix, image), true
	}
	return target{}, false
}

// fileTarget resolves a file path: for an image in a framed topic body, as
// the src DocImageSrc returns, when that is non-empty, otherwise by relaying
// ImageSrc's daemon-path URL through the host; for an image on a page with
// ImageSrc, as the src ImageSrc returns (the destination's own query and fragment are
// dropped), when that is non-empty; for an image OutsideImage serves, as its
// Href with its action kept for the image's own marks; else as path text on
// a page with FileText, with the FileActions action when the page has them
// (OutsideImage's when FileActions gives no Href), and for an image in a
// framed body that OutsideImage serves with the relay its frame asks the
// host for; else as the href fileHref builds.
func (p *pageData) fileTarget(path, suffix string, image bool) target {
	if image && p.framing && p.DocImageSrc != nil {
		if src := p.DocImageSrc(path); src != "" {
			return target{href: src}
		}
	}
	if image && p.ImageSrc != nil {
		if src := p.ImageSrc(path); src != "" {
			// An opaque frame cannot load a protected route itself; ask its
			// same-origin host, just as for an outside-root image.
			if p.framing && p.DocImageSrc != nil && daemonPath(src) {
				return target{text: filepath.ToSlash(path), relay: p.recordImageRelay(src)}
			}
			return target{href: src}
		}
	}
	outside := p.outsideImage(path)
	if image && outside.Href != "" {
		return target{href: outside.Href, action: outside}
	}
	if p.FileText != nil {
		t := target{text: p.FileText(path)}
		if image {
			t.relay = p.relayImage(path)
		}
		if t.text == "" {
			t.text = filepath.ToSlash(path)
		}
		if p.linkActions() {
			t.action = p.FileActions(path)
			if t.action.Href == "" && outside.Href != "" {
				t.action = outside
			}
			if !daemonPath(t.action.Href) {
				t.action.Href = ""
			}
		}
		return t
	}
	return target{href: p.fileHref(path, suffix)}
}

// outsideImage is OutsideImage's action for path on a page with link
// actions, outside every topic body, with an Href that passes daemonPath;
// zero otherwise.
func (p *pageData) outsideImage(path string) FileAction {
	if p.OutsideImage == nil || p.inDoc || !p.linkActions() {
		return FileAction{}
	}
	a := p.OutsideImage(path)
	if !a.Outside || !daemonPath(a.Href) {
		return FileAction{}
	}
	return a
}

// relayImage is, for an image in a framed topic body, the image route URL
// OutsideImage gives path (URL-escaped, as an image's src is), recorded in
// relays for the frame's allowlist; empty otherwise. The frame's opaque
// origin cannot load that route itself (its requests are cross-site, which
// the route refuses an outside image), so the body keeps the path text and
// marks it data-relay; the frame asks its host page for the bytes, and the
// host fetches only a URL in the frame's own data-relay list (framedDoc).
// Only a loopback viewer's fetch succeeds; anywhere else the path text stays.
func (p *pageData) relayImage(path string) string {
	if !p.framing || p.OutsideImage == nil || !p.linkActions() {
		return ""
	}
	a := p.OutsideImage(path)
	if !a.Outside || !daemonPath(a.Href) {
		return ""
	}
	return p.recordImageRelay(a.Href)
}

// recordImageRelay records a daemon image URL in this frame's host allowlist.
func (p *pageData) recordImageRelay(src string) string {
	href := string(util.URLEscape([]byte(src), false))
	for _, h := range p.relays {
		if h == href {
			return href
		}
	}
	p.relays = append(p.relays, href)
	return href
}

// linkActions reports whether the page renders the served page's action
// links: it has FileActions and FileText.
func (p *pageData) linkActions() bool { return p.FileActions != nil && p.FileText != nil }

// daemonPath reports whether href is a scheme-less absolute path on the
// serving host, the only href an action link takes from FileActions: no
// scheme, no host ("//host/x" or a backslash a browser reads as one), no
// control character.
func daemonPath(href string) bool {
	if len(href) < 2 || href[0] != '/' || href[1] == '/' || href[1] == '\\' {
		return false
	}
	for i := 0; i < len(href); i++ {
		if href[i] < 0x21 || href[i] == 0x7f || href[i] == '\\' {
			return false
		}
	}
	return true
}

// pathURLEscaper keeps a decoded "#" or "?" in a file name from starting a
// fragment or query.
var pathURLEscaper = strings.NewReplacer("#", "%23", "?", "%3F")

// fileHref checks a file path before using it as an href: a relative path
// whose first segment holds a colon ("javascript:alert(1)", for example)
// would read as a scheme, so it is anchored with "./". Only a scheme-less
// href or a file: URL leaves here as is.
func (p *pageData) fileHref(path, suffix string) string {
	href := filepath.ToSlash(path)
	href = pathURLEscaper.Replace(href)
	if u, err := url.Parse(href); err != nil || (u.Scheme != "" && !strings.EqualFold(u.Scheme, "file")) {
		href = "./" + href
	}
	return href + suffix
}

// mdRenderer overrides goldmark's HTML renderer for every node that carries
// a destination, for mermaid fences, for item references, and for paragraphs.
type mdRenderer struct {
	page        *pageData
	inline      bool
	keepSingleP bool
	noLinks     bool
}

func (r *mdRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindParagraph, r.paragraph)
	reg.Register(ast.KindLink, r.link)
	reg.Register(ast.KindAutoLink, r.autoLink)
	reg.Register(ast.KindImage, r.image)
	reg.Register(ast.KindFencedCodeBlock, r.fencedCode)
	reg.Register(kindMathInline, r.mathInline)
	reg.Register(kindMathBlock, r.mathBlock)
	reg.Register(kindChange, renderChange)
	reg.Register(kindInlineTag, renderInlineTag)
	reg.Register(kindInlineBreak, renderInlineBreak)
	reg.Register(kindKbd, renderKbd)
}

// paragraph drops the <p> wrapper around a document's only paragraph, and
// every wrapper in inline mode, where paragraphs join with a space.
func (r *mdRenderer) paragraph(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if r.inline {
		if entering && n.PreviousSibling() != nil {
			_ = w.WriteByte(' ')
		}
		return ast.WalkContinue, nil
	}
	if !r.keepSingleP && n.Parent().Kind() == ast.KindDocument && n.PreviousSibling() == nil && n.NextSibling() == nil {
		return ast.WalkContinue, nil
	}
	if entering {
		_, _ = w.WriteString("<p>")
	} else {
		_, _ = w.WriteString("</p>\n")
	}
	return ast.WalkContinue, nil
}

// link renders an allowed destination as an anchor and any other as its
// text alone.
func (r *mdRenderer) link(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if r.noLinks {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Link)
	t, ok := r.page.resolveTarget(destination(n.Destination), false)
	if !ok {
		return ast.WalkContinue, nil
	}
	if t.isAction() {
		// A file link on a served page with link actions: the label is the
		// action link.
		if entering {
			r.page.writeActionOpen(w, t, n.Title)
		} else {
			_, _ = w.WriteString("</a>")
		}
		return ast.WalkContinue, nil
	}
	if t.text != "" {
		// A file link on a served page: the label, then the path as text
		// unless the label already is that path or the link is a bare path,
		// whose label is the path as written.
		if !entering && !isBarePath(n) && plainText(source, n) != t.text {
			writePathText(w, t.text)
		}
		return ast.WalkContinue, nil
	}
	if entering {
		r.writeAnchorOpen(w, t, n.Title)
	} else {
		_, _ = w.WriteString("</a>")
	}
	return ast.WalkContinue, nil
}

// autoLink is a separate node kind from link, so "<javascript:...>" would
// bypass a link-only override.
func (r *mdRenderer) autoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	label := util.EscapeHTML(n.Label(source))
	if r.noLinks {
		_, _ = w.Write(label)
		return ast.WalkSkipChildren, nil
	}
	t, ok := target{}, false
	if n.AutoLinkType == ast.AutoLinkURL {
		t, ok = r.page.resolveTarget(string(n.URL(source)), false)
	}
	switch {
	case !ok:
		_, _ = w.Write(label)
	case t.isAction():
		r.page.writeActionOpen(w, t, nil)
		_, _ = w.Write(label)
		_, _ = w.WriteString("</a>")
	case t.text != "":
		writePathText(w, t.text)
	default:
		r.writeAnchorOpen(w, t, nil)
		_, _ = w.Write(label)
		_, _ = w.WriteString("</a>")
	}
	return ast.WalkSkipChildren, nil
}

// destination resolves the backslash escapes and entity references goldmark
// leaves in a link or image destination or title for its renderer, so
// "java&#x73;cript:" is classified as the javascript: URL a browser would
// read it as.
func destination(raw []byte) string {
	v := util.UnescapePunctuations(raw)
	v = util.ResolveNumericReferences(v)
	return string(util.ResolveEntityNames(v))
}

// writeAnchorOpen opens an anchor to a resolved link's href (linkAttrs),
// with a wiki link's marks after it.
func (r *mdRenderer) writeAnchorOpen(w util.BufWriter, t target, title []byte) {
	attrs := r.page.linkAttrs(t.href)
	if t.wikiName != "" {
		attrs = append(attrs, [2]string{"data-wiki", t.wikiName}, [2]string{"data-page", t.wikiPage})
	}
	_, _ = w.WriteString(`<a`)
	writeAttrs(w, attrs[:1])
	r.page.writeTrustRef(w, attrs, false)
	if len(title) > 0 {
		writeAttrs(w, [][2]string{{"title", destination(title)}})
	}
	writeAttrs(w, attrs[1:])
	_ = w.WriteByte('>')
}

// linkAttrs are the attributes a resolved link that is not an action link
// opens with besides its title: the URL-escaped href, and for http(s) the
// new-tab pair and, on a page with link actions, the url marker
// (data-wl="url") the link menu keys on. The markdown link writer and the
// reply sanitizer both take them from here, so an attribute added here
// reaches every link either one resolves.
func (p *pageData) linkAttrs(href string) [][2]string {
	attrs := [][2]string{{"href", string(util.URLEscape([]byte(href), false))}}
	if _, _, ok := ParseAttachmentURL(href); ok && p.linkActions() {
		return append(attrs, [2]string{"data-wl", "attachment"})
	}
	if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
		// Leaving the board in place would drop an answer in progress.
		attrs = append(attrs, [2]string{"target", "_blank"}, [2]string{"rel", "noopener noreferrer"})
		if p.linkActions() {
			attrs = append(attrs, [2]string{"data-wl", "url"})
		}
	}
	return attrs
}

// writeActionOpen opens a file target's action link (View.FileActions),
// titled with the link's own title or else the target's path text.
func (p *pageData) writeActionOpen(w util.BufWriter, t target, title []byte) {
	attrs := actionAttrs(t)
	_, _ = w.WriteString(`<a`)
	writeAttrs(w, attrs)
	p.writeTrustRef(w, attrs, false)
	if len(title) > 0 {
		writeAttrs(w, [][2]string{{"title", destination(title)}})
	} else {
		writeAttrs(w, [][2]string{{"title", t.text}})
	}
	_ = w.WriteByte('>')
}

// actionAttrs are the attributes a file target's action link opens with
// besides its title: an href to the file view when the action has one, else
// a tabindex for an anchor the link menu offers to copy only, then the file
// marker (data-wl="file") with the root-relative and absolute paths. The
// markdown writer and the reply sanitizer both take them from here.
func actionAttrs(t target) [][2]string {
	var attrs [][2]string
	if t.action.Href != "" {
		attrs = append(attrs, [2]string{"href", string(util.URLEscape([]byte(t.action.Href), false))})
	} else {
		attrs = append(attrs, [2]string{"tabindex", "0"})
	}
	attrs = append(attrs, [2]string{"data-wl", "file"})
	if t.action.Rel != "" {
		attrs = append(attrs, [2]string{"data-rel", t.action.Rel})
	}
	if t.action.Abs != "" {
		attrs = append(attrs, [2]string{"data-abs", t.action.Abs})
	}
	if t.action.Image {
		attrs = append(attrs, [2]string{"data-img", ""})
	}
	if t.action.Outside {
		attrs = append(attrs, [2]string{"data-out", ""})
	}
	return attrs
}

// imageAttrs are the attributes a resolved image opens with besides its alt
// and title: the URL-escaped src, and for an image OutsideImage serves the
// outside marker (data-out) with its absolute path, which the page shows in
// the image's place when it fails to load. The markdown writer and the reply
// sanitizer both take them from here.
func imageAttrs(t target) [][2]string {
	attrs := [][2]string{{"src", string(util.URLEscape([]byte(t.href), false))}}
	if t.action.Outside {
		attrs = append(attrs, [2]string{"data-out", ""}, [2]string{"data-abs", t.action.Abs})
	}
	return attrs
}

// writeAttrs writes each attribute with its value HTML-escaped.
func writeAttrs(w util.BufWriter, attrs [][2]string) {
	for _, a := range attrs {
		_, _ = w.WriteString(" " + a[0] + `="`)
		_, _ = w.Write(util.EscapeHTML([]byte(a[1])))
		_ = w.WriteByte('"')
	}
}

// writeTrustRef marks a link or image the markdown renderer resolved while a
// finished reply renders (pageData.trusted): the mark is an index into the
// page's own record of the attributes it opened with, so the sanitizer takes
// them from that record, never from the markup, and a forged or misplaced
// mark can only yield attributes resolveTarget already produced, of the same
// kind.
func (p *pageData) writeTrustRef(w util.BufWriter, attrs [][2]string, image bool) {
	if p.trusted == nil {
		return
	}
	*p.trusted = append(*p.trusted, trustedTarget{attrs: attrs, image: image})
	_, _ = w.WriteString(` ` + trustAttr + `="` + strconv.Itoa(len(*p.trusted)-1) + `"`)
}

// image renders an allowed destination as <img> and any other, or any image
// in inline mode, as its alt text.
func (r *mdRenderer) image(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	t, ok := target{}, false
	if !r.inline {
		t, ok = r.page.resolveTarget(destination(n.Destination), true)
	}
	if t.text != "" {
		// A board image on a served page: its alt text and its path, never
		// a file: URL or a path the browser would resolve against the server;
		// with link actions the path is an action link.
		_, _ = w.WriteString(`<span class="img-text"`)
		if t.relay != "" {
			writeAttrs(w, [][2]string{{"data-relay", t.relay}})
		}
		_ = w.WriteByte('>')
		writeAltText(w, source, n)
		if t.isAction() {
			_ = w.WriteByte(' ')
			r.page.writeActionOpen(w, t, nil)
			writePathCode(w, t.text)
			_, _ = w.WriteString(`</a>`)
		} else {
			writePathText(w, t.text)
		}
		_, _ = w.WriteString(`</span>`)
		return ast.WalkSkipChildren, nil
	}
	if !ok {
		writeAltText(w, source, n)
		return ast.WalkSkipChildren, nil
	}
	attrs := imageAttrs(t)
	_, _ = w.WriteString(`<img`)
	writeAttrs(w, attrs)
	r.page.writeTrustRef(w, attrs, true)
	_, _ = w.WriteString(` alt="`)
	writeAltText(w, source, n)
	_ = w.WriteByte('"')
	if len(n.Title) > 0 {
		_, _ = w.WriteString(` title="`)
		_, _ = w.Write(util.EscapeHTML([]byte(destination(n.Title))))
		_ = w.WriteByte('"')
	}
	_ = w.WriteByte('>')
	return ast.WalkSkipChildren, nil
}

// writePathText writes a file path a served page shows instead of a link.
func writePathText(w util.BufWriter, path string) {
	_ = w.WriteByte(' ')
	writePathCode(w, path)
}

// writePathCode writes a file path as a path code span.
func writePathCode(w util.BufWriter, path string) {
	_, _ = w.WriteString(`<code class="fpath">`)
	_, _ = w.Write(util.EscapeHTML([]byte(path)))
	_, _ = w.WriteString(`</code>`)
}

// plainText is the unescaped text under n.
func plainText(source []byte, n ast.Node) string {
	var sb strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			sb.Write(t.Segment.Value(source))
		case *ast.String:
			sb.Write(t.Value)
		default:
			sb.WriteString(plainText(source, c))
		}
	}
	return sb.String()
}

// writeAltText writes the escaped plain text under n.
func writeAltText(w util.BufWriter, source []byte, n ast.Node) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Text:
			html.DefaultWriter.Write(w, t.Segment.Value(source))
			if t.SoftLineBreak() || t.HardLineBreak() {
				_ = w.WriteByte(' ')
			}
		case *ast.String:
			_, _ = w.Write(util.EscapeHTML(t.Value))
		default:
			writeAltText(w, source, c)
		}
	}
}

// fencedCode renders mermaid as a diagram source, diff/patch as escaped
// wb-diff lines, and other fenced code blocks with a safe lowercase language
// class and syntax-highlighted wb-hl-* spans via wssyntax (falling back to
// plain escaped text when unknown, over bounds, or on lexer errors/panics).
func (r *mdRenderer) fencedCode(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.FencedCodeBlock)
	rawLang := string(n.Language(source))
	mermaid := strings.EqualFold(rawLang, "mermaid") && !r.page.noMermaid
	diff := strings.EqualFold(rawLang, "diff") || strings.EqualFold(rawLang, "patch")
	safeLang := wssyntax.SafeLanguage(rawLang)
	if mermaid {
		r.page.Mermaid = true
		_, _ = w.WriteString(`<pre class="mermaid">`)
		for i := 0; i < n.Lines().Len(); i++ {
			seg := n.Lines().At(i)
			_, _ = w.Write(util.EscapeHTML(seg.Value(source)))
		}
		_, _ = w.WriteString("</pre>\n")
		return ast.WalkSkipChildren, nil
	}
	_, _ = w.WriteString("<pre><code")
	if safeLang != "" {
		_, _ = w.WriteString(` class="language-` + safeLang + `"`)
	}
	_ = w.WriteByte('>')
	if diff {
		lines := make([][]byte, n.Lines().Len())
		for i := range lines {
			seg := n.Lines().At(i)
			lines[i] = seg.Value(source)
		}
		kinds := diffLineKinds(lines)
		for i, line := range lines {
			_, _ = w.WriteString(`<span class="wb-diff-` + kinds[i] + `">`)
			_, _ = w.Write(util.EscapeHTML(line))
			_, _ = w.WriteString(`</span>`)
		}
	} else if safeLang != "" && n.Lines().Len() > 0 {
		var raw bytes.Buffer
		for i := 0; i < n.Lines().Len(); i++ {
			seg := n.Lines().At(i)
			raw.Write(seg.Value(source))
		}
		_ = wssyntax.WriteMarkdownCode(w, safeLang, raw.Bytes())
	} else {
		for i := 0; i < n.Lines().Len(); i++ {
			seg := n.Lines().At(i)
			_, _ = w.Write(util.EscapeHTML(seg.Value(source)))
		}
	}
	_, _ = w.WriteString("</code></pre>\n")
	return ast.WalkSkipChildren, nil
}

var diffHunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

// diffLineKinds classifies a diff/patch fence's lines. "---" and "+++" are
// file headers only by position: before the first hunk, once a hunk's line
// counts are used up, or as a "--- "/"+++ " pair leading straight into the
// next "@@". Elsewhere in a hunk they are a removed "--..." or added "++..."
// source line. "diff " and "index " can never be hunk lines.
func diffLineKinds(lines [][]byte) []string {
	kinds := make([]string, len(lines))
	has := func(i int, prefix string) bool {
		return i >= 0 && i < len(lines) && strings.HasPrefix(string(lines[i]), prefix)
	}
	inHunk := false
	oldLeft, newLeft := -1, -1 // -1: the hunk header gave no counts
	for i := 0; i < len(lines); i++ {
		s := string(lines[i])
		switch {
		case strings.HasPrefix(s, "@@"):
			kinds[i], inHunk = "hunk", true
			oldLeft, newLeft = -1, -1
			if m := diffHunkHeader.FindStringSubmatch(s); m != nil {
				oldLeft, newLeft = diffHunkCount(m[1]), diffHunkCount(m[2])
			}
			continue
		case strings.HasPrefix(s, "diff "), strings.HasPrefix(s, "index "):
			kinds[i], inHunk = "file", false
			continue
		}
		if inHunk && oldLeft == 0 && newLeft == 0 {
			inHunk = false
		}
		if strings.HasPrefix(s, "---") || strings.HasPrefix(s, "+++") {
			if !inHunk {
				kinds[i] = "file"
				continue
			}
			// A counted hunk ends only when both counts run out (above), so
			// the header-pair guess is for hunks without counts.
			counted := oldLeft >= 0 && newLeft >= 0
			if !counted && has(i, "--- ") && has(i+1, "+++ ") && has(i+2, "@@") {
				kinds[i], kinds[i+1], inHunk = "file", "file", false
				i++
				continue
			}
		}
		switch {
		case strings.HasPrefix(s, "+"):
			kinds[i] = "add"
			newLeft--
		case strings.HasPrefix(s, "-"):
			kinds[i] = "remove"
			oldLeft--
		case strings.HasPrefix(s, "\\"):
			kinds[i] = "context" // "\ No newline at end of file"
		default:
			kinds[i] = "context"
			oldLeft--
			newLeft--
		}
		oldLeft, newLeft = max(oldLeft, -1), max(newLeft, -1)
	}
	return kinds
}

func diffHunkCount(s string) int {
	if s == "" {
		return 1
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}
