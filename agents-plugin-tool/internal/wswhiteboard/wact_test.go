package wswhiteboard

import (
	"encoding/json"
	"html"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
)

const demoAction = `<ws:act name="demo.item.focus" item="12">Focus &amp; inspect</ws:act>`

func TestActionFormsAndLabels(t *testing.T) {
	for _, tt := range []struct {
		source, label string
		valid         bool
	}{
		{demoAction, "Focus & inspect", true},
		{`<ws:act name="example.panel.open" label=" Label "/>`, "Label", true},
		{`<ws:act name="example.panel.open"/>`, "example.panel.open", true},
		{`<ws:act name="demo.item.focus" label="Attr"> Body </ws:act>`, "Body", true},
		{`<ws:act name="demo.item.focus" label=" Attr ">  </ws:act>`, "Attr", true},
		{`<ws:act name="demo.item.focus">  </ws:act>`, "demo.item.focus", true},
		{`<ws:act label="Fallback"/>`, "Fallback", false},
		{`<ws:act name="INVALID"/>`, "", false},
		{`<ws:act name="INVALID" label="Fallback"> Body </ws:act>`, "Body", false},
		{`<ws:act/>`, "", false},
		{`<ws:act name="demo.item.focus" label="` + strings.Repeat("界", 121) + `"/>`, strings.Repeat("界", 120), true},
		{`<ws:act name="demo.item.focus"> ` + strings.Repeat("界", 121) + ` </ws:act>`, strings.Repeat("界", 120), true},
	} {
		got, n := ParseAction(tt.source)
		if n != len(tt.source) || got.Label != tt.label || got.Valid != tt.valid || !utf8.ValidString(got.Label) {
			t.Errorf("%s: %+v (%d)", tt.source, got, n)
		}
		if plain := PrepareActionText(tt.source).Plain(); plain != tt.label {
			t.Errorf("plain=%q want %q", plain, tt.label)
		}
	}
	for _, source := range []string{`<ws:action name="demo.item.focus"/>`, `<ws:act name="demo.item.focus">unfinished`, `<ws:act name="unfinished`} {
		if _, n := ParseAction(source); n != 0 {
			t.Errorf("incomplete or non-action parsed: %s", source)
		}
	}
}

func TestActionValidation(t *testing.T) {
	for _, tone := range []string{"", "unknown", "default", "blue", "green", "amber", "red", "muted"} {
		source := `<ws:act name="demo.item.focus" tone="` + tone + `"/>`
		got, _ := ParseAction(source)
		want := tone
		if tone == "" || tone == "unknown" {
			want = "default"
		}
		if !got.Valid || got.Tone != want {
			t.Errorf("tone %q: %+v", tone, got)
		}
		out := string(RenderText(source, TextTargets{HTML: true}))
		if !strings.Contains(out, `class="wsact wsact-`+want+`"`) || !strings.Contains(out, `data-ws-act-params="{}"`) {
			t.Errorf("tone render: %s", out)
		}
	}
	good := `<ws:act name="` + strings.Repeat("a", 64) + `" z="last" a_b-2="  first &amp; &quot;quoted&quot;  ">Label</ws:act>`
	tok, _ := ParseAction(good)
	if !tok.Valid || tok.Params != `{"a_b-2":"  first \u0026 \"quoted\"  ","z":"last"}` {
		t.Fatalf("valid scalar params: %+v", tok)
	}
	var params map[string]string
	if err := json.Unmarshal([]byte(tok.Params), &params); err != nil || params["a_b-2"] != `  first & "quoted"  ` {
		t.Fatalf("JSON roundtrip: %v %v", params, err)
	}
	attrs := []string{
		`name="` + strings.Repeat("a", 65) + `"`, `name="BAD"`, `name=" demo.item.focus"`,
		`name="demo.item.focus" 1bad="x"`, `name="demo.item.focus" Bad="x"`,
		`name="demo.item.focus" ` + strings.Repeat("a", 33) + `="x"`,
		`name="demo.item.focus" item="1" item="2"`,
		`name="demo.item.focus" name="demo.item.focus"`,
		`name="demo.item.focus" label="X" label="Y"`,
		`name="demo.item.focus" tone="red" tone="green"`,
		`name="demo.item.focus" a="1" b="2" c="3" d="4" e="5" f="6" g="7" h="8" i="9"`,
		`name="demo.item.focus" item="` + strings.Repeat("界", 257) + `"`,
		`name="demo.item.focus" item="` + strings.Repeat("&lt;", 256) + `"`, // JSON escapes exceed 1024 bytes.
		`name="demo.item.focus" item=unquoted`,
		`name="demo.item.focus" item="1"next="2"`,
	}
	for _, key := range []string{"class", "style", "id", "href", "src", "rel", "target", "onclick", "on", "data-foo"} {
		attrs = append(attrs, `name="demo.item.focus" `+key+`="x"`)
	}
	for _, attr := range attrs {
		source := `<ws:act ` + attr + `> &lt;plain&gt; &amp; safe </ws:act>`
		tok, n := ParseAction(source)
		if tok.Valid || n != len(source) {
			t.Errorf("accepted %s: %+v", attr, tok)
		}
		out := string(RenderText(source, TextTargets{HTML: true}))
		if strings.Contains(out, "<button") || strings.Contains(out, "data-ws-act") || !strings.Contains(out, `&lt;plain&gt; &amp; safe`) {
			t.Errorf("invalid fallback %s: %s", attr, out)
		}
	}
	boundary := `<ws:act name="demo.item.focus" a="` + strings.Repeat("界", 256) + `" b="2" c="3" d="4" e="5" f="6" g="7" h="8"/>`
	if tok, _ := ParseAction(boundary); !tok.Valid {
		t.Fatalf("valid boundary: %+v", tok)
	}
}

