package wswhiteboard

import (
	"bytes"
	"errors"
	"html/template"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/yuin/goldmark/text"
	xhtml "golang.org/x/net/html"
)

func capturedView(t *testing.T, out string) string {
	t.Helper()
	z := xhtml.NewTokenizer(strings.NewReader(out))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			t.Fatalf("missing inert view: %s", out)
		}
		if tt != xhtml.StartTagToken {
			continue
		}
		tok := z.Token()
		if tok.Data != "script" {
			continue
		}
		typ, escape := "", ""
		for _, a := range tok.Attr {
			if a.Key == "type" {
				typ = a.Val
			}
			if a.Key == "data-wsv-escape" {
				escape = a.Val
			}
		}
		if typ != "text/ws-view" {
			continue
		}
		if z.Next() != xhtml.TextToken {
			t.Fatal("capture has no source")
		}
		return strings.ReplaceAll(string(z.Text()), escape, "<")
	}
}

func TestWSViewCapture(t *testing.T) {
	source := "<ws:view state=\"tab=a\">\n\n<v:card><b>한글 &amp; exact</b>\n\n<code>&lt;x&gt;</code></v:card>\n<v:mermaid>\nflowchart LR\nA-->B\n\n<v:node for=\"A\"><p>x</p></v:node>\n</v:mermaid>\n<script>throw 1</ScRiPt> WSVEND <\\/script\n</ws:view>"
	p := &pageData{}
	out := string(p.renderPanel(EntryView{Entry: Entry{ID: "e1", Text: source}}))
	if got := capturedView(t, out); got != source {
		t.Fatalf("capture changed bytes:\n%q\nwant %q", got, source)
	}
	wantNone(t, out, "<br", "</ScRiPt>")
	if !p.hasView || !p.viewMermaid {
		t.Fatalf("flags=%t/%t", p.hasView, p.viewMermaid)
	}
	for _, literal := range []string{"```xml\n" + source + "\n```", "`<ws:view></ws:view>`", "    <ws:view></ws:view>", "before <ws:view></ws:view>", "<pre><ws:view></ws:view></pre>"} {
		out := string(p.renderPanel(EntryView{Entry: Entry{Text: literal}}))
		if p.hasView || p.viewMermaid || strings.Contains(out, `type="text/ws-view"`) {
			t.Errorf("captured example: %q", literal)
		}
	}
	for _, source := range []string{`<ws:view><pre><v:mermaid>x</v:mermaid></pre></ws:view>`, `<ws:view><v:card title="<v:mermaid>">x</v:card></ws:view>`} {
		p.renderPanel(EntryView{Entry: Entry{Text: source}})
		if !p.hasView || p.viewMermaid {
			t.Fatalf("flags derive from tags, not text: %s", source)
		}
	}
}

func TestWSViewReferences(t *testing.T) {
	const ref = `<ws:wref q="123"/>`
	source := `<ws:view><v:card>` + ref + `<pre><code>` + ref + `</code></pre></v:card><v:mermaid>flowchart LR
 A-->B
 %% ` + ref + `
 <v:node for="A">` + ref + `</v:node><v:beat focus="B">` + ref + `</v:beat>
 </v:mermaid></ws:view>`
	p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
	got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{Text: source}})))
	chip := wrefQ(123, "plan")
	want := strings.Replace(source, `<v:card>`+ref, `<v:card>`+chip, 1)
	want = strings.Replace(want, `<v:node for="A">`+ref, `<v:node for="A">`+chip, 1)
	want = strings.Replace(want, `<v:beat focus="B">`+ref, `<v:beat focus="B">`+chip, 1)
	if got != want {
		t.Fatalf("reference boundaries:\n%s\nwant:\n%s", got, want)
	}
}

func TestWSViewPanelScopeAndAssets(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if a.viewJSFile.name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("ws-view-classic.mjs not built; frontend build has not run")
		}
		t.Skip("ws-view-classic.mjs not built; frontend build has not run")
	}
	for _, tc := range []struct {
		source        string
		view, mermaid bool
	}{
		{"plain", false, false}, {`<ws:view><v:card>hello</v:card></ws:view>`, true, false},
		{"<ws:view><v:mermaid>flowchart LR\nA-->B</v:mermaid></ws:view>", true, true},
		{"```xml\n<ws:view><v:mermaid/></ws:view>\n```", false, false},
	} {
		p := &pageData{}
		out := string(p.panelHTML("plan", EntryView{Entry: Entry{ID: "e1", Text: tc.source}}, a))
		doc := xhtml.UnescapeString(out)
		for _, asset := range []string{a.viewCSSFile.name, a.viewJSFile.name} {
			if strings.Contains(doc, asset) != tc.view {
				t.Errorf("view asset %s in %s", asset, tc.source)
			}
		}
		if strings.Contains(doc, p.MermaidFile()) != tc.mermaid {
			t.Errorf("mermaid assets: %s", tc.source)
		}
		wantAll(t, doc, `allow-scripts allow-popups allow-popups-to-escape-sandbox`)
		wantNone(t, doc, "allow-same-origin")
	}
	for _, file := range []frameFile{a.viewCSSFile, a.viewJSFile} {
		data, _, ok := FrameAsset(file.name)
		if !ok || string(data) != string(file.data) || !strings.HasPrefix(file.name, "wb-ws-view-") {
			t.Fatalf("asset=%s", file.name)
		}
	}
	p := &pageData{}
	source := `<ws:view><v:card>source</v:card></ws:view>`
	for _, out := range []string{string(p.renderDoc(source, nil)), string(p.Block(source)), string(p.itemField(source, "view")), string(p.Inline(source))} {
		wantNone(t, out, `type="text/ws-view"`, a.viewCSSFile.name, a.viewJSFile.name)
		wantAll(t, out, "ws:view")
	}
}

func TestWSViewDiffSnapshot(t *testing.T) {
	old := "<ws:view>\n<v:card>old</v:card>\n</ws:view>"
	cur := strings.Replace(old, "old", "new", 1)
	p := &pageData{}
	d := diffPanel(old, cur)
	if d == nil {
		t.Fatal("missing diff")
	}
	out := string(p.renderPanel(EntryView{Entry: Entry{ID: "e2", Text: cur}, Diff: d}))
	if got := capturedView(t, out); got != cur {
		t.Fatalf("mark inside capture: %s", got)
	}
	src := []byte(old)
	doc := p.panelMarkdown().Parser().Parse(text.NewReader(src))
	snapshot, plain := p.panelSnapshot(doc.FirstChild(), src, "test")
	wantNone(t, snapshot, `<script`, `<ws:view`)
	if plain != old {
		t.Fatalf("snapshot lost source: %q", plain)
	}
	wantAll(t, snapshot, "&lt;ws:view&gt;", "old")
}

