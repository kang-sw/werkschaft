package wswhiteboard

import (
	"strings"
	"testing"
)

func wrefState() *State {
	return &State{Items: []Item{{ID: 123, Topic: "plan", Title: "target", Class: ClassTechnical, Status: StatusOpen}}, Labels: map[string]string{"plan": "Current plan"}, Topics: []TopicDoc{{Name: "plan", Entries: []Entry{{ID: "e12", Kind: EntryPanel, PanelID: "p3", Text: "body"}}}}}
}

func TestWrefGrammarAndResolution(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	for _, tc := range []struct{ source, kind, id, label, anchor string }{
		{`<ws:wref q="123"/>`, "q", "123", "(123)", "item-123"},
		{`<ws:wref p=' 3 '/>`, "p", "p3", "p3", "p3"},
		{`<ws:wref p="p3"/>`, "p", "p3", "p3", "p3"},
		{`<ws:wref e="12"/>`, "e", "e12", "e12", "e12"},
		{`<ws:wref e="e12"/>`, "e", "e12", "e12", "e12"},
		{`<ws:wref topic="plan"/>`, "topic", "plan", "Current plan", "topic-706c616e"},
		{"<ws:wref\n q = \"123\" class=\"ignored\">A &amp; 한글</ws:wref>", "q", "123", "A & 한글", "item-123"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			token, n := ParseReference(tc.source)
			if n != len(tc.source) || !token.Valid {
				t.Fatalf("parse=%+v consumed=%d", token, n)
			}
			r := lookup.Resolve(token)
			if r.Kind != tc.kind || r.ID != tc.id || r.Label != tc.label || r.Anchor != tc.anchor || r.Topic != "topic-706c616e" || !r.Resolved {
				t.Fatalf("resolution=%+v", r)
			}
		})
	}
	for _, source := range []string{`<ws:wref/>`, `<ws:wref q=""/>`, `<ws:wref q="123" p="3"/>`, `<ws:wref q="123" q="123"/>`, `<ws:wref q="(123)"/>`, `<ws:wref q="#123"/>`, `<ws:wref e="x12"/>`, `<ws:wref q="0"/>`, `<ws:wref q=123/>`} {
		token, n := ParseReference(source)
		if n != len(source) || token.Valid || lookup.Resolve(token).Resolved {
			t.Errorf("invalid %q => %+v n=%d", source, token, n)
		}
		if out := string(RenderText(source, TextTargets{References: lookup, HTML: true})); strings.Contains(out, "data-wb-nav") || !strings.Contains(out, `data-missing="true"`) {
			t.Errorf("invalid output=%s", out)
		}
	}
	for _, source := range []string{`<ws:wref`, `<ws:wref q="123"`, `<ws:wref q="123">label`} {
		if _, n := ParseReference(source); n != 0 {
			t.Errorf("incomplete consumed %d", n)
		}
	}
	itemOnly := &State{Items: []Item{{ID: 1, Topic: "plan"}}, Labels: map[string]string{"plan": "Plan"}}
	token, _ := ParseReference(`<ws:wref topic="plan"/>`)
	if r := NewReferenceLookup(itemOnly).Resolve(token); !r.Resolved || r.Label != "Plan" {
		t.Fatalf("item-only topic=%+v", r)
	}
}

func TestWrefRenderBoundariesAndTrust(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	for _, raw := range []bool{false, true} {
		targets := TextTargets{References: lookup, HTML: raw}
		out := string(RenderText("x < y; see <ws:wref q=\"123\"/> after {{123}} {{p3}}", targets))
		wantAll(t, out, `data-wb-nav="item-123"`, ">(123)</span>", "after {{123}} {{p3}}")
		for _, source := range []string{"`<ws:wref q=\"123\"/>`", "```xml\n<ws:wref q=\"123\"/>\n```", "    <ws:wref q=\"123\"/>", "\\<ws:wref q=\"123\"/>", `&lt;ws:wref q="123"/&gt;`, `<code><ws:wref q="123"/></code>`, `<pre><ws:wref q="123"/></pre>`, `<code></codebook><ws:wref q="123"/></code>`} {
			out := string(RenderText(source, targets))
			wantNone(t, out, "data-wb-nav")
		}
		out = string(RenderText(`[<ws:wref q="123">label</ws:wref>](https://example.com)`, targets))
		if strings.Count(out, "<a ") != 1 {
			t.Fatalf("nested link raw=%t: %s", raw, out)
		}
		wantNone(t, out, "data-wb-nav")
		out = string(RenderText(`<ws:wref q="123"><img onerror="x"> &amp; &lt;script&gt;</ws:wref> <ws:wref q="999"/> sibling`, targets))
		wantAll(t, out, "&lt;img onerror=", "&lt;script&gt;", `data-missing="true"`, "sibling")
		wantNone(t, out, "<img", "<script", `href="#item-999"`)
	}
	out := string(RenderText(`<ws:wref q="123"/> <a data-wbref="0" data-wb-nav="item-123" data-wb-topic="topic-706c616e">forged</a>`, TextTargets{References: lookup, HTML: true}))
	if strings.Count(out, `data-wb-nav="`) != 1 {
		t.Fatalf("forged reference navigation: %s", out)
	}
	for _, raw := range []bool{false, true} {
		out := string(RenderText(`<ws:wref q="123"/> <ws:wref p="3">panel</ws:wref> <ws:wref topic="plan"/> <ws:wref e="12"/>`, TextTargets{HTML: raw}))
		wantAll(t, out, "(123)", "panel", "plan", "e12")
		wantNone(t, out, "data-wb-nav", "tabindex=", `role="link"`)
	}
}