func TestActionProtectedSpans(t *testing.T) {
	for name, source := range map[string]string{
		"inline":     "`" + demoAction + "`",
		"fenced":     "```html\n" + demoAction + "\n```",
		"block math": "$$\n" + demoAction + "\n$$",
		"escape":     `\` + demoAction,
		"entity":     strings.ReplaceAll(strings.ReplaceAll(demoAction, "<", "&lt;"), ">", "&gt;"),
		"attribute":  `<span title='` + demoAction + `'>text</span>`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := PrepareActionText(source).Plain(); got != source {
				t.Errorf("protected projection changed: %q", got)
			}
			out := string(RenderText(source, TextTargets{HTML: true}))
			if strings.Contains(out, `data-ws-act=`) || strings.Contains(out, "WSWACTTOKEN") {
				t.Errorf("protected action restored: %s", out)
			}
		})
	}
	for _, tag := range []string{"code", "pre", "script", "style", "textarea"} {
		source := "<" + tag + ">" + demoAction + "</" + tag + ">"
		if got := PrepareActionText(source).Plain(); got != source {
			t.Errorf("literal %s changed: %q", tag, got)
		}
		out := string(RenderText(source+"\n\nOutside "+demoAction, TextTargets{HTML: true}))
		if strings.Count(out, `data-ws-act=`) != 1 || strings.Contains(out, "WSWACTTOKEN") {
			t.Errorf("literal %s: %s", tag, out)
		}
	}
	source := `<ws:act name="demo.item.focus">WSWACT&#84;OKEN1END</ws:act> ` + demoAction
	if got := PrepareActionText(source).Plain(); got != "WSWACTTOKEN1END Focus & inspect" {
		t.Fatalf("marker collision: %s", got)
	}
}

func TestActionInlineDollarBoundary(t *testing.T) {
	source := "$" + demoAction + "$"
	out := string(RenderText(source, TextTargets{HTML: true}))
	if strings.Contains(out, "ws-math") {
		t.Errorf("inline dollar-wrapped action unexpectedly parsed as math: %s", out)
	}
	if strings.Contains(out, "WSWACTTOKEN") {
		t.Errorf("action token leaked: %s", out)
	}
	if strings.Count(out, "$") != 2 || !strings.HasPrefix(out, "$") || !strings.HasSuffix(out, "$") {
		t.Errorf("inline dollar delimiters not both preserved: %s", out)
	}
	wantAll(t, out,
		`$<span role="button" tabindex="0"`,
		`data-ws-act="demo.item.focus"`,
		`data-ws-act-params="{&#34;item&#34;:&#34;12&#34;}"`,
		`class="wsact-lbl">`+"\u2060"+`Focus &amp; inspect</span>`,
		`</span>$`,
	)
	if got := PrepareActionText(source).Plain(); got != "$Focus & inspect$" {
		t.Errorf("plain projection = %q, want %q", got, "$Focus & inspect$")
	}
}

func TestActionReplyScopeAndPlainHTML(t *testing.T) {
	out := string(RenderText(demoAction, TextTargets{HTML: true}))
	for _, want := range []string{`<span role="button" tabindex="0"`, `data-ws-act="demo.item.focus"`, `data-ws-act-params="{&#34;item&#34;:&#34;12&#34;}"`, `class="wsact-ico"`, `<svg`, `focusable="false"`, `<path`, `class="wsact-lbl">` + "\u2060" + `Focus &amp; inspect`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s: %s", want, out)
		}
	}
	if strings.Contains(out, trustAttr) || strings.Contains(out, `<button`) || strings.Contains(out, `type="button"`) {
		t.Errorf("leaked trust marker: %s", out)
	}
	for name, out := range map[string]string{
		"stream": string(RenderText(demoAction, TextTargets{})),
		"item":   string((&pageData{}).itemField(demoAction, "test")),
		"panel":  string((&pageData{}).renderPanel(EntryView{Entry: Entry{ID: "e1", Text: demoAction}})),
	} {
		if strings.Contains(out, "<button") || strings.Contains(out, "data-ws-act") || !strings.Contains(out, "Focus &amp; inspect") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if got := PlainHTML("Before " + demoAction + ` <ws:act name="bad!" label="Safe"/> after`); got != "Before Focus & inspect Safe after" {
		t.Errorf("PlainHTML: %q", got)
	}
	literal := "`" + demoAction + "`"
	if got := PlainHTML(literal); got != literal {
		t.Errorf("plain code changed: %q", got)
	}
}

func TestActionNestedControlsAndForgery(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	for name, source := range map[string]string{
		"anchor":              `<a href="https://example.com">` + demoAction + `</a>`,
		"markdown link":       `[` + demoAction + `](https://example.com)`,
		"button":              `<button>` + demoAction + `</button>`,
		"button role":         `<span role="button"><span>Nested label</span>` + demoAction + `</span>`,
		"section button role": `<section role="button">` + demoAction + `</section>`,
		"math":                `<span class="ws-math" data-ws-math="inline">` + demoAction + `</span>`,
	} {
		out := string(RenderText(source, TextTargets{HTML: true}))
		if strings.Contains(out, "<button") || strings.Contains(out, "data-ws-act") || !strings.Contains(out, "Focus &amp; inspect") {
			t.Errorf("%s: %s", name, out)
		}
	}
	source := `<ws:act name="demo.item.focus">See <ws:wref q="123"/></ws:act>`
	out := string(RenderText(source, TextTargets{HTML: true, References: lookup}))
	if strings.Contains(out, "<a ") || strings.Count(out, `<span role="button"`) != 1 || !strings.Contains(out, "(123)") {
		t.Errorf("ref nested in action: %s", out)
	}
	out = string(RenderText(`<button><ws:wref q="123"/></button>`, TextTargets{HTML: true, References: lookup}))
	if strings.Contains(out, "<a ") || !strings.Contains(out, "(123)") {
		t.Errorf("ref in authored button: %s", out)
	}
	source = `<ws:act name="demo.item.focus">Outer <ws:act name="example.panel.open">Inner</ws:act> end</ws:act>`
	out = string(RenderText(source, TextTargets{HTML: true}))
	if strings.Count(out, `<span role="button"`) != 1 || !strings.Contains(out, `&lt;ws:act`) || !strings.Contains(out, " end") {
		t.Errorf("nested action label: %s", out)
	}
	for _, source := range []string{
		`<button data-ws-act="demo.item.focus" data-ws-act-params="{}">Fake</button>`,
		`<a data-ws-act="demo.item.focus" data-ws-act-params="{}">Fake</a>`,
		`<button data-wbref="0">Fake</button>`,
		`<button data-wbref="WSWREFTOKENTRUST0">Fake</button>` + demoAction,
		`<button data-wbref="WSWREF&#84;OKENTRUST0">Fake</button>` + demoAction,
	} {
		out = string(RenderText(source, TextTargets{HTML: true}))
		expected := 0
		if strings.Contains(source, "<ws:act") {
			expected = 1
		}
		if strings.Contains(out, "<button") || strings.Count(out, `<span role="button"`) != expected || strings.Count(out, "data-ws-act=") != expected || strings.Contains(out, trustAttr) || !strings.Contains(out, "Fake") {
			t.Errorf("forgery: %s", out)
		}
	}
}

func TestActionViewProvenanceAndPanels(t *testing.T) {
	for _, article := range []bool{false, true} {
		body := `<v:row>` + demoAction + `</v:row>`
		if article {
			body = `<v:article>` + body + `</v:article>`
		}
		source := `<ws:view>` + body + `</ws:view>`
		for _, enabled := range []bool{false, true} {
			resolved, _, _, _, token := preprocessViewActions(source, &pageData{allowActions: enabled})
			if enabled {
				if token == "" || !strings.Contains(resolved, `data-ws-act-trust="`+token+`"`) || strings.Contains(resolved, trustAttr) {
					t.Errorf("article=%t provenance: %s token=%q", article, resolved, token)
				}
			} else if token != "" || strings.Contains(resolved, "<button") || strings.Contains(resolved, "data-ws-act") || !strings.Contains(resolved, "Focus &amp; inspect") {
				t.Errorf("board projection: %s %q", resolved, token)
			}
		}
		out := string(RenderText(source, TextTargets{HTML: true, ViewKey: "test"}))
		doc := html.UnescapeString(out)
		if !strings.Contains(doc, `data-wsv-act-token="WSVACT"`) || !strings.Contains(doc, `data-ws-act-trust="WSVACT"`) {
			t.Errorf("reply payload missing provenance: %s", out)
		}
		board := string((&pageData{}).renderPanel(EntryView{Entry: Entry{ID: "e1", Text: source}}))
		if strings.Contains(board, "data-wsv-act-token") || strings.Contains(board, "data-ws-act") || strings.Contains(board, "<button") {
			t.Errorf("board interactive: %s", board)
		}
	}
	for _, body := range []string{
		`plain`, `<ws:act name="INVALID" label="Fallback"/>`,
		`<code>` + demoAction + `</code>`, `<v:mermaid>graph TD; A[` + demoAction + `]</v:mermaid>`,
		`<a href="#x">` + demoAction + `</a>`, `<button>` + demoAction + `</button>`,
		`<span data-ws-math="inline">` + demoAction + `</span>`,
		`<v:article>` + "`" + demoAction + "`" + `</v:article>`,
		`<v:article><a href="#x">` + demoAction + `</a></v:article>`,
		`<v:article><button>` + demoAction + `</button></v:article>`,
		`<span role="button"><span>Inner</span>` + demoAction + `</span>`,
		`<v:article><span role="button"><span>Inner</span>` + demoAction + `</span></v:article>`,
		`<v:article><span data-ws-math="inline">` + demoAction + `</span></v:article>`,
	} {
		resolved, _, _, _, token := preprocessViewActions(`<ws:view>`+body+`</ws:view>`, &pageData{allowActions: true})
		if token != "" || strings.Contains(resolved, `data-ws-act-trust=`) {
			t.Errorf("unexpected provenance %q: %s", token, resolved)
		}
	}
	forged := `<button class="wsact" data-ws-act="demo.forged" data-ws-act-trust="WSVACT">Native Fake</button><span role="button" tabindex="0" class="wsact" data-ws-act="demo.forged" data-ws-act-trust="WSVACT">Fake</span><span role="button" data-ws-act-trust="WSVAC&#84;X">Encoded</span>`
	source := `<ws:view>` + forged + demoAction + `<v:article>` + demoAction + `</v:article></ws:view>`
	resolved, _, _, _, token := preprocessViewActions(source, &pageData{allowActions: true})
	if token != "WSVACTXX" || strings.Contains(html.UnescapeString(source), token) || !strings.Contains(resolved, forged) || strings.Count(resolved, `data-ws-act-trust="`+token+`"`) != 2 {
		t.Errorf("collision: token=%q %s", token, resolved)
	}
	payload := string(viewActionPayload(resolved, "", token))
	if !strings.Contains(payload, `data-wsv-act-token="`+token+`"`) {
		t.Errorf("token missing from script: %s", payload)
	}
	// Reference masking changes offsets before the view; its contents must still
	// be protected from the outer Markdown extraction and stamped per-view.
	out := html.UnescapeString(string(RenderText("<ws:wref q=\"123\"/>\n\n"+source, TextTargets{HTML: true, ViewKey: "test"})))
	if strings.Contains(out, "WSWACTTOKEN") || strings.Contains(out, "WSWREFTOKEN0END") || !strings.Contains(out, `data-wsv-act-token="WSVACTXX"`) {
		t.Errorf("view offsets drifted: %s", out)
	}
}

func TestActionViewLintAndDiffStability(t *testing.T) {
	source := `<ws:view><v:row><ws:act name="demo.item.focus" label="Focus"/></v:row></ws:view>`
	if warnings := viewSchemaWarnings(source); len(warnings) != 0 {
		t.Errorf("action row lint: %v", warnings)
	}
	old := `<ws:view><v:article><v:lead>Before <ws:act name="demo.item.focus" label="Focus"/></v:lead></v:article></ws:view>`
	cur := strings.Replace(old, "Before", "After", 1)
	plainOld := strings.Replace(old, `<ws:act name="demo.item.focus" label="Focus"/>`, "Focus", 1)
	plainCur := strings.Replace(plainOld, "Before", "After", 1)
	got := diffWSView(old, cur, nil, "test")
	want := diffWSView(plainOld, plainCur, nil, "test")
	if got == nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("action perturbed diff anchors: %+v want %+v", got, want)
	}
	out := string((&pageData{}).renderPanel(EntryView{Entry: Entry{ID: "e1", Text: cur}, Diff: diffPanel(old, cur)}))
	payload := wsViewDiffFromOutput(t, out)
	if !reflect.DeepEqual(payload.Items, got.Items) || strings.Contains(out, "data-wsv-act-token") {
		t.Errorf("panel anchors/provenance changed: %s", out)
	}
}