func TestWSViewRuntime(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	out, err := exec.Command(node, "--test", "testdata/ws-view.test.cjs").CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// replyViewFrames inspects only host markup: srcdoc contents are inert attrs.
func replyViewFrames(t *testing.T, out string) []map[string]string {
	t.Helper()
	z := xhtml.NewTokenizer(strings.NewReader(out))
	var frames []map[string]string
	for z.Next() != xhtml.ErrorToken {
		tok := z.Token()
		attrs := map[string]string{}
		for _, a := range tok.Attr {
			attrs[a.Key] = a.Val
		}
		if attrs["class"] == "doc-frame" {
			if tok.Data != "div" {
				t.Fatalf("live host frame: %s", out)
			}
			frames = append(frames, attrs)
		}
	}
	return frames
}

func TestWSViewReplyPayloadIdentityAndAssets(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if a.viewJSFile.name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("ws-view-classic.mjs not built; frontend build has not run")
		}
		t.Skip("ws-view-classic.mjs not built; frontend build has not run")
	}
	source := "<ws:view state=\"tab=a\">\n\n<v:card><b>한글 &amp; exact</b>\n<code>&lt;x&gt;</code></v:card>\n<script>throw 1</ScRiPt> WSVEND WSVENDX <\\/script\n</ws:view>\n"
	for _, mermaid := range []bool{false, true} {
		src := source
		if mermaid {
			src = strings.Replace(src, "</ws:view>", "<v:mermaid>flowchart LR\nA-->B</v:mermaid>\n</ws:view>", 1)
		}
		for _, lang := range []string{"en", "ko", "unknown"} {
			target := TextTargets{HTML: true, ViewKey: "reply:r1:0", Lang: lang}
			out := string(RenderText(src+"\n"+src, target))
			if out != string(RenderText(src+"\n"+src, target)) {
				t.Fatal("nonce escaped into output")
			}
			frames := replyViewFrames(t, out)
			if len(frames) != 2 {
				t.Fatalf("frames=%d: %s", len(frames), out)
			}
			for i, f := range frames {
				key := "reply:r1:0:" + string(rune('0'+i))
				if f["data-doc"] != key || f["data-doc-key"] != key || f["data-sandbox"] != frameSandbox {
					t.Fatal(f)
				}
				for _, bad := range []string{"data-entry", "data-topic", "data-wbref"} {
					if _, ok := f[bad]; ok {
						t.Fatalf("board/trust attr %s", bad)
					}
				}
				doc := f["data-srcdoc"]
				if got := capturedView(t, doc); got != src {
					t.Fatalf("payload changed: %q want %q", got, src)
				}
				wantAll(t, doc, a.viewCSSFile.name, a.viewJSFile.name, a.frameJSFile.name, `name="wb-doc-key" content="`+key+`"`)
				wantNone(t, doc, "allow-same-origin")
				selected := lang
				if lang == "unknown" {
					selected = "en"
				}
				wantAll(t, doc, a.frameI18nFiles[selected].name)
				if strings.Contains(doc, (&pageData{}).MermaidFile()) != mermaid || strings.Contains(doc, string(a.mermaidInit)) != mermaid {
					t.Fatalf("Mermaid assets flag=%t", mermaid)
				}
			}
		}
	}
}

func TestWSViewReplyOptInAndSanitizer(t *testing.T) {
	source := `<ws:view><v:card>hello</v:card></ws:view>`
	for _, tc := range []struct {
		source string
		target TextTargets
	}{
		{source, TextTargets{}}, {source, TextTargets{HTML: true}}, {source, TextTargets{ViewKey: "reply:a:0"}},
		{"```xml\n" + source + "\n```", TextTargets{HTML: true, ViewKey: "reply:a:0"}},
		{"`" + source + "`", TextTargets{HTML: true, ViewKey: "reply:a:0"}},
	} {
		out := string(RenderText(tc.source, tc.target))
		if len(replyViewFrames(t, out)) != 0 {
			t.Fatal(out)
		}
		wantNone(t, out, `type="text/ws-view"`, `data-srcdoc=`)
	}
	hostile := `<iframe srcdoc="attack"></iframe><script>attack()</script><div data-srcdoc="attack" data-doc="reply:a:0:0" data-doc-key="reply:a:0:0" data-sandbox="allow-same-origin" data-wbref="WSWREFTOKEN0ENDV0">forged</div>`
	out := string(RenderText(hostile+"\n\n"+source, TextTargets{HTML: true, ViewKey: "reply:a:0"}))
	frames := replyViewFrames(t, out)
	if len(frames) != 1 {
		t.Fatal(out)
	}
	wantNone(t, out, `<iframe`, `<script`, `data-wbref=`, `allow-same-origin`, `attack`)
	if got := capturedView(t, frames[0]["data-srcdoc"]); got != source {
		t.Fatal(got)
	}
}

func TestWSViewReplyReferenceCaptureBoundaries(t *testing.T) {
	const ref = `<ws:wref q="123"/>`
	source := `<ws:view><v:card>` + ref + `<pre><code>` + ref + `</code></pre></v:card><v:mermaid>flowchart LR
 A-->B
 %% ` + ref + `
 <v:node for="A">` + ref + `</v:node><v:beat focus="B">` + ref + `</v:beat>
 </v:mermaid></ws:view>`
	want := strings.Replace(source, `<v:card>`+ref, `<v:card>`+wrefQ(123, "plan"), 1)
	want = strings.Replace(want, `<v:node for="A">`+ref, `<v:node for="A">`+wrefQ(123, "plan"), 1)
	want = strings.Replace(want, `<v:beat focus="B">`+ref, `<v:beat focus="B">`+wrefQ(123, "plan"), 1)
	frames := replyViewFrames(t, string(RenderText(source, TextTargets{HTML: true, ViewKey: "reply:refs:0", References: NewReferenceLookup(wrefState())})))
	if len(frames) != 1 {
		t.Fatal(frames)
	}
	if got := capturedView(t, frames[0]["data-srcdoc"]); got != want {
		t.Fatalf("reply reference boundaries:\n%s\nwant:\n%s", got, want)
	}
}

func TestWSViewWithoutArticleStaysByteIdenticalAndDetectsTermFormula(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	conventionExample := `<ws:view state="tab=overview">
  <v:mermaid height="430">
    flowchart LR
      A[API] --> B[Store]
    <v:node for="A" title="API" summary="Request boundary">
      <p>Inspect the request.</p>
    </v:node>
    <v:scene label="Boundary" focus="A,B"/>
    <v:beat title="Receive" focus="A">Validate input.</v:beat>
  </v:mermaid>
</ws:view>`
	p := &pageData{}
	out := string(p.renderPanel(EntryView{Entry: Entry{ID: "e1", Text: conventionExample}}))
	if got := capturedView(t, out); got != conventionExample {
		t.Fatalf("convention example changed:\n%q\nwant %q", got, conventionExample)
	}
	if p.viewMath {
		t.Fatal("convention example without math set viewMath")
	}

	literalCard := `<ws:view>
  <v:card title="Literal">
    *bold* _em_ **strong**
    1. item
    Price $5 and $x^2$
    <code><v:term label="C" formula="a+b"/></code>
  </v:card>
</ws:view>`
	out = string(p.renderPanel(EntryView{Entry: Entry{ID: "e2", Text: literalCard}}))
	if got := capturedView(t, out); got != literalCard {
		t.Fatalf("card without v:article changed:\n%q\nwant %q", got, literalCard)
	}
	if p.viewMath {
		t.Fatal("literal card without live v:term formula set viewMath")
	}

	termFormula := `<ws:view>
  <v:card>*not em* <v:term label="Energy" formula="E=mc^2">Mass-energy</v:term></v:card>
</ws:view>`
	panelDoc := xhtml.UnescapeString(string(p.panelHTML("plan", EntryView{Entry: Entry{ID: "e3", Text: termFormula}}, a)))
	if got := capturedView(t, panelDoc); got != termFormula {
		t.Fatalf("card with v:term formula changed:\n%q\nwant %q", got, termFormula)
	}
	if !p.viewMath {
		t.Fatal("v:term formula outside v:article did not set viewMath")
	}
	wantAll(t, panelDoc, p.KaTeXFile(), string(a.mathInit))
}

