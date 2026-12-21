package wschat

import (
	"net/url"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

// oracleCleanURL normalizes an active URL the way a browser would before
// scheme/host decisions (strip ASCII tab/CR/LF and other C0 controls
// anywhere, trim surrounding space). It is deliberately reimplemented here
// instead of calling the production cleanMailURL so the oracle below stays
// an independent check on the sanitizer rather than a restatement of it.
func oracleCleanURL(raw string) string {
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

// oracleURLScheme returns the lower-cased scheme of an already-cleaned URL,
// or "" when no valid scheme precedes the first '/', '\\', '?', or '#'.
func oracleURLScheme(cleaned string) string {
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		switch {
		case c == ':':
			if i == 0 {
				return ""
			}
			return strings.ToLower(cleaned[:i])
		case c == '/' || c == '\\' || c == '?' || c == '#':
			return ""
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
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

func oracleIsScriptableURL(raw string) bool {
	cleaned := oracleCleanURL(raw)
	switch oracleURLScheme(cleaned) {
	case "javascript", "vbscript":
		return true
	}
	// Backslash spellings normalize to slashes in special-scheme URLs, so
	// judging the slash-normalized form too keeps obfuscation from hiding
	// a scriptable scheme from this oracle.
	switch oracleURLScheme(strings.ReplaceAll(cleaned, "\\", "/")) {
	case "javascript", "vbscript":
		return true
	}
	return false
}

func oracleIsHex(s string) bool {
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

// oracleValidRasterDataImage independently re-checks that a data: URL is a
// raster image (SVG and other scriptable data documents are not inline-safe).
func oracleValidRasterDataImage(cleaned string) bool {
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

// oracleIsInlineSafeImageURL reports whether a single active <img> URL (a
// src value or one srcset candidate) may load without touching the network:
// only cid:/mid:/archived blob/archive references and raster data: images
// qualify. Every other form -- http(s) in any case or backslash spelling,
// protocol-relative or backslash network-path references, scriptable
// schemes, unknown schemes, relative references -- is unsafe here.
func oracleIsInlineSafeImageURL(raw string) bool {
	cleaned := oracleCleanURL(raw)
	if cleaned == "" || strings.ContainsAny(cleaned, "\"<>\\ ") {
		return false
	}
	colon := strings.IndexByte(cleaned, ':')
	if colon < 0 {
		return false
	}
	rest := cleaned[colon+1:]
	switch oracleURLScheme(cleaned) {
	case "cid", "mid":
		if rest == "" || len(rest) > 256 {
			return false
		}
		for _, r := range rest {
			ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
				r == '.' || r == '_' || r == '%' || r == '+' || r == '-' || r == '@' || r == '='
			if !ok {
				return false
			}
		}
		return true
	case "blob":
		return (strings.HasPrefix(rest, "blob_") && len(rest) == len("blob_")+32 && oracleIsHex(rest[len("blob_"):])) ||
			(len(rest) == 64 && oracleIsHex(rest))
	case "archive":
		return len(rest) == 64 && oracleIsHex(rest)
	case "data":
		return oracleValidRasterDataImage(cleaned)
	}
	return false
}

// oracleSrcsetCandidateURLs splits a srcset attribute into its candidate
// URLs, independently of the production parser: a URL runs to the next
// whitespace (data: URIs keep their internal comma), trailing commas mark
// a candidate with no descriptors, otherwise descriptors run to the next
// comma. Every candidate is returned, including later entries.
func oracleSrcsetCandidateURLs(value string) []string {
	var urls []string
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }
	i := 0
	for i < len(value) {
		for i < len(value) && (isSpace(value[i]) || value[i] == ',') {
			i++
		}
		if i >= len(value) {
			break
		}
		start := i
		for i < len(value) && !isSpace(value[i]) {
			i++
		}
		token := value[start:i]
		urls = append(urls, strings.TrimRight(token, ","))
		if strings.HasSuffix(token, ",") {
			continue
		}
		for i < len(value) && value[i] != ',' {
			i++
		}
	}
	return urls
}

// oracleIsExternalBlockedURL reports whether a BlockedImage metadata URL is
// a genuine external reference: an http(s) URL with a host, or a
// network-path reference with a host, in forward-slash or backslash
// spelling (two leading backslashes normalize to a network-path reference)
// and in any scheme/host case.
func oracleIsExternalBlockedURL(raw string) bool {
	cleaned := oracleCleanURL(raw)
	if cleaned == "" {
		return false
	}
	normalized := strings.ReplaceAll(cleaned, "\\", "/")
	if strings.HasPrefix(strings.ToLower(normalized), "//") {
		u, err := url.Parse("https:" + normalized)
		return err == nil && u.Host != ""
	}
	switch oracleURLScheme(normalized) {
	case "http", "https":
		u, err := url.Parse(normalized)
		return err == nil && u.Host != ""
	}
	return false
}

// assertBlockedImagesExternal fails unless every blocked-metadata entry is
// an external URL (see oracleIsExternalBlockedURL). The metadata is inert
// text for the UI, but an entry that is not a real external reference means
// the sanitizer misclassified a source.
func assertBlockedImagesExternal(t *testing.T, blocked []BlockedImage, out string) {
	t.Helper()
	for _, entry := range blocked {
		if !oracleIsExternalBlockedURL(entry.OriginalURL) {
			t.Fatalf("blocked entry %q is not an external URL (out=%q)", entry.OriginalURL, out)
		}
	}
}

// assertSanitizedMailHTMLSafe re-parses sanitized output and fails on any
// surviving active vector: dangerous tags, on* handlers, a style url(), a
// scriptable scheme in an active href/src/srcset, or an <img> whose active
// src or any srcset candidate is not inline-safe. Inert text attributes
// (alt, title, class, ...) are not URL-bearing: scheme-like text there is
// harmless tooltip/accessible text, so only href on <a> and src/srcset on
// <img> are scheme-checked. All URL judgments use the independent oracle
// helpers above, never production classification helpers.
func assertSanitizedMailHTMLSafe(t *testing.T, out string) {
	t.Helper()
	doc, err := xhtml.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("sanitized output does not reparse: %v\n%s", err, out)
	}
	var walk func(n *xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "script", "style", "iframe", "object", "embed", "form", "link", "base", "svg", "math", "video", "audio", "source":
				t.Fatalf("dangerous tag <%s> survived sanitization:\n%s", tag, out)
			}
			for _, a := range n.Attr {
				key := strings.ToLower(a.Key)
				if strings.HasPrefix(key, "on") {
					t.Fatalf("event handler attribute %q survived on <%s>:\n%s", a.Key, tag, out)
				}
				if key == "style" && strings.Contains(strings.ToLower(a.Val), "url(") {
					t.Fatalf("style url() survived:\n%s", out)
				}
				// Only active, URL-bearing attributes are scheme-checked;
				// alt/title and other inert text stay exempt (see above).
				// data-blocked-src is inert metadata, likewise exempt.
				switch {
				case tag == "a" && key == "href":
					if oracleIsScriptableURL(a.Val) || oracleURLScheme(oracleCleanURL(a.Val)) == "data" {
						t.Fatalf("scriptable scheme in active href=%q on <%s>:\n%s", a.Val, tag, out)
					}
				case tag == "img" && key == "src":
					if oracleIsScriptableURL(a.Val) || !oracleIsInlineSafeImageURL(a.Val) {
						t.Fatalf("active <img> src %q is not inline-safe:\n%s", a.Val, out)
					}
				case tag == "img" && key == "srcset":
					candidates := oracleSrcsetCandidateURLs(a.Val)
					if len(candidates) == 0 {
						t.Fatalf("empty active <img> srcset survived:\n%s", out)
					}
					for idx, candidate := range candidates {
						if oracleIsScriptableURL(candidate) || !oracleIsInlineSafeImageURL(candidate) {
							t.Fatalf("active <img> srcset candidate %d %q is not inline-safe:\n%s", idx, candidate, out)
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
}

func TestMailHTMLSanitizePreservesSafeMarkup(t *testing.T) {
	raw := `<p>Hello <b>World</b> &amp; friends</p>` +
		`<table><tr><td colspan="2" align="center">cell</td></tr></table>` +
		`<blockquote cite="https://example.invalid/q"><p>quoted</p></blockquote>`
	out, blocked := SanitizeMailHTML(raw)
	if len(blocked) != 0 {
		t.Fatalf("blocked = %+v, want none", blocked)
	}
	for _, want := range []string{
		"<p>Hello <b>World</b>", "friends</p>",
		`<td colspan="2" align="center">cell</td>`,
		"<blockquote><p>quoted</p></blockquote>",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sanitized %q missing %q", out, want)
		}
	}
	assertSanitizedMailHTMLSafe(t, out)
}

func TestMailHTMLSanitizeStripsActiveContent(t *testing.T) {
	raw := `<script>alert(1)</script>` +
		`<style>@import "https://example.invalid/x.css"; p{background:url(https://example.invalid/bg)}</style>` +
		`<iframe src="https://example.invalid/frame"></iframe>` +
		`<object data="https://example.invalid/o.swf"></object>` +
		`<embed src="https://example.invalid/e.swf">` +
		`<form action="https://example.invalid/collect"><input name="x"><p>inside form</p></form>` +
		`<base href="https://example.invalid/">` +
		`<meta http-equiv="refresh" content="0;url=https://example.invalid/">` +
		`<link rel="stylesheet" href="https://example.invalid/s.css">` +
		`<svg><a xlink:href="javascript:alert(1)"><text>svgtext</text></a></svg>` +
		`<math><annotation-xml encoding="text/html"><script>alert(2)</script></annotation-xml></math>` +
		`<p onclick="alert(3)" onmouseover="alert(4)">visible</p>` +
		`<video poster="https://example.invalid/poster.jpg"><source src="https://example.invalid/v.mp4"></video>`
	out, blocked := SanitizeMailHTML(raw)
	if len(blocked) != 0 {
		t.Fatalf("blocked = %+v, want none (dropped subtrees are not placeholders)", blocked)
	}
	for _, want := range []string{"<p>visible</p>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("sanitized %q missing %q", out, want)
		}
	}
	for _, unwanted := range []string{
		"alert", "script", "iframe", "object", "embed", "form", "base href",
		"meta ", "link ", "svgtext", "https://example.invalid",
		"onclick", "onmouseover", "poster", "v.mp4",
	} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(unwanted)) {
			t.Fatalf("sanitized %q still contains %q", out, unwanted)
		}
	}
	assertSanitizedMailHTMLSafe(t, out)
}

func TestMailHTMLSanitizeBlocksExternalImages(t *testing.T) {
	raw := `<p>chart:</p>` +
		`<img src="https://tracker.example.invalid/pixel.gif?a=1&amp;b=2" alt="budget chart">` +
		`<img src="//cdn.example.invalid/logo.png" alt="logo">` +
		`<img src="cid:chart1@example.invalid" alt="inline chart">` +
		`<img src="blob:blob_0123456789abcdef0123456789abcdef" alt="archived">` +
		`<img src="data:image/png;base64,iVBORw0KGgo=" alt="raster">`
	out, blocked := SanitizeMailHTML(raw)
	if len(blocked) != 2 {
		t.Fatalf("blocked = %+v, want 2 entries", blocked)
	}
	if blocked[0].ID != "img-1" || blocked[0].OriginalURL != "https://tracker.example.invalid/pixel.gif?a=1&b=2" || blocked[0].Alt != "budget chart" {
		t.Fatalf("blocked[0] = %+v", blocked[0])
	}
	if blocked[1].ID != "img-2" || blocked[1].OriginalURL != "//cdn.example.invalid/logo.png" || blocked[1].Alt != "logo" {
		t.Fatalf("blocked[1] = %+v", blocked[1])
	}
	for _, want := range []string{
		`data-blocked-src="https://tracker.example.invalid/pixel.gif?a=1&amp;b=2"`,
		`data-blocked-image-id="img-1"`,
		`alt="budget chart"`,
		`data-blocked-src="//cdn.example.invalid/logo.png"`,
		`data-blocked-image-id="img-2"`,
		`src="cid:chart1@example.invalid"`,
		`src="blob:blob_0123456789abcdef0123456789abcdef"`,
		`src="data:image/png;base64,iVBORw0KGgo="`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sanitized %q missing %q", out, want)
		}
	}
	if strings.Contains(out, ` src="https://`) || strings.Contains(out, ` src="//`) || strings.Contains(out, ` srcset=`) {
		t.Fatalf("active external source survived: %q", out)
	}
	assertSanitizedMailHTMLSafe(t, out)
}

func TestMailHTMLSanitizeSrcset(t *testing.T) {
	raw := `<img src="cid:inline@x" srcset="cid:inline@x 1x, https://cdn.example.invalid/big.png 2x, //cdn.example.invalid/huge.png 3x" alt="mixed">` +
		`<img srcset="https://cdn.example.invalid/only.png 480w, https://cdn.example.invalid/only2.png 800w" alt="srcset only">` +
		`<img src="cid:a@x" srcset="cid:a@x 1x, cid:b@x 2x" alt="all inline">`
	out, blocked := SanitizeMailHTML(raw)
	wantURLs := []string{
		"https://cdn.example.invalid/big.png",
		"//cdn.example.invalid/huge.png",
		"https://cdn.example.invalid/only.png",
		"https://cdn.example.invalid/only2.png",
	}
	if len(blocked) != len(wantURLs) {
		t.Fatalf("blocked = %+v, want %d entries", blocked, len(wantURLs))
	}
	for i, want := range wantURLs {
		if blocked[i].OriginalURL != want {
			t.Fatalf("blocked[%d].OriginalURL = %q, want %q (all: %+v)", i, blocked[i].OriginalURL, want, blocked)
		}
	}
	// Mixed srcset is dropped whole; the safe cid: src stays active.
	if !strings.Contains(out, `src="cid:inline@x"`) || strings.Contains(out, "big.png 2x") {
		t.Fatalf("mixed srcset handling wrong: %q", out)
	}
	// Srcset-only external image becomes a placeholder from its first URL.
	if !strings.Contains(out, `data-blocked-src="https://cdn.example.invalid/only.png"`) {
		t.Fatalf("srcset-only placeholder missing: %q", out)
	}
	// All-inline srcset is preserved.
	if !strings.Contains(out, `srcset="cid:a@x 1x, cid:b@x 2x"`) {
		t.Fatalf("all-inline srcset missing: %q", out)
	}
	assertSanitizedMailHTMLSafe(t, out)
}

func TestMailHTMLSanitizeURLObfuscation(t *testing.T) {
	cases := map[string]string{
		"entity javascript":              `<a href="&#106;avascript:alert(1)">x</a>`,
		"tab javascript":                 "<a href=\"java\tscript:alert(1)\">x</a>",
		"newline javascript":             "<a href=\"java\nscript:alert(1)\">x</a>",
		"leading spaces":                 `<a href="   javascript:alert(1)">x</a>`,
		"mixed case":                     `<a href="JaVaScRiPt:alert(1)">x</a>`,
		"mixed case vbscript href":       `<a href="VbScRiPt:msgbox(1)">x</a>`,
		"mixed case https img":           `<img src="HTTPS://tracker.example.invalid/x.png" alt="p">`,
		"mixed case javascript img":      `<img src="JaVaScRiPt:alert(1)" alt="j">`,
		"backslash network img":          `<img src="\\tracker.example.invalid\x.png" alt="p">`,
		"mixed case backslash https img": `<img src="HtTpS:\\tracker.example.invalid\x.png" alt="p">`,
		"vbscript":                       `<a href="vbscript:msgbox(1)">x</a>`,
		"data html href":                 `<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>`,
		"protocol relative href":         `<a href="//example.invalid/path">x</a>`,
		"backslash https img":            `<img src="https:\\tracker.example.invalid\x.png" alt="p">`,
		"svg data image":                 `<img src="data:image/svg+xml;base64,PHN2Zz48c2NyaXB0Pg==" alt="s">`,
		"data text image":                `<img src="data:text/html;base64,PHNjcmlwdD4=" alt="t">`,
		"javascript img":                 `<img src="javascript:alert(1)" alt="j">`,
		"unquoted handler":               `<img src=x onerror=alert(1)>`,
		"duplicate src smuggling":        `<img src="cid:ok@x" src="https://tracker.example.invalid/evil.png" alt="d">`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			out, blocked := SanitizeMailHTML(raw)
			assertSanitizedMailHTMLSafe(t, out)
			lower := strings.ToLower(out)
			for _, bad := range []string{"javascript:", "vbscript:", "data:text/html", "data:image/svg", "onerror", "tracker.example.invalid/evil.png\""} {
				if strings.Contains(lower, bad) {
					t.Fatalf("case %s: sanitized %q contains %q", name, out, bad)
				}
			}
			// The backslash-obfuscated https image is external: it must be
			// recorded as blocked and carry no active src.
			if name == "backslash https img" || name == "backslash network img" || name == "mixed case backslash https img" {
				if len(blocked) != 1 || !strings.Contains(out, "data-blocked-src=") {
					t.Fatalf("backslash external not blocked: out=%q blocked=%+v", out, blocked)
				}
				assertBlockedImagesExternal(t, blocked, out)
			}
			// A first safe src wins over a smuggled duplicate (parser keeps
			// the first attribute occurrence).
			if name == "duplicate src smuggling" && !strings.Contains(out, `src="cid:ok@x"`) {
				t.Fatalf("duplicate src: got %q", out)
			}
		})
	}
}

func TestMailHTMLSanitizeAnchorsAndStyle(t *testing.T) {
	raw := `<a href="https://example.invalid/report?x=1&amp;y=2" ping="https://tracker.example.invalid/p" target="_self">report</a>` +
		`<a href="/internal/admin">relative</a>` +
		`<a href="mailto:team@example.invalid">mail</a>` +
		`<p style="color: red; background-image: url(https://example.invalid/bg.png); font-weight: bold; width: expression(alert(1))">styled</p>` +
		`<p style="background-color: rgb(1, 2, 3); background: u/**/rl(javascript:alert(1))">comment trick</p>`
	out, blocked := SanitizeMailHTML(raw)
	if len(blocked) != 0 {
		t.Fatalf("blocked = %+v, want none", blocked)
	}
	for _, want := range []string{
		`<a href="https://example.invalid/report?x=1&amp;y=2" target="_blank" rel="noopener noreferrer">report</a>`,
		`<a href="mailto:team@example.invalid" target="_blank" rel="noopener noreferrer">mail</a>`,
		`style="color: red; font-weight: bold"`,
		`style="background-color: rgb(1, 2, 3)"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sanitized %q missing %q", out, want)
		}
	}
	for _, unwanted := range []string{"ping=", "background-image", "expression(", "url(", "javascript:", "/internal/admin"} {
		if strings.Contains(strings.ToLower(out), unwanted) {
			t.Fatalf("sanitized %q still contains %q", out, unwanted)
		}
	}
	assertSanitizedMailHTMLSafe(t, out)
}

func TestMailHTMLSanitizeMalformed(t *testing.T) {
	cases := []string{
		"",
		"plain text, no tags at all <<<",
		`<p>unclosed <b>bold <div><span>deep`,
		`<table><td>cell without row</td></table>`,
		`<img src="https://example.invalid/a.png"`,
		`<a href="https://example.invalid">never closed`,
		strings.Repeat("<div>", 5000) + "deep" + strings.Repeat("</div>", 5000),
		strings.Repeat("<p>", 5000),
		"\x00\x01\x02<script>\x00alert(1)</script>",
		`<svg><script>alert(1)</script></svg><math><mi>x</mi></math>`,
		`<template><img src="https://example.invalid/t.png"></template>`,
		`<noscript><p>noscript text</p></noscript>`,
		`<xmp><script>alert(1)</script></xmp>`,
		`<!-- comment --><p>after</p><!-- unterminated`,
	}
	for i, raw := range cases {
		out, _ := SanitizeMailHTML(raw)
		assertSanitizedMailHTMLSafe(t, out)
		if i == 0 && out != "" {
			t.Fatalf("empty input sanitized to %q", out)
		}
	}
	// Deeply nested allowed markup keeps its text without recursion limits.
	out, _ := SanitizeMailHTML(strings.Repeat("<div>", 5000) + "deep" + strings.Repeat("</div>", 5000))
	if !strings.Contains(out, "deep") {
		t.Fatalf("deep nesting lost text: %.120q", out)
	}
}

func TestMailHTMLSanitizeHarmlessAltTitleSchemeText(t *testing.T) {
	// Scheme-like text in inert attributes (alt/title) is harmless text,
	// not an active URL: the sanitizer keeps it and the oracle must not
	// flag it. Only active href/src/srcset schemes are scriptable vectors.
	raw := `<p title="javascript:alert(1)">t</p>` +
		`<img src="cid:chart@x" alt="JaVaScRiPt:alert(1)" title="vbscript:msgbox(1)">` +
		`<a href="https://example.invalid/r" title="javascript:tooltip">r</a>`
	out, blocked := SanitizeMailHTML(raw)
	if len(blocked) != 0 {
		t.Fatalf("blocked = %+v, want none", blocked)
	}
	for _, want := range []string{
		`title="javascript:alert(1)"`,
		`alt="JaVaScRiPt:alert(1)"`,
		`title="vbscript:msgbox(1)"`,
		`title="javascript:tooltip"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sanitized %q missing harmless %q", out, want)
		}
	}
	assertSanitizedMailHTMLSafe(t, out)
	assertBlockedImagesExternal(t, blocked, out)
}

