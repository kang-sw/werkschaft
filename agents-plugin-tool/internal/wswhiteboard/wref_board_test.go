package wswhiteboard

import (
	"bytes"
	"fmt"
	"html"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Integration expectations share the chip renderer, while grammar, trust and
// label tests in wref_test.go independently pin the public display contract.
func wrefQ(id int, topic string, serialized ...bool) string {
	return wrefExpected(string(RenderReference(Reference{Kind: "q", ID: fmt.Sprint(id), Label: FormatID(id), Anchor: fmt.Sprintf("item-%d", id), Topic: referenceTopic(topic), Resolved: true})), serialized)
}
func wrefPanel(id, topic string, serialized ...bool) string {
	return wrefExpected(string(RenderReference(Reference{Kind: "p", ID: id, Label: id, Anchor: id, Topic: referenceTopic(topic), Resolved: true})), serialized)
}

// HTML sanitizers serialize SVG empty elements with explicit closing tags.
func wrefExpected(source string, serialized []bool) string {
	if len(serialized) == 0 || !serialized[0] {
		return source
	}
	nodes, err := xhtml.ParseFragment(strings.NewReader(source), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		panic(err)
	}
	var out bytes.Buffer
	for _, n := range nodes {
		if err := xhtml.Render(&out, n); err != nil {
			panic(err)
		}
	}
	return out.String()
}

func TestWrefBoardEveryPipeline(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	p := &pageData{View: View{References: lookup}}
	source := `<ws:wref q="123"/> <ws:wref p="3"/> <ws:wref topic="plan">설계 &amp; plan</ws:wref> <ws:wref e="12"/> {{123}}`
	for name, out := range map[string]string{
		"Inline": string(p.Inline(source)), "TextInline": string(p.TextInline(source)),
		"Block": string(p.Block(source)), "itemField": string(p.itemField("<div>"+source+"</div>", "wref")),
		"rawBlock": string(p.renderDoc("<div>"+source+"</div>", nil)),
		"picked":   string((itemData{Page: p}).PickedChip(OptionView{Text: "<b>" + source + "</b>"})),
	} {
		t.Run(name, func(t *testing.T) {
			wantAll(t, out, `data-wb-nav="item-123"`, `data-wb-nav="p3"`, `data-wb-nav="topic-706c616e"`, `data-wb-nav="e12"`, "설계 &amp; plan", "{{123}}")
			wantNone(t, out, "WSWREFTOKEN", "data-wbref=", "<ws:wref")
		})
	}
	var parts strings.Builder
	for _, part := range p.Parts(source) {
		if part.HTML != "" {
			parts.WriteString(string(part.HTML))
		} else {
			parts.WriteString(html.EscapeString(part.Text))
		}
	}
	wantAll(t, parts.String(), wrefQ(123, "plan"), wrefPanel("p3", "plan"), "설계 &amp; plan", "{{123}}")
	if got := PlainHTML(source); got != "(123) p3 설계 & plan e12 {{123}}" {
		t.Fatalf("PlainHTML=%q", got)
	}
	if got := Plain(source); got != "(123) p3 설계 & plan e12 {{123}}" {
		t.Fatalf("Plain=%q", got)
	}
}

func TestWrefLiteralSourceIsVisible(t *testing.T) {
	const token = `<ws:wref q="123"/>`
	p := &pageData{View: View{References: NewReferenceLookup(wrefState())}}
	for name, source := range map[string]string{
		"span": "`" + token + "`", "fence": "```xml\n" + token + "\n```", "indented": "    " + token,
		"escaped": "\\" + token, "encoded": `&lt;ws:wref q="123"/&gt;`,
		"code": "<code>" + token + "</code>", "pre": "<pre>" + token + "</pre>",
		"paired code": `<pre><code><ws:wref p="3">custom &amp; title</ws:wref></code></pre>`,
	} {
		for _, raw := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/raw=%t", name, raw), func(t *testing.T) {
				out := string(RenderText(source, TextTargets{References: p.References, HTML: raw}))
				wantNone(t, out, "data-wb-nav=", "WSWREFTOKEN")
				// A non-navigating but vanished token is still a literal-boundary bug.
				wantAll(t, html.UnescapeString(out), "<ws:wref")
			})
		}
	}
	for _, source := range []string{"<code>" + token + "</code>", "<pre>" + token + "</pre>"} {
		wantAll(t, string(p.Inline(source)), "&lt;ws:wref")
		wantAll(t, PlainHTML(source), token)
	}
}