func TestWSViewArticleInnerMarkdownAndPrimitives(t *testing.T) {
	source := `<ws:view>
  <v:article eyebrow="Mechanism" title="Orbital Free Fall" subtitle="How orbits work">
    <v:beat num="01" title="Curvature">
      <v:lead>A satellite falls **continuously**, matching ` + "`curvature`" + `.</v:lead>
      ### Key ideas
      - Horizontal speed <v:em tone="danger">outpaces</v:em> the drop.
      - Hover <v:term label="Momentum" tone="blue">
          Product of **mass** and velocity:
          $P = mv$
        </v:term> for the relation.
      - Next bullet stays in the same list.

      ` + "```xml" + `
      <v:deep summary="literal inside fence">- not parsed</v:deep>
      ` + "```" + `
      <v:deep summary="Orbit speed" badge="Math">
        By circular balance:
        $$v = \sqrt{\frac{GM}{r}}$$
        <v:kv k="LEO" v="7.8 km/s" mono/>
      </v:deep>
    </v:beat>
    <v:steps>
      <v:step title="Launch">Accelerate **horizontally**.</v:step>
    </v:steps>
    <v:compare cols="1:1">
      <v:card title="Fast">Enters *orbit*.</v:card>
      <v:card title="Slow">Falls **back**.</v:card>
    </v:compare>
    <v:callout title="Takeaway" tone="green">Stay above ` + "`7.8 km/s`" + `.</v:callout>
    <v:figure title="Diagram" caption="Coexistence">
      <v:mermaid height="260">
        flowchart LR
          A[*literal*] --> B[$x^2$]
          %% <ws:wref q="123"/>
        <v:node for="A" title="Node A">
          Detail with **bold**, $a_1 + b_2$, and <ws:wref q="123"/>.
        </v:node>
        <v:beat title="Focus A" focus="A">
          Beat with *emphasis* and <ws:wref q="123"/>.
        </v:beat>
      </v:mermaid>
    </v:figure>
    <v:metric label="LEO" value="7.8" unit="km/s" delta="+0.1" tone="green"/>
  </v:article>
</ws:view>`

	p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
	got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e1", Text: source}})))
	if !p.hasView || !p.viewMermaid || !p.viewMath {
		t.Fatalf("flags hasView=%t viewMermaid=%t viewMath=%t", p.hasView, p.viewMermaid, p.viewMath)
	}
	chip := wrefQ(123, "plan")
	wantAll(t, got,
		`<v:lead>A satellite falls <strong>continuously</strong>, matching <code>curvature</code>.</v:lead>`,
		`<h3>Key ideas</h3>`,
		`<li>Horizontal speed <v:em tone="danger">outpaces</v:em> the drop.</li>`,
		`<li>Hover <v:term label="Momentum" tone="blue">`,
		`Product of <strong>mass</strong> and velocity:<br>`,
		`<span class="ws-math ws-math-inline" data-ws-math="inline">P = mv</span>`,
		`</v:term> for the relation.</li>`,
		`<li>Next bullet stays in the same list.</li>`,
		`<pre><code class="language-xml"><span class="wb-hl-nt">&lt;v:deep</span> <span class="wb-hl-na">summary=</span><span class="wb-hl-s">&quot;literal inside fence&quot;</span><span class="wb-hl-nt">&gt;</span>- not parsed<span class="wb-hl-nt">&lt;/v:deep&gt;</span>`,
		`<div class="ws-math ws-math-block" data-ws-math="block">v = \sqrt{\frac{GM}{r}}</div>`,
		`<v:kv k="LEO" v="7.8 km/s" mono/>`,
		`<v:step title="Launch"><p>Accelerate <strong>horizontally</strong>.</p></v:step>`,
		`<v:card title="Fast"><p>Enters <em>orbit</em>.</p></v:card>`,
		`<v:callout title="Takeaway" tone="green"><p>Stay above <code>7.8 km/s</code>.</p></v:callout>`,
		`A[*literal*] --> B[$x^2$]`,
		`%% <ws:wref q="123"/>`,
		`Detail with <strong>bold</strong>, <span class="ws-math ws-math-inline" data-ws-math="inline">a_1 + b_2</span>, and `+chip+`.`,
		`Beat with <em>emphasis</em> and `+chip+`.`,
		`<v:metric label="LEO" value="7.8" unit="km/s" delta="+0.1" tone="green"/>`,
	)
	// Inline <v:em> and <v:term> must never be HTML-escaped by Goldmark, and all
	// three bullets must stay inside a single <ul>.
	wantNone(t, got, `&lt;v:em`, `&lt;v:term`, "</ul>\n<ul>")
}

func TestWSViewArticleLiteralCodePreMathWrefAndIndent(t *testing.T) {
	const ref = `<ws:wref q="123"/>`
	source := `<ws:view>
  <v:article title="Boundaries">
    <v:beat num="01" title="Literals">
      Inline literal <code>*not em* $x$ ` + ref + `</code> stays raw.

      <pre>*not em* $y$ ` + ref + `</pre>

      Math ref $x + ` + ref + `$ and block:
      $$
      z = ` + ref + `
      $$
      Prose ref ` + ref + ` and <v:term label="T">Term ref ` + ref + `</v:term>.
      <v:deep summary="Deep ref">
        Deep ` + ref + `
      </v:deep>
    </v:beat>
    <v:beat num="02" title="Pretty Indent">
      Intro line.

          Four extra spaces prose with ` + ref + ` and **bold**.

          <div class="box"><span>Pretty HTML</span></div>
    </v:beat>
  </v:article>
</ws:view>`

	frames := replyViewFrames(t, string(RenderText(source, TextTargets{
		HTML:       true,
		ViewKey:    "reply:art:0",
		References: NewReferenceLookup(wrefState()),
	})))
	if len(frames) != 1 {
		t.Fatalf("frames=%d", len(frames))
	}
	got := capturedView(t, frames[0]["data-srcdoc"])
	chip := wrefQ(123, "plan")
	wantAll(t, got,
		`Inline literal <code>*not em* $x$ `+ref+`</code> stays raw.`,
		`<pre>*not em* $y$ `+ref+`</pre>`,
		`Math ref $x + `+chip+`$ and block:`,
		`<div class="ws-math ws-math-block" data-ws-math="block">z = &lt;ws:wref q=&quot;123&quot;/&gt;</div>`,
		`Prose ref `+chip+` and <v:term label="T">Term ref `+chip+`</v:term>.`,
		`Deep `+chip,
		`Four extra spaces prose with `+chip+` and <strong>bold</strong>.`,
		`<div class="box"><span>Pretty HTML</span></div>`,
	)
	// Reply views must never leak data-wbref trust attributes, <pre> must not
	// be wrapped in <p>, and 4-space indentation must not produce <pre><code>.
	wantNone(t, got, `data-wbref=`, `<p><pre>`, `<pre><code>`, `data-ws-math="inline"`)
}

