package wswhiteboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// legacyTopicRevision retains the complete pre-incremental implementation.
func legacyTopicRevision(p *pageData, t TopicView) string {
	if p.topicContext == "" {
		raw, _ := json.Marshal(struct {
			Lang, ReplyID string
			LazyHistory   bool
		}{p.Lang, p.ReplyID, p.LazyHistory})
		sum := sha256.Sum256(raw)
		p.topicContext = hex.EncodeToString(sum[:])
	}
	raw, _ := json.Marshal(t)
	h := sha256.New()
	h.Write([]byte(p.topicContext))
	h.Write(raw)
	referenceKey := func(source string) { h.Write([]byte(referenceDependencyKey(source, p.References))) }
	referenceKey(t.Doc)
	referenceKey(t.Recap)
	itemReferences := func(item ItemView) {
		referenceKey(item.Title)
		referenceKey(item.Answer)
		referenceKey(item.RecText)
		referenceKey(item.Rationale)
		for _, option := range item.Options {
			referenceKey(option.Text)
		}
		for _, source := range item.Links {
			referenceKey(source)
		}
	}
	for _, list := range [][]ItemView{t.Policy, t.Acks, t.Checks, t.Expanded, t.Collapsed} {
		for _, item := range list {
			itemReferences(item)
		}
	}
	entryReferences := func(e EntryView) {
		referenceKey(EntryReferenceSource(e.Entry))
		referenceKey(e.Recap)
		if e.Item != nil {
			itemReferences(*e.Item)
		}
	}
	for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
		for _, run := range page.Runs {
			entryReferences(run.Entry)
			for _, e := range run.Systems {
				entryReferences(e)
			}
		}
	}
	if p.MockupSrc != nil {
		for _, page := range append([]EntryPage{t.Stream}, t.Older...) {
			for _, run := range page.Runs {
				if run.Entry.Kind == EntryPanel && run.Entry.Mockup != nil {
					h.Write([]byte("\x00" + run.Entry.ID + "=" + p.MockupSrc(run.Entry.ID, run.Entry.Mockup.SHA256)))
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func legacyProjectionHash(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("whiteboard projection key: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func revisionPage() pageData {
	return pageData{View: View{
		Lang: "en", ReplyID: "fixture-reply", LazyHistory: true,
		References: ReferenceLookup{
			"topic:plan": {Kind: "topic", ID: "plan", Label: "Plan", Anchor: "topic-plan", Resolved: true},
			"q:999":      {Kind: "q", ID: "999", Label: "(999)", Anchor: "item-999", Resolved: true},
		},
		MockupSrc: func(id, sha string) string { return "/fixture/" + id + "/" + sha },
	}}
}

func checkTopicRevision(t *testing.T, topic TopicView, p pageData) string {
	t.Helper()
	// Each side computes its context independently; never inherit a populated cache.
	p.topicContext = ""
	oracle := p
	want := legacyTopicRevision(&oracle, topic)
	got := p.topicRevision(topic)
	if got != want || p.topicContext != oracle.topicContext {
		t.Fatalf("topic revision = %q (context %q), legacy = %q (context %q)", got, p.topicContext, want, oracle.topicContext)
	}
	return got
}

func revisionHashResult(hash func(any) string, v any) (result string, failure any) {
	defer func() { failure = recover() }()
	result = hash(v)
	return
}

func checkProjectionHash(t *testing.T, v any) {
	t.Helper()
	want, wantPanic := revisionHashResult(legacyProjectionHash, v)
	got, gotPanic := revisionHashResult(projectionHash, v)
	if got != want || fmt.Sprint(gotPanic) != fmt.Sprint(wantPanic) {
		t.Fatalf("%T hash = %q, panic = %v; legacy = %q, panic = %v", v, got, gotPanic, want, wantPanic)
	}
}

func revisionTopic() TopicView {
	item := ItemView{ID: 999, Title: "old <ws:wref topic=\"plan\"/>",
		Answer: "<>&\u2028\u2029\xff", RecText: "{{999}}", Rationale: "<ws:wref topic=\"plan\"/>",
		Options: []OptionView{{Letter: "a", Text: "{{999}}", Recommended: true}}, Links: []string{"<ws:wref topic=\"plan\"/>"}}
	panel := EntryView{Entry: Entry{ID: "e7", Kind: EntryPanel, Text: "<b>&\xff</b>", Recap: "{{999}}",
		Mockup:  &MockupMeta{Root: "fixture.html", SHA256: "fixture-sha"},
		unknown: map[string]json.RawMessage{"z_future": json.RawMessage("{\"z\":2,\"a\":\"<>&\"}"), "a_future": json.RawMessage("[null,true,3]")}},
		Clock: "10:00", Historical: true, Item: &item}
	system := EntryView{Entry: Entry{ID: "e8", Kind: EntrySystem, Text: "Items added: technical {{999}}."}, Item: &item}
	page := func() EntryPage {
		return EntryPage{Count: 3, Runs: []EntryRun{{Entry: panel}, {Systems: []EntryView{system}}}}
	}
	return TopicView{Name: "fixture", Label: "<>&\xff", Doc: "<ws:wref topic=\"plan\"/>", Recap: "{{999}}",
		Policy: []ItemView{item}, Acks: []ItemView{item}, Checks: []ItemView{item}, Expanded: []ItemView{item}, Collapsed: []ItemView{item},
		Stream: page(), Older: []EntryPage{page()}, PanelRecaps: []EntryView{panel},
		Timeline: []timelinePart{{Gap: true, Rows: []timelineRow{{Key: "fold", Page: page(), Item: &item,
			Created: []timelineRow{{Key: "created", Item: &item}}, Members: []timelineRow{{Key: "member", Page: page()}},
			Inputs: []inputHeader{{InboxID: "input", ChipIDs: []string{"999"}, Clock: "10:01"}}}}}},
	}
}

func TestTopicRevisionLegacyParity(t *testing.T) {
	for name, topic := range map[string]TopicView{
		"zero": {}, "rich": revisionTopic(),
		"empty": {DocMarks: []BlockMark{}, Policy: []ItemView{}, Acks: []ItemView{}, Checks: []ItemView{},
			Expanded: []ItemView{}, Collapsed: []ItemView{}, Older: []EntryPage{}, PanelRecaps: []EntryView{},
			Timeline: []timelinePart{}, Asks: []askGroup{}, Stream: EntryPage{Runs: []EntryRun{}}},
		"escaped": {Name: "<>&\"\\\n\u2028\u2029\xff", Doc: strings.Repeat("<>&\xff", 2048)},
	} {
		t.Run(name, func(t *testing.T) { checkTopicRevision(t, topic, revisionPage()) })
	}
	t.Run("context", func(t *testing.T) {
		topic := revisionTopic()
		base := checkTopicRevision(t, topic, revisionPage())
		for _, mutate := range []func(*pageData){
			func(p *pageData) { p.Lang = "ko" }, func(p *pageData) { p.ReplyID = "<>&\xff" },
			func(p *pageData) { p.LazyHistory = false },
		} {
			p := revisionPage()
			mutate(&p)
			if checkTopicRevision(t, topic, p) == base {
				t.Fatal("context change left revision unchanged")
			}
		}
	})
	t.Run("promoted-marshaler", func(t *testing.T) {
		e := revisionTopic().Stream.Runs[0].Entry
		entryJSON, err := json.Marshal(e.Entry)
		if err != nil {
			t.Fatal(err)
		}
		viewJSON, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if string(entryJSON) != string(viewJSON) || !strings.Contains(string(viewJSON), "z_future") {
			t.Fatalf("promoted marshaler/unknown fields lost: %s", viewJSON)
		}
		topic := TopicView{Stream: EntryPage{Runs: []EntryRun{{Entry: e}}}}
		before := checkTopicRevision(t, topic, revisionPage())
		topic.Stream.Runs[0].Entry.Clock = "different display clock"
		topic.Stream.Runs[0].Entry.Diff = &panelDiff{old: "<ws:wref topic=\"plan\"/>"}
		topic.Stream.Runs[0].Entry.PairedReply = &EntryView{Entry: Entry{Text: "<ws:wref topic=\"plan\"/>"}}
		if checkTopicRevision(t, topic, revisionPage()) != before {
			t.Fatal("display extras entered promoted Entry JSON")
		}
	})
}

func TestTopicRevisionLegacyParityDependencies(t *testing.T) {
	// Every legacy suffix source is exercised without changing the topic JSON.
	sources := map[string]func(*TopicView){
		"doc":   func(v *TopicView) { v.Doc = "<ws:wref topic=\"plan\"/>" },
		"recap": func(v *TopicView) { v.Recap = "<ws:wref topic=\"plan\"/>" },
	}
	for _, list := range []string{"Policy", "Acks", "Checks", "Expanded", "Collapsed"} {
		for _, field := range []string{"Title", "Answer", "RecText", "Rationale", "Options", "Links"} {
			sources[list+"/"+field] = revisionItemSource(list, field)
		}
	}
	for _, older := range []bool{false, true} {
		for _, system := range []bool{false, true} {
			for _, field := range []string{"text", "recap", "historical-item"} {
				sources[fmt.Sprint("entry/", older, "/", system, "/", field)] = func(v *TopicView) {
					e := EntryView{Entry: Entry{Kind: EntryAgent, Text: "<ws:wref topic=\"plan\"/>"}}
					switch field {
					case "recap":
						e.Text = ""
						e.Recap = "<ws:wref topic=\"plan\"/>"
					case "historical-item":
						e.Text = ""
						e.Item = &ItemView{Title: "<ws:wref topic=\"plan\"/>"}
					}
					if system && field == "text" {
						e.Kind = EntrySystem
						e.Text = "Items added: technical {{999}}."
					}
					run := EntryRun{Entry: e}
					if system {
						run = EntryRun{Systems: []EntryView{e}}
					}
					page := EntryPage{Runs: []EntryRun{run}}
					if older {
						v.Older = []EntryPage{page}
					} else {
						v.Stream = page
					}
				}
			}
		}
	}
	for name, setup := range sources {
		t.Run(name, func(t *testing.T) {
			var topic TopicView
			setup(&topic)
			p := revisionPage()
			base := checkTopicRevision(t, topic, p)
			p.References["q:unrelated"] = Reference{Label: "unrelated", Resolved: true}
			if checkTopicRevision(t, topic, p) != base {
				t.Fatal("unrelated lookup invalidated topic")
			}
			for key, ref := range p.References {
				ref.Label += " changed"
				p.References[key] = ref
			}
			if checkTopicRevision(t, topic, p) == base {
				t.Fatal("reference dependency omitted")
			}
		})
	}
	t.Run("mockup-suffix", func(t *testing.T) {
		topic := revisionTopic()
		p := revisionPage()
		base := checkTopicRevision(t, topic, p)
		p.MockupSrc = nil
		if checkTopicRevision(t, topic, p) == base {
			t.Fatal("nil MockupSrc did not remove suffix")
		}
		p.MockupSrc = func(id, sha string) string { return "/changed/" + id + sha }
		if checkTopicRevision(t, topic, p) == base {
			t.Fatal("MockupSrc value absent from suffix")
		}
	})
}

func TestTopicRevisionMarshalFailure(t *testing.T) {
	for name, breakTopic := range map[string]func(*TopicView){
		"head": func(v *TopicView) { v.Head = &Entry{TopicState: json.RawMessage("{")} },
		"late-older-unknown": func(v *TopicView) {
			v.Older[0].Runs[1].Systems[0].unknown = map[string]json.RawMessage{"z_bad": json.RawMessage("{")}
		},
		"late-timeline": func(v *TopicView) {
			v.Timeline[0].Rows[0].Members[0].Page.Runs[1].Systems[0].Inputs = json.RawMessage("[")
		},
	} {
		t.Run(name, func(t *testing.T) {
			topic := revisionTopic()
			breakTopic(&topic)
			if name != "head" {
				if _, err := json.Marshal(topic.Stream); err != nil {
					t.Fatalf("late failure contaminated the earlier stream: %v", err)
				}
			}
			if name == "late-timeline" {
				if _, err := json.Marshal(topic.Older); err != nil {
					t.Fatalf("late timeline failure contaminated earlier history: %v", err)
				}
			}
			if raw, err := json.Marshal(topic); err == nil || raw != nil {
				t.Fatalf("fixture did not fail atomically: %q, %v", raw, err)
			}
			p := revisionPage()
			got := checkTopicRevision(t, topic, p)
			// Change bytes that precede the failing member, but no reference sources.
			topic.Name = "different early JSON bytes"
			topic.Label = strings.Repeat("early", 4096)
			if checkTopicRevision(t, topic, p) != got {
				t.Fatal("partial topic JSON survived marshal error")
			}
			p.Lang = "ko"
			if checkTopicRevision(t, topic, p) == got {
				t.Fatal("context lost on failure")
			}
			p = revisionPage()
			p.MockupSrc = nil
			if checkTopicRevision(t, topic, p) == got {
				t.Fatal("MockupSrc suffix lost on failure")
			}
			p = revisionPage()
			ref := p.References["topic:plan"]
			ref.Label = "changed"
			p.References["topic:plan"] = ref
			if checkTopicRevision(t, topic, p) == got {
				t.Fatal("reference suffix lost on failure")
			}
		})
	}
}

func TestProjectionHashLegacyParity(t *testing.T) {
	for name, v := range map[string]any{
		"nil": nil, "typed-nil": (*TopicProjection)(nil), "topic": revisionTopic(),
		"nil-map": map[string]any(nil), "empty-map": map[string]any{}, "nil-slice": []string(nil), "empty-slice": []string{},
		"invalid-keys": map[string]bool{"z": true, "\xff": false, "<>&": true},
		"sorted":       map[string]any{"z": "<>&\xff", "a": []any{nil, true, "\u2028\u2029"}, "10": 10},
		"integer-keys": map[int]bool{10: true, 2: false, -1: true},
		"unknown":      revisionTopic().Stream.Runs[0].Entry,
		"raw":          json.RawMessage(" { \"z\": 1, \"a\": \"<>&\" } "),
		"promoted-anonymous": struct {
			EntryView
			Extra any
		}{revisionTopic().Stream.Runs[0].Entry, make(chan int)},
		"bad-raw": json.RawMessage("{"), "late-failure": struct {
			First string
			Data  any
		}{"early", map[string]any{"z": json.RawMessage("[")}},
		"unsupported": struct{ Data any }{make(chan int)}, "nonfinite": math.NaN(),
		"anonymous-nesting": struct{ Outer any }{struct {
			TopicProjection
			Extra any
		}{TopicProjection: TopicProjection{Name: "<>&\xff"}, Extra: map[string]any{"z": 2, "a": 1}}},
	} {
		t.Run(name, func(t *testing.T) { checkProjectionHash(t, v) })
	}
	t.Run("callers", func(t *testing.T) {
		p := revisionPage()
		p.onPage = map[int]bool{10: true, 2: false}
		p.Stored = map[int]bool{}
		p.panelOnPage = map[string]bool{"z": true, "a": false}
		for _, present := range []bool{false, true} {
			if present {
				p.FileText = func(string) string { return "fixture" }
				p.ImageSrc, p.DocImageSrc = p.FileText, p.FileText
				p.FileActions = func(string) FileAction { return FileAction{} }
				p.OutsideImage = p.FileActions
				p.StoredPanels = map[string]bool{"a": true, "z": false}
			}
			if got, want := p.projectionContext(), legacyProjectionHash(revisionContextValue(&p)); got != want {
				t.Fatalf("projectionContext = %s, legacy %s", got, want)
			}
		}
		b := projectionBuilder{context: p.projectionContext()}
		for _, input := range revisionNodeInputs(&p) {
			t.Run(input.name, func(t *testing.T) {
				data, sources := p.nodeDependencies(input.name, input.data)
				refs := make([]string, 0, len(sources))
				for _, src := range sources {
					refs = append(refs, referenceDependencyKey(src, p.References))
				}
				wrapper := struct {
					Context, Kind string
					Data          any
					References    []string
				}{b.context, input.name, data, refs}
				if got, want := b.dependencyKey(&p, input.name, data, sources), legacyProjectionHash(wrapper); got != want {
					t.Fatalf("dependencyKey = %s, legacy %s", got, want)
				}
				checkProjectionHash(t, data)
				checkProjectionHash(t, wrapper)
			})
		}
		frame := &FramedDocSpec{Key: "frame", Topic: "<>&\xff", Relay: []string{"z", "a"}}
		for _, f := range []*FramedDocSpec{nil, frame} {
			got := renderedFragment(FragmentNode, "<b>&\xff</b>", f)
			want := legacyProjectionHash(struct {
				Kind, HTML string
				Frame      *FramedDocSpec
			}{FragmentNode, "<b>&\xff</b>", f})
			if got.Hash != want {
				t.Fatalf("fragment hash = %s, legacy %s", got.Hash, want)
			}
		}
		_, board, err := ProjectBoard(View{Lang: "en", LazyHistory: true, Topics: []TopicView{{Name: "fixture"}}}, BoardJSONReuse{})
		if err != nil {
			t.Fatal(err)
		}
		digests := map[string]string{}
		for name, topic := range board.Topics {
			digests[name] = legacyProjectionHash(topic)
		}
		want := BoardJSONRevPrefix + legacyProjectionHash(struct {
			Shell  BoardShellState
			Order  []string
			Topics map[string]string
		}{board.Shell, board.Order, digests})
		if board.Rev != want {
			t.Fatalf("board revision = %s, legacy %s", board.Rev, want)
		}
	})
}

type revisionNodeInput struct {
	name string
	data any
}

func revisionNodeInputs(p *pageData) []revisionNodeInput {
	topic := revisionTopic()
	row := topic.Timeline[0].Rows[0]
	entry := topic.Stream.Runs[0].Entry
	inputs := []revisionNodeInput{}
	for _, name := range []string{"topic", "stream", "live", "history", "asks", "treply", "doc", "head"} {
		inputs = append(inputs, revisionNodeInput{name, topicData{topic, p}})
	}
	return append(inputs,
		revisionNodeInput{"row", timelineData{row, p}},
		revisionNodeInput{"timeline", timelineData{row, p}},
		revisionNodeInput{"fold", rowData{StreamRow: StreamRow{Systems: []EntryView{entry}}, Page: p}},
		revisionNodeInput{"entry", entryData{EntryView: entry, Page: p}},
		revisionNodeInput{"item", itemData{ItemView: *entry.Item, Page: p, History: &entry}},
		revisionNodeInput{"input", inputHeader{InboxID: "input", Clock: "10:00", Chips: []inputChip{{ID: "999", Answer: "<>&"}}}},
		revisionNodeInput{"gap", gapData{topic.Timeline[0], p}},
		revisionNodeInput{"ask-group", askGroupData{askGroup: askGroup{Kind: "policy"}, Page: p}},
	)
}

func TestRevisionHashConcurrent(t *testing.T) {
	topic := revisionTopic()
	p := revisionPage()
	oracle := p
	wantTopic := legacyTopicRevision(&oracle, topic)
	wantProjection := legacyProjectionHash(topic)
	var wg sync.WaitGroup
	start, done := make(chan struct{}), make(chan struct{})
	errs := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			local := p // Immutable View/maps are shared; cached page context is not.
			for range 32 {
				if got := local.topicRevision(topic); got != wantTopic {
					errs <- "topic revision differs"
					return
				}
				if got := projectionHash(topic); got != wantProjection {
					errs <- "projection hash differs"
					return
				}
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "immutable revision readers", done)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
