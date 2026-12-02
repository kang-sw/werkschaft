package wswhiteboard

import (
	"regexp"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

func TestMathInlineAndPandocBoundaries(t *testing.T) {
	t.Run("valid inline math", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			input string
			want  string
		}{
			{
				name:  "basic equation",
				input: "$E = mc^2$",
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">E = mc^2</span>`,
			},
			{
				name:  "subscripts and plus",
				input: "$a_1 + b_2$",
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">a_1 + b_2</span>`,
			},
			{
				name:  "underscores and asterisks stay inside math",
				input: "$a_1 * b_2$",
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">a_1 * b_2</span>`,
			},
			{
				name:  "bold CJK adjacent to math",
				input: "**굵게**$x^2$",
				want:  `<strong>굵게</strong><span class="ws-math ws-math-inline" data-ws-math="inline">x^2</span>`,
			},
			{
				name:  "math followed by CJK particle",
				input: "$x$가",
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">x</span>가`,
			},
			{
				name:  "escaped dollar inside math",
				input: `$a + \$5$`,
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">a + \$5</span>`,
			},
			{
				name:  "HTML entities escaped inside math",
				input: `$a < b & c > d$`,
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">a &lt; b &amp; c &gt; d</span>`,
			},
			{
				name:  "multiline inline math within paragraph",
				input: "$a +\nb$",
				want:  "<span class=\"ws-math ws-math-inline\" data-ws-math=\"inline\">a +\nb</span>",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := &pageData{}
				got := string(p.Block(tc.input))
				if got != tc.want {
					t.Errorf("Block(%q) = %q, want %q", tc.input, got, tc.want)
				}
				if !p.hasMath {
					t.Errorf("Block(%q): expected hasMath=true", tc.input)
				}
			})
		}
	})

	t.Run("currency and escaped dollars stay literal", func(t *testing.T) {
		for _, input := range []string{
			"$5",
			"$100",
			"$5 and $10",
			"cost $50.",
			"($5) and ($10)",
			`\$x$`,
			"`$x$`",
			"$ x $",
			"$x $",
			"$ x$",
		} {
			p := &pageData{}
			got := string(p.Block(input))
			if strings.Contains(got, "ws-math") {
				t.Errorf("Block(%q) unexpectedly parsed math: %q", input, got)
			}
			if p.hasMath {
				t.Errorf("Block(%q): expected hasMath=false", input)
			}
		}
	})

	t.Run("TextInline keeps math literal", func(t *testing.T) {
		p := &pageData{}
		got := string(p.TextInline("$E = mc^2$"))
		if got != "$E = mc^2$" || p.hasMath {
			t.Errorf("TextInline = %q (hasMath=%t), want literal", got, p.hasMath)
		}
	})
}

func TestMathBlock(t *testing.T) {
	t.Run("valid block math", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			input string
			want  string
		}{
			{
				name:  "multiline block",
				input: "$$\na^2 + b^2 = c^2\n$$",
				want:  `<div class="ws-math ws-math-block" data-ws-math="block">a^2 + b^2 = c^2</div>`,
			},
			{
				name:  "indented up to 3 spaces",
				input: "   $$  \nx + y\n  $$  ",
				want:  `<div class="ws-math ws-math-block" data-ws-math="block">x + y</div>`,
			},
			{
				name:  "single line block",
				input: "$$E = mc^2$$",
				want:  `<div class="ws-math ws-math-block" data-ws-math="block">E = mc^2</div>`,
			},
			{
				name:  "single line with spaces",
				input: "  $$ E = mc^2 $$  ",
				want:  `<div class="ws-math ws-math-block" data-ws-math="block">E = mc^2</div>`,
			},
			{
				name:  "unclosed block reaches EOF",
				input: "$$\nx + y",
				want:  `<div class="ws-math ws-math-block" data-ws-math="block">x + y</div>`,
			},
			{
				name:  "interrupts paragraph",
				input: "before\n$$x^2$$\nafter",
				want:  "<p>before</p>\n<div class=\"ws-math ws-math-block\" data-ws-math=\"block\">x^2</div>\n<p>after</p>",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := &pageData{}
				got := string(p.Block(tc.input))
				if got != tc.want {
					t.Errorf("Block(%q) = %q, want %q", tc.input, got, tc.want)
				}
				if !p.hasMath {
					t.Errorf("Block(%q): expected hasMath=true", tc.input)
				}
			})
		}
	})

	t.Run("invalid single-line block math stays literal", func(t *testing.T) {
		for _, input := range []string{"$$5", "$$$$", "$$   $$", `$$a + \$$`} {
			p := &pageData{}
			got := string(p.Block(input))
			if strings.Contains(got, "ws-math-block") {
				t.Errorf("Block(%q) unexpectedly parsed block math: %q", input, got)
			}
		}
	})

	t.Run("fenced code block takes precedence", func(t *testing.T) {
		p := &pageData{}
		got := string(p.Block("```tex\n$$\nx^2\n$$\n```"))
		if strings.Contains(got, "ws-math") || p.hasMath {
			t.Errorf("fenced code parsed math: %q (hasMath=%t)", got, p.hasMath)
		}
	})
}