func TestWSViewArticleCurrencyDollarBoundaries(t *testing.T) {
	t.Run("currency preserves article markup and chart", func(t *testing.T) {
		source := `<ws:view>
  <v:article title="Pricing">
    <v:beat num="01" title="Cost">
      <v:em>$1.26</v:em> per request, <v:metric label="Unit" value="$0.268"/> and <v:metric label="Tier" value="$1,000"/>.
      <v:chart title="Spend">{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"x":"A","y":1.26}]},"mark":"bar"}</v:chart>
    </v:beat>
  </v:article>
</ws:view>`
		p := &pageData{}
		got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e1", Text: source}})))
		wantAll(t, got,
			`<v:em>$1.26</v:em>`,
			`<v:metric label="Unit" value="$0.268"/>`,
			`<v:metric label="Tier" value="$1,000"/>`,
			`<v:chart title="Spend">{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"x":"A","y":1.26}]},"mark":"bar"}</v:chart>`,
		)
		wantNone(t, got, `ws-math`, `data-ws-math=`, `&lt;v:em`, `&lt;v:metric`, `&lt;v:chart`)
		if p.viewMath || !p.viewChart || p.viewMermaid {
			t.Fatalf("flags math=%t chart=%t mermaid=%t", p.viewMath, p.viewChart, p.viewMermaid)
		}
		if warnings := viewSchemaWarnings(source); len(warnings) != 0 {
			t.Fatalf("valid currency article chart warnings = %v", warnings)
		}
	})

	t.Run("article masks do not create math", func(t *testing.T) {
		const ref = `<ws:wref q="123"/>`
		source := `<ws:view><v:article><v:beat num="01" title="Masks">` +
			`<v:em>$1.26</v:em> $<v:em>wrapped</v:em>$ $` + ref + `$` +
			`</v:beat></v:article></ws:view>`
		p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
		got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e2", Text: source}})))
		chip := wrefQ(123, "plan")
		wantAll(t, got,
			`<v:em>$1.26</v:em>`,
			`$<v:em>wrapped</v:em>$`,
			`$`+chip+`$`,
		)
		wantNone(t, got, `ws-math`, `data-ws-math=`, `WSVMASK`, `WSWREFTOKEN`)
		if p.viewMath {
			t.Fatal("masked article tags set viewMath")
		}
	})

	t.Run("inline action mask does not create math", func(t *testing.T) {
		const act = `<ws:act name="demo.item.focus" label="Focus"/>`
		source := `<ws:view><v:article><v:beat num="01" title="Action">$` + act + `$</v:beat></v:article></ws:view>`
		p := &pageData{allowActions: true}
		got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e3", Text: source}})))
		wantAll(t, got, `$<span`, `data-ws-act="demo.item.focus"`, `$`)
		wantNone(t, got, `ws-math`, `data-ws-math=`, `WSWACTTOKEN`)
		if p.viewMath {
			t.Fatal("masked action tag set viewMath")
		}
	})

	t.Run("valid math next to currency renders", func(t *testing.T) {
		source := `<ws:view><v:article><v:beat num="01" title="Math"><v:em>$1.26</v:em> and $1 + 2 = 3$ and $0 < x < 1$.</v:beat></v:article></ws:view>`
		p := &pageData{}
		got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e4", Text: source}})))
		wantAll(t, got,
			`<v:em>$1.26</v:em>`,
			`<span class="ws-math ws-math-inline" data-ws-math="inline">1 + 2 = 3</span>`,
			`<span class="ws-math ws-math-inline" data-ws-math="inline">0 &lt; x &lt; 1</span>`,
		)
		if !p.viewMath {
			t.Fatal("valid arithmetic did not set viewMath")
		}
	})
}

func TestWSViewArticleHTMLBlockBoundaries(t *testing.T) {
	acrossViewTag := `<ws:view>
  <v:article>
    <div>x</div>
    <v:deep summary="s">
      - item
    </v:deep>
  </v:article>
</ws:view>`
	p := &pageData{}
	got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e1", Text: acrossViewTag}})))
	wantAll(t, got, `<div>x</div>`, `<v:deep summary="s">`, `<ul>`, `<li>item</li>`, `</ul>`)

	withBlankLine := `<ws:view>
  <v:article>
    <div>x</div>

    - item
  </v:article>
</ws:view>`
	got = capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e2", Text: withBlankLine}})))
	wantAll(t, got, `<div>x</div>`, `<ul>`, `<li>item</li>`, `</ul>`)

	withoutBlankLine := `<ws:view>
  <v:article>
    <div>x</div>
    - item
  </v:article>
</ws:view>`
	got = capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e3", Text: withoutBlankLine}})))
	wantAll(t, got, "<div>x</div>\n- item")
	wantNone(t, got, `<ul>`, `<li>`)
}

func TestWSViewArticleMathAssetOnDemand(t *testing.T) {
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	katexFile := (&pageData{}).KaTeXFile()
	cases := []struct {
		name     string
		source   string
		wantMath bool
	}{
		{
			name:     "article-no-math-with-currency",
			source:   "<ws:view><v:article title=\"Plain\"><v:beat num=\"01\" title=\"Cost\">Costs $5 and $10 total.</v:beat></v:article></ws:view>",
			wantMath: false,
		},
		{
			name:     "article-inline-math",
			source:   "<ws:view><v:article title=\"Inline\"><v:beat num=\"01\" title=\"Eq\">Energy $E = mc^2$.</v:beat></v:article></ws:view>",
			wantMath: true,
		},
		{
			name:     "article-block-math",
			source:   "<ws:view><v:article title=\"Block\"><v:deep summary=\"Eq\">\n$$\nF = ma\n$$\n</v:deep></v:article></ws:view>",
			wantMath: true,
		},
		{
			name:     "article-term-formula-only",
			source:   "<ws:view><v:article title=\"Term\"><v:beat num=\"01\" title=\"Def\">See <v:term label=\"Force\" formula=\"F=ma\">Newton's second law.</v:term></v:beat></v:article></ws:view>",
			wantMath: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &pageData{}
			panelDoc := xhtml.UnescapeString(string(p.panelHTML("plan", EntryView{Entry: Entry{ID: "e1", Text: tc.source}}, a)))
			if strings.Contains(panelDoc, katexFile) != tc.wantMath || strings.Contains(panelDoc, string(a.mathInit)) != tc.wantMath {
				t.Fatalf("panel frame KaTeX injection mismatch (wantMath=%t): %s", tc.wantMath, panelDoc)
			}

			frames := replyViewFrames(t, string(RenderText(tc.source, TextTargets{HTML: true, ViewKey: "reply:" + tc.name + ":0"})))
			if len(frames) != 1 {
				t.Fatalf("reply frames=%d", len(frames))
			}
			replyDoc := frames[0]["data-srcdoc"]
			if strings.Contains(replyDoc, katexFile) != tc.wantMath || strings.Contains(replyDoc, string(a.mathInit)) != tc.wantMath {
				t.Fatalf("reply frame KaTeX injection mismatch (wantMath=%t): %s", tc.wantMath, replyDoc)
			}
		})
	}
}

