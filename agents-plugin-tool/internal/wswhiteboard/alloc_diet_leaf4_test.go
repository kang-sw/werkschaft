package wswhiteboard

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

func legacyInlinePipeline(p *pageData, noLinks bool) goldmark.Markdown {
	inlineOptions := []parser.Option{
		parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
		parser.WithInlineParsers(inlineParsers(false, !p.noInlineTags, true)...),
	}
	if !p.noInlineTags {
		inlineOptions = append(inlineOptions, parser.WithASTTransformers(util.Prioritized(inlineTagTransformer{}, 100)))
	}
	return goldmark.New(
		goldmark.WithParser(parser.NewParser(inlineOptions...)),
		goldmark.WithRendererOptions(
			renderer.WithNodeRenderers(util.Prioritized(&mdRenderer{page: p, inline: true, noLinks: noLinks}, 100)),
		),
	)
}

func legacyInlineTextPipeline(p *pageData) goldmark.Markdown {
	return goldmark.New(
		goldmark.WithParser(parser.NewParser(
			parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), 100)),
			parser.WithInlineParsers(inlineParsers(false, false, false)...),
		)),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(&mdRenderer{page: p, inline: true}, 100))),
	)
}

func legacyBlockPipeline(p *pageData, opts blockMarkdownOpts) goldmark.Markdown {
	options := []renderer.Option{
		html.WithHardWraps(),
		renderer.WithNodeRenderers(util.Prioritized(&mdRenderer{page: p, keepSingleP: opts.keepSingleP}, 100)),
	}
	if opts.rawHTML {
		options = append(options, html.WithUnsafe(), renderer.WithNodeRenderers(util.Prioritized(&rawHTMLRenderer{page: p}, 100)))
	}
	if opts.panel {
		options = append(options, renderer.WithNodeRenderers(util.Prioritized(&wsViewRenderer{page: p}, 50)))
	}
	return goldmark.New(
		goldmark.WithParser(blockParserFor(p.noInlineTags, opts)),
		goldmark.WithExtensions(blockMarkdownExtensionsWithFootnote(extension.NewFootnote(extension.WithFootnoteIDPrefixFunction(func(ast.Node) []byte {
			return []byte(p.footnotePrefix)
		})))...),
		goldmark.WithRendererOptions(options...),
	)
}

func TestAllocDietLeaf4SharedParserSingletonWiring(t *testing.T) {
	if got := sharedBlockParser(false, blockMarkdownOpts{rawHTML: true, panel: true, noIndentedCode: true}); got != panelDiffParser {
		t.Fatal("sharedBlockParser(false, rawHTML/panel) did not return panelDiffParser")
	}
	if got := sharedBlockParser(true, blockMarkdownOpts{rawHTML: true, panel: true, noIndentedCode: true}); got != panelDiffParser {
		t.Fatal("sharedBlockParser(true, rawHTML/panel) did not return panelDiffParser")
	}
	if sharedBlockParser(false, blockMarkdownOpts{rawHTML: true, noIndentedCode: true}) != sharedBlockParser(true, blockMarkdownOpts{rawHTML: true, noIndentedCode: true}) {
		t.Fatal("rawHTML block parser should ignore noInlineTags")
	}
	if sharedBlockParser(false, blockMarkdownOpts{noIndentedCode: true}) == sharedBlockParser(true, blockMarkdownOpts{noIndentedCode: true}) {
		t.Fatal("non-rawHTML block parsers must differ by noInlineTags")
	}
}