func TestMathIsBlock(t *testing.T) {
	p := &pageData{}
	if !p.IsBlock("$$x^2$$") {
		t.Error("IsBlock(single-line block math) = false, want true")
	}
	if !p.IsBlock("$$\nx^2\n$$") {
		t.Error("IsBlock(multi-line block math) = false, want true")
	}
	if !p.IsBlock("intro\n$$x^2$$") {
		t.Error("IsBlock(paragraph + block math) = false, want true")
	}
	if p.IsBlock("$x^2$") {
		t.Error("IsBlock(inline math) = true, want false")
	}
	if p.IsBlock("value $x^2$ here") {
		t.Error("IsBlock(paragraph with inline math) = true, want false")
	}
}

func TestMathWrefProtectionAndRestore(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())

	inlineOut := string(RenderText(`$<ws:wref q="123"/>$ and <ws:wref q="123"/>`, TextTargets{
		References: lookup,
		HTML:       true,
	}))
	if !strings.Contains(inlineOut, `<span class="ws-math ws-math-inline" data-ws-math="inline">&lt;ws:wref q=&#34;123&#34;/&gt;</span>`) &&
		!strings.Contains(inlineOut, `<span class="ws-math ws-math-inline" data-ws-math="inline">&lt;ws:wref q="123"/&gt;</span>`) {
		t.Errorf("inline math did not keep wref literal: %s", inlineOut)
	}
	if strings.Count(inlineOut, `class="wbref"`) != 1 {
		t.Errorf("expected exactly 1 chip outside math, got: %s", inlineOut)
	}

	blockOut := string(RenderText("$$\n<ws:wref q=\"123\"/>\n$$\n\n<ws:wref q=\"123\"/>", TextTargets{
		References: lookup,
		HTML:       true,
	}))
	if !strings.Contains(blockOut, `data-ws-math="block">&lt;ws:wref q=`) {
		t.Errorf("block math did not keep wref literal: %s", blockOut)
	}
	if strings.Count(blockOut, `class="wbref"`) != 1 {
		t.Errorf("expected exactly 1 chip outside block math, got: %s", blockOut)
	}

	// Direct restoreHTML must also skip chip restoration inside math elements.
	refs := PrepareReferenceText(`<span class="ws-math" data-ws-math="inline"><ws:wref q="123"/></span> <ws:wref q="123"/>`, lookup)
	restored := string(refs.HTML(refs.Source))
	if !strings.Contains(restored, `<span class="ws-math" data-ws-math="inline">(123)</span>`) {
		t.Errorf("restoreHTML did not suppress chip inside inline math element: %s", restored)
	}
	if strings.Count(restored, `class="wbref"`) != 1 {
		t.Errorf("expected 1 chip outside math element, got: %s", restored)
	}
}

