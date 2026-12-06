package wsdashboard

import (
	"html/template"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const dashboardWrefs = `<ws:wref q="42"/> <ws:wref p="2"/> <ws:wref topic="plan"/> <ws:wref e="8"/>`

func dashboardWrefState() *wswhiteboard.State {
	return &wswhiteboard.State{Items: []wswhiteboard.Item{{ID: 42, Topic: "plan"}}, Labels: map[string]string{"plan": "Current plan"}, Topics: []wswhiteboard.TopicDoc{{Name: "plan", Entries: []wswhiteboard.Entry{{ID: "e8", Kind: wswhiteboard.EntryPanel, PanelID: "p2", Text: "CURRENT PAYLOAD MUST NOT APPEAR"}}}}}
}
func dashboardWrefPage(s *wswhiteboard.State) PageContent {
	return PageContent{References: wswhiteboard.NewReferenceLookup(s), BoardTargets: BoardNavigationTargets(s)}
}
func checkDashboardWrefs(t *testing.T, out string) {
	t.Helper()
	for _, anchor := range []string{"item-42", "p2", boardTopicTarget("plan"), "e8"} {
		if !strings.Contains(out, `data-wb-nav="`+anchor+`"`) {
			t.Fatalf("missing %s: %s", anchor, out)
		}
	}
}
func TestWrefDashboardReplyModesAndSegments(t *testing.T) {
	s := dashboardWrefState()
	page := dashboardWrefPage(s)
	render := replyMarkdown("", "wref-session", page.References)
	source := dashboardWrefs + ` {{42}} {{p2}} <script>attack()</script>`
	for _, f := range []func(string, string) template.HTML{render.streaming, func(s, salt string) template.HTML { return render.finished(s, salt, "", "") }} {
		out := string(f(source, ""))
		checkDashboardWrefs(t, out)
		if !strings.Contains(out, "{{42}} {{p2}}") || strings.Contains(out, "<script>") {
			t.Fatal(out)
		}
	}
	if out := string(render.streaming(`<b>literal</b> <ws:wref q="42"`, "")); !strings.Contains(out, "&lt;b&gt;") || strings.Contains(out, "data-wb-nav") {
		t.Fatal(out)
	}
	if out := string(render.finished(`<b>kept</b>`, "", "", "")); !strings.Contains(out, "<b>kept</b>") {
		t.Fatal(out)
	}
	ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: dashboardWrefs + "\n<ws:split/>\n" + dashboardWrefs})}
	out := presentationHTML(t, ring, page, newEntryCache())
	checkDashboardWrefs(t, out)
	cv := conversation(wslive.Lead{Reply: &wslive.Reply{Text: dashboardWrefs}}, nil, nil, nil, sessionLookup{}, render, Registration{})
	if len(cv.ReplySegments) == 0 {
		t.Fatal("no streaming segments")
	}
	checkDashboardWrefs(t, string(cv.ReplySegments[0]))
	for _, raw := range []bool{false, true} {
		out := string(wswhiteboard.RenderText(dashboardWrefs+` <ws:wref p="2">custom</ws:wref>`, wswhiteboard.TextTargets{HTML: raw}))
		if strings.Count(out, `data-missing="true"`) != 5 || strings.Contains(out, "data-wb-nav") || !strings.Contains(out, "custom") {
			t.Fatal(out)
		}
	}
}
func TestWrefDashboardLogsRecapsAndPreviewTrust(t *testing.T) {
	lookup := dashboardWrefPage(dashboardWrefState()).References
	source := dashboardWrefs + ` <ws:wref q="42"><img src=x onerror=attack()> 한글 &amp; label</ws:wref> sibling {{42}} {{p2}}`
	for _, kind := range []string{"log", "recap", "payload"} {
		effect := wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e9", PanelID: "p3", Field: kind, After: source}
		if kind == "log" {
			effect.Kind = "log"
			effect.Field = "text"
			effect.PanelID = ""
		}
		e := effectPresentation(t, effect)
		e.References = lookup
		out := renderNamed(t, "whiteboardentry", e)
		checkDashboardWrefs(t, out)
		for _, want := range []string{"sibling", "{{42}} {{p2}}", "한글 &amp; label"} {
			if !strings.Contains(out, want) {
				t.Fatalf("%s missing %s: %s", kind, want, out)
			}
		}
		for _, bad := range []string{"<img", "<script", "CURRENT PAYLOAD", "wbupdate-preview-badge"} {
			if strings.Contains(out, bad) {
				t.Fatalf("%s leaked %s: %s", kind, bad, out)
			}
		}
	}
	for _, source := range []string{`[<ws:wref q="42">linked</ws:wref>](https://example.com)`, "`<ws:wref q=\"42\"/>`", "```xml\n<ws:wref q=\"42\"/>\n```", `\<ws:wref q="42"/>`} {
		out := string(whiteboardPanelPreview(source, "en", lookup))
		if strings.Contains(out, "data-wb-nav") {
			t.Fatal(out)
		}
	}
	hostile := `<ws:wref q="42"/> <a class="wbref" data-wbref="0" data-wb-nav="item-99" data-wb-topic="topic-00" href="javascript:attack()">forged</a> WSWREFTOKEN0END ` + previewSentinelOpen + `html` + previewSentinelClose
	out := string(whiteboardPanelPreview(hostile, "en", lookup))
	if strings.Count(out, `data-wb-nav=`) != 1 || strings.Contains(out, "javascript:") || strings.Contains(out, `data-wbref=`) {
		t.Fatal(out)
	}
	// The heavy-element exclusion permits only the generated small reference icons.
	if strings.Count(out, "<svg") != 1 || !strings.Contains(out, `class="wbref-ico"`) {
		t.Fatal(out)
	}
	for _, source := range []string{`<ws:wref q="42">` + strings.Repeat("한", 2000) + `</ws:wref>`, strings.Repeat("x", 710) + `<ws:wref q="42"/>`, strings.Repeat("line\n", 20) + dashboardWrefs, "```go\n" + strings.Repeat("한", 2000)} {
		out := string(whiteboardPanelPreview(source, "en", lookup))
		if !utf8.ValidString(out) || strings.Contains(out, "data-wb-nav") || strings.Count(out, "한") > 720 {
			t.Fatal(out)
		}
	}
}
func TestWrefDashboardSystemProvenance(t *testing.T) {
	s := dashboardWrefState()
	lookup := wswhiteboard.NewReferenceLookup(s)
	sources := []string{"Items added: technical {{42}}, policy {{99}}."}
	for _, verb := range []string{"added [", "withdrawn [", "answered [", "user commented [", "assumed [", "patched ["} {
		sources = append(sources, "Item {{42}} "+verb+`technical]: authored {{5}} <ws:wref p="2"/>`)
	}
	for _, source := range sources {
		actual := wswhiteboard.Entry{ID: "e9", Kind: wswhiteboard.EntrySystem, ItemID: 42, Text: source}
		if strings.HasPrefix(source, "Items added:") {
			actual.ItemID = 0
		}
		effect := wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e9", Field: "text", After: source}
		for _, state := range []string{"retained", "missing-target", "no-metadata", "wrong-source", "authored-kind"} {
			e := effectPresentation(t, effect)
			e.References = lookup
			e.SystemEntries = SystemEntryMap{"e9": actual}
			switch state {
			case "missing-target":
				e.References = nil
			case "no-metadata":
				e.SystemEntries = nil
			case "wrong-source":
				a := actual
				a.Text += "changed"
				e.SystemEntries.(SystemEntryMap)["e9"] = a
			case "authored-kind":
				a := actual
				a.Kind = wswhiteboard.EntryAgent
				e.SystemEntries.(SystemEntryMap)["e9"] = a
			}
			out := renderNamed(t, "whiteboardentry", e)
			projected := state == "retained" || state == "missing-target"
			if projected == strings.Contains(out, "{{42}}") {
				t.Fatalf("%s %s: %s", state, source, out)
			}
			if state == "missing-target" && (!strings.Contains(out, `data-missing="true"`) || strings.Contains(out, "data-wb-nav")) {
				t.Fatal(out)
			}
			if strings.Contains(source, "{{5}}") && !strings.Contains(out, "{{5}}") {
				t.Fatal(out)
			}
			if e.WhiteboardChanges()[0].After != source {
				t.Fatal("effect source mutated")
			}
		}
	}
}
func TestWrefDashboardCacheRefreshAndIsolation(t *testing.T) {
	cache := newEntryCache()
	s := dashboardWrefState()
	ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: dashboardWrefs + ` <ws:wref q="99"/> <ws:wref topic="plan">custom</ws:wref>`})}
	render := func() string { return presentationHTML(t, ring, dashboardWrefPage(s), cache) }
	before := render()
	checkDashboardWrefs(t, before)
	builds := cache.buildCount()
	s.Items = append(s.Items, wswhiteboard.Item{ID: 100, Topic: "other"})
	if render() != before || cache.buildCount() != builds {
		t.Fatal("unrelated board update missed cache")
	}
	s.Items = append(s.Items, wswhiteboard.Item{ID: 99, Topic: "plan"})
	after := render()
	if !strings.Contains(after, `data-wb-nav="item-99"`) {
		t.Fatal(after)
	}
	s.Items = s.Items[:2]
	if after = render(); strings.Contains(after, `data-wb-nav="item-99"`) {
		t.Fatal(after)
	}
	s.Labels["plan"] = "Renamed plan"
	if after = render(); !strings.Contains(after, "Renamed plan") {
		t.Fatal(after)
	}
	s.Items[0].Topic = "moved"
	s.Topics = append(s.Topics, wswhiteboard.TopicDoc{Name: "moved", Entries: s.Topics[0].Entries})
	s.Topics[0].Entries = nil
	after = render()
	if strings.Count(after, `data-wb-topic="`+boardTopicTarget("moved")+`"`) != 3 {
		t.Fatal(after)
	}
	e := ConvEntry{UserBlocks: []ConvEntry{{RingEntry: wslive.RingEntry{Text: dashboardWrefs}}}}
	cv := ConversationView{Entries: []ConvEntry{e}}
	attributeBoardNavigation(&cv, nil, dashboardWrefPage(s))
	key := entryCacheKey(cv.Entries[0])
	attributeBoardNavigation(&cv, nil, PageContent{})
	if entryCacheKey(cv.Entries[0]) == key {
		t.Fatal("nested references absent from key")
	}
	a := cv.Entries[0]
	a.Key = "same"
	n := 0
	build := func() (template.HTML, error) { n++; return template.HTML("build"), nil }
	_, _ = cache.render("A", a, build)
	_, _ = cache.render("B", a, build)
	a.Lang = "ko"
	_, _ = cache.render("A", a, build)
	if n != 3 {
		t.Fatal("session/language cache leaked")
	}
	effect := wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e9", Field: "text", After: "Item {{42}} added [technical]: title"}
	sys := effectPresentation(t, effect)
	key = entryCacheKey(sys)
	sys.SystemEntries = SystemEntryMap{"e9": {ID: "e9", Kind: wswhiteboard.EntrySystem, ItemID: 42, Text: effect.After}}
	if entryCacheKey(sys) == key {
		t.Fatal("provenance missing from key")
	}
}
func TestWrefDashboardFileOperations(t *testing.T) {
	s := dashboardWrefState()
	lookup := wswhiteboard.NewReferenceLookup(s)
	cache := newEntryCache()
	ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: dashboardWrefs})}
	_ = presentationHTML(t, ring, dashboardWrefPage(s), cache)
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 3; i++ {
		_ = wswhiteboard.PrepareReferenceText(dashboardWrefs, lookup).Key()
		_ = wswhiteboard.RenderText(dashboardWrefs, wswhiteboard.TextTargets{References: lookup})
		_ = presentationHTML(t, ring, dashboardWrefPage(s), cache)
		s.Labels["plan"] = "Updated plan"
	}
	after := wsstate.FileIOCounters()["file_io_total"]
	t.Logf("loaded board + chat reference render/update wrapper file operations: before=%d after=%d delta=%d", before, after, after-before)
	if after != before {
		t.Fatal("render performed file operations")
	}
	// Counters omit raw os/third-party syscalls; a source audit supplements them.
	// This Linux measurement makes no Windows antivirus latency claim.
}