func TestAllocDietLeaf4SharedParserParity(t *testing.T) {
	samples := []struct {
		name string
		src  string
	}{
		{
			name: "table_align",
			src:  "| Left | Center | Right | Plain |\n| :--- | :---: | ---: | --- |\n| a | b | c | d |\n",
		},
		{
			name: "strikethrough",
			src:  "~~strike~~ and ~single~ and ~~~triple~~~\n",
		},
		{
			name: "tasklist",
			src:  "- [ ] todo\n- [x] done\n- [X] upper\n",
		},
		{
			name: "footnotes",
			src:  "See note[^1] and again[^1] and second[^b].\n\n[^1]: First note\n[^b]: Second note\n",
		},
		{
			name: "inline_tags",
			src:  "<b>bold</b> <strong>strong</strong> <i>italic</i> <em>em</em> <code>x < y</code> <kbd>Cmd</kbd><br/>next\n",
		},
		{
			name: "raw_html",
			src:  "<div class=\"box\">raw <span>inner</span></div>\n\ninline <em data-x=\"1\">html</em>\n",
		},
		{
			name: "math",
			src:  "Inline $x+1$ and $$a^2+b^2$$\n\n$$\n\\frac{1}{2}\n$$\n",
		},
		{
			name: "ws_view_panel",
			src:  "<ws:view><v:card title=\"Status\"><p>body ~~old~~</p></v:card></ws:view>\n\nAfter [^1]\n\n[^1]: Footnote after view\n",
		},
		{
			name: "cjk_and_links",
			src:  "CJK **太字** 와 *기울임* ~~취소~~ [link](https://example.com) `path/to/file.go`\n",
		},
	}

	for _, noInlineTags := range []bool{false, true} {
		mode := fmt.Sprintf("noInlineTags=%t", noInlineTags)
		t.Run(mode, func(t *testing.T) {
			for _, tc := range samples {
				t.Run(tc.name, func(t *testing.T) {
					// Block
					pShared := &pageData{noInlineTags: noInlineTags}
					pLegacy := &pageData{noInlineTags: noInlineTags}
					if got, want := pShared.Block(tc.src), pLegacy.convert(legacyBlockPipeline(pLegacy, blockMarkdownOpts{noIndentedCode: true}), tc.src); got != want {
						t.Fatalf("Block mismatch:\ngot:  %q\nwant: %q", got, want)
					}

					// Inline
					pShared = &pageData{noInlineTags: noInlineTags}
					pLegacy = &pageData{noInlineTags: noInlineTags}
					if got, want := pShared.Inline(tc.src), pLegacy.convert(legacyInlinePipeline(pLegacy, false), tc.src); got != want {
						t.Fatalf("Inline mismatch:\ngot:  %q\nwant: %q", got, want)
					}

					// RecapInline
					pShared = &pageData{noInlineTags: noInlineTags}
					pLegacy = &pageData{noInlineTags: noInlineTags}
					if got, want := pShared.RecapInline(tc.src), pLegacy.convert(legacyInlinePipeline(pLegacy, true), tc.src); got != want {
						t.Fatalf("RecapInline mismatch:\ngot:  %q\nwant: %q", got, want)
					}

					// TextInline
					pShared = &pageData{noInlineTags: noInlineTags}
					pLegacy = &pageData{noInlineTags: noInlineTags}
					if got, want := pShared.TextInline(tc.src), pLegacy.convert(legacyInlineTextPipeline(pLegacy), tc.src); got != want {
						t.Fatalf("TextInline mismatch:\ngot:  %q\nwant: %q", got, want)
					}

					// rawMarkdown with distinct salts
					for _, salt := range []string{"", "item/1/optA", "item/2/optB"} {
						pShared = &pageData{noInlineTags: noInlineTags}
						pLegacy = &pageData{noInlineTags: noInlineTags}
						got := pShared.convertWith(pShared.rawMarkdown(), tc.src, salt, nil)
						want := pLegacy.convertWith(legacyBlockPipeline(pLegacy, blockMarkdownOpts{rawHTML: true, noIndentedCode: true}), tc.src, salt, nil)
						if got != want {
							t.Fatalf("rawMarkdown (salt=%q) mismatch:\ngot:  %q\nwant: %q", salt, got, want)
						}
					}

					// panelMarkdown
					pShared = &pageData{noInlineTags: noInlineTags}
					pLegacy = &pageData{noInlineTags: noInlineTags}
					gotPanel := pShared.convertWith(pShared.panelMarkdown(), tc.src, "entry/e1", nil)
					wantPanel := pLegacy.convertWith(legacyBlockPipeline(pLegacy, blockMarkdownOpts{rawHTML: true, panel: true, noIndentedCode: true}), tc.src, "entry/e1", nil)
					if gotPanel != wantPanel {
						t.Fatalf("panelMarkdown mismatch:\ngot:  %q\nwant: %q", gotPanel, wantPanel)
					}

					// viewArticleMarkdown
					pShared = &pageData{noInlineTags: noInlineTags}
					pLegacy = &pageData{noInlineTags: noInlineTags}
					gotArt := pShared.convertWith(pShared.viewArticleMarkdown(), tc.src, "art/1", nil)
					wantArt := pLegacy.convertWith(legacyBlockPipeline(pLegacy, blockMarkdownOpts{rawHTML: true, noIndentedCode: true, keepSingleP: true}), tc.src, "art/1", nil)
					if gotArt != wantArt {
						t.Fatalf("viewArticleMarkdown mismatch:\ngot:  %q\nwant: %q", gotArt, wantArt)
					}

					// viewArticleInlineMarkdown
					pShared = &pageData{noInlineTags: noInlineTags}
					pLegacy = &pageData{noInlineTags: noInlineTags}
					gotArtIn := pShared.convertWith(pShared.viewArticleInlineMarkdown(), tc.src, "art/2", nil)
					wantArtIn := pLegacy.convertWith(legacyBlockPipeline(pLegacy, blockMarkdownOpts{rawHTML: true, noIndentedCode: true}), tc.src, "art/2", nil)
					if gotArtIn != wantArtIn {
						t.Fatalf("viewArticleInlineMarkdown mismatch:\ngot:  %q\nwant: %q", gotArtIn, wantArtIn)
					}
				})
			}
		})
	}

	// renderPanel with diff parity
	oldPanel := "# Plan\n\n- [ ] step one\n\n~~old~~ text[^1]\n\n[^1]: Old note\n"
	curPanel := "# Plan\n\n- [x] step one\n\nnew text[^1]\n\n| K | V |\n| - | - |\n| a | 1 |\n\n[^1]: New note\n"
	diff := diffPanel(oldPanel, curPanel)
	pShared := &pageData{}
	pLegacy := &pageData{}
	gotDiff := pShared.renderPanel(EntryView{Entry: Entry{ID: "e9", Text: curPanel}, Diff: diff})
	pLegacy.md = &markdown{panel: legacyBlockPipeline(pLegacy, blockMarkdownOpts{rawHTML: true, panel: true, noIndentedCode: true}), raw: legacyBlockPipeline(pLegacy, blockMarkdownOpts{rawHTML: true, noIndentedCode: true})}
	wantDiff := pLegacy.renderPanel(EntryView{Entry: Entry{ID: "e9", Text: curPanel}, Diff: diff})
	if gotDiff != wantDiff {
		t.Fatalf("renderPanel diff mismatch:\ngot:  %q\nwant: %q", gotDiff, wantDiff)
	}
}