func TestMailHTMLSanitizeBackslashNetworkPathImages(t *testing.T) {
	// Two leading backslashes are a valid network-path reference once
	// backslashes normalize to slashes: the image is external, must be
	// recorded as blocked with its original backslash spelling, and must
	// carry no active src/srcset. Mixed-case backslash https is likewise
	// external.
	cases := []struct {
		name        string
		raw         string
		wantBlocked []string
		wantSrc     string // exact active src attribute, "" for none
	}{
		{
			name:        "two leading backslashes src",
			raw:         `<img src="\\cdn.example.invalid\logo.png" alt="logo">`,
			wantBlocked: []string{`\\cdn.example.invalid\logo.png`},
		},
		{
			name:        "mixed case backslash https src",
			raw:         `<img src="HtTpS:\\cdn.example.invalid\logo.png" alt="mixed">`,
			wantBlocked: []string{`HtTpS:\\cdn.example.invalid\logo.png`},
		},
		{
			name:        "backslash network path in later srcset candidate",
			raw:         `<img src="cid:a@x" srcset="cid:a@x 1x, \\cdn.example.invalid\huge.png 2x" alt="later">`,
			wantBlocked: []string{`\\cdn.example.invalid\huge.png`},
			wantSrc:     `src="cid:a@x"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, blocked := SanitizeMailHTML(tc.raw)
			assertSanitizedMailHTMLSafe(t, out)
			assertBlockedImagesExternal(t, blocked, out)
			if len(blocked) != len(tc.wantBlocked) {
				t.Fatalf("blocked = %+v, want %d entries (out=%q)", blocked, len(tc.wantBlocked), out)
			}
			for i, want := range tc.wantBlocked {
				if blocked[i].OriginalURL != want {
					t.Fatalf("blocked[%d].OriginalURL = %q, want %q (all: %+v)", i, blocked[i].OriginalURL, want, blocked)
				}
			}
			if strings.Contains(out, "srcset=") {
				t.Fatalf("active srcset survived for external candidate: %q", out)
			}
			if tc.wantSrc == "" {
				if strings.Contains(out, ` src="`) {
					t.Fatalf("active src survived for external image: %q", out)
				}
			} else if !strings.Contains(out, tc.wantSrc) {
				t.Fatalf("sanitized %q missing %q", out, tc.wantSrc)
			}
		})
	}
}