func TestWSViewArticleSingleParagraphInlineCode(t *testing.T) {
	source := `<ws:view>
  <v:article title="Inline code containers">
    Article ` + "`root`" + ` prose.
    <v:beat num="01" title="Lead beat">
      <v:lead>Lead ` + "`thesis`" + ` stays unwrapped.</v:lead>
      Beat ` + "`body`" + ` with <v:em tone="ok">inline ` + "`em`" + `</v:em>.
    </v:beat>
    <v:steps>
      <v:step title="Run">Run ` + "`go test`" + ` now.</v:step>
    </v:steps>
    <v:callout title="Note" tone="blue">Use ` + "`--short`" + ` flag.</v:callout>
    <v:side>Side ` + "`panel`" + ` note.</v:side>
    <v:deep summary="Details" open>Deep ` + "`detail`" + ` text.</v:deep>
    <v:card title="Card">Card ` + "`item`" + ` text.</v:card>
    <v:box>Box ` + "`wrap`" + ` text.</v:box>
  </v:article>
</ws:view>`

	assertRendered := func(t *testing.T, got string) {
		t.Helper()
		wantAll(t, got,
			"<p>Article <code>root</code> prose.</p>",
			"<v:lead>Lead <code>thesis</code> stays unwrapped.</v:lead>",
			"<p>Beat <code>body</code> with <v:em tone=\"ok\">inline <code>em</code></v:em>.</p>",
			"<v:step title=\"Run\"><p>Run <code>go test</code> now.</p></v:step>",
			"<v:callout title=\"Note\" tone=\"blue\"><p>Use <code>--short</code> flag.</p></v:callout>",
			"<v:side><p>Side <code>panel</code> note.</p></v:side>",
			"<v:deep summary=\"Details\" open><p>Deep <code>detail</code> text.</p></v:deep>",
			"<v:card title=\"Card\"><p>Card <code>item</code> text.</p></v:card>",
			"<v:box><p>Box <code>wrap</code> text.</p></v:box>",
		)
		wantNone(t, got, "<v:lead><p>", "<v:em tone=\"ok\"><p>")
	}

	p := &pageData{}
	assertRendered(t, capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "e1", Text: source}}))))

	frames := replyViewFrames(t, string(RenderText(source, TextTargets{HTML: true, ViewKey: "reply:inline:0"})))
	if len(frames) != 1 {
		t.Fatalf("frames=%d", len(frames))
	}
	assertRendered(t, capturedView(t, frames[0]["data-srcdoc"]))
}

func TestWSViewArticleCodeXMLEntityDecoding(t *testing.T) {
	source := `<ws:view>
  <v:article title="Entity Decoding">
    <v:beat num="01" title="Code">
      Escaped inline ` + "`id:remote-&lt;conv-id&gt;`" + `, ` + "`hop_count &lt; max_hops`" + `, ` + "`say &quot;hi&quot; &amp; ok`" + `.
      Raw inline ` + "`id:remote-<conv-id>`" + `.
      Double-escaped ` + "`&amp;lt;`" + ` and bare ` + "`a & b`" + `.
      Ref ` + "`&lt;ws:wref q=\"123\"/&gt;`" + ` stays literal.
      Prose Vec&lt;T&gt; and &amp;lt; stay unchanged.

      ` + "```go" + `
      after_seq=&lt;N&gt;
      raw := "<conv-id>"
      ` + "```" + `

      ` + "```" + `
      &amp;lt;
      ` + "```" + `

      Inline math $Igt &gt; Igt$, $Ilt &lt; Ilt$, $Iamp &amp; Iamp$, $IampEq &amp;= IampEq$, $IescAmp \&amp; IescAmp$, $IrawEq &= IrawEq$, $IrawEsc \& IrawEsc$, $Idouble &amp;lt; Idouble$, $IrawLt < IrawLt$, $IrawGt > IrawGt$, and $Iquote &quot; Iquote$.
      $$Bgt &gt; Bgt$$
      $$Blt &lt; Blt$$
      $$Bamp &amp; Bamp$$
      $$BampEq &amp;= BampEq$$
      $$BescAmp \&amp; BescAmp$$
      $$BrawEq &= BrawEq$$
      $$BrawEsc \& BrawEsc$$
      $$Bdouble &amp;lt; Bdouble$$
      $$BrawLt < BrawLt$$
      $$BrawGt > BrawGt$$
      $$Bquote &quot; Bquote$$
      $$
      \begin{aligned}
      MampEq &amp;= N \\
      Mlt &lt; Mgt &gt; N
      \end{aligned}
      $$
      Legacy math $A &gt; B$, $A &lt; B$, $A &amp; B$, $A &amp;= B$, $A \&amp; B$, $A &= B$, $A \& B$, $A &amp;lt; B$, $A < B$, and $A > B$.
      $$A &gt; B$$
      $$A &lt; B$$
      $$A &amp; B$$
      $$A &amp;= B$$
      $$A \&amp; B$$
      $$A &= B$$
      $$A \& B$$
      $$A &amp;lt; B$$
      $$A < B$$
      $$A > B$$
    </v:beat>
  </v:article>
</ws:view>`

	refs := NewReferenceLookup(wrefState())

	// Path 1: <wb:raw><ws:view>...</ws:view></wb:raw> -> Apply -> renderPanel
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:panel name="p" title="r"><wb:raw>`+"\n"+source+"\n"+`</wb:raw></wb:panel></wb:topic>`)
	if len(st.Topics) != 1 || len(st.Topics[0].Entries) == 0 || st.Topics[0].Entries[0].Kind != EntryPanel {
		t.Fatalf("unexpected state: %+v", st.Topics)
	}
	p := &pageData{View: View{References: refs}}
	panelGot := capturedView(t, string(p.renderPanel(EntryView{Entry: st.Topics[0].Entries[0]})))

	// Path 2: dashboard reply RenderText with ViewKey
	frames := replyViewFrames(t, string(RenderText(source, TextTargets{
		HTML:       true,
		ViewKey:    "reply:entities:0",
		References: refs,
	})))
	if len(frames) != 1 {
		t.Fatalf("frames=%d", len(frames))
	}
	replyGot := capturedView(t, frames[0]["data-srcdoc"])

	inlineMath := func(tex string) string {
		return `<span class="ws-math ws-math-inline" data-ws-math="inline">` + tex + `</span>`
	}
	blockMath := func(tex string) string {
		return `<div class="ws-math ws-math-block" data-ws-math="block">` + tex + `</div>`
	}

	for _, tc := range []struct {
		name string
		got  string
	}{
		{"panel", panelGot},
		{"reply", replyGot},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantAll(t, tc.got,
				`Escaped inline <code>id:remote-&lt;conv-id&gt;</code>, <code>hop_count &lt; max_hops</code>, <code>say &quot;hi&quot; &amp; ok</code>.`,
				`Raw inline <code>id:remote-&lt;conv-id&gt;</code>.`,
				`Double-escaped <code>&amp;lt;</code> and bare <code>a &amp; b</code>.`,
				`Ref <code>&lt;ws:wref q=&quot;123&quot;/&gt;</code> stays literal.`,
				`Prose Vec&lt;T&gt; and &amp;lt; stay unchanged.`,
				"<pre><code class=\"language-go\">after_seq=&lt;N&gt;\nraw := <span class=\"wb-hl-s\">&quot;&lt;conv-id&gt;&quot;</span>\n</code></pre>",
				"<pre><code>&amp;lt;\n</code></pre>",
				inlineMath(`Igt &gt; Igt`),
				inlineMath(`Ilt &lt; Ilt`),
				inlineMath(`Iamp &amp; Iamp`),
				inlineMath(`IampEq &amp;= IampEq`),
				inlineMath(`IescAmp \&amp; IescAmp`),
				inlineMath(`IrawEq &amp;= IrawEq`),
				inlineMath(`IrawEsc \&amp; IrawEsc`),
				inlineMath(`Idouble &amp;lt; Idouble`),
				inlineMath(`IrawLt &lt; IrawLt`),
				inlineMath(`IrawGt &gt; IrawGt`),
				inlineMath(`Iquote &quot; Iquote`),
				blockMath(`Bgt &gt; Bgt`),
				blockMath(`Blt &lt; Blt`),
				blockMath(`Bamp &amp; Bamp`),
				blockMath(`BampEq &amp;= BampEq`),
				blockMath(`BescAmp \&amp; BescAmp`),
				blockMath(`BrawEq &amp;= BrawEq`),
				blockMath(`BrawEsc \&amp; BrawEsc`),
				blockMath(`Bdouble &amp;lt; Bdouble`),
				blockMath(`BrawLt &lt; BrawLt`),
				blockMath(`BrawGt &gt; BrawGt`),
				blockMath(`Bquote &quot; Bquote`),
				blockMath(`\begin{aligned}
MampEq &amp;= N \\
Mlt &lt; Mgt &gt; N
\end{aligned}`),
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &gt; B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &lt; B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &amp; B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &amp;= B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A \&amp; B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &amp;lt; B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &lt; B</span>`,
				`<span class="ws-math ws-math-inline" data-ws-math="inline">A &gt; B</span>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &gt; B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &lt; B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &amp; B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &amp;= B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A \&amp; B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &amp;lt; B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &lt; B</div>`,
				`<div class="ws-math ws-math-block" data-ws-math="block">A &gt; B</div>`,
			)
			wantNone(t, tc.got, `&amp;lt;conv-id&amp;gt;`, `&amp;lt;N&amp;gt;`, `Vec<T>`, `wbref`)
		})
	}

	// Non-<ws:view> regular Markdown stays 100% unchanged.
	plainMD := "Regular `id:remote-&lt;conv-id&gt;` and\n\n```\nafter_seq=&lt;N&gt;\n```\n\nMath $Pgt &gt; Pgt$, $Plt &lt; Plt$, $PampEq &amp;= PampEq$, $PescAmp \\&amp; PescAmp$, $Pdouble &amp;lt; Pdouble$, $PrawEq &= PrawEq$, $PrawEsc \\& PrawEsc$, $PrawLt < PrawLt$, $PrawGt > PrawGt$, and $Pquote &quot; Pquote$."
	plainPanel := string((&pageData{}).renderPanel(EntryView{Entry: Entry{ID: "plain", Text: plainMD}}))
	plainReply := string(RenderText(plainMD, TextTargets{HTML: true, ViewKey: "reply:plain:0"}))
	for _, out := range []string{plainPanel, plainReply} {
		wantAll(t, out, `<code>id:remote-&amp;lt;conv-id&amp;gt;</code>`, `after_seq=&amp;lt;N&amp;gt;`,
			inlineMath(`Pgt &amp;gt; Pgt`),
			inlineMath(`Plt &amp;lt; Plt`),
			inlineMath(`PampEq &amp;amp;= PampEq`),
			inlineMath(`PescAmp \&amp;amp; PescAmp`),
			inlineMath(`Pdouble &amp;amp;lt; Pdouble`),
			inlineMath(`PrawEq &amp;= PrawEq`),
			inlineMath(`PrawEsc \&amp; PrawEsc`),
			inlineMath(`PrawLt &lt; PrawLt`),
			inlineMath(`PrawGt &gt; PrawGt`),
			inlineMath(`Pquote &amp;quot; Pquote`),
		)
	}
}

