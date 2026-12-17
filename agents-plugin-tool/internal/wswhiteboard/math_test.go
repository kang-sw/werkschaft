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
				name:  "valid arithmetic",
				input: `$1 + 2 = 3$`,
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">1 + 2 = 3</span>`,
			},
			{
				name:  "spaced inequality",
				input: `$0 < x < 1$`,
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">0 &lt; x &lt; 1</span>`,
			},
			{
				name:  "numeric math factor",
				input: `$2x + 1$`,
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">2x + 1</span>`,
			},
			{
				name:  "sum with scripts",
				input: `$\sum_{i=1}^n x_i$`,
				want:  `<span class="ws-math ws-math-inline" data-ws-math="inline">\sum_{i=1}^n x_i</span>`,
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
			"$1.26",
			"$0.045",
			"$1,000",
			"$1.26 each and $2.00",
			"$5 per item and $10",
			"$5/month and $10",
			"$5원 and $10",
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

	t.Run("currency prose before valid math yields only math", func(t *testing.T) {
		p := &pageData{}
		got := string(p.Block("$1.26 each:$x$"))
		want := `$1.26 each:<span class="ws-math ws-math-inline" data-ws-math="inline">x</span>`
		if got != want {
			t.Errorf("Block($1.26 each:$x$) = %q, want %q", got, want)
		}
		if !p.hasMath {
			t.Error("Block($1.26 each:$x$): expected hasMath=true")
		}
	})

	t.Run("single-line inline math rejects newlines and tags", func(t *testing.T) {
		for _, input := range []string{
			"$a +\nb$",
			"$a\r\nb$",
			"$a <b>x</b>$",
			"$a </v:em>$",
			"$a <v:em>x$",
			`$a <ws:wref q="1"/>$`,
			`$a "$`,
			`{"$schema":"a","b":"$c"}`,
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
		// Valid inline math after a rejected candidate still renders.
		p := &pageData{}
		got := string(p.Block(`$a <v:em>x$ and $y^2$`))
		if !strings.Contains(got, `<span class="ws-math ws-math-inline" data-ws-math="inline">y^2</span>`) || !p.hasMath {
			t.Errorf("Block() = %q, want trailing y^2 math", got)
		}
	})

	t.Run("multiline inline math stays literal", func(t *testing.T) {
		p := &pageData{}
		got := string(p.Block("$a +\nb$"))
		if strings.Contains(got, "ws-math") || p.hasMath {
			t.Errorf("Block(multiline inline) = %q (hasMath=%t), want literal", got, p.hasMath)
		}
		if !strings.Contains(got, "$a +") || !strings.Contains(got, "b$") {
			t.Errorf("Block(multiline inline) = %q, lost literal dollars", got)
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

func TestMathInlineScannerBoundaries(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  int
	}{
		{"valid arithmetic", "$1 + 2 = 3$", len("$1 + 2 = 3$")},
		{"spaced inequality", "$0 < x < 1$", len("$0 < x < 1$")},
		{"numeric factor", "$2x$", len("$2x$")},
		{"numeric standalone", "$1$", len("$1$")},
		{"numeric decimal expression", "$1.5 + 2.5$", len("$1.5 + 2.5$")},
		{"numeric ratio", "$1:2$", len("$1:2$")},
		{"numeric product", "$2 xy + 3$", len("$2 xy + 3$")},
		{"numeric slash", "$1/xy$", len("$1/xy$")},
		{"numeric set membership", `$1 \in (0,2]$`, len(`$1 \in (0,2]$`)},
		{"escaped opener", `\$x$`, 0},
		{"escaped inner dollar", `$a + \$5$`, len(`$a + \$5$`)},
		{"even backslashes before closer", `$a \\$`, len(`$a \\$`)},
		{"escaped inner then closer", `$a \$$`, len(`$a \$$`)},
		{"newline", "$a +\nb$", 0},
		{"carriage return", "$a\rb$", 0},
		{"escaped newline", "$a \\\nb$", 0},
		{"tag boundary opener", "$<v:em>x$", 0},
		{"tag boundary closer", "$a </v:em>$", 0},
		{"html tag boundary", "$a <b>x</b>$", 0},
		{"reference tag boundary", `$a <ws:wref q="1"/>$`, 0},
		{"escaped tag boundary", `$a \<b$`, 0},
		{"escaped non-tag less than", `$a \< b$`, len(`$a \< b$`)},
		{"json quote closer", `$a "$`, 0},
		{"json quote closer inside object", `{"$schema":"a","b":"$c"}`, 0},
		{"currency decimal", "$1.26", 0},
		{"currency three decimals", "$0.045", 0},
		{"currency thousands", "$1,000", 0},
		{"currency prose", "$1.26 each and $2.00", 0},
		{"currency per unit", "$5/month and $10", 0},
		{"currency punctuation", "($5) and ($10)", 0},
		{"currency cjk prose", "$5원 and $10", 0},
		{"currency against later math", "$1.26 < $2.00", 0},
		{"currency prose before valid closer", "$1.26 each:$x$", 0},
		{"currency parenthesized prose before math", "$1.26 ($x$ per token)", 0},
		{"currency comma before math", "$1.26,$x$", 0},
		{"reference mask marker", "$WSWREFTOKEN0END$", 0},
		{"action mask marker", "$WSWACTTOKEN0END$", 0},
		{"view mask marker", "$WSVMASK0END$", 0},
		{"extended view mask marker", "$WSVMASKXX12END$", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inlineMathSpan(tc.input); got != tc.want {
				t.Errorf("inlineMathSpan(%q) = %d, want %d", tc.input, got, tc.want)
			}
			if got := inlineMathSpan([]byte(tc.input)); got != tc.want {
				t.Errorf("inlineMathSpan([]byte(%q)) = %d, want %d", tc.input, got, tc.want)
			}
			const prefix = "zz"
			source := prefix + tc.input
			wantScan := 0
			if tc.want > 0 {
				wantScan = len(prefix) + tc.want
			}
			if got := scanInlineMath(source, len(prefix), len(source)); got != wantScan {
				t.Errorf("scanInlineMath(%q, %d) = %d, want %d", source, len(prefix), got, wantScan)
			}
			if got := scanInlineMath(tc.input, 0, len(tc.input)); got != tc.want {
				t.Errorf("scanInlineMath(%q, 0) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
	if got := scanInlineMath(`\$x$`, 1, len(`\$x$`)); got != 0 {
		t.Errorf("scanInlineMath(%q, 1) = %d, want 0", `\$x$`, got)
	}
}

func TestMathNumericAndCurrencyRenderTextBoundaries(t *testing.T) {
	formulas := []struct{ name, input, want string }{
		{"numeric ratio", `$1:2$`, `1:2`},
		{"numeric product", `$2 xy + 3$`, `2 xy + 3`},
		{"numeric slash", `$1/xy$`, `1/xy`},
		{"spaced inequality", `$0 < x < 1$`, `0 &lt; x &lt; 1`},
		{"arithmetic", `$1 + 2 = 3$`, `1 + 2 = 3`},
		{"set membership", `$1 \in (0,2]$`, `1 \in (0,2]`},
	}
	currency := []struct{ name, input, literal string }{
		{"parenthesized prose", "$1.26 ($x$ per token)", "$1.26 ("},
		{"comma before formula", "$1.26,$x$", "$1.26,"},
	}
	render := func(t *testing.T, target, input string) string {
		t.Helper()
		switch target {
		case "plain":
			return string(RenderText(input, TextTargets{HTML: true}))
		case "article":
			source := `<ws:view><v:article><v:beat num="01" title="Cost">` + input + `</v:beat></v:article></ws:view>`
			frames := replyViewFrames(t, string(RenderText(source, TextTargets{HTML: true, ViewKey: "reply:math-boundary:0"})))
			if len(frames) != 1 {
				t.Fatalf("frames=%d", len(frames))
			}
			return capturedView(t, frames[0]["data-srcdoc"])
		}
		t.Fatalf("unknown target %q", target)
		return ""
	}
	for _, target := range []string{"plain", "article"} {
		t.Run(target, func(t *testing.T) {
			for _, tc := range formulas {
				t.Run(tc.name, func(t *testing.T) {
					got := render(t, target, tc.input)
					want := `<span class="ws-math ws-math-inline" data-ws-math="inline">` + tc.want + `</span>`
					if !strings.Contains(got, want) {
						t.Errorf("RenderText(%q) = %q, want math %q", tc.input, got, want)
					}
				})
			}
			for _, tc := range currency {
				t.Run(tc.name, func(t *testing.T) {
					got := render(t, target, tc.input)
					if !strings.Contains(got, tc.literal) {
						t.Errorf("RenderText(%q) = %q, want preserved price %q", tc.input, got, tc.literal)
					}
					if n := strings.Count(got, `data-ws-math="inline"`); n != 1 {
						t.Errorf("RenderText(%q) = %q, math spans = %d, want 1", tc.input, got, n)
					}
					if !strings.Contains(got, `data-ws-math="inline">x</span>`) {
						t.Errorf("RenderText(%q) = %q, want x math", tc.input, got)
					}
					if strings.Contains(got, `data-ws-math="inline">1.26`) {
						t.Errorf("RenderText(%q) = %q, price became math", tc.input, got)
					}
				})
			}
		})
	}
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
	if strings.Contains(inlineOut, "ws-math") {
		t.Errorf("inline dollar-wrapped wref unexpectedly parsed as math: %s", inlineOut)
	}
	if strings.Count(inlineOut, `class="wbref"`) != 2 {
		t.Errorf("expected 2 chips with inline wref exposed, got: %s", inlineOut)
	}
	wantAll(t, inlineOut, `$<a class="wbref"`, `</a>$ and <a class="wbref"`)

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

	// Inline math terminates at the HTML tag boundary; script content never runs.
	inlineXSS := string(RenderText(`$<script>alert(1)</script>$`, TextTargets{HTML: true}))
	wantNone(t, inlineXSS, "<script>", "alert(1)", `data-ws-math="inline"`)
	if got := string((&pageData{}).Block(`$<script>alert(1)</script>$`)); strings.Contains(got, "ws-math") {
		t.Errorf("Block(inline script) unexpectedly parsed math: %q", got)
	}

	// Display math still escapes script payloads, never executes them.
	blockXSS := string(RenderText(`$$<script>alert(1)</script>$$`, TextTargets{HTML: true}))
	wantNone(t, blockXSS, "<script>")
	wantAll(t, blockXSS, `data-ws-math="block"`, `&lt;script&gt;alert(1)&lt;/script&gt;`)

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