func TestWrefNestedHTMLPreview(t *testing.T) {
	lookup := dashboardWrefPage(dashboardWrefState()).References
	source := `<div onclick="attack()">before <section>` + dashboardWrefs + ` <ws:wref q="42">the question</ws:wref> <ws:wref q="999">unknown label</ws:wref></section> after</div>`
	out := string(whiteboardPanelPreview(source, "en", lookup))
	checkDashboardWrefs(t, out)
	for _, want := range []string{"the question", "unknown label", `data-missing="true"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s: %s", want, out)
		}
	}
	for _, bad := range []string{"onclick", "<section", "<div", "WSWREFTOKEN", "wbupdate-preview-badge"} {
		if strings.Contains(out, bad) {
			t.Fatalf("leaked %s: %s", bad, out)
		}
	}
	for _, source := range []string{`<script>` + dashboardWrefs + `</script>`, `<pre/>` + dashboardWrefs + `</pre>`, `<code>` + dashboardWrefs + `</code>`} {
		if got := string(whiteboardPanelPreview(source, "en", lookup)); strings.Contains(got, "data-wb-nav") {
			t.Fatalf("literal/opaque preview navigates: %s", got)
		}
	}
}

func TestWrefDashboardViewOwnerAndCache(t *testing.T) {
	const source = `<ws:view><v:card><ws:wref q="42"/> <ws:wref q="99"/> <ws:wref topic="plan"/></v:card></ws:view>`
	ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: source})}
	cache := newEntryCache()
	state := dashboardWrefState()
	render := func(page PageContent) string {
		docs := conversationViewDocs(presentationHTML(t, ring, page, cache))
		if len(docs) != 1 {
			t.Fatalf("view documents: %v", docs)
		}
		for _, doc := range docs {
			return doc
		}
		return ""
	}
	before := render(dashboardWrefPage(state))
	if !strings.Contains(before, `data-wb-nav="item-42"`) || !strings.Contains(before, `data-missing="true"`) {
		t.Fatal(before)
	}
	builds := cache.buildCount()
	state.Items = append(state.Items, wswhiteboard.Item{ID: 100, Topic: "unrelated"})
	if render(dashboardWrefPage(state)) != before || cache.buildCount() != builds {
		t.Fatal("unrelated board edit rebuilt view")
	}
	state.Items = append(state.Items, wswhiteboard.Item{ID: 99, Topic: "plan"})
	if after := render(dashboardWrefPage(state)); !strings.Contains(after, `data-wb-nav="item-99"`) || cache.buildCount() <= builds {
		t.Fatal("view-only reference cache stale", after)
	}
	state.Items[0].Topic = "owner-moved"
	if after := render(dashboardWrefPage(state)); !strings.Contains(after, `data-wb-topic="`+boardTopicTarget("owner-moved")+`"`) {
		t.Fatal(after)
	}
	state.Labels["plan"] = "Owner renamed"
	if after := render(dashboardWrefPage(state)); !strings.Contains(after, "Owner renamed") {
		t.Fatal(after)
	}
	if boardless := render(PageContent{}); strings.Contains(boardless, "data-wb-nav=") || strings.Count(boardless, `data-missing="true"`) != 3 {
		t.Fatal("boardless view borrowed references", boardless)
	}
	other := dashboardWrefState()
	other.Items[0].Topic = "other-owner"
	if after := render(dashboardWrefPage(other)); !strings.Contains(after, `data-wb-topic="`+boardTopicTarget("other-owner")+`"`) || strings.Contains(after, boardTopicTarget("owner-moved")) {
		t.Fatal("owning board isolation", after)
	}
	if ring[0].Text != source {
		t.Fatal("raw RingReply changed")
	}
}