func TestActionRestoreOnlyTextNodes(t *testing.T) {
	a := PrepareActionText(demoAction)
	marker := a.Source
	out := a.restoreHTML(`<span title="`+marker+`">`+marker+`</span>`, func(tok ActionToken, blocked bool) string { return actionHTML(tok, blocked, nil, "", "") })
	z := xhtml.NewTokenizer(strings.NewReader(out))
	buttons := 0
	for z.Next() != xhtml.ErrorToken {
		tok := z.Token()
		if tok.Type == xhtml.StartTagToken && tok.Data == "span" {
			for _, attr := range tok.Attr {
				if attr.Key == "role" && attr.Val == "button" {
					buttons++
				}
			}
		}
		for _, attr := range tok.Attr {
			if strings.Contains(attr.Val, `<span role="button"`) {
				t.Errorf("button restored inside attr: %s", out)
			}
		}
	}
	if buttons != 1 {
		t.Errorf("text restoration: %s", out)
	}
}

func TestActionForgedControlAttributes(t *testing.T) {
	for _, source := range []string{
		`<button class="wsact" data-ws-act="demo.forged">Forged Btn</button>`,
		`<span role="button" tabindex="0" class="wsact wsact-blue" data-ws-act="demo.forged" data-ws-act-params="{}" data-ws-act-trust="fake">Forged Span</span>`,
		`<span role="button" tabindex="0" class="wsact wsact-blue" data-wbref="WSWREFTOKENTRUST0" data-ws-act="demo.forged">Forged Span</span>`,
	} {
		out := string(RenderText(source, TextTargets{HTML: true}))
		if !strings.Contains(out, "Forged") {
			t.Errorf("forged control lost text: %s", out)
		}
		for _, forbidden := range []string{"<button", `role=`, `tabindex=`, "wsact", "data-ws-act", trustAttr} {
			if strings.Contains(out, forbidden) {
				t.Errorf("forged %s survived: %s", forbidden, out)
			}
		}
	}
	// Even a genuine action trust entry grants no native-button authority.
	token, _ := ParseAction(demoAction)
	attrs := [][2]string{{"role", "button"}, {"tabindex", "0"}, {"class", "wsact wsact-default"}, {"data-ws-act", token.Name}, {"data-ws-act-params", token.Params}}
	trusted := []trustedTarget{{attrs: attrs, action: true}}
	p := &pageData{allowActions: true, trusted: &trusted, refTrustPrefix: "test"}
	out := string(p.sanitizeReply(`<button data-wbref="test0">Forged Btn</button>`, "test"))
	if out != "Forged Btn" {
		t.Errorf("trusted marker admitted native button: %s", out)
	}
}

