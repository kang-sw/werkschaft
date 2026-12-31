package wswhiteboard

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unsafe"
)

func TestReferenceSummaryParity(t *testing.T) {
	runeLimit := "<b>" + strings.Repeat("🙂", 480) + "</b> tail"
	inputs := []string{
		"", " \n\t ", "  one\u00a0 two   three  ", "<p>Hello &amp; <b>goodbye</b><br>world</p>",
		"```html\n<x>a &amp; b</x>\n```\n<p>after</p>",
		"`<b>&amp;</b>` and $x < y$ <pre>literal &amp; text</pre>",
		`See <ws:wref topic="a"/> <ws:wref e="1">custom &amp; label</ws:wref>`,
		strings.Repeat("한", 480), strings.Repeat("한", 481),
		runeLimit, "<b>" + strings.Repeat("字", 12000) + "</b>",
	}
	for _, src := range inputs {
		want := uncachedReferenceSummary(src)
		for range 2 {
			if got := referenceSummary(src); got != want {
				t.Fatalf("source length %d: got %q, want %q", len(src), got, want)
			}
		}
	}
	if got := referenceSummary(runeLimit); got != strings.Repeat("🙂", 480)+"…" {
		t.Fatalf("truncation after HTML projection: %q", got)
	}
}

func TestReferenceSummaryNestedPlan(t *testing.T) {
	// Warm the nested plan independently of the fresh summary cache.
	const source = `<div>Historical <b>markup</b> &amp; &#169; <ws:wref q="123"/></div>`
	c := newReferenceSummaryCache(1, 4096, 1024)
	referencePlans.get(source)
	before := referencePlans.stats()
	const want = "Historical markup & © (123)"
	if got := c.get(source); got != want {
		t.Fatalf("cold historical summary = %q", got)
	}
	after := referencePlans.stats()
	if after.Hits != before.Hits+1 || after.Parses != before.Parses || c.stats().Misses != 1 {
		t.Fatalf("cold summary missed the nested plan: before=%+v after=%+v", before, after)
	}
	if got := c.get(source); got != want || c.stats().Hits != 1 || referencePlans.stats() != after {
		t.Fatalf("warm summary revisited the nested plan or changed output: %q", got)
	}
}

func TestReferenceSummaryBounds(t *testing.T) {
	const cost = summaryEntryOverhead + 2
	for _, c := range []*referenceSummaryCache{
		newReferenceSummaryCache(2, 100*cost, 32),
		newReferenceSummaryCache(100, 2*cost, 32),
	} {
		for _, src := range []string{"a", "b", "a", "c"} {
			if got := c.get(src); got != src {
				t.Fatal(got)
			}
			if st := c.stats(); st.Bytes > c.maxBytes || st.Entries > c.maxEntries {
				t.Fatalf("exceeded budget: %+v", st)
			}
		}
		if got, want := c.stats(), (referenceSummaryCacheStats{Entries: 2, Bytes: 2 * cost, Hits: 1, Misses: 3, Evictions: 1}); got != want || c.entries["b"] != nil {
			t.Fatalf("LRU: %+v", got)
		}
		src := strings.Repeat("<b>큰</b>", 100)
		if c.get(src) != uncachedReferenceSummary(src) || c.get("a") != "a" {
			t.Fatal("oversize bypass changed results")
		}
		if st := c.stats(); st.Hits != 2 || st.Misses != 4 || st.Skipped != 1 || st.Bytes != 2*cost || st.Evictions != 1 {
			t.Fatalf("bypass displaced an entry: %+v", st)
		}
	}
	for _, c := range []*referenceSummaryCache{
		newReferenceSummaryCache(0, 1024, 32),
		newReferenceSummaryCache(2, 0, 32),
		newReferenceSummaryCache(2, 1024, 0),
		newReferenceSummaryCache(2, summaryEntryOverhead+8, 32), // source fits, result does not
	} {
		if c.get("<b>x</b>") != "x" || c.stats() != (referenceSummaryCacheStats{Misses: 1, Skipped: 1}) {
			t.Fatalf("disabled/over budget: %+v", c.stats())
		}
	}
}

