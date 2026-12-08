package wswhiteboard

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestProjectionReferencesForScansOnlySource(t *testing.T) {
	refs := ReferenceLookup{"q:1": {Kind: "q", ID: "1", Resolved: true}, "e:e1": {Kind: "e", ID: "e1", Resolved: true}}
	for i := 2; i < 2000; i++ {
		refs[fmt.Sprintf("q:%d", i)] = Reference{Kind: "q", ID: fmt.Sprint(i)}
	}
	p := &BoardDisplayProjection{
		references: refs,
		board:      State{Items: []Item{{Title: "<ws:wref e=\"900\"/>"}}, CloseResults: map[string]string{"old": "<ws:wref e=\"901\"/>"}},
		topics:     []displayTopic{{Metadata: TopicDoc{Body: "<ws:wref e=\"902\"/>"}, Entries: []Entry{{Text: "<ws:wref e=\"903\"/>"}}}},
		lookup: func(ids []string) map[string]EntryTarget {
			t.Fatalf("unrelated board text triggered lookup: %v", ids)
			return nil
		},
	}
	for _, source := range []string{"", strings.Repeat("ordinary conversation ", 100), "<ws:wref q=\"1\"/>", "<ws:wref e=\"1\"/>", "<ws:wref e=\"invalid\"/>"} {
		if got := p.ReferencesFor(source); len(got) != len(refs) || got["q:1"] != refs["q:1"] {
			t.Fatalf("fast-path lookup differs for %q", source)
		}
	}
	source := strings.Repeat("ordinary conversation ", 100)
	if allocs := testing.AllocsPerRun(100, func() { _ = p.ReferencesFor(source) }); allocs != 0 {
		t.Fatalf("reference-free source allocated %.1f times", allocs)
	}
}

func TestProjectionReferencesForMissingEntriesAndConcurrency(t *testing.T) {
	p := &BoardDisplayProjection{
		board:      State{ClosedTopics: []string{"old"}},
		references: ReferenceLookup{"q:1": {Kind: "q", ID: "1"}, "e:e1": {Kind: "e", ID: "e1"}},
		lookup: func(ids []string) map[string]EntryTarget {
			if !reflect.DeepEqual(ids, []string{"e2", "e3"}) {
				t.Errorf("requested IDs = %v", ids)
			}
			return map[string]EntryTarget{"e2": {Topic: "old", Entry: Entry{Text: "older body", Recap: "summary"}}}
		},
	}
	const source = "<ws:wref e=\"2\"/> <ws:wref e=\"3\"/> <ws:wref e=\"02\"/> <ws:wref e=\"1\"/>"
	check := func() {
		got := p.ReferencesFor(source)
		ref := got["e:e2"]
		if !ref.Resolved || ref.Topic != referenceTopic("old") || ref.Summary != "summary older body" || ref.Status != "closed" {
			t.Errorf("resolved target = %+v", ref)
		}
		if _, ok := got["e:e3"]; ok {
			t.Error("missing identity resolved")
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); check() }()
	}
	wg.Wait()
	if len(p.references) != 2 {
		t.Fatal("entry resolution mutated the immutable base")
	}
}
