package wswhiteboard

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/util"
)

func cjkRender(t *testing.T, src string) string {
	t.Helper()
	md := goldmark.New(goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.NewLinkParser(), 200),
			util.Prioritized(NewCJKEmphasisParser(), 500),
		),
	)))
	var b bytes.Buffer
	if err := md.Convert([]byte(src), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestCJKEmphasisClosesAndOpensNextToPunctuation(t *testing.T) {
	cases := map[string]string{
		"**[Windows 11.pvm](file:///tmp/Windows%2011.pvm)**만": `<strong><a href="">Windows 11.pvm</a></strong>만`,
		"**`901Gi`**까지":      "<strong><code>901Gi</code></strong>까지",
		"한글**(괄호)**은":        "한글<strong>(괄호)</strong>은",
		"한글**`code`**까지":     "한글<strong><code>code</code></strong>까지",
		"日本語**「引用」**です":      "日本語<strong>「引用」</strong>です",
		"中文**（括号）**的":        "中文<strong>（括号）</strong>的",
		"테스트**\"인용\"**이다":    "테스트<strong>&quot;인용&quot;</strong>이다",
		"***`code`***만":      "<em><strong><code>code</code></strong></em>만",
		"*italic(`x`)*만":     "<em>italic(<code>x</code>)</em>만",
		"**bold *it* more**": "<strong>bold <em>it</em> more</strong>",
	}
	for src, want := range cases {
		if got := cjkRender(t, src); !strings.Contains(got, want) {
			t.Errorf("%q\n got %s\nwant %s", src, got, want)
		}
	}
}

func TestCJKEmphasisKeepsCommonMarkGuards(t *testing.T) {
	cases := map[string]string{
		"foo_bar_baz":     "<p>foo_bar_baz</p>",
		"2 * 3 * 4":       "<p>2 * 3 * 4</p>",
		"`**code**`":      "<code>**code**</code>",
		`\*\*escaped\*\*`: "<p>**escaped**</p>",
		"한글_(괄호)_조사":      "_(괄호)_",
		"** 만 **":         "<p>** 만 **</p>",
	}
	for src, want := range cases {
		got := cjkRender(t, src)
		if !strings.Contains(got, want) {
			t.Errorf("%q\n got %s\nwant %s", src, got, want)
		}
		if strings.Contains(got, "<strong>") && src != "" && !strings.Contains(src, "code") {
			t.Errorf("%q unexpectedly bold: %s", src, got)
		}
		if strings.ContainsRune(got, '​') {
			t.Errorf("%q output holds U+200B", src)
		}
	}
}

func TestMarkdownTitleCJKBold(t *testing.T) {
	out := mdBoard(t, LayoutFull, Item{ID: 1, Class: ClassTechnical, Topic: "t", Title: "**`901Gi`**까지 그리고 한글**(괄호)**은", Status: StatusOpen})
	wantAll(t, out, "<strong><code>901Gi</code></strong>까지", "한글<strong>(괄호)</strong>은")
	wantNone(t, out, "**")
}