func TestReferenceSummaryOwnership(t *testing.T) {
	c := newReferenceSummaryCache(8, 4096, 64)
	large := strings.Repeat("prefix", 1<<17) + "word"
	source := large[len(large)-4:]
	c.get(source)
	entry := c.entries[source].Value.(referenceSummaryEntry)
	for _, s := range []string{entry.source, entry.summary} {
		if s != "word" || unsafe.StringData(s) == unsafe.StringData(source) {
			t.Fatal("retained caller's backing string")
		}
	}
	c.get(" word ")
	if st := c.stats(); st.Entries != 2 || st.Bytes != 2*summaryEntryOverhead+18 {
		t.Fatalf("exact keys and compact results: %+v", st)
	}
}

func summaryLookupState() *State {
	const text = `See <ws:wref topic="b"/> <ws:wref topic="b" panel="same"/> <ws:wref e="6"/> <ws:wref q="2"/> <ws:wref topic="missing"/>`
	return &State{
		Labels: map[string]string{"a": "Alpha", "b": "Beta"}, ClosedTopics: []string{"b"},
		Items: []Item{
			{ID: 1, Topic: "a", Title: text, Status: StatusOpen, Class: ClassTechnical},
			{ID: 2, Topic: "legacy", Title: "Item only", Status: StatusAnswered, Class: ClassCheck},
		},
		Topics: []TopicDoc{
			{Name: "a", Recap: "Stored <b>recap</b>", Entries: []Entry{
				{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "old", Text: "obsolete"},
				{ID: "e2", Kind: EntryPanel, PanelID: "p1", PanelName: "same", Text: "renamed"},
				{ID: "e3", Kind: EntryPanel, PanelID: "p2", PanelName: "same", Text: "other"},
				{ID: "e4", Kind: EntryPanel, PanelID: "p1", Recap: "Final", Text: "<b>body</b>"},
				{ID: "e5", Kind: EntryAgent, Text: text},
			}},
			{Name: "b", Body: "fallback", Entries: []Entry{
				{ID: "e6", Kind: EntryPanel, PanelID: "p3", PanelName: "same", Recap: "Beta panel", Text: text},
				{ID: "e7", Kind: EntryAgent, Text: "Latest log"},
			}},
		},
	}
}

func TestReferenceSummaryProjection(t *testing.T) {
	s := summaryLookupState()
	want := NewReferenceLookup(s)
	for k, r := range want {
		if r.Kind == "e" {
			delete(want, k)
		}
	}
	if want["topic:a"].Summary != "Stored recap" || want["topic:b"].Summary != "Latest log" || want["topic:legacy"].Summary != "Item only" ||
		want["p:p1"].Summary != "Final body" || want[panelReferenceKey("a", "same")].Anchor != "p1" || want[panelReferenceKey("a", "old")].Resolved ||
		want[panelReferenceKey("b", "same")].Status != "closed" || want[panelReferenceKey("b", "same")].Anchor != "p3" {
		t.Fatalf("unexpected history resolution: %+v", want)
	}
	facts := collectTopicFacts(s)
	before := referenceSummaries.stats()
	p := projectState(*s, DisplayTail, facts)
	after := referenceSummaries.stats()
	// Two items, a legacy topic, two topic recaps and three final panels.
	if calls := after.Hits - before.Hits + after.Misses - before.Misses; calls != 8 || !reflect.DeepEqual(p.references, want) {
		t.Fatalf("projection: %d summaries, refs %+v", calls, p.references)
	}
	if e := p.lookup([]string{"e1"})["e1"]; e.Topic != "a" || e.Entry.Text != "obsolete" {
		t.Fatal("lost historical point lookup")
	}
	topics, _ := selectDisplayTopics(*s, DisplayTail, facts, nil)
	if referenceSummaries.stats() != after || !reflect.DeepEqual(topics, p.topics) {
		t.Fatal("topic selection did reference work or changed selected data")
	}
	display := buildBoardDisplayWithFacts(s, nil, nil, facts)
	end := referenceSummaries.stats()
	// Metadata includes both topic documents. Each full-history fold replaces
	// its metadata-only topic reference and adds only final panels.
	if calls := end.Hits - after.Hits + end.Misses - after.Misses; calls != 10 || !reflect.DeepEqual(display.References, want) {
		t.Fatalf("display: %d summaries, refs %+v", calls, display.References)
	}
	for _, topic := range topics {
		summary := display.Topics[topic.Metadata.Name]
		if !reflect.DeepEqual(summary.Entries, topic.Entries) || !reflect.DeepEqual(summary.Facts, topic.Facts) {
			t.Fatalf("display selection changed for %s", topic.Metadata.Name)
		}
		for key, r := range summary.References {
			if r.Kind == "e" || r != want[key] {
				t.Fatalf("unexpected display reference %s: %+v", key, r)
			}
		}
	}
}