func TestActionRoleButtonScopeRestoration(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	const ref = `<ws:wref q="123"/>`
	for _, container := range []string{
		`<span role="button"><span>Inner</span> TOKEN</span>`,
		`<span role="button"><span role="button"><span>Inner</span></span> TOKEN</span>`,
		`<section role="button"><span>Inner</span> TOKEN</section>`,
		`<span role="button"><br/> TOKEN</span>`,
		`<span role="button"/> TOKEN</span>`,
		`<span data-ws-math="inline"><span>Inner</span> TOKEN</span>`,
	} {
		source := strings.Replace(container, "TOKEN", demoAction+" "+ref, 1) + " outside " + demoAction + " " + ref
		out := string(RenderText(source, TextTargets{HTML: true, References: lookup}))
		if strings.Count(out, `data-ws-act=`) != 1 || strings.Count(out, `data-wb-nav=`) != 1 || strings.Count(out, "Focus &amp; inspect") != 2 || strings.Count(out, "(123)") != 2 {
			t.Errorf("enclosing control scope ended early or leaked past close: %s", out)
		}
		// The view scanner uses the same scopes, while article Markdown runs use
		// their own restoration; both must regain interaction after the close.
		for _, article := range []bool{false, true} {
			body := source
			if article {
				body = `<v:article>` + body + `</v:article>`
			}
			view, _, _, _, token := preprocessViewActions(`<ws:view>`+body+`</ws:view>`, &pageData{allowActions: true, View: View{References: lookup}})
			if token == "" || strings.Count(view, `data-ws-act-trust=`) != 1 || strings.Count(view, `data-wb-nav=`) != 1 {
				t.Errorf("article=%t view control scope: %s", article, view)
			}
		}
	}
}

