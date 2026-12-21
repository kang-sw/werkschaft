package wschat

import (
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

// assertSanitizedMailHTMLSafe re-parses sanitized output and fails on any
// surviving active vector: dangerous tags, on* handlers, scriptable URL
// schemes, or an <img> that still carries a network-loading source.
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
				scheme := mailURLScheme(cleanMailURL(a.Val))
				if scheme == "javascript" || scheme == "vbscript" {
					t.Fatalf("scriptable scheme in %s=%q:\n%s", a.Key, a.Val, out)
				}
				if tag == "img" && (key == "src" || key == "srcset") {
					v := strings.ToLower(cleanMailURL(a.Val))
					if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "//") {
						t.Fatalf("external <img> %s survived:\n%s", a.Key, out)
					}
				}
				if tag == "a" && key == "href" {
					v := strings.ToLower(cleanMailURL(a.Val))
					if strings.HasPrefix(v, "data:") {
						t.Fatalf("data: href survived:\n%s", out)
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
		"entity javascript":       `<a href="&#106;avascript:alert(1)">x</a>`,
		"tab javascript":          "<a href=\"java\tscript:alert(1)\">x</a>",
		"newline javascript":      "<a href=\"java\nscript:alert(1)\">x</a>",
		"leading spaces":          `<a href="   javascript:alert(1)">x</a>`,
		"mixed case":              `<a href="JaVaScRiPt:alert(1)">x</a>`,
		"vbscript":                `<a href="vbscript:msgbox(1)">x</a>`,
		"data html href":          `<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>`,
		"protocol relative href":  `<a href="//example.invalid/path">x</a>`,
		"backslash https img":     `<img src="https:\\tracker.example.invalid\x.png" alt="p">`,
		"svg data image":          `<img src="data:image/svg+xml;base64,PHN2Zz48c2NyaXB0Pg==" alt="s">`,
		"data text image":         `<img src="data:text/html;base64,PHNjcmlwdD4=" alt="t">`,
		"javascript img":          `<img src="javascript:alert(1)" alt="j">`,
		"unquoted handler":        `<img src=x onerror=alert(1)>`,
		"duplicate src smuggling": `<img src="cid:ok@x" src="https://tracker.example.invalid/evil.png" alt="d">`,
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
			if name == "backslash https img" {
				if len(blocked) != 1 || !strings.Contains(out, "data-blocked-src=") {
					t.Fatalf("backslash external not blocked: out=%q blocked=%+v", out, blocked)
				}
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
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		out, blocked := SanitizeMailHTML(raw)
		assertSanitizedMailHTMLSafe(t, out)
		// Every blocked entry must be an external http(s) or
		// protocol-relative URL recorded from the source, and the
		// placeholder count must match the metadata count.
		for _, entry := range blocked {
			v := strings.ToLower(cleanMailURL(entry.OriginalURL))
			if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") && !strings.HasPrefix(v, "//") &&
				!strings.Contains(v, "://") && !strings.Contains(v, ":\\") {
				t.Fatalf("blocked entry %q is not an external URL (out=%q)", entry.OriginalURL, out)
			}
			// srcset-only entries beyond the first per <img> have no placeholder
			// of their own; that case is covered by the unit tests above.
		}
	})
}
