package wsdashboard

import (
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func wrefPlanHistoricalState() *wswhiteboard.State {
	s := dashboardWrefState()
	s.Topics[0].Entries[0].PanelName = "state"
	s.Topics[0].Entries = append(s.Topics[0].Entries, wswhiteboard.Entry{
		ID: "e9", Seq: 2, Kind: wswhiteboard.EntryAgent,
		Recap: "Historical summary",
		Text:  `<div><b>Markup</b> &amp; &#169; <ws:wref q="42"/></div>`,
	})
	for i := 10; i < wswhiteboard.DisplayTail+20; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, wswhiteboard.Entry{
			ID: fmt.Sprintf("e%d", i), Seq: i, Kind: wswhiteboard.EntryAgent, Text: "Later entry",
		})
	}
	s.EntrySeq = wswhiteboard.DisplayTail + 19
	return s
}

func wrefPlanProjectedPage(s *wswhiteboard.State) PageContent {
	p := wswhiteboard.ProjectState(*s, wswhiteboard.DisplayTail)
	return PageContent{BoardTargets: ProjectedBoardNavigation(p), References: p.ReferencesFor(""),
		ResolveReferences: p.ReferencesFor, SystemEntries: ProjectedSystemEntries(p)}
}

func TestWrefPlanEntryCacheKeyHits(t *testing.T) {
	state := wrefPlanHistoricalState()
	page := wrefPlanProjectedPage(state)
	if _, retained := page.References["e:e9"]; retained {
		t.Fatal("historical target unexpectedly in base lookup")
	}
	source := strings.Repeat("## Section\n\n**Text** &amp; `code`\n\n"+
		`<section><ws:wref q="42"/> <ws:wref p="2"/> <ws:wref topic="plan"/> <ws:wref e="9"/></section>`+
		"\n\n```xml\n<ws:wref q=\"42\"/>\n```\n\n$<ws:wref e=\"9\"/>$\n\n", 32)
	const historicalSummary = "Historical summary Markup & © (42)"
	if got := page.ResolveReferences(source)["e:e9"].Summary; got != historicalSummary {
		t.Fatalf("historical display summary = %q", got)
	}
	base := make(wswhiteboard.ReferenceLookup, len(page.References))
	for k, v := range page.References {
		base[k] = v
	}
	resolve := page.ResolveReferences
	var displayCalls atomic.Int64
	page.ResolveReferences = func(s string) wswhiteboard.ReferenceLookup {
		displayCalls.Add(1)
		return resolve(s)
	}
	effectSource := strings.Repeat(`**Effect** <ws:wref e="9"/> <ws:wref q="42"/>`+"\n\n", 16)
	effect := effectPresentation(t,
		wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e100", Field: "text", After: effectSource},
		wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: "e101", PanelID: "p3", Field: "payload", After: effectSource})
	if effects := effect.WhiteboardChanges(); len(effects) != 2 || effects[0].After != effectSource || effects[1].After != effectSource {
		t.Fatal("fixture effects did not survive the bounded display envelope")
	}
	cv := ConversationView{Entries: []ConvEntry{{
		RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: source}, Key: "plan-key-hit", Lang: "en",
		UserBlocks: []ConvEntry{{UserBlocks: []ConvEntry{effect}}},
	}}}
	attributeBoardNavigation(&cv, page.BoardTargets, page)
	entry := cv.Entries[0]
	// Use the fallback display-resolving path as an independent key oracle.
	// Copy nested slices before removing projected resolvers.
	var fallback func(ConvEntry) ConvEntry
	fallback = func(e ConvEntry) ConvEntry {
		e.BoardTargets = nil
		e.UserBlocks = append([]ConvEntry(nil), e.UserBlocks...)
		for i := range e.UserBlocks {
			e.UserBlocks[i] = fallback(e.UserBlocks[i])
		}
		return e
	}
	wantKey := entryCacheKey(fallback(entry))
	if displayCalls.Load() < 3 {
		t.Fatal("fixture did not exercise text and both effect display lookups")
	}
	displayCalls.Store(0)
	if entryCacheKey(entry) != wantKey {
		t.Fatal("projected entry key differs from fallback key")
	}
	cache := newEntryCache()
	var renders atomic.Int64
	build := func() (template.HTML, error) {
		renders.Add(1)
		return wswhiteboard.RenderText(source, wswhiteboard.TextTargets{HTML: true, References: entry.referenceLookup(source)}), nil
	}
	want, err := cache.render("plan-session", entry, build)
	if err != nil || want == "" || !strings.Contains(string(want), `data-wb-nav="e9"`) {
		t.Fatalf("initial render: %v, historical reference present = %t", err, strings.Contains(string(want), `data-wb-nav="e9"`))
	}
	displayCalls.Store(0)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				if entryCacheKey(entry) != wantKey {
					t.Error("warm entry key changed")
				}
				got, err := cache.render("plan-session", entry, build)
				if err != nil || got != want {
					t.Errorf("warm render differs: %v", err)
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "conversation key readers joined", done)
	if displayCalls.Load() != 0 || renders.Load() != 1 || cache.buildCount() != 1 {
		t.Fatalf("warm work: display=%d renders=%d misses=%d", displayCalls.Load(), renders.Load(), cache.buildCount())
	}
	if !reflect.DeepEqual(page.References, base) || entry.Text != source || entry.UserBlocks[0].UserBlocks[0].WhiteboardChanges()[0].After != effectSource {
		t.Fatal("key reads mutated references or source")
	}
	if got := entry.referenceLookup(source)["e:e9"].Summary; got != historicalSummary || displayCalls.Load() != 1 {
		t.Fatal("display lookup lost historical markup/entity summary")
	}
}