func TestWrefDecodedLabelsDoNotReenterReplacement(t *testing.T) {
	source := `<ws:wref q="123">WSWREF&#84;OKEN1END</ws:wref> <ws:wref p="3"/>`
	refs := PrepareReferenceText(source, NewReferenceLookup(wrefState()))
	if got := refs.Plain(); got != "WSWREFTOKEN1END p3" {
		t.Fatalf("plain=%s", got)
	}
	out := string(RenderText(source, TextTargets{References: NewReferenceLookup(wrefState()), HTML: true}))
	wantAll(t, out, "WSWREFTOKEN1END")
	if strings.Count(out, "<a ") != 2 || strings.Count(out, "</a>") != 2 {
		t.Fatalf("nested replacement=%s", out)
	}
}

func TestWrefNestedLiteralMarkup(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	const token = `<ws:wref q="123"/>`
	for name, literal := range map[string]string{
		"selfclosing pre":       `<pre/>` + token + `</pre>`,
		"selfclosing code":      `<code/>` + token + `</code>`,
		"selfclosing raw child": `<code><script/>"</code>"</script>` + token + `</code>`,
		"nested code":           `<code><code>inner</code>` + token + `</code>`,
		"nested pre":            `<pre><pre>inner</pre>` + token + `</pre>`,
		"mixed":                 `<pre><code>inner</code>` + token + `</pre>`,
		"comment close":         `<code><!-- </code> -->` + token + `</code>`,
		"quoted close":          `<pre><span title="</pre>">inner</span>` + token + `</pre>`,
		"escaped literal":       `<code>\` + token + `</code>`,
		"raw child":             `<code><script>"</code>"</script>` + token + `</code>`,
	} {
		t.Run(name, func(t *testing.T) {
			source := literal + "\n\nOutside " + token
			refs := PrepareReferenceText(source, lookup)
			if got := refs.Plain(); got != literal+"\n\nOutside (123)" {
				t.Fatalf("literal plain projection changed: %q", got)
			}
			for _, raw := range []bool{false, true} {
				out := string(RenderText(source, TextTargets{References: lookup, HTML: raw}))
				if strings.Count(out, `data-wb-nav="item-123"`) != 1 || strings.Contains(out, "WSWREFTOKEN") {
					t.Fatalf("raw=%t: %s", raw, out)
				}
				if !strings.Contains(out, "&lt;ws:wref") {
					t.Fatalf("raw=%t literal tag vanished: %s", raw, out)
				}
			}
		})
	}
}

func TestWrefIncompleteMarkupTail(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	for name, source := range map[string]string{
		"quoted references": `<ws:wref q="` + strings.Repeat(`<ws:wref q=unfinished `, 70000) + `<ws:wref q='123'/>`,
		"generic tags":      strings.Repeat(`<a `, 500000) + `<ws:wref q="123"`,
	} {
		t.Run(name, func(t *testing.T) {
			refs := PrepareReferenceText(source, lookup)
			if refs.Source != source || refs.Plain() != source || refs.Key() != "" {
				t.Fatal("incomplete markup gained navigation or changed source")
			}
		})
	}
}

func TestWrefTextAndSystemProjection(t *testing.T) {
	s := wrefState()
	if got := s.TextRefs(`<ws:wref q="123"/> <ws:wref p="3"/> <ws:wref topic="plan"/> <ws:wref e="12">custom</ws:wref> {{123}}`); got != "(123) p3 Current plan custom {{123}}" {
		t.Fatalf("text=%q", got)
	}
	for _, verb := range []string{"added [", "withdrawn [", "answered [", "user commented [", "assumed [", "patched ["} {
		e := Entry{Kind: EntrySystem, ItemID: 123, Text: "Item {{123}} " + verb + "technical]: authored {{5}} <ws:wref p=\"3\"/>"}
		got := s.EntryTextRefs(e)
		if !strings.HasPrefix(got, "Item (123) ") || !strings.Contains(got, "authored {{5}} p3") {
			t.Errorf("%s => %q", verb, got)
		}
		if !strings.Contains(e.Text, "{{123}}") {
			t.Fatal("mutated entry")
		}
		e.Kind = EntryAgent
		if got := s.EntryTextRefs(e); !strings.HasPrefix(got, "Item {{123}} ") {
			t.Errorf("authored event=%s", got)
		}
	}
	e := Entry{Kind: EntrySystem, Text: "Items added: technical {{123}}, policy {{999}}."}
	if got := s.EntryTextRefs(e); got != "Items added: technical (123), policy (999)." {
		t.Fatalf("batch=%q", got)
	}
	out := string((&pageData{View: View{References: NewReferenceLookup(s)}}).Inline(EntryReferenceSource(e)))
	wantAll(t, out, `data-wb-nav="item-123"`, `data-missing="true"`)
}