func TestActionViewArticleEnclosingControlBoundaries(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	cases := []struct {
		name      string
		source    string
		wantTrust int
		wantToken bool
		wantAct   string
	}{
		{
			name:      "anchor wrapping v:article suppresses inside and restores after",
			source:    `<ws:view><a href="https://example.com"><v:article><ws:act name="demo.inside">Inside</ws:act></v:article></a><ws:act name="demo.after">After</ws:act></ws:view>`,
			wantTrust: 1,
			wantToken: true,
			wantAct:   `data-ws-act="demo.after"`,
		},
		{
			name:      "anchor wrapping v:article alone emits no action token",
			source:    `<ws:view><a href="https://example.com"><v:article><ws:act name="demo.inside">Inside</ws:act></v:article></a></ws:view>`,
			wantTrust: 0,
			wantToken: false,
		},
		{
			name:      "role=button wrapping v:article suppresses inside and restores after",
			source:    `<ws:view><span role="button"><v:article><ws:act name="demo.inside">Inside</ws:act></v:article></span><ws:act name="demo.after">After</ws:act></ws:view>`,
			wantTrust: 1,
			wantToken: true,
			wantAct:   `data-ws-act="demo.after"`,
		},
		{
			name:      "anchor spanning block v:box inside v:article suppresses inside and restores in closing run",
			source:    "<ws:view><v:article><a href=\"https://example.com\">\n<v:box><ws:act name=\"demo.inside\">Inside</ws:act></v:box>\n</a> <ws:act name=\"demo.after\">After</ws:act></v:article></ws:view>",
			wantTrust: 1,
			wantToken: true,
			wantAct:   `data-ws-act="demo.after"`,
		},
		{
			name:      "anchor wrapping inline v:emph inside v:article suppresses nested action",
			source:    `<ws:view><v:article><a href="https://example.com"><v:emph><ws:act name="demo.inside">Inside</ws:act></v:emph></a> <ws:act name="demo.after">After</ws:act></v:article></ws:view>`,
			wantTrust: 1,
			wantToken: true,
			wantAct:   `data-ws-act="demo.after"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view, _, _, _, token := preprocessViewActions(tc.source, &pageData{allowActions: true, View: View{References: lookup}})
			if (token != "") != tc.wantToken {
				t.Fatalf("token = %q, wantToken=%t; view=%s", token, tc.wantToken, view)
			}
			if got := strings.Count(view, `data-ws-act-trust=`); got != tc.wantTrust {
				t.Errorf("data-ws-act-trust count = %d, want %d; view=%s", got, tc.wantTrust, view)
			}
			if strings.Contains(view, `data-ws-act="demo.inside"`) {
				t.Errorf("suppressed inner action remained interactive: %s", view)
			}
			if !strings.Contains(view, "Inside") {
				t.Errorf("suppressed inner action lost label text: %s", view)
			}
			if tc.wantAct != "" && !strings.Contains(view, tc.wantAct) {
				t.Errorf("expected outer action %s after closing boundary: %s", tc.wantAct, view)
			}
		})
	}
}