func TestWrefCompleteTokensAndEntityBoundary(t *testing.T) {
	targets := TextTargets{References: NewReferenceLookup(wrefState()), HTML: true}
	for _, source := range []string{`<ws:wreference q="123"/>`, `<ws:wref q="123"`, `<ws:wref q="123">pending`, `<ws:wref q="123"/>suffix`} {
		out := string(RenderText(source, targets))
		if strings.HasSuffix(source, "suffix") {
			wantAll(t, out, wrefQ(123, "plan", true), "suffix")
		} else {
			wantNone(t, out, "data-wb-nav=")
		}
	}
	out := string(RenderText(`<ws:wref q="&#49;23">&amp;lt;script&amp;gt; &lt;button onclick=&quot;x&quot;&gt;한글&lt;/button&gt;</ws:wref><b>after</b>`, targets))
	wantAll(t, out, `data-wb-nav="item-123"`, "&amp;lt;script&amp;gt;", "&lt;button onclick=", "after")
	wantNone(t, out, "<button", "<script")
	out = string(RenderText(`<div title='<ws:wref q="123"/>'>body</div><!-- <ws:wref q="123"/> -->`, targets))
	wantNone(t, out, "data-wb-nav=")
}

func TestWrefBoardFieldsAndRetainedEntries(t *testing.T) {
	s := wrefState()
	const ref = `<ws:wref q="123"/>`
	s.Items = append(s.Items,
		Item{ID: 124, Topic: "plan", Class: ClassPolicy, Title: "title " + ref, Options: []string{"option " + ref, "other"}, Recommendation: "a: rec " + ref, Rationale: "why <div>" + ref + "</div>", Links: []string{"link " + ref}, Status: StatusOpen},
		Item{ID: 125, Topic: "plan", Class: ClassPolicy, Title: "settled " + ref, Options: []string{"picked " + ref, "other"}, Answer: "a: reading " + ref, Status: StatusAnswered, Settled: 1},
	)
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e13", Kind: EntryAgent, Text: "log " + ref})
	out := render(t, BuildView(s, ViewInput{ReplyID: "wref", Layout: LayoutFull}))
	for _, prefix := range []string{"title ", "option ", "rec ", "link ", "settled ", "picked ", "reading ", "log "} {
		wantAll(t, out, prefix+wrefQ(123, "plan", prefix == "option " || prefix == "rec "))
	}
	wantAll(t, out, `<div>`+wrefQ(123, "plan", true)+`</div>`)
}

