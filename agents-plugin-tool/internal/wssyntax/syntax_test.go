package wssyntax

import (
	"bytes"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
	"golang.org/x/net/html"
)

func extractTextContent(t *testing.T, fragment string) string {
	t.Helper()
	// Wrap in <pre><code>...</code></pre> so HTML parser preserves whitespace/newlines.
	doc, err := html.Parse(strings.NewReader("<!doctype html><html><body><pre><code>" + fragment + "</code></pre></body></html>"))
	if err != nil {
		t.Fatalf("html.Parse failed: %v", err)
	}
	var code *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "code" {
			code = n
			return
		}
		for c := n.FirstChild; c != nil && code == nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if code == nil {
		t.Fatal("missing <code> element")
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(code)
	return sb.String()
}

func TestClassMappingExactSet(t *testing.T) {
	cases := []struct {
		tok  chroma.TokenType
		want string
	}{
		{chroma.Keyword, "k"},
		{chroma.KeywordDeclaration, "k"},
		{chroma.KeywordNamespace, "k"},
		{chroma.KeywordType, "kt"},
		{chroma.KeywordConstant, "kc"},
		{chroma.NameBuiltin, "kc"},
		{chroma.NameBuiltinPseudo, "kc"},
		{chroma.NameConstant, "kc"},
		{chroma.NameFunction, "nf"},
		{chroma.NameFunctionMagic, "nf"},
		{chroma.NameClass, "nf"},
		{chroma.NameDecorator, "nf"},
		{chroma.NameTag, "nt"},
		{chroma.NameAttribute, "na"},
		{chroma.LiteralString, "s"},
		{chroma.LiteralStringDouble, "s"},
		{chroma.LiteralNumber, "m"},
		{chroma.LiteralNumberInteger, "m"},
		{chroma.LiteralNumberFloat, "m"},
		{chroma.Comment, "c"},
		{chroma.CommentSingle, "c"},
		{chroma.CommentMultiline, "c"},
		{chroma.CommentPreproc, "cp"},
		{chroma.CommentPreprocFile, "cp"},
		{chroma.NameOther, ""},
		{chroma.Operator, ""},
		{chroma.Punctuation, ""},
		{chroma.Text, ""},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		got := Class(tc.tok)
		if got != tc.want {
			t.Errorf("Class(%v) = %q, want %q", tc.tok, got, tc.want)
		}
		if got != "" {
			if !IsClass(got) {
				t.Errorf("IsClass(%q) = false", got)
			}
			seen[got] = true
		}
	}
	for _, code := range []string{"k", "kt", "kc", "nf", "nt", "na", "s", "m", "c", "cp"} {
		if !seen[code] {
			t.Errorf("class %q not exercised", code)
		}
	}
	for _, bad := range []string{"", "kw", "wb-hl-k", "k ", "K", "other"} {
		if IsClass(bad) {
			t.Errorf("IsClass(%q) = true, want false", bad)
		}
	}
}

func TestSafeLanguage(t *testing.T) {
	valid := map[string]string{
		"go":          "go",
		"GO":          "go",
		"Python":      "python",
		"c++":         "c++",
		"C++":         "c++",
		"objective-c": "objective-c",
		"py_3":        "py_3",
		"diff":        "diff",
		"PATCH":       "patch",
		"x86-64":      "x86-64",
	}
	for in, want := range valid {
		if got := SafeLanguage(in); got != want {
			t.Errorf("SafeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
	invalid := []string{
		"",
		`go" onclick="alert(1)`,
		`<script>`,
		"foo bar",
		"c#",
		"go/../../etc",
		"go.txt",
		"한글",
		strings.Repeat("a", maxLanguageLen+1),
	}
	for _, in := range invalid {
		if got := SafeLanguage(in); got != "" {
			t.Errorf("SafeLanguage(%q) = %q, want empty", in, got)
		}
	}
}

func TestHighlightLanguageBoundsAndFallbacks(t *testing.T) {
	opts := MarkdownOptions()

	// Exact byte boundary: 128 KiB highlighted, 128 KiB + 1 skipped.
	line := "var x = 1\n" // 10 bytes
	atBytes := []byte(strings.Repeat("// c\n", MarkdownMaxBytes/5))
	// Keep within line cap too when testing byte cap:
	longLine := "// " + strings.Repeat("a", 120) + "\n"
	linesNeeded := MarkdownMaxBytes / len(longLine)
	atBytes = bytes.Repeat([]byte(longLine), linesNeeded)
	if len(atBytes) < MarkdownMaxBytes {
		atBytes = append(atBytes, bytes.Repeat([]byte("a"), MarkdownMaxBytes-len(atBytes))...)
	}
	if len(atBytes) != MarkdownMaxBytes {
		t.Fatalf("setup len = %d", len(atBytes))
	}
	if got := HighlightLanguage("go", atBytes, opts); got == nil {
		t.Errorf("exactly %d bytes returned nil", MarkdownMaxBytes)
	}
	overBytes := append(append([]byte{}, atBytes...), 'a')
	if got := HighlightLanguage("go", overBytes, opts); got != nil {
		t.Errorf("%d bytes was not skipped", len(overBytes))
	}

	// Exact line boundary: 2000 lines highlighted, 2001 lines skipped.
	atLines := bytes.Repeat([]byte(line), MarkdownMaxLines)
	if got := HighlightLanguage("go", atLines, opts); got == nil {
		t.Errorf("exactly %d lines returned nil", MarkdownMaxLines)
	}
	overLines := append(append([]byte{}, atLines...), []byte("var y = 2\n")...)
	if got := HighlightLanguage("go", overLines, opts); got != nil {
		t.Errorf("%d lines was not skipped", MarkdownMaxLines+1)
	}
	// 2001 lines without trailing newline must also be skipped.
	overLinesNoNL := append(append([]byte{}, atLines...), []byte("var y = 2")...)
	if got := HighlightLanguage("go", overLinesNoNL, opts); got != nil {
		t.Errorf("%d lines without trailing newline was not skipped", MarkdownMaxLines+1)
	}

	// Unknown / plaintext / unsafe / binary / invalid UTF-8 fallbacks.
	for _, lang := range []string{"", "unknownlangxyz", "plaintext", "text", "txt", `<script>`} {
		if got := HighlightLanguage(lang, []byte("var x = 1\n"), opts); got != nil {
			t.Errorf("HighlightLanguage(%q) = %+v, want nil", lang, got)
		}
	}
	if got := HighlightLanguage("go", []byte("var x = 1\x00\n"), opts); got != nil {
		t.Errorf("binary input highlighted: %+v", got)
	}
	if got := HighlightLanguage("go", []byte{0xff, 0xfe, '\n'}, opts); got != nil {
		t.Errorf("invalid UTF-8 highlighted: %+v", got)
	}
}

func TestWriteMarkdownCodePreservesBytesAndEscapesXSS(t *testing.T) {
	samples := []struct {
		name string
		lang string
		code string
	}{
		{"go-trailing-nl", "go", "package main\n\n/* line1\nline2 */\nfunc f() string { return \"<script>alert(1)</script> & '\" }\n"},
		{"go-no-trailing-nl", "go", "x := 1\ny := 2"},
		{"go-blank-in-raw-string", "go", "s := `a\n\nb`\n"},
		{"go-crlf", "go", "package m\r\nvar x = 1\r\n"},
		{"sh-no-nl", "sh", "make all"},
		{"xml-xss", "xml", "<v:deep attr=\"1&2\">\n  </pre></code><img src=x onerror=alert(1)>\n</v:deep>\n"},
		{"unknown-xss", "unknownlang", "<script>alert(1)</script>\n&amp;\n"},
		{"empty", "go", ""},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := WriteMarkdownCode(&buf, tc.lang, []byte(tc.code)); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			if strings.Contains(out, "<script>") || strings.Contains(out, "</pre>") || strings.Contains(out, "</code>") || strings.Contains(out, "<img") {
				t.Fatalf("unescaped HTML in output: %s", out)
			}
			// Verify no newline is wrapped inside any <span>.
			for _, line := range strings.Split(out, "\n") {
				if strings.Count(line, "<span ") != strings.Count(line, "</span>") {
					t.Fatalf("span crosses newline in %q: %s", line, out)
				}
			}
			gotText := extractTextContent(t, out)
			wantDOM := strings.ReplaceAll(strings.ReplaceAll(tc.code, "\r\n", "\n"), "\r", "\n")
			if gotText != wantDOM {
				t.Fatalf("DOM textContent mismatch:\ngot:  %q\nwant: %q\nhtml: %s", gotText, wantDOM, out)
			}
			if tc.code == "package m\r\nvar x = 1\r\n" && !strings.Contains(out, "\r\n") {
				t.Fatalf("CRLF bytes were not preserved in output HTML: %q", out)
			}
		})
	}
}

type stubLexer struct {
	name string
	fn   func(opts *chroma.TokeniseOptions, text string) (chroma.Iterator, error)
}

func (s *stubLexer) Config() *chroma.Config { return &chroma.Config{Name: s.name} }
func (s *stubLexer) Tokenise(opts *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	return s.fn(opts, text)
}
func (s *stubLexer) SetRegistry(*chroma.LexerRegistry) chroma.Lexer { return s }
func (s *stubLexer) SetAnalyser(func(string) float32) chroma.Lexer { return nil }
func (s *stubLexer) AnalyseText(string) float32                      { return 0 }

func TestHighlightLexerErrorPanicAndByteMismatchFallback(t *testing.T) {
	src := []byte("var x = 1\r\n")

	errLexer := &stubLexer{
		name: "err",
		fn:   func(*chroma.TokeniseOptions, string) (chroma.Iterator, error) { return nil, errors.New("boom") },
	}
	if got := HighlightLexer(errLexer, src, MarkdownOptions()); got != nil {
		t.Errorf("error lexer returned %+v, want nil", got)
	}

	panicInitLexer := &stubLexer{
		name: "panicInit",
		fn:   func(*chroma.TokeniseOptions, string) (chroma.Iterator, error) { panic("init panic") },
	}
	if got := HighlightLexer(panicInitLexer, src, MarkdownOptions()); got != nil {
		t.Errorf("init-panicking lexer returned %+v, want nil", got)
	}

	panicIterLexer := &stubLexer{
		name: "panicIter",
		fn: func(*chroma.TokeniseOptions, string) (chroma.Iterator, error) {
			return func() chroma.Token { panic("iter panic") }, nil
		},
	}
	if got := HighlightLexer(panicIterLexer, src, MarkdownOptions()); got != nil {
		t.Errorf("iter-panicking lexer returned %+v, want nil", got)
	}

	// Lexer that strips '\r' or appends '\n': VerifyBytes rejects it.
	mutatingLexer := &stubLexer{
		name: "stripcr",
		fn: func(*chroma.TokeniseOptions, string) (chroma.Iterator, error) {
			done := false
			return func() chroma.Token {
				if done {
					return chroma.EOF
				}
				done = true
				return chroma.Token{Type: chroma.Keyword, Value: "var x = 1\n"}
			}, nil
		},
	}
	if got := HighlightLexer(mutatingLexer, src, MarkdownOptions()); got != nil {
		t.Errorf("mutating lexer passed VerifyBytes: %+v", got)
	}
	if got := HighlightLexer(mutatingLexer, src, GitDiffOptions()); got == nil {
		t.Errorf("mutating lexer without VerifyBytes returned nil; gitdiff checks per-line later")
	}

	// WriteHTML ignores unknown class names rather than emitting arbitrary classes.
	var buf bytes.Buffer
	if err := WriteHTML(&buf, Lines{{{Text: "x", Class: `k" onclick="alert(1)`}}}); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "x" {
		t.Errorf("unsafe class was not stripped: %s", buf.String())
	}
}

func TestHighlightLexerLargeAlternatingSameClassLinearMemory(t *testing.T) {
	// 40,000 alternating distinct Chroma token types that all fold to Class == ""
	// (preventing chroma.Coalesce from merging them). Quadratic concatenation
	// would allocate ~800 MiB; strings.Builder stays well under 4 MiB.
	const nTokens = 40000
	types := []chroma.TokenType{
		chroma.NameOther,
		chroma.Operator,
		chroma.Punctuation,
		chroma.TextWhitespace,
	}
	vals := []string{"a", "+", ",", " "}
	var srcBuf strings.Builder
	for i := 0; i < nTokens; i++ {
		srcBuf.WriteString(vals[i%len(vals)])
	}
	// Include empty line ("\n\n") and class transition ("var" -> "k", "1" -> "m").
	srcBuf.WriteString("\n\nvar1\n")
	src := []byte(srcBuf.String())

	altLexer := &stubLexer{
		name: "alt",
		fn: func(_ *chroma.TokeniseOptions, _ string) (chroma.Iterator, error) {
			idx := 0
			tail := 0
			return func() chroma.Token {
				if idx < nTokens {
					t := chroma.Token{Type: types[idx%len(types)], Value: vals[idx%len(vals)]}
					idx++
					return t
				}
				switch tail {
				case 0:
					tail++
					return chroma.Token{Type: chroma.TextWhitespace, Value: "\n\n"}
				case 1:
					tail++
					return chroma.Token{Type: chroma.Keyword, Value: "va"}
				case 2:
					tail++
					return chroma.Token{Type: chroma.KeywordDeclaration, Value: "r"}
				case 3:
					tail++
					return chroma.Token{Type: chroma.LiteralNumberInteger, Value: "1"}
				case 4:
					tail++
					return chroma.Token{Type: chroma.TextWhitespace, Value: "\n"}
				default:
					return chroma.EOF
				}
			}, nil
		},
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := HighlightLexer(altLexer, src, MarkdownOptions())
	runtime.ReadMemStats(&after)

	if got == nil {
		t.Fatal("HighlightLexer returned nil")
	}
	if len(got) != 4 {
		t.Fatalf("len(lines) = %d, want 4", len(got))
	}
	if len(got[0]) != 1 || got[0][0].Class != "" || len(got[0][0].Text) != nTokens {
		t.Fatalf("line 0 = %d tokens (class=%q len=%d), want 1 plain coalesced token of len %d",
			len(got[0]), got[0][0].Class, len(got[0][0].Text), nTokens)
	}
	if got[1] != nil {
		t.Fatalf("empty line 1 = %#v, want nil", got[1])
	}
	if len(got[2]) != 2 || got[2][0] != (Token{Text: "var", Class: "k"}) || got[2][1] != (Token{Text: "1", Class: "m"}) {
		t.Fatalf("line 2 = %#v, want [{var k} {1 m}]", got[2])
	}
	if got[3] != nil {
		t.Fatalf("trailing empty line 3 = %#v, want nil", got[3])
	}
	allocBytes := after.TotalAlloc - before.TotalAlloc
	t.Logf("allocated %d bytes for %d alternating tokens", allocBytes, nTokens)
	if allocBytes > 4<<20 {
		t.Errorf("allocated %d bytes (> 4 MiB), suspected quadratic concatenation", allocBytes)
	}
}