func TestWSViewAbsentGeneratedScriptDegradesCleanly(t *testing.T) {
	absent := func() ([]byte, error) { return nil, fs.ErrNotExist }
	a, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{view: absent, chart: absent})
	if err != nil {
		t.Fatal(err)
	}
	if a.viewJSFile.name != "" {
		t.Fatalf("absent view script has a name: %q", a.viewJSFile.name)
	}
	if a.chartJSFile.name != "" {
		t.Fatalf("absent chart script has a name: %q", a.chartJSFile.name)
	}
	doc := (&pageData{}).frameDocument("view", template.HTML("<p>body</p>"), false, false, false, true, true, a, "")
	wantNone(t, doc, `<script src="">`)
	wantAll(t, doc, `<link rel="stylesheet" href="`+a.viewCSSFile.name+`">`)
	if _, _, ok := FrameAsset(""); ok {
		t.Fatal("empty asset name must never resolve")
	}

	viewOnly, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{
		view:  func() ([]byte, error) { return []byte("/*view*/"), nil },
		chart: absent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if viewOnly.chartJSFile.name != "" || viewOnly.viewJSFile.name == "" {
		t.Fatalf("viewOnly names = view:%q chart:%q", viewOnly.viewJSFile.name, viewOnly.chartJSFile.name)
	}
	viewOnlyDoc := (&pageData{}).frameDocument("view", template.HTML("<p>body</p>"), false, false, false, true, true, viewOnly, "")
	wantNone(t, viewOnlyDoc, `<script src="">`, "wb-vega-lite-")
	wantAll(t, viewOnlyDoc, `<script src="`+viewOnly.viewJSFile.name+`"></script>`)

	denied := errors.New("generated script denied")
	if _, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{
		view:  func() ([]byte, error) { return nil, denied },
		chart: absent,
	}); !errors.Is(err, denied) {
		t.Fatalf("non-missing generated view script error = %v, want %v", err, denied)
	}
	if _, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{
		view:  absent,
		chart: func() ([]byte, error) { return nil, denied },
	}); !errors.Is(err, denied) {
		t.Fatalf("non-missing generated chart script error = %v, want %v", err, denied)
	}

	previousView := generatedViewScript.Load()
	previousChart := generatedChartScript.Load()
	t.Cleanup(func() {
		generatedViewScript.Store(previousView)
		generatedChartScript.Store(previousChart)
	})
	for _, tc := range []struct {
		name string
		body []byte
		err  error
	}{
		{"bundle", []byte("provider bundle"), nil},
		{"missing", nil, fs.ErrNotExist},
		{"denied", nil, denied},
	} {
		t.Run("view/"+tc.name, func(t *testing.T) {
			calls := 0
			RegisterGeneratedViewScript(func() ([]byte, error) {
				calls++
				return tc.body, tc.err
			})
			got, err := loadGeneratedViewScript()
			if calls != 1 || !bytes.Equal(got, tc.body) || err != tc.err {
				t.Fatalf("provider calls=%d, result=%q, %v; want %q, %v", calls, got, err, tc.body, tc.err)
			}
		})
		t.Run("chart/"+tc.name, func(t *testing.T) {
			calls := 0
			RegisterGeneratedChartScript(func() ([]byte, error) {
				calls++
				return tc.body, tc.err
			})
			got, err := loadGeneratedChartScript()
			if calls != 1 || !bytes.Equal(got, tc.body) || err != tc.err {
				t.Fatalf("chart provider calls=%d, result=%q, %v; want %q, %v", calls, got, err, tc.body, tc.err)
			}
		})
	}
}