func TestWrefSystemEventsHistoricalAndMissing(t *testing.T) {
	s := wrefState()
	p := &pageData{View: View{References: NewReferenceLookup(s)}}
	for _, id := range []int{123, 999} {
		for _, verb := range []string{"added", "withdrawn", "answered", "user commented", "assumed", "patched"} {
			// Historical rows and current rows use the same metadata-aware projection.
			for _, historical := range []bool{false, true} {
				e := Entry{ID: "e40", Kind: EntrySystem, ItemID: id, Text: fmt.Sprintf(`Item {{%d}} %s [technical]: title {{5}} <ws:wref p="3"/>`, id, verb)}
				original := e.Text
				data := entryData{EntryView: EntryView{Entry: e, Historical: historical}, Page: p}
				out := string(data.ReferenceHTML())
				wantAll(t, out, "title {{5}}", wrefPanel("p3", "plan"))
				if id == 123 {
					wantAll(t, out, wrefQ(123, "plan"))
				} else {
					wantAll(t, out, `data-missing="true"`, "(999)")
					wantNone(t, out, `data-wb-nav="item-999"`)
				}
				if e.Text != original {
					t.Fatal("source changed during projection")
				}
			}
		}
	}
	for _, historical := range []bool{false, true} {
		e := Entry{ID: "e41", Kind: EntrySystem, Text: "Items added: technical {{123}}, policy {{999}}."}
		out := string((entryData{EntryView: EntryView{Entry: e, Historical: historical}, Page: p}).ReferenceHTML())
		wantAll(t, out, wrefQ(123, "plan"), `data-missing="true"`, "(999)")
		wantNone(t, out, `data-wb-nav="item-999"`)
		if got := s.EntryTextRefs(e); got != "Items added: technical (123), policy (999)." {
			t.Fatalf("coalesced text=%q", got)
		}
		if e.Text != "Items added: technical {{123}}, policy {{999}}." {
			t.Fatal("coalesced source changed")
		}
	}
	for _, e := range []Entry{
		{Kind: EntrySystem, ItemID: 124, Text: "Item {{123}} added [technical]: mismatch"},
		{Kind: EntrySystem, ItemID: 123, Text: "Item {{123}} invented [technical]: unknown"},
		{Kind: EntryAgent, ItemID: 123, Text: "Item {{123}} added [technical]: authored"},
		{Kind: EntrySystem, Text: "Items added: hostile {{123}}."},
	} {
		if got := EntryReferenceSource(e); got != e.Text {
			t.Fatalf("unattributed producer converted: %s", got)
		}
	}
}

func TestWrefCommandBodyPassThrough(t *testing.T) {
	for _, token := range []string{`<ws:wref q="123"/>`, `<ws:wref p="p3">paired 한글 &amp; label</ws:wref>`} {
		t.Run(token, func(t *testing.T) {
			command := `<wb:topic name="t"><wb:panel recap="panel">` + token + `</wb:panel><wb:log>` + token + `</wb:log><wb:add class="policy"><wb:title>` + token + `</wb:title><wb:option>` + token + `</wb:option><wb:option>other</wb:option><wb:why>` + token + `</wb:why><wb:recommend>a: ` + token + `</wb:recommend><wb:link>` + token + `</wb:link></wb:add></wb:topic>`
			cmds := mustParse(t, command)
			if len(cmds) != 3 {
				t.Fatalf("enclosing boundaries: %+v", cmds)
			}
			// The command decoder keeps its existing entity-decoding boundary.
			expected := html.UnescapeString(token)
			if cmds[0].Body != expected || cmds[1].Body != expected {
				t.Fatalf("leaf bodies=%+v", cmds)
			}
			s := &State{}
			mustApply(t, s, command)
			item := s.Items[0]
			if item.Title != expected || item.Options[0] != expected || item.Rationale != expected || item.Links[0] != expected || item.Recommendation != "a: "+expected {
				t.Fatalf("field source changed: %+v", item)
			}
			_, problems := Apply(&State{}, strings.Replace(command, "<wb:recommend>a: ", "<wb:recommend>", 1), Env{})
			if len(problems) == 0 {
				t.Fatal("recommendation without option prefix was accepted")
			}
		})
	}
}