func TestMailHTMLSanitizeSrcsetLaterCandidates(t *testing.T) {
	// Every srcset candidate counts, not just the first: a later remote,
	// scriptable, mixed-case, backslash, or scriptable-data candidate
	// invalidates the whole active srcset, while an all-inline srcset
	// (including later entries) is preserved candidate-for-candidate.
	cases := []struct {
		name        string
		raw         string
		wantBlocked []string
		wantSrcset  string // exact active srcset attribute, "" for none
	}{
		{
			name:        "later https candidate",
			raw:         `<img src="cid:a@x" srcset="cid:a@x 1x, https://cdn.example.invalid/big.png 2x" alt="later">`,
			wantBlocked: []string{"https://cdn.example.invalid/big.png"},
		},
		{
			name:        "later mixed-case scriptable candidate",
			raw:         `<img src="cid:a@x" srcset="cid:a@x 1x, JaVaScRiPt:alert(1) 2x" alt="later">`,
			wantBlocked: nil,
		},
		{
			name:        "later scriptable data candidate",
			raw:         `<img src="cid:a@x" srcset="cid:a@x 1x, data:image/svg+xml;base64,PHN2Zz48L3N2Zz4= 2x" alt="later">`,
			wantBlocked: nil,
		},
		{
			name:        "later backslash network candidate",
			raw:         `<img src="cid:a@x" srcset="cid:a@x 1x, \\cdn.example.invalid\huge.png 2x" alt="later">`,
			wantBlocked: []string{`\\cdn.example.invalid\huge.png`},
		},
		{
			name:        "third mixed-case https candidate",
			raw:         `<img src="cid:a@x" srcset="cid:a@x 1x, cid:b@x 2x, HTTPS://cdn.example.invalid/huge.png 3x" alt="third">`,
			wantBlocked: []string{"HTTPS://cdn.example.invalid/huge.png"},
		},
		{
			name:        "srcset only, later https candidate",
			raw:         `<img srcset="cid:a@x 1x, https://cdn.example.invalid/only2.png 800w" alt="only">`,
			wantBlocked: []string{"https://cdn.example.invalid/only2.png"},
		},
		{
			name:       "all inline including later entries",
			raw:        `<img src="cid:a@x" srcset="cid:a@x 1x, cid:b@x 2x, data:image/png;base64,iVBORw0KGgo= 3x" alt="inline">`,
			wantSrcset: `srcset="cid:a@x 1x, cid:b@x 2x, data:image/png;base64,iVBORw0KGgo= 3x"`,
		},
		{
			name:       "all inline mixed-case schemes normalize",
			raw:        `<img src="CID:a@x" srcset="CID:a@x 1x, Cid:b@x 2x" alt="inline">`,
			wantSrcset: `srcset="cid:a@x 1x, cid:b@x 2x"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, blocked := SanitizeMailHTML(tc.raw)
			// The independent oracle judges every surviving candidate.
			assertSanitizedMailHTMLSafe(t, out)
			assertBlockedImagesExternal(t, blocked, out)
			if len(blocked) != len(tc.wantBlocked) {
				t.Fatalf("blocked = %+v, want %d entries (out=%q)", blocked, len(tc.wantBlocked), out)
			}
			for i, want := range tc.wantBlocked {
				if blocked[i].OriginalURL != want {
					t.Fatalf("blocked[%d].OriginalURL = %q, want %q (all: %+v)", i, blocked[i].OriginalURL, want, blocked)
				}
			}
			if tc.wantSrcset == "" {
				if strings.Contains(out, "srcset=") {
					t.Fatalf("active srcset survived a non-inline candidate: %q", out)
				}
			} else if !strings.Contains(out, tc.wantSrcset) {
				t.Fatalf("sanitized %q missing %q", out, tc.wantSrcset)
			}
		})
	}
}

func FuzzSanitizeMailHTML(f *testing.F) {
	seeds := []string{
		`<p>Hello <b>World</b></p>`,
		`<img src="https://tracker.example.invalid/pixel.gif" alt="x">`,
		`<img src="cid:logo@x" srcset="cid:logo@x 1x, https://cdn.example.invalid/a.png 2x">`,
		`<a href="javascript:alert(1)" onclick="alert(2)">click</a>`,
		`<script>alert(1)</script><style>@import "https://x.invalid/s.css"</style>`,
		`<table><tr><td colspan="2">cell</td></tr></table>`,
		`<svg><a xlink:href="javascript:alert(1)"><text>t</text></a></svg>`,
		`<p style="color:red;background:url(https://x.invalid/b)">s</p>`,
		"<a href=\"java\tscript:alert(1)\">tab</a>",
		`<img src="&#104;ttps://tracker.example.invalid/p.png">`,
		`<form><input formaction="javascript:alert(1)"></form>`,
		`<img src="http:">`,
		`<img src="https://">`,
		`<div><span>unclosed`,
		`<p title="javascript:alert(1)">t</p><img src="cid:logo@x" alt="JaVaScRiPt:alert(1)" title="vbscript:x">`,
		`<img src="\\cdn.example.invalid\logo.png" alt="backslash net">`,
		`<img src="HtTpS:\\cdn.example.invalid\logo.png" alt="mixed backslash">`,
		`<img src="cid:a@x" srcset="cid:a@x 1x, JaVaScRiPt:alert(1) 2x">`,
		`<img src="cid:a@x" srcset="cid:a@x 1x, \\cdn.example.invalid\huge.png 2x">`,
		`<img src="cid:a@x" srcset="cid:a@x 1x, data:image/svg+xml;base64,PHN2Zz48L3N2Zz4= 2x">`,
		`<img src="cid:a@x" srcset="cid:a@x 1x, cid:b@x 2x, HTTPS://cdn.example.invalid/huge.png 3x">`,
		`<a href="JaVaScRiPt:alert(1)" title="javascript:harmless">x</a>`,
		`<img srcset="cid:a@x 1x, cid:b@x 2x, data:image/png;base64,iVBORw0KGgo= 3x">`,
		`<img src="\\cdn.example.invalid\a.png" srcset="\\cdn.example.invalid\a.png 1x, https://cdn.example.invalid/b.png 2x">`,
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		out, blocked := SanitizeMailHTML(raw)
		// Active href/src/srcset (every srcset candidate) must be
		// scriptable-free and inline-safe; inert alt/title text is exempt.
		assertSanitizedMailHTMLSafe(t, out)
		// Every blocked entry must be an external http(s) or
		// protocol-relative/network-path URL recorded from the source,
		// in forward-slash or backslash spelling and any case.
		assertBlockedImagesExternal(t, blocked, out)
	})
}
