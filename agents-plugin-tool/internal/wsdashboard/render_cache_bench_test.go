package wsdashboard

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Keep the historical target outside DisplayTail, with summary work that is
// visible in the baseline key path even after the projection has been built.
func renderCacheBenchmarkPage(b *testing.B) PageContent {
	b.Helper()
	state := wswhiteboard.State{
		Items:  []wswhiteboard.Item{{ID: 42, Topic: "plan", Title: "Synthetic question"}},
		Labels: map[string]string{"plan": "Synthetic plan"},
		Topics: []wswhiteboard.TopicDoc{{Name: "plan", Entries: []wswhiteboard.Entry{
			{ID: "e1", Seq: 1, Kind: wswhiteboard.EntryPanel, PanelID: "p2", Text: "Synthetic panel"},
			{ID: "e2", Seq: 2, Kind: wswhiteboard.EntryAgent,
				Recap: "Historical **summary** &amp; entities",
				Text:  strings.Repeat("<div><b>Synthetic history</b> &amp; &#169; <em>details</em></div>\n\n", 16)},
		}}},
	}
	for i := 3; i <= wswhiteboard.DisplayTail+16; i++ {
		state.Topics[0].Entries = append(state.Topics[0].Entries, wswhiteboard.Entry{
			ID: fmt.Sprintf("e%d", i), Seq: i, Kind: wswhiteboard.EntryAgent, Text: "Later synthetic entry",
		})
	}
	state.EntrySeq = wswhiteboard.DisplayTail + 16
	p := wswhiteboard.ProjectState(state, wswhiteboard.DisplayTail)
	page := PageContent{
		BoardTargets: ProjectedBoardNavigation(p), References: p.ReferencesFor(""),
		ResolveReferences: p.ReferencesFor, SystemEntries: ProjectedSystemEntries(p),
	}
	if _, retained := page.References["e:e2"]; retained {
		b.Fatal("historical reference unexpectedly in base lookup")
	}
	ref := page.ResolveReferences(`<ws:wref e="2"/>`)["e:e2"]
	if !ref.Resolved || ref.Summary == "" || page.BoardTargets.Resolve("e2") == "" {
		b.Fatal("historical reference did not resolve")
	}
	return page
}

func renderCacheBenchmarkSource() string {
	return strings.Repeat("## Synthetic section\n\n"+
		"Paragraph with **emphasis**, [a link](https://example.invalid/), and `inline code`.\n\n"+
		`<section><span>Markup &amp; entities</span> <ws:wref q="42"/> <ws:wref p="2"/> <ws:wref topic="plan"/> <ws:wref e="2"/></section>`+
		"\n\n```xml\n<ws:wref q=\"42\"/>\n```\n\n$<ws:wref e=\"2\"/>$\n\n", 32)
}

func BenchmarkRenderCacheEntryCacheKey(b *testing.B) {
	page := renderCacheBenchmarkPage(b)
	cv := ConversationView{Entries: []ConvEntry{{
		RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Text: renderCacheBenchmarkSource()},
		Key:       "synthetic-reply", Lang: "en",
	}}}
	attributeBoardNavigation(&cv, page.BoardTargets, page)
	entry := cv.Entries[0]
	want := entryCacheKey(entry)
	if want == "" {
		b.Fatal("empty entry cache key")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := entryCacheKey(entry); got != want {
			b.Fatal("unchanged entry cache key differs")
		}
	}
}

func BenchmarkRenderCacheStreamingReply(b *testing.B) {
	page := renderCacheBenchmarkPage(b)
	source := renderCacheBenchmarkSource()
	cache := newEntryCache()
	ctx := streamingReplyContext{cache: cache, lang: "en"}
	want := pageReplyMarkdown("", "synthetic-session", page, ctx).streaming(source, "live:0")
	if want == "" {
		b.Fatal("empty streaming reply")
	}
	builds := cache.streamingBuildCount()
	if builds != 1 {
		b.Fatalf("warm streaming builds = %d, want 1", builds)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Construct the renderer on each view, as the live page path does.
		render := pageReplyMarkdown("", "synthetic-session", page, ctx)
		if got := render.streaming(source, "live:0"); got != want {
			b.Fatal("unchanged streaming reply differs")
		}
	}
	b.StopTimer()
	if cache.streamingBuildCount() != builds {
		b.Fatal("unchanged streaming reply missed the warm memo")
	}
}

func BenchmarkRenderCacheWarmEntryRegionsAndSplit(b *testing.B) {
	page := renderCacheBenchmarkPage(b)
	var ring []wslive.RingRecord
	for i := 1; i <= 64; i++ {
		kind := wslive.RingReply
		if i%2 != 0 {
			kind = wslive.RingUser
		}
		ring = append(ring, ringRecord(i, wslive.RingEntry{
			Kind: kind, Origin: wslive.OriginTerminal,
			Text: fmt.Sprintf("Synthetic message %d\n\n", i) + strings.Repeat("**Unchanged** text &amp; details.\n\n", 16),
		}))
	}
	view := historyView(ring, "", page, sessionLookup{})
	view.Lang = "en"
	assets, err := loadDashboardAssets()
	if err != nil {
		b.Fatal(err)
	}
	cache := newEntryCache()
	regions, board, plan, err := renderSessionRegionsWithEntryPlan(assets, view, cache, nil)
	if err != nil {
		b.Fatal(err)
	}
	previous := (pageRender{regions: regions, board: board}).withEntrySplit(plan.build).withSessionSplits(pageRender{})
	rows, err := previous.keyedRows(context.Background(), regionEntries, nil)
	if err != nil || rows == nil || len(rows.order) == 0 {
		b.Fatal("empty warm entries split")
	}
	cell := previous.splits.entries
	builds := cache.buildCount()
	if builds == 0 {
		b.Fatal("entry cache was not warmed")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		regions, board, plan, err := renderSessionRegionsWithEntryPlan(assets, view, cache, nil)
		if err != nil {
			b.Fatal(err)
		}
		region := regions[regionEntries]
		current := (pageRender{regions: regions, board: board}).withEntrySplit(plan.build).withSessionSplits(previous)
		got, err := current.keyedRows(context.Background(), regionEntries, nil)
		if err != nil || region.HTML == "" || got != rows || current.splits.entries != cell {
			b.Fatal("empty cached entries region or split")
		}
		previous = current
	}
	b.StopTimer()
	if cache.buildCount() != builds {
		b.Fatal("unchanged entries missed the warm fragment cache")
	}
	if cell.computations.Load() != 1 {
		b.Fatal("unchanged entries repeated split computation")
	}
}