func TestWrefPlanEntryInvalidationParity(t *testing.T) {
	const source = `<ws:wref q="42"/> <ws:wref q="99"/> <ws:wref p="2"/> <ws:wref topic="plan">custom</ws:wref> <ws:wref topic="plan" panel="state"/> <ws:wref e="9"/> <ws:wref e="999"/>`
	for _, tc := range []struct {
		name    string
		change  func(*wswhiteboard.State)
		changed bool
	}{
		{"create", func(s *wswhiteboard.State) { s.Items = append(s.Items, wswhiteboard.Item{ID: 99, Topic: "plan"}) }, true},
		{"delete", func(s *wswhiteboard.State) { s.Items = nil }, true},
		{"rename", func(s *wswhiteboard.State) { s.Topics[0].Entries[0].PanelName = "renamed" }, true},
		{"label", func(s *wswhiteboard.State) { s.Labels["plan"] = "Renamed plan" }, true},
		{"move", func(s *wswhiteboard.State) { s.Items[0].Topic = "moved"; s.Topics[0].Name = "moved" }, true},
		{"historical-create", func(s *wswhiteboard.State) {
			s.Topics = append(s.Topics, wswhiteboard.TopicDoc{Name: "archive", Entries: []wswhiteboard.Entry{{ID: "e999", Kind: wswhiteboard.EntryAgent, Text: "created"}, {ID: "e1000", Kind: wswhiteboard.EntryAgent, Text: "later"}}})
		}, true},
		{"historical-delete", func(s *wswhiteboard.State) {
			s.Topics[0].Entries = append(s.Topics[0].Entries[:1], s.Topics[0].Entries[2:]...)
		}, true},
		{"historical-move", func(s *wswhiteboard.State) {
			e := s.Topics[0].Entries[1]
			s.Topics[0].Entries = append(s.Topics[0].Entries[:1], s.Topics[0].Entries[2:]...)
			s.Topics = append(s.Topics, wswhiteboard.TopicDoc{Name: "archive", Entries: []wswhiteboard.Entry{e}})
		}, true},
		{"unrelated", func(s *wswhiteboard.State) {
			s.Items = append(s.Items, wswhiteboard.Item{ID: 100, Topic: "other"})
			s.Labels["other"] = "Other"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := wrefPlanHistoricalState()
			ring := []wslive.RingRecord{ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: source})}
			cache := newEntryCache()
			check := func() (string, string) {
				page := wrefPlanProjectedPage(s)
				got := presentationHTML(t, ring, page, cache)
				if want := presentationHTML(t, ring, page, nil); got != want {
					t.Fatal("cached HTML differs from uncached rendering")
				}
				cv := ConversationView{Entries: []ConvEntry{{RingEntry: ring[0].RingEntry, Key: "stable"}}}
				attributeBoardNavigation(&cv, page.BoardTargets, page)
				key := entryCacheKey(cv.Entries[0])
				cv.Entries[0].BoardTargets = nil
				if key != entryCacheKey(cv.Entries[0]) {
					t.Fatal("projection metadata key differs from display-resolved fallback")
				}
				return key, got
			}
			before, html := check()
			builds := cache.buildCount()
			tc.change(s)
			after, next := check()
			if (after != before) != tc.changed || (cache.buildCount() > builds) != tc.changed || (next != html) != tc.changed {
				t.Fatalf("invalidation: key=%t cache-miss=%t HTML=%t, want %t", after != before, cache.buildCount() > builds, next != html, tc.changed)
			}
		})
	}
}