func TestWSViewChartFlagAndScriptInjection(t *testing.T) {
	a, err := buildAssets(wsdevassets.Embedded(), embeddedAsset, generatedScripts{
		view:  func() ([]byte, error) { return []byte("window.WsView = {};"), nil },
		chart: func() ([]byte, error) { return []byte("window.__wbVegaLite = {};"), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(a.chartJSFile.name, "wb-vega-lite-") || strings.HasPrefix(a.chartJSFile.name, "wb-frame-") || !strings.HasSuffix(a.chartJSFile.name, ".js") {
		t.Fatalf("unexpected chart asset name: %q", a.chartJSFile.name)
	}
	hexPart := strings.TrimSuffix(strings.TrimPrefix(a.chartJSFile.name, "wb-vega-lite-"), ".js")
	if len(hexPart) != 12 {
		t.Fatalf("unexpected chart hash length in %q", a.chartJSFile.name)
	}
	chartTag := `<script src="` + a.chartJSFile.name + `"></script>`
	viewTag := `<script src="` + a.viewJSFile.name + `"></script>`

	// chart=true without view=true must not inject the chart bundle.
	noViewDoc := (&pageData{}).frameDocument("plain", template.HTML("<p>body</p>"), false, false, false, true, false, a, "")
	wantNone(t, noViewDoc, a.chartJSFile.name, a.viewJSFile.name)

	cases := []struct {
		name      string
		source    string
		wantChart bool
	}{
		{"plain view", `<ws:view><v:card>hello</v:card></ws:view>`, false},
		{"mermaid only", "<ws:view><v:mermaid>flowchart LR\nA-->B</v:mermaid></ws:view>", false},
		{"math only", `<ws:view><v:term label="E" formula="E=mc^2"/></ws:view>`, false},
		{"chart outside article", `<ws:view><v:chart title="Latency">{"mark":"bar","data":{"values":[{"p":"a","ms":1}]}}</v:chart></ws:view>`, true},
		{"chart inside article", `<ws:view><v:article><v:chart>{"mark":"line"}</v:chart></v:article></ws:view>`, true},
		{"self-closing chart", `<ws:view><v:chart title="empty"/></ws:view>`, true},
		{"self-closing chart spaced", `<ws:view><v:chart /></ws:view>`, true},
		{"multi-view second has chart", "<ws:view><v:card>a</v:card></ws:view>\n\n<ws:view><v:chart>{\"mark\":\"bar\"}</v:chart></ws:view>", true},
		{"multi-view first has chart", "<ws:view><v:chart>{\"mark\":\"bar\"}</v:chart></ws:view>\n\n<ws:view><v:card>b</v:card></ws:view>", true},
		{"pre literal chart", `<ws:view><pre><v:chart>x</v:chart></pre></ws:view>`, false},
		{"nested tag inside pre literal chart", `<ws:view><pre><b><v:chart/></b></pre></ws:view>`, false},
		{"code literal chart", `<ws:view><code><v:chart>x</v:chart></code></ws:view>`, false},
		{"textarea uppercase literal chart", `<ws:view><TEXTAREA><v:chart>{"mark":"bar"}</v:chart></TEXTAREA></ws:view>`, false},
		{"html comment literal chart", `<ws:view><!-- <v:chart>{"mark":"bar"}</v:chart> --></ws:view>`, false},
		{"attr text chart", `<ws:view><v:card title="<v:chart>">x</v:card></ws:view>`, false},
		{"fenced code chart", "```xml\n<ws:view><v:chart/></ws:view>\n```", false},
		{"similar tag prefix", `<ws:view><v:charts>nope</v:charts></ws:view>`, false},
		{"chart text inside mermaid", "<ws:view><v:mermaid>flowchart LR\nA[\"<v:chart>\"]-->B</v:mermaid></ws:view>", false},
		{"full chart inside mermaid source", `<ws:view><v:mermaid>flowchart LR; A-->B %% <v:chart>{"mark":"bar"}</v:chart></v:mermaid></ws:view>`, false},
		{"literal and mermaid chart inside article", `<ws:view><v:article><pre><v:chart>{"mark":"bar"}</v:chart></pre><v:mermaid>flowchart LR; A-->B %% <v:chart>{"mark":"bar"}</v:chart></v:mermaid></v:article></ws:view>`, false},
		{"chart inside mermaid node annotation", `<ws:view><v:mermaid>flowchart LR; A<v:node for="A"><v:chart>{"mark":"bar"}</v:chart></v:node></v:mermaid></ws:view>`, true},
	}

	p := &pageData{}
	for _, tc := range cases {
		t.Run("panel/"+tc.name, func(t *testing.T) {
			out := string(p.panelHTML("plan", EntryView{Entry: Entry{ID: "e1", Text: tc.source}}, a))
			doc := xhtml.UnescapeString(out)
			if p.viewChart != tc.wantChart {
				t.Fatalf("p.viewChart = %t, want %t for %s", p.viewChart, tc.wantChart, tc.source)
			}
			if tc.wantChart {
				wantAll(t, doc, chartTag+viewTag)
			} else {
				wantNone(t, doc, a.chartJSFile.name, "wb-vega-lite-")
			}
		})
	}
	// Reset check: after a chart panel, a non-chart panel on the same pageData clears viewChart.
	_ = p.panelHTML("plan", EntryView{Entry: Entry{ID: "c1", Text: `<ws:view><v:chart>{"mark":"bar"}</v:chart></ws:view>`}}, a)
	if !p.viewChart {
		t.Fatal("expected viewChart=true on chart panel")
	}
	plainOut := xhtml.UnescapeString(string(p.panelHTML("plan", EntryView{Entry: Entry{ID: "p2", Text: `<ws:view><v:card>ok</v:card></ws:view>`}}, a)))
	if p.viewChart {
		t.Fatal("expected viewChart reset on subsequent non-chart panel")
	}
	wantNone(t, plainOut, a.chartJSFile.name)

	// Reply view path using real Markdown + expandReplyViews with deterministic assets.
	rp := &pageData{assets: a, replyViewKey: "reply:chart:0", refTrustPrefix: "r"}
	replySrc := "<ws:view><v:card>no chart</v:card></ws:view>\n\n<ws:view><v:chart>{\"mark\":\"bar\"}</v:chart></ws:view>"
	rendered := rp.convertWith(rp.replyMarkdown(), replySrc, "reply", nil)
	expanded := string(rp.expandReplyViews(rendered))
	frames := replyViewFrames(t, expanded)
	if len(frames) != 2 {
		t.Fatalf("reply frames=%d: %s", len(frames), expanded)
	}
	wantNone(t, frames[0]["data-srcdoc"], a.chartJSFile.name, "wb-vega-lite-")
	wantAll(t, frames[0]["data-srcdoc"], viewTag)
	wantAll(t, frames[1]["data-srcdoc"], chartTag+viewTag)

	// Real RenderText + FrameAsset path when built on disk.
	realAssets, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	if realAssets.chartJSFile.name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("ws-view-vega-lite-classic.mjs not built; frontend build has not run")
		}
		t.Skip("ws-view-vega-lite-classic.mjs not built; frontend build has not run")
	}
	if !strings.HasPrefix(realAssets.chartJSFile.name, "wb-vega-lite-") || strings.HasPrefix(realAssets.chartJSFile.name, "wb-frame-") {
		t.Fatalf("real chart asset name=%q", realAssets.chartJSFile.name)
	}
	data, ct, ok := FrameAsset(realAssets.chartJSFile.name)
	if !ok || ct != "text/javascript; charset=utf-8" || string(data) != string(realAssets.chartJSFile.data) {
		t.Fatalf("FrameAsset(%q) = ok:%t ct:%q len:%d", realAssets.chartJSFile.name, ok, ct, len(data))
	}
	realOut := string(RenderText(replySrc, TextTargets{HTML: true, ViewKey: "reply:real:0"}))
	realFrames := replyViewFrames(t, realOut)
	if len(realFrames) != 2 {
		t.Fatalf("real reply frames=%d", len(realFrames))
	}
	wantNone(t, realFrames[0]["data-srcdoc"], realAssets.chartJSFile.name, "wb-vega-lite-")
	wantAll(t, realFrames[1]["data-srcdoc"], `<script src="`+realAssets.chartJSFile.name+`"></script><script src="`+realAssets.viewJSFile.name+`"></script>`)
}

func TestWSViewChartBodyPreservedVerbatim(t *testing.T) {
	const ref = `<ws:wref q="123"/>`
	const act = `<ws:act id="act-1" label="Run"/>`
	chartJSON := `{
  "$schema": "https://vega.github.io/schema/vega-lite/v5.json",
  "title": "*bold* _em_ $x^2$ ` + "`inline`" + ` <v:node for=\"A\"> ` + ref + ` ` + act + ` <!-- not a comment --> <a>1 < 2</a>",
  "data": {
    "values": [
      { "phase": "Parse < 1", "ms": 12 },
      { "phase": "Render $y$", "ms": 28 }
    ]
  },
  "mark": "bar",
  "encoding": {
    "x": { "field": "phase", "type": "nominal" },
    "y": { "field": "ms", "type": "quantitative" }
  }
}`

	outsideSrc := "<ws:view>\n<v:chart title=\"Latency\" height=\"360\">\n" + chartJSON + "\n</v:chart>\n" + ref + "\n</ws:view>"
	pOutside := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
	gotOutside := capturedView(t, string(pOutside.renderPanel(EntryView{Entry: Entry{ID: "c-out", Text: outsideSrc}})))
	if !pOutside.viewChart || pOutside.viewMermaid || pOutside.viewMath {
		t.Fatalf("outside flags chart=%t mermaid=%t math=%t", pOutside.viewChart, pOutside.viewMermaid, pOutside.viewMath)
	}
	wantOutside := strings.Replace(outsideSrc, "\n"+ref+"\n", "\n"+wrefQ(123, "plan")+"\n", 1)
	if gotOutside != wantOutside {
		t.Fatalf("outside <v:chart> body altered:\n%s\nwant:\n%s", gotOutside, wantOutside)
	}

	insideSrc := "<ws:view>\n  <v:article title=\"Perf\">\n    Intro **markdown** and " + ref + ".\n\n    <v:chart title=\"Latency\" height=\"auto\">\n" + chartJSON + "\n    </v:chart>\n\n    Outro *markdown* and " + ref + ".\n  </v:article>\n</ws:view>"
	pInside := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
	gotInside := capturedView(t, string(pInside.renderPanel(EntryView{Entry: Entry{ID: "c-in", Text: insideSrc}})))
	if !pInside.viewChart || pInside.viewMermaid || pInside.viewMath {
		t.Fatalf("inside flags chart=%t mermaid=%t math=%t", pInside.viewChart, pInside.viewMermaid, pInside.viewMath)
	}
	chip := wrefQ(123, "plan")
	wantAll(t, gotInside,
		"<v:chart title=\"Latency\" height=\"auto\">\n"+chartJSON+"\n    </v:chart>",
		"<p>Intro <strong>markdown</strong> and "+chip+".</p>",
		"<p>Outro <em>markdown</em> and "+chip+".</p>",
	)
	// Reply pipeline must also keep chart body verbatim while rendering surrounding article prose.
	frames := replyViewFrames(t, string(RenderText(insideSrc, TextTargets{
		HTML:       true,
		ViewKey:    "reply:chart-verbatim:0",
		References: NewReferenceLookup(wrefState()),
	})))
	if len(frames) != 1 {
		t.Fatalf("reply frames=%d", len(frames))
	}
	gotReply := capturedView(t, frames[0]["data-srcdoc"])
	if gotReply != gotInside {
		t.Fatalf("reply vs panel mismatch:\n%s\nwant:\n%s", gotReply, gotInside)
	}
}

func TestWSViewChartEndTagFastPrefix(t *testing.T) {
	manySpaces := "</v:chart" + strings.Repeat(" ", 5000)
	manyOpenFragments := strings.Repeat("</v:chart ", 1000)
	for _, nonClose := range []string{
		"</script>",
		"</div",
		"</",
		"</v:charts>",
		"</v:chart",
		"</v:chartx>",
		"</v:chart foo>",
		"</v:chart/>",
		"</v:chart />",
		strings.Repeat("</not-chart", 50),
		manySpaces,
		manyOpenFragments,
	} {
		if _, _, ok := matchChartEndTag(nonClose); ok {
			t.Fatalf("unexpected match for %q", nonClose)
		}
		if allocs := testing.AllocsPerRun(100, func() {
			_, _, _ = matchChartEndTag(nonClose)
		}); allocs != 0 {
			t.Fatalf("matchChartEndTag(%q) allocated %.1f times", nonClose, allocs)
		}
	}
	for _, valid := range []string{"</v:chart>", "</V:CHART >", "</v:chart\n>", "</v:chart\t\r\f >"} {
		_, rawLen, ok := matchChartEndTag(valid + "trailing")
		if !ok || rawLen != len(valid) {
			t.Fatalf("matchChartEndTag(%q) = ok:%t rawLen:%d, want true/%d", valid, ok, rawLen, len(valid))
		}
		if allocs := testing.AllocsPerRun(100, func() {
			_, _, _ = matchChartEndTag(valid + "trailing")
		}); allocs != 0 {
			t.Fatalf("matchChartEndTag(%q) allocated %.1f times", valid, allocs)
		}
	}

	// Non-closing </ sequences, attribute-bearing close tags and self-closing </v:chart/> inside <v:chart>
	// must NOT end the opaque region in article, non-article, or lint paths.
	const ref = `<ws:wref q='123'/>`
	const act = `<ws:act name='demo.item.focus' label='Focus'/>`
	body := `{"html":"</script></div</v:charts></ </v:chart foo> </v:chart/> *not-md* ` + ref + ` ` + act + `","mark":"bar"}`
	for _, src := range []string{
		"<ws:view><v:chart>" + body + "</v:chart></ws:view>",
		"<ws:view><v:article><v:chart>" + body + "</v:chart></v:article></ws:view>",
	} {
		p := &pageData{View: View{References: NewReferenceLookup(wrefState())}, allowActions: true}
		got := capturedView(t, string(p.renderPanel(EntryView{Entry: Entry{ID: "end-tag", Text: src}})))
		if !strings.Contains(got, body) || !p.viewChart {
			t.Fatalf("chart body corrupted or flag lost for %s: %s", src, got)
		}
		if strings.Contains(got, "<em>not-md</em>") || strings.Contains(got, "data-wbref") || strings.Contains(got, "WSVACT") {
			t.Fatalf("chart body leaked markdown/ref/action processing after </v:chart foo> or </v:chart/>: %s", got)
		}
		if warns := viewSchemaWarnings(src); len(warns) != 0 {
			t.Fatalf("unexpected warnings for %s: %v", src, warns)
		}
	}

	// Many repeated "</v:chart " fragments without '>' inside an unclosed chart body stay intact and linear.
	unclosedFragments := strings.Repeat("</v:chart ", 2000) + `{"mark":"bar"}`
	for _, src := range []string{
		"<ws:view><v:chart>" + unclosedFragments + "</ws:view>",
		"<ws:view><v:article><v:chart>" + unclosedFragments + "</v:article></ws:view>",
	} {
		resolved, _, _, chartFlag, _ := preprocessViewActions(src, &pageData{})
		if !chartFlag || !strings.Contains(resolved, unclosedFragments) {
			t.Fatalf("unclosed repeated fragments altered or chartFlag=%t", chartFlag)
		}
	}
}