func TestAllocDietLeaf4ConcurrentRenderRace(t *testing.T) {
	const workers = 12
	const iters = 8
	oldPanel := "Intro\n\n- [ ] item\n\nRef[^1]\n\n[^1]: Prior note\n"
	curPanel := "Intro updated\n\n- [x] item\n\n~~gone~~ | A | B |\n| - | - |\n| 1 | 2 |\n\nRef[^1]\n\n[^1]: Current note\n"
	diff := diffPanel(oldPanel, curPanel)

	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				salt := fmt.Sprintf("page-%d-iter-%d", w, i)
				body := fmt.Sprintf("Worker %d text ~~old~~ with note[^n].\n\n| H1 | H2 |\n| :--- | ---: |\n| %d | %d |\n\n- [x] done\n\n[^n]: Note %s\n", w, w, i, salt)
				wantPrefix := footnoteIDPrefix(salt, body)
				p := &pageData{noInlineTags: w%2 == 1}
				got := string(p.convertWith(p.markdown().block, body, salt, nil))
				if !strings.Contains(got, `id="`+wantPrefix+`fnref:1"`) || !strings.Contains(got, `id="`+wantPrefix+`fn:1"`) {
					errs <- fmt.Sprintf("worker %d iter %d missing expected footnote prefix %q in %s", w, i, wantPrefix, got)
					return
				}
				panelPage := &pageData{}
				panelOut := string(panelPage.renderPanel(EntryView{Entry: Entry{ID: salt, Text: curPanel}, Diff: diff}))
				if !strings.Contains(panelOut, "wbpdg-data:") {
					errs <- fmt.Sprintf("worker %d iter %d missing panel diff metadata", w, i)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}

func TestAllocDietLeaf4CanFastRestoreHTMLAndEquivalence(t *testing.T) {
	refSource := `See <ws:wref q="1"/> here`
	refLookup := ReferenceLookup{
		"q:1": {Kind: "q", ID: "1", Label: "Q-1", Anchor: "item-1", Topic: "topic-1", Resolved: true},
	}
	refs := PrepareReferenceText(refSource, refLookup)
	refMarker := refs.marker(0)
	if len(refs.refs) != 1 || refs.prefix == "" {
		t.Fatalf("unexpected refs: %+v", refs)
	}

	actSource := `Click <ws:act name="demo.item.focus" label="Focus"/> now`
	acts := PrepareActionText(actSource)
	actMarker := acts.marker(0)
	if len(acts.acts) != 1 || acts.prefix == "" {
		t.Fatalf("unexpected acts: %+v", acts)
	}

	cases := []struct {
		name      string
		fragment  string
		wantFast  bool
		initBlock int
	}{
		{name: "plain_text", fragment: "before MARKER after", wantFast: true},
		{name: "simple_markdown", fragment: "<p>text <strong>MARKER</strong> <code>x</code><br/>end</p>", wantFast: true},
		{name: "whitespace_and_self_close", fragment: "<p >MARKER<br / ></p\n>", wantFast: true},
		{name: "anchor", fragment: "<a href=\"#x\">MARKER</a>", wantFast: false},
		{name: "bare_anchor", fragment: "<a>MARKER</a>", wantFast: false},
		{name: "uppercase_anchor", fragment: "<A>MARKER</A>", wantFast: false},
		{name: "button", fragment: "<button>MARKER</button>", wantFast: false},
		{name: "uppercase_button", fragment: "<BUTTON>MARKER</BUTTON>", wantFast: false},
		{name: "role_button_quoted", fragment: `<span role="button">MARKER</span>`, wantFast: false},
		{name: "role_button_unquoted", fragment: `<span role=button>MARKER</span>`, wantFast: false},
		{name: "math_inline_attr", fragment: `<span data-ws-math="inline">MARKER</span>`, wantFast: false},
		{name: "math_block_attr", fragment: `<div data-ws-math="block">MARKER</div>`, wantFast: false},
		{name: "init_blocked", fragment: "<p>MARKER</p>", wantFast: true, initBlock: 1},
		{name: "attr_marker", fragment: `<span title="MARKER">MARKER</span>`, wantFast: false},
		{name: "comment_marker", fragment: "<!-- MARKER --><p>MARKER</p>", wantFast: false},
		{name: "quoted_gt_in_attr", fragment: `<span title="a>b">MARKER</span>`, wantFast: false},
		{name: "unclosed_lt", fragment: "MARKER <p", wantFast: false},
		{name: "bare_lt", fragment: "1 < 2 and MARKER", wantFast: false},
		{name: "empty_tag", fragment: "<>MARKER", wantFast: false},
		{name: "end_tag_slash", fragment: "<p>MARKER</p/>", wantFast: false},
		{name: "processing_instruction", fragment: "<?pi?>MARKER", wantFast: false},
		{name: "doctype", fragment: "<!DOCTYPE html>MARKER", wantFast: false},
		{name: "script", fragment: "<script>MARKER</script>", wantFast: false},
		{name: "uppercase_script", fragment: "<SCRIPT>MARKER</SCRIPT>", wantFast: false},
		{name: "style", fragment: "<style>MARKER</style>", wantFast: false},
		{name: "textarea", fragment: "<textarea>MARKER</textarea>", wantFast: false},
		{name: "title", fragment: "<title>MARKER</title>", wantFast: false},
		{name: "xmp", fragment: "<xmp>MARKER</xmp>", wantFast: false},
		{name: "iframe", fragment: "<iframe>MARKER</iframe>", wantFast: false},
		{name: "noembed", fragment: "<noembed>MARKER</noembed>", wantFast: false},
		{name: "noframes", fragment: "<noframes>MARKER</noframes>", wantFast: false},
		{name: "plaintext", fragment: "<plaintext>MARKER", wantFast: false},
		{name: "noscript", fragment: "<noscript>MARKER</noscript>", wantFast: false},
		{name: "svg", fragment: "<svg>MARKER</svg>", wantFast: false},
		{name: "math_tag", fragment: "<math>MARKER</math>", wantFast: false},
	}

	renderRef := func(ref Reference, inLink bool) string { return referenceHTML(ref, inLink, nil, "") }
	renderAct := func(tok ActionToken, blocked bool) string { return actionHTML(tok, blocked, nil, "", "") }

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var init *inlineRestoreContext
			if tc.initBlock > 0 {
				init = &inlineRestoreContext{blocked: tc.initBlock}
			}

			refFrag := strings.ReplaceAll(tc.fragment, "MARKER", refMarker)
			if got := canFastRestoreHTML(refFrag, refs.prefix); got != tc.wantFast {
				t.Fatalf("canFastRestoreHTML(ref %q) = %t, want %t", refFrag, got, tc.wantFast)
			}
			gotRef := refs.restoreHTMLWith(refFrag, init, renderRef)
			wantRef := refs.restoreHTMLTokenizer(refFrag, init, renderRef)
			if gotRef != wantRef {
				t.Fatalf("wref fast/tokenizer mismatch:\nfast: %q\ntok:  %q", gotRef, wantRef)
			}

			actFrag := strings.ReplaceAll(tc.fragment, "MARKER", actMarker)
			if got := canFastRestoreHTML(actFrag, acts.prefix); got != tc.wantFast {
				t.Fatalf("canFastRestoreHTML(act %q) = %t, want %t", actFrag, got, tc.wantFast)
			}
			gotAct := acts.restoreHTMLWith(actFrag, init, renderAct)
			wantAct := acts.restoreHTMLTokenizer(actFrag, init, renderAct)
			if gotAct != wantAct {
				t.Fatalf("wact fast/tokenizer mismatch:\nfast: %q\ntok:  %q", gotAct, wantAct)
			}
		})
	}

	// Marker inside tag name itself must fail closed.
	if canFastRestoreHTML("<"+refs.prefix+"0END>text</"+refs.prefix+"0END>", refs.prefix) {
		t.Fatal("expected marker inside tag name to fail closed")
	}
	if canFastRestoreHTML("<"+acts.prefix+"0END>text</"+acts.prefix+"0END>", acts.prefix) {
		t.Fatal("expected action marker inside tag name to fail closed")
	}
}