func TestWrefTopicCacheTracksFoldedHistoryDependencies(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	history := ItemView{Title: `old <ws:wref topic="plan"/>`, Options: []OptionView{{Text: `<ws:wref p="3"/>`}}}
	topic := TopicView{Name: "history", Stream: EntryPage{Runs: []EntryRun{
		{Entry: EntryView{Item: &history}},
		{Systems: []EntryView{{Entry: Entry{Kind: EntrySystem, Text: "Items added: technical {{999}}."}}}},
	}}}
	key := func() string { return (&pageData{View: View{References: lookup}}).topicRevision(topic) }
	original := key()
	lookup["q:unrelated"] = Reference{Kind: "q", ID: "unrelated", Label: "unrelated", Resolved: true}
	if got := key(); got != original {
		t.Fatal("unrelated dependency invalidated topic")
	}
	changed := lookup["topic:plan"]
	changed.Label = "Renamed"
	lookup["topic:plan"] = changed
	if key() == original {
		t.Fatal("historical snapshot topic label absent from dependencies")
	}
	original = key()
	lookup["q:999"] = Reference{Kind: "q", ID: "999", Label: "(999)", Anchor: "item-999", Topic: referenceTopic("plan"), Resolved: true}
	if key() == original {
		t.Fatal("folded coalesced system dependency absent")
	}
}

func TestWrefEntityEncodedTrustCannotForgeNavigation(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	source := `<ws:wref q="123"/> <a data-wbref="&#87;SWREFTOKEN0ENDTRUST0" data-wb-nav="item-123">forged</a> <a data-wbref="&#87;SWREFTOKENTRUST0">forged exact</a>`
	p := &pageData{View: View{References: lookup}}
	for name, out := range map[string]string{
		"reply": string(RenderText(source, TextTargets{References: lookup, HTML: true})),
		"field": string(p.itemField(source, "forged")),
	} {
		if got := strings.Count(out, `data-wb-nav="`); got != 1 {
			t.Fatalf("%s forged navigation count=%d: %s", name, got, out)
		}
		wantNone(t, out, `data-wbref=`)
	}
}

// Large literal payloads exercise repeated comparisons and incomplete paired
// openers without changing which source is literal or where navigation starts.
func TestWrefLargeLiteralPayload(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	const token = `<ws:wref q="123"/>`
	for _, source := range []string{
		"<PRE><code>" + strings.Repeat(`< <1 <ws:wref q="123">`, 100000) + token + "</code></PRE> " + token,
		strings.Repeat("1 < 2 and <3 << ", 100000) + token,
	} {
		refs := PrepareReferenceText(source, lookup)
		want := strings.TrimSuffix(source, token) + "(123)"
		if got := refs.Plain(); got != want {
			t.Fatalf("large literal projection changed source: got %d bytes, want %d", len(got), len(want))
		}
	}
}

func BenchmarkWrefLiteralScanner(b *testing.B) {
	lookup := NewReferenceLookup(wrefState())
	for _, count := range []int{3000, 100000} {
		source := "<pre>" + strings.Repeat(`< <1 <ws:wref q="123">`, count) + "</pre>"
		b.Run(fmt.Sprint(len(source)), func(b *testing.B) {
			b.SetBytes(int64(len(source)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				PrepareReferenceText(source, lookup)
			}
		})
	}
}

func TestWrefTextConsumerCanonicalAndCustomLabels(t *testing.T) {
	s := wrefState()
	canonical := `<ws:wref q="123"/> <ws:wref p="3"/> <ws:wref topic="plan"/> <ws:wref e="12"/> {{123}}`
	if got := s.TextRefs(canonical); got != "(123) p3 Current plan e12 {{123}}" {
		t.Fatalf("canonical TextRefs=%q", got)
	}
	custom := `<ws:wref q="123">Q &amp; title</ws:wref> <ws:wref p="3">P 한글</ws:wref> <ws:wref topic="plan">Topic label</ws:wref> <ws:wref e="12">Entry label</ws:wref> {{123}}`
	want := "Q & title P 한글 Topic label Entry label {{123}}"
	for name, got := range map[string]string{"TextRefs": s.TextRefs(custom), "Plain": Plain(custom), "PlainHTML": PlainHTML(custom)} {
		if got != want {
			t.Fatalf("%s=%q", name, got)
		}
	}
}
