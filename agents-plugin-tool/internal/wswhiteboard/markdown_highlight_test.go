package wswhiteboard

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssyntax"
	xhtml "golang.org/x/net/html"
)

var (
	wbHLClassRe = regexp.MustCompile(`class="wb-hl-([^"]+)"`)
	langClassRe = regexp.MustCompile(`class="language-([^"]+)"`)
	safeLangRe  = regexp.MustCompile(`^[a-z0-9_+-]+$`)
)

func parseFirstCodeElement(t *testing.T, rendered string) (classAttr string, textContent string, spans []string) {
	t.Helper()
	doc, err := xhtml.Parse(strings.NewReader("<!doctype html><html><body>" + rendered + "</body></html>"))
	if err != nil {
		t.Fatalf("html.Parse failed: %v\nhtml: %s", err, rendered)
	}
	var code *xhtml.Node
	var findCode func(*xhtml.Node)
	findCode = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.Data == "code" {
			code = n
			return
		}
		for c := n.FirstChild; c != nil && code == nil; c = c.NextSibling {
			findCode(c)
		}
	}
	findCode(doc)
	if code == nil {
		t.Fatalf("missing <code> element in %s", rendered)
	}
	for _, a := range code.Attr {
		if a.Key == "class" {
			classAttr = a.Val
		}
	}
	var text strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		switch n.Type {
		case xhtml.TextNode:
			text.WriteString(n.Data)
		case xhtml.ElementNode:
			if n != code {
				if n.Data != "span" {
					t.Fatalf("unexpected non-span element <%s> inside <code>: %s", n.Data, rendered)
				}
				for _, a := range n.Attr {
					if a.Key == "class" {
						spans = append(spans, a.Val)
					} else {
						t.Fatalf("unexpected attribute %q=%q on span inside <code>: %s", a.Key, a.Val, rendered)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(code)
	return classAttr, text.String(), spans
}

func TestMarkdownFencedHighlightingClassesAndSanitization(t *testing.T) {
	samples := []struct {
		name string
		lang string
		code string
		want []string
	}{
		{
			name: "go",
			lang: "GO",
			code: "package main\n\n/* c1\nc2 */\nfunc F(x int) bool {\n\treturn true && len(\"s\") == 1\n}\n",
			want: []string{"wb-hl-k", "wb-hl-c", "wb-hl-nf", "wb-hl-kt", "wb-hl-kc", "wb-hl-s", "wb-hl-m"},
		},
		{
			name: "xml",
			lang: "XML",
			code: "<tag attr=\"val\">text</tag>\n",
			want: []string{"wb-hl-nt", "wb-hl-na", "wb-hl-s"},
		},
		{
			name: "c-preproc",
			lang: "c",
			code: "#include <stdio.h>\nint main(void) { return 0; }\n",
			want: []string{"wb-hl-cp", "wb-hl-kt", "wb-hl-nf", "wb-hl-m"},
		},
	}

	seen := map[string]bool{}
	for _, htmlMode := range []bool{false, true} {
		modeName := "escaped"
		if htmlMode {
			modeName = "sanitized"
		}
		for _, tc := range samples {
			t.Run(modeName+"/"+tc.name, func(t *testing.T) {
				md := "```" + tc.lang + "\n" + tc.code + "```"
				out := string(RenderText(md, TextTargets{HTML: htmlMode}))
				classAttr, gotText, spans := parseFirstCodeElement(t, out)
				wantLangClass := "language-" + strings.ToLower(tc.lang)
				if classAttr != wantLangClass {
					t.Fatalf("code class = %q, want %q\nhtml: %s", classAttr, wantLangClass, out)
				}
				if gotText != tc.code {
					t.Fatalf("textContent mismatch:\ngot:  %q\nwant: %q\nhtml: %s", gotText, tc.code, out)
				}
				has := map[string]bool{}
				for _, cls := range spans {
					if !strings.HasPrefix(cls, "wb-hl-") || !wssyntax.IsClass(strings.TrimPrefix(cls, "wb-hl-")) {
						t.Fatalf("invalid span class %q in %s", cls, out)
					}
					has[cls] = true
					seen[strings.TrimPrefix(cls, "wb-hl-")] = true
				}
				for _, w := range tc.want {
					if !has[w] {
						t.Errorf("missing expected class %q in spans %v\nhtml: %s", w, spans, out)
					}
				}
				// Verify no span crosses a newline boundary.
				for _, line := range strings.Split(out, "\n") {
					if strings.Count(line, `<span class="wb-hl-`) != strings.Count(line, `</span>`) {
						t.Fatalf("span crosses newline in line %q\nhtml: %s", line, out)
					}
				}
			})
		}
	}

	for _, suffix := range []string{"k", "kt", "kc", "nf", "nt", "na", "s", "m", "c", "cp"} {
		if !seen[suffix] {
			t.Errorf("suffix %q was not observed across markdown highlighting tests", suffix)
		}
	}
}

func TestMarkdownFencedUnknownDiffMermaidAndEmptyFallbacks(t *testing.T) {
	// Unknown and plaintext fences fall back to plain escaped text with safe language class.
	for _, lang := range []string{"unknownlangxyz", "plaintext", "text", "txt"} {
		code := "if x < 1 && y > 0 {\n\treturn \"ok\"\n}\n"
		out := string(RenderText("```"+lang+"\n"+code+"```", TextTargets{HTML: true}))
		classAttr, gotText, spans := parseFirstCodeElement(t, out)
		if classAttr != "language-"+lang {
			t.Errorf("%s: class = %q, want %q", lang, classAttr, "language-"+lang)
		}
		if len(spans) != 0 {
			t.Errorf("%s: unexpected highlight spans %v", lang, spans)
		}
		if gotText != code {
			t.Errorf("%s: textContent = %q, want %q", lang, gotText, code)
		}
	}

	// diff and patch keep wb-diff-* rendering, never wb-hl-*.
	for _, lang := range []string{"diff", "patch", "DIFF", "PATCH"} {
		code := "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-var x = 1\n+var x = 2\n"
		out := string(RenderText("```"+lang+"\n"+code+"```", TextTargets{HTML: true}))
		classAttr, gotText, spans := parseFirstCodeElement(t, out)
		if classAttr != "language-"+strings.ToLower(lang) {
			t.Errorf("%s: class = %q", lang, classAttr)
		}
		if gotText != code {
			t.Errorf("%s: textContent = %q, want %q", lang, gotText, code)
		}
		for _, cls := range spans {
			if !strings.HasPrefix(cls, "wb-diff-") {
				t.Errorf("%s: unexpected non-diff span class %q", lang, cls)
			}
		}
		if wbHLClassRe.MatchString(out) {
			t.Errorf("%s: diff/patch emitted wb-hl-* class: %s", lang, out)
		}
	}

	// Mermaid keeps diagram rendering when on and plain code block when off.
	mermaidSrc := "```mermaid\ngraph TD; A-->B\n```"
	if on := string(RenderText(mermaidSrc, TextTargets{Mermaid: true})); !strings.Contains(on, `<pre class="mermaid">`) || wbHLClassRe.MatchString(on) {
		t.Errorf("mermaid on unexpected output: %s", on)
	}
	if off := string(RenderText(mermaidSrc, TextTargets{Mermaid: false})); !strings.Contains(off, `<code class="language-mermaid">`) || wbHLClassRe.MatchString(off) {
		t.Errorf("mermaid off unexpected output: %s", off)
	}

	// Empty code fence.
	empty := string(RenderText("```go\n```", TextTargets{}))
	if empty != "<pre><code class=\"language-go\"></code></pre>" {
		t.Errorf("empty fence = %q", empty)
	}
}

func TestMarkdownFencedBoundsHugeBlocks(t *testing.T) {
	// Over 2000 lines falls back to plain escaped text and preserves exact bytes.
	overLinesCode := strings.Repeat("var x = 1\n", wssyntax.MarkdownMaxLines+1)
	overLinesOut := string(RenderText("```go\n"+overLinesCode+"```", TextTargets{}))
	if wbHLClassRe.MatchString(overLinesOut) {
		t.Fatalf("over-line block (>%d lines) was highlighted", wssyntax.MarkdownMaxLines)
	}
	classAttr, gotText, _ := parseFirstCodeElement(t, overLinesOut)
	if classAttr != "language-go" || gotText != overLinesCode {
		t.Fatalf("over-line fallback failed: class=%q len(text)=%d want=%d", classAttr, len(gotText), len(overLinesCode))
	}

	// Exactly 2000 lines is still highlighted.
	atLinesCode := strings.Repeat("var x = 1\n", wssyntax.MarkdownMaxLines)
	atLinesOut := string(RenderText("```go\n"+atLinesCode+"```", TextTargets{}))
	if !strings.Contains(atLinesOut, `<span class="wb-hl-k">var</span>`) {
		t.Fatalf("at-limit block (%d lines) was not highlighted", wssyntax.MarkdownMaxLines)
	}

	// Over 128 KiB (even with <= 2000 lines) falls back to plain escaped text.
	longLine := "var s = \"" + strings.Repeat("a", 200) + "\"\n"
	repeats := wssyntax.MarkdownMaxBytes/len(longLine) + 1
	if repeats > wssyntax.MarkdownMaxLines {
		t.Fatalf("test setup exceeded line cap: %d", repeats)
	}
	overBytesCode := strings.Repeat(longLine, repeats)
	if len(overBytesCode) <= wssyntax.MarkdownMaxBytes {
		t.Fatalf("test setup did not exceed byte cap: %d", len(overBytesCode))
	}
	overBytesOut := string(RenderText("```go\n"+overBytesCode+"```", TextTargets{}))
	if wbHLClassRe.MatchString(overBytesOut) {
		t.Fatalf("over-byte block (>%d bytes) was highlighted", wssyntax.MarkdownMaxBytes)
	}
	_, gotBytesText, _ := parseFirstCodeElement(t, overBytesOut)
	if gotBytesText != overBytesCode {
		t.Fatalf("over-byte fallback altered text: len=%d want=%d", len(gotBytesText), len(overBytesCode))
	}
}

func TestMarkdownFencedXSSAndLanguageClassSafety(t *testing.T) {
	// Malicious language tags must never inject attributes or invalid language-* classes.
	badLangs := []string{
		`go" onclick="alert(1)`,
		`<script>alert(1)</script>`,
		`c#`,
		`go/../../etc`,
		`foo.bar`,
		`한글`,
		strings.Repeat("a", 80),
	}
	for _, lang := range badLangs {
		for _, htmlMode := range []bool{false, true} {
			out := string(RenderText("```"+lang+"\nvar x = 1\n```", TextTargets{HTML: htmlMode}))
			if m := langClassRe.FindStringSubmatch(out); m != nil && !safeLangRe.MatchString(m[1]) {
				t.Errorf("unsafe language class emitted for %q: %s", lang, out)
			}
			if strings.Contains(out, "onclick") || strings.Contains(out, "<script>") {
				t.Errorf("XSS payload leaked in language tag %q: %s", lang, out)
			}
			classAttr, gotText, spans := parseFirstCodeElement(t, out)
			if classAttr != "" {
				t.Errorf("unsafe language %q kept class %q", lang, classAttr)
			}
			if len(spans) != 0 {
				t.Errorf("unsafe language %q emitted highlight spans %v", lang, spans)
			}
			if gotText != "var x = 1\n" {
				t.Errorf("unsafe language %q altered code text: %q", lang, gotText)
			}
		}
	}

	// Safe punctuation and uppercase in language tags normalize to lowercase.
	for in, want := range map[string]string{
		"C++":         "language-c++",
		"Objective-C": "language-objective-c",
		"PY_3":        "language-py_3",
	} {
		out := string(RenderText("```"+in+"\nx = 1\n```", TextTargets{}))
		classAttr, _, _ := parseFirstCodeElement(t, out)
		if classAttr != want {
			t.Errorf("language %q class = %q, want %q", in, classAttr, want)
		}
	}

	// XSS payloads inside highlighted code blocks are strictly escaped.
	xssCode := "s := \"</code></pre><script>alert(1)</script><img src=x onerror=alert(2)>\"\n// <ws:wref q=\"99\"/>\n"
	for _, htmlMode := range []bool{false, true} {
		out := string(RenderText("```go\n"+xssCode+"```", TextTargets{HTML: htmlMode}))
		for _, bad := range []string{"<script>", "<img", "<ws:wref"} {
			if strings.Contains(out, bad) {
				t.Errorf("htmlMode=%v leaked %q in %s", htmlMode, bad, out)
			}
		}
		if strings.Count(out, "</code>") != 1 || strings.Count(out, "</pre>") != 1 {
			t.Errorf("htmlMode=%v broke out of <pre><code> in %s", htmlMode, out)
		}
		_, gotText, spans := parseFirstCodeElement(t, out)
		if len(spans) == 0 {
			t.Errorf("expected highlight spans for go code")
		}
		if gotText != xssCode {
			t.Errorf("htmlMode=%v altered XSS code text:\ngot:  %q\nwant: %q", htmlMode, gotText, xssCode)
		}
	}
}

func TestMarkdownFencedNewlineIntegrityStreamingAndMultiline(t *testing.T) {
	// Streaming partial fence without closing fence preserves exact goldmark code bytes.
	plainStreaming := string(RenderText("```\nvar x = 1\ny := 2", TextTargets{}))
	_, wantStream, _ := parseFirstCodeElement(t, plainStreaming)
	streaming := string(RenderText("```go\nvar x = 1\ny := 2", TextTargets{}))
	_, gotStream, spans := parseFirstCodeElement(t, streaming)
	if len(spans) == 0 {
		t.Fatalf("streaming fence was not highlighted: %s", streaming)
	}
	if gotStream != wantStream {
		t.Fatalf("streaming textContent = %q, want %q", gotStream, wantStream)
	}

	// Multiline raw string and block comment keep exact newlines and per-line spans.
	multi := "```go\n/* a\n\nb */\ns := `1\n\n2`\n```"
	out := string(RenderText(multi, TextTargets{HTML: true}))
	_, gotMulti, _ := parseFirstCodeElement(t, out)
	wantMulti := "/* a\n\nb */\ns := `1\n\n2`\n"
	if gotMulti != wantMulti {
		t.Fatalf("multiline textContent = %q, want %q\nhtml: %s", gotMulti, wantMulti, out)
	}
}