func TestReferenceSummaryQuery(t *testing.T) {
	s := summaryLookupState()
	for _, deleted := range []bool{false, true} {
		if deleted {
			s.Topics = s.Topics[:1]
			s.Items = s.Items[:1]
		}
		full := NewReferenceLookup(s)
		before := referenceSummaries.stats()
		for _, payload := range []map[string]any{{"id": 1.0, "depth": "full"}, {"topic": "a"}, {"entries": "all", "topic": "a"}} {
			r, errs := Query(s, payload)
			if len(errs) > 0 || len(r.references) != len(full) {
				t.Fatalf("%v: %v, refs %+v", payload, errs, r.references)
			}
			for key, ref := range full {
				ref.Summary = ""
				if ref.Kind != "q" {
					ref.Status = ""
				}
				if got := r.references[key]; got != ref {
					t.Fatalf("%s: got %+v, want %+v", key, got, ref)
				}
			}
			got := FormatQueryOutput(r)
			r.references = full
			if want := FormatQueryOutput(r); !reflect.DeepEqual(got, want) || strings.Contains(got.Text, "Beta · same") == deleted {
				t.Fatalf("%v deleted=%v: got %+v, want %+v", payload, deleted, got, want)
			}
		}
		if referenceSummaries.stats() != before {
			t.Fatal("query summarized a target")
		}
	}
	for _, tc := range []struct {
		kind, id string
		entry    Entry
	}{
		{"entry", "e5", s.Topics[0].Entries[4]},
		{"panel", "p1", s.Topics[0].Entries[3]},
	} {
		r, errs := Query(s, map[string]any{tc.kind: tc.id})
		if len(errs) > 0 || r.Direct == nil || !reflect.DeepEqual(r.Direct.Entry, tc.entry) || !strings.HasSuffix(FormatQuery(r), "\n"+tc.entry.Text) {
			t.Fatalf("direct %s: %+v %v", tc.id, r, errs)
		}
	}
}

func TestReferenceSummaryConcurrent(t *testing.T) {
	s := summaryLookupState()
	facts := collectTopicFacts(s)
	full := NewReferenceLookup(s)
	projected := projectState(*s, DisplayTail, facts).references
	c := newReferenceSummaryCache(4, 4096, 128)
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 16 {
				source := fmt.Sprintf("<b>%d</b>", (i+worker)%11)
				want := uncachedReferenceSummary(source)
				if c.get(source) != want || c.get(source) != want || referenceSummary(source) != want {
					t.Error("concurrent summary changed")
					return
				}
				if !reflect.DeepEqual(NewReferenceLookup(s), full) || !reflect.DeepEqual(projectState(*s, DisplayTail, facts).references, projected) {
					t.Error("concurrent references changed")
					return
				}
				items, ie := queryItems(s, map[string]any{"id": 1.0}, QueryOptions{})
				logs, le := queryDiscovery(s, map[string]any{"topic": "a"}, QueryOptions{})
				if len(ie)+len(le) != 0 || !strings.Contains(FormatQuery(items), "Beta · same") || !strings.Contains(FormatQuery(logs), "Beta · same") {
					t.Errorf("concurrent query: %v %v", ie, le)
					return
				}
			}
		}()
	}
	wg.Wait()
	if st := c.stats(); st.Evictions == 0 || st.Entries != 4 || st.Bytes > 4096 || st.Hits+st.Misses != 256 {
		t.Fatalf("concurrent bounds: %+v", st)
	}
}
