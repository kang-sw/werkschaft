package wswhiteboard

import (
	"os/exec"
	"strings"
	"testing"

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