func BenchmarkNewMarkdownBlockRender(b *testing.B) {
	const src = "Summary with ~~removed~~ text and note[^1].\n\n| Col A | Col B |\n| :--- | ---: |\n| foo | 42 |\n\n- [x] ready\n- [ ] pending\n\n[^1]: Footnote detail.\n"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p := &pageData{}
		if out := p.Block(src); len(out) == 0 {
			b.Fatal("empty render")
		}
	}
}

func BenchmarkWrefRestoreHTMLFastPath(b *testing.B) {
	refs := PrepareReferenceText(`Compare <ws:wref q="1"/> and <ws:wref q="2"/>.`, ReferenceLookup{
		"q:1": {Kind: "q", ID: "1", Label: "Q-1", Anchor: "item-1", Topic: "topic-1", Resolved: true},
		"q:2": {Kind: "q", ID: "2", Label: "Q-2", Anchor: "item-2", Topic: "topic-1", Resolved: true},
	})
	fragment := "<p>Compare " + refs.marker(0) + " and <strong>" + refs.marker(1) + "</strong>.</p>"
	render := func(ref Reference, inLink bool) string { return referenceHTML(ref, inLink, nil, "") }
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if out := refs.restoreHTMLWith(fragment, nil, render); len(out) == 0 {
			b.Fatal("empty restore")
		}
	}
}