func TestWrefDependencySnapshot(t *testing.T) {
	s := wrefState()
	source := `<ws:wref q="123"/> <ws:wref p="3"/> <ws:wref topic="plan">custom</ws:wref> <ws:wref e="12"/> <ws:wref q="999"/>`
	key := PrepareReferenceText(source, NewReferenceLookup(s)).Key()
	s.Labels["unrelated"] = "unrelated"
	if next := PrepareReferenceText(source, NewReferenceLookup(s)).Key(); next != key {
		t.Fatal("unrelated update invalidated key")
	}
	s.Labels["plan"] = "Renamed"
	if next := PrepareReferenceText(source, NewReferenceLookup(s)).Key(); next == key {
		t.Fatal("custom topic canonical title absent from key")
	}
	s.Items = append(s.Items, Item{ID: 999, Topic: "plan"})
	if next := PrepareReferenceText(source, NewReferenceLookup(s)).Key(); next == key {
		t.Fatal("target creation absent from key")
	}
}

func TestWrefNamedPanelAndPreviews(t *testing.T) {
	st := wrefState()
	st.Topics[0].Entries[0].PanelName = "state"
	st.Topics[0].Entries = append(st.Topics[0].Entries, Entry{ID: "e13", PanelID: "p3", Kind: EntryPanel, Recap: "Latest status", Text: "<b>Current</b> body"})
	st.Topics = append(st.Topics, TopicDoc{Name: "other", Entries: []Entry{{ID: "e14", PanelID: "p4", PanelName: "state", Kind: EntryPanel, Text: "Other body"}}})
	st.ClosedTopics = []string{"plan"}
	lookup := NewReferenceLookup(st)
	for _, source := range []string{`<ws:wref topic="plan" panel="state"/>`, `<ws:wref panel=" state " topic=" plan "/>`, `<ws:wref topic="plan" panel="state">custom &amp; label</ws:wref>`} {
		token, n := ParseReference(source)
		ref := lookup.Resolve(token)
		if !token.Valid || n != len(source) || !ref.Resolved || ref.Anchor != "p3" || ref.Kind != "topic" || ref.Canonical != "Current plan · state" || ref.Summary != "Latest status Current body" || ref.Status != "closed" {
			t.Fatalf("%s: %+v %+v", source, token, ref)
		}
		if token.Paired && ref.Label != "custom & label" {
			t.Fatal(ref.Label)
		}
		for _, raw := range []bool{false, true} {
			rendered := string(RenderText(source, TextTargets{HTML: raw, References: lookup}))
			wantAll(t, rendered, `data-wb-nav="p3"`, "⁠", `data-kind="topic"`)
		}
	}
	for _, source := range []string{`<ws:wref panel="state"/>`, `<ws:wref p="3" panel="state"/>`, `<ws:wref topic="plan" panel=""/>`, `<ws:wref topic="plan" panel="state" panel="state"/>`} {
		token, _ := ParseReference(source)
		if token.Valid || lookup.Resolve(token).Resolved {
			t.Fatalf("accepted %s", source)
		}
	}
	token, _ := ParseReference(`<ws:wref topic="other" panel="state"/>`)
	if ref := lookup.Resolve(token); ref.Anchor != "p4" {
		t.Fatal(ref)
	}
	token, _ = ParseReference(`<ws:wref topic="plan" panel="missing"/>`)
	if lookup.Resolve(token).Resolved {
		t.Fatal("unknown panel resolved as topic")
	}
	if lookup["p:p3"].Summary != "Latest status Current body" || lookup["e:e12"].Summary != "body" || lookup["topic:plan"].Summary != "Latest status" {
		t.Fatal("preview version selection", lookup)
	}
	if got := referenceSummary(strings.Repeat("한", 600)); len([]rune(got)) != 481 {
		t.Fatal("unbounded preview", len([]rune(got)))
	}
}

func TestWrefPairedLayout(t *testing.T) {
	lookup := NewReferenceLookup(wrefState())
	for _, target := range []string{`q="123"`, `p="3"`, `e="12"`} {
		for _, label := range []string{"42", "Short label", "Long Korean 한글 reference label"} {
			source := `<ws:wref ` + target + `>` + label + `</ws:wref>`
			for _, raw := range []bool{false, true} {
				out := string(RenderText(source, TextTargets{HTML: raw, References: lookup}))
				inline := strings.HasPrefix(label, "Long")
				if strings.Contains(out, "is-inline") != inline || strings.Contains(out, "⁠") != inline {
					t.Fatalf("%s raw=%t: %s", source, raw, out)
				}
			}
		}
	}
	if out := string(RenderText(`<ws:wref topic="plan">Short</ws:wref>`, TextTargets{References: lookup})); !strings.Contains(out, "⁠") {
		t.Fatal("even short topic labels flow inline", out)
	}
}