func TestMathSanitizeAndPlainHTML(t *testing.T) {
	// Rendered math survives sanitizeReply cleanly.
	got := string(RenderText(`Inline $a < b$ and`+"\n\n$$x^2 + y^2$$", TextTargets{HTML: true}))
	wantAll(t, got,
		`<span class="ws-math ws-math-inline" data-ws-math="inline">a &lt; b</span>`,
		`<div class="ws-math ws-math-block" data-ws-math="block">x^2 + y^2</div>`,
	)

	// XSS payloads inside math are escaped, never executed.
	xss := string(RenderText(`$<script>alert(1)</script>$`, TextTargets{HTML: true}))
	wantNone(t, xss, "<script>")
	wantAll(t, xss, `data-ws-math="inline"`, `&lt;script&gt;alert(1)&lt;/script&gt;`)

	// Raw HTML allowlist rules for data-ws-math.
	for _, tc := range []struct {
		name  string
		input string
		keep  bool
	}{
		{"valid inline span", `<span class="ws-math ws-math-inline" data-ws-math="inline">x</span>`, true},
		{"valid block div", `<div class="ws-math ws-math-block" data-ws-math="block">x</div>`, true},
		{"wrong tag p", `<p class="ws-math" data-ws-math="inline">x</p>`, false},
		{"missing ws-math class", `<span class="other" data-ws-math="inline">x</span>`, false},
		{"substring class name", `<span class="ws-math-fake" data-ws-math="inline">x</span>`, false},
		{"invalid value", `<span class="ws-math" data-ws-math="evil">x</span>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pageData{}
			out := string(p.sanitizeReply(tc.input, ""))
			if strings.Contains(out, "data-ws-math=") != tc.keep {
				t.Errorf("sanitizeReply(%q) = %q, want keep=%t", tc.input, out, tc.keep)
			}
		})
	}

	// Event handlers and script children on math elements are stripped.
	p := &pageData{}
	stripped := string(p.sanitizeReply(`<span class="ws-math" data-ws-math="inline" onclick="alert(1)"><script>bad()</script>x</span>`, ""))
	wantNone(t, stripped, "onclick", "<script>", "bad()")
	wantAll(t, stripped, `data-ws-math="inline"`, `>x</span>`)

	// PlainHTML preserves readable TeX containing < and &.
	if got := PlainHTML(`$a < b & c$`); got != `$a < b & c$` {
		t.Errorf("PlainHTML(inline math) = %q, want %q", got, `$a < b & c$`)
	}
	if got := PlainHTML("$$\na < b & c\n$$"); got != "$$\na < b & c\n$$" {
		t.Errorf("PlainHTML(block math) = %q, want %q", got, "$$\na < b & c\n$$")
	}
}

func TestKaTeXAssetAndFrameInjection(t *testing.T) {
	name, data := KaTeXAsset()
	if !regexp.MustCompile(`^wb-katex-[0-9a-f]{12}\.js$`).MatchString(name) {
		t.Fatalf("KaTeXAsset name = %q, want wb-katex-<12hex>.js", name)
	}
	if len(data) < 100_000 {
		t.Fatalf("KaTeXAsset bytes = %d, expected vendored katex.min.js", len(data))
	}
	name2, data2 := KaTeXAsset()
	if name != name2 || len(data) != len(data2) {
		t.Fatalf("KaTeXAsset not deterministic: %q/%d vs %q/%d", name, len(data), name2, len(data2))
	}

	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}

	// Panel frame without math injects NO KaTeX script or WsMath init.
	pNoMath := &pageData{}
	noMathFrame := xhtml.UnescapeString(string(pNoMath.panelHTML("plan", EntryView{Entry: Entry{ID: "e1", Text: "Cost is $5 and $10."}}, a)))
	wantNone(t, noMathFrame, name, "WsMath")
	if pNoMath.hasMath {
		t.Errorf("panel without math set pageData.hasMath=true")
	}

	// Panel frame with math injects KaTeX script and math-init.js, scoped to the frame.
	pMath := &pageData{}
	mathFrame := xhtml.UnescapeString(string(pMath.panelHTML("plan", EntryView{Entry: Entry{ID: "e2", Text: "Energy $E = mc^2$."}}, a)))
	wantAll(t, mathFrame, `<script src="`+name+`"></script>`, "window.WsMath")
	if pMath.hasMath {
		t.Errorf("frame-only math leaked into pageData.hasMath")
	}

	// RenderRegionsWithTopics: frame-only math stays false on Regions.Math,
	// while board item math sets Regions.Math and TopicUnit.Math true.
	frameOnlyView := View{
		Topics: []TopicView{{
			Name: "t1",
			Doc:  "Doc math $a + b$.",
		}},
	}
	regions, units, err := RenderRegionsWithTopics(frameOnlyView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if regions.Math {
		t.Errorf("frame-only topic doc math should not set Regions.Math")
	}
	if len(units.Topics) != 1 || units.Topics[0].Math {
		t.Errorf("frame-only topic doc math should not set TopicUnit.Math: %+v", units.Topics)
	}
	if !strings.Contains(xhtml.UnescapeString(string(regions.Board)), name) {
		t.Errorf("topic doc frame missing KaTeX script %s", name)
	}

	boardMathState := &State{
		Seq: 1,
		Items: []Item{{
			ID:        1,
			Topic:     "t2",
			Title:     "Use $O(n \\log n)$ sort?",
			Status:    StatusOpen,
			Class:     ClassPolicy,
			Rationale: "Complexity $$T(n) = 2T(n/2) + n$$",
			Changed:   1,
		}},
	}
	boardMathView := BuildView(boardMathState, ViewInput{Layout: LayoutFull})
	regions2, units2, err := RenderRegionsWithTopics(boardMathView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !regions2.Math {
		t.Errorf("board item math should set Regions.Math=true")
	}
	if len(units2.Topics) != 1 || !units2.Topics[0].Math {
		t.Errorf("board item math should set TopicUnit.Math=true")
	}
}
