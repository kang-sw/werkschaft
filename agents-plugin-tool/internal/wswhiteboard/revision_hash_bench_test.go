package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

func benchmarkTopicRevisionReferences() ReferenceLookup {
	return ReferenceLookup{
		"topic:plan":     {Kind: "topic", ID: "plan", Label: "Plan", Anchor: "topic-plan", Resolved: true},
		"topic:research": {Kind: "topic", ID: "research", Label: "Research", Anchor: "topic-research", Resolved: true},
		"q:42":           {Kind: "q", ID: "42", Label: "Synthetic question", Anchor: "item-42", Topic: "plan", Resolved: true},
		"q:43":           {Kind: "q", ID: "43", Label: "Another question", Anchor: "item-43", Topic: "research", Resolved: true},
		"p:2":            {Kind: "p", ID: "p2", Label: "Design panel", Anchor: "p2", Topic: "plan", Resolved: true},
	}
}

func benchmarkTopicRevisionView(paragraphs, entries int) TopicView {
	const paragraph = "## Synthetic design note\n\nA realistic multiline document carries **emphasis**, [a link](https://example.invalid/), and `inline code`.\n\n<section><span>Markup &amp; entities</span> <ws:wref q=\"42\"/> <ws:wref topic=\"plan\"/> <ws:wref p=\"2\"/></section>\n\n```xml\n<ws:wref e=\"e7\"/>\n```\n\n"
	topic := TopicView{
		Name:  "synthetic-plan",
		Label: "Synthetic planning topic",
		Doc:   strings.Repeat(paragraph, paragraphs),
		Recap: "A folded history of decisions, checks, and panel revisions.",
		Dependencies: []DependencyView{
			{Token: "topic:plan", Label: "Plan", Topic: "plan", Anchor: "topic-plan", Resolved: true},
			{Token: "topic:research", Label: "Research", Topic: "research", Anchor: "topic-research", Resolved: true},
		},
		Stream: EntryPage{Runs: make([]EntryRun, 0, entries)},
	}
	for i := 0; i < entries; i++ {
		item := ItemView{
			ID:           42 + i,
			Label:        fmt.Sprintf("(%d)", 42+i),
			Class:        []string{"policy", "technical", "check"}[i%3],
			Status:       []string{"open", "answered", "assumed"}[i%3],
			Held:         i%5 == 0,
			Title:        fmt.Sprintf("Decision item %02d: choose the durable path", i),
			RecLetter:    "a",
			RecText:      "Prefer the bounded option with explicit evidence.",
			Rationale:    "The synthetic rationale includes a multiline reference and history.",
			Answer:       "The owner answer keeps the item stable across warm renders.",
			AnswerLetter: "a",
			AnswerText:   "Bounded and reversible.",
			Links:        []string{`see <ws:wref q="42"/>`, `related <ws:wref topic="research"/>`},
			Options: []OptionView{
				{Letter: "a", Text: "Keep the existing projection", Recommended: true, Picked: i%3 == 1},
				{Letter: "b", Text: "Rebuild the complete history", Picked: i%3 == 2},
			},
		}
		if i%3 == 0 {
			topic.Policy = append(topic.Policy, item)
		} else if i%3 == 1 {
			topic.Checks = append(topic.Checks, item)
		} else {
			topic.Expanded = append(topic.Expanded, item)
		}
		entry := EntryView{
			Entry: Entry{
				ID:    fmt.Sprintf("e%d", i+1),
				Kind:  EntryAgent,
				Text:  fmt.Sprintf("Agent update %02d: resolved <ws:wref q=\"%d\"/> with <ws:wref topic=\"plan\"/>.", i, 42+i),
				At:    fmt.Sprintf("2026-12-31T%02d:%02d:00Z", (i/60)%24, i%60),
				Recap: "Historical entry recap with a folded dependency.",
			},
			Clock:   fmt.Sprintf("%02d:%02d", (i/60)%24, i%60),
			Stamp:   fmt.Sprintf("2026-12-31T%02d:%02d:00Z", (i/60)%24, i%60),
			Ms:      int64(i * 60000),
			Current: i == entries-1,
			Item:    &item,
		}
		run := EntryRun{Entry: entry}
		if i%4 == 0 {
			run.Systems = []EntryView{
				{Entry: Entry{ID: fmt.Sprintf("e%d-system-a", i+1), Kind: EntrySystem, Text: "Items added: technical {{42}} and check {{43}}."}},
				{Entry: Entry{ID: fmt.Sprintf("e%d-system-b", i+1), Kind: EntrySystem, Text: "Folded system history retains the original decision context."}},
			}
		}
		topic.Stream.Runs = append(topic.Stream.Runs, run)
	}
	topic.Stream.Count = len(topic.Stream.Runs)
	topic.Older = []EntryPage{{Runs: append([]EntryRun(nil), topic.Stream.Runs[:entries/2]...), Count: entries / 2}}
	return topic
}

func BenchmarkTopicRevisionWarm(b *testing.B) {
	for _, tc := range []struct {
		name       string
		paragraphs int
		entries    int
	}{
		{name: "medium", paragraphs: 8, entries: 18},
		{name: "large", paragraphs: 28, entries: 64},
	} {
		b.Run(tc.name, func(b *testing.B) {
			topic := benchmarkTopicRevisionView(tc.paragraphs, tc.entries)
			page := &pageData{View: View{References: benchmarkTopicRevisionReferences()}}
			page.topicRevision(topic)
			b.ReportAllocs()
			b.ResetTimer()
			var revision string
			for i := 0; i < b.N; i++ {
				revision = page.topicRevision(topic)
			}
			b.StopTimer()
			if revision == "" {
				b.Fatal("empty topic revision")
			}
		})
	}
}

func benchmarkTopicProjection() TopicProjection {
	p := TopicProjection{
		Name:        "synthetic-plan",
		Label:       "Synthetic planning topic",
		State:       "implementing",
		Owner:       "worker",
		Eta:         &TopicEtaState{Minutes: 17, StartedAt: "2026-12-31T08:00:00Z", DueAt: "2026-12-31T08:17:00Z"},
		WaitingOn:   "topic:research",
		UpdatedAt:   "2026-12-31T08:17:00Z",
		HeadlineRef: "node-headline",
		Counts:      TopicCounts{Open: 12, Answered: 8, Held: 3, Ack: 4},
		Relations: TopicRelations{
			Agents:  []KeyedChip{{Key: "agent-a", Label: "Worker A", Status: "running"}, {Key: "agent-b", Label: "Worker B", Status: "waiting"}},
			Tickets: []KeyedChip{{Key: "270101-plan-a", Label: "Plan A", Status: "ready", Anchor: "ticket-a"}},
			Topics:  []KeyedChip{{Key: "research", Label: "Research", Status: "open", Anchor: "topic-research"}},
			Deps:    []KeyedChip{{Key: "topic:research", Label: "Research dependency", Status: "resolved"}},
		},
		Th:           "th-synthetic",
		After:        "\n",
		Root:         "node-root",
		Nodes:        make(map[string]NodeProjection, 48),
		EntriesOrder: make([]string, 0, 32),
		Entries:      make(map[string]EntryProjection, 32),
		ItemsOrder:   make([]string, 0, 20),
		Items:        make(map[string]ItemProjection, 20),
		SettledItems: make([]HistoryItemProjection, 0, 12),
		Pairings:     make(map[string]ReplyPairFact, 8),
		LazyHistory:  &LazyHistoryMeta{Gaps: 3, Hidden: 24, More: true},
		Mermaid:      true,
		Math:         true,
	}
	for i := 0; i < 48; i++ {
		key := fmt.Sprintf("node-%02d", i)
		p.Nodes[key] = NodeProjection{
			Kind:     []string{NodeEntry, NodeCard, NodeFold, NodeStatic}[i%4],
			Ref:      fmt.Sprintf("fragment-%02d", i),
			Match:    fmt.Sprintf(".synthetic-node:nth-child(%d)", i+1),
			Children: []string{fmt.Sprintf("node-%02d-child-a", i), fmt.Sprintf("node-%02d-child-b", i)},
			Slots:    []string{fmt.Sprintf("fragment-%02d-body", i), fmt.Sprintf("fragment-%02d-recap", i)},
		}
	}
	for i := 0; i < 32; i++ {
		key := fmt.Sprintf("entry-%02d", i)
		p.EntriesOrder = append(p.EntriesOrder, key)
		p.Entries[key] = EntryProjection{Node: fmt.Sprintf("node-%02d", i), Kind: EntryAgent, Fold: fmt.Sprintf("fold-%02d", i/4), Historical: i < 8, Current: i == 31}
	}
	for i := 0; i < 20; i++ {
		key := fmt.Sprintf("item-%02d", i)
		p.ItemsOrder = append(p.ItemsOrder, key)
		p.Items[key] = ItemProjection{Node: fmt.Sprintf("node-%02d", i+32), Class: []string{"policy", "technical", "check"}[i%3], Status: []string{"open", "answered", "assumed"}[i%3], Held: i%5 == 0, Entry: fmt.Sprintf("entry-%02d", i)}
	}
	for i := 0; i < 12; i++ {
		p.SettledItems = append(p.SettledItems, HistoryItemProjection{ID: fmt.Sprintf("item-%02d", i+20), Node: fmt.Sprintf("node-%02d", i), Status: "settled", Class: "technical"})
	}
	for i := 0; i < 8; i++ {
		p.Pairings[fmt.Sprintf("e%d", i+1)] = ReplyPairFact{Reply: fmt.Sprintf("e%d", i+1), Panel: fmt.Sprintf("p%d", i+1), PanelEntry: fmt.Sprintf("e%d", i+20), Anchor: fmt.Sprintf("pair-%d", i+1)}
	}
	return p
}

func BenchmarkProjectionHashTopic(b *testing.B) {
	projection := benchmarkTopicProjection()
	b.ReportAllocs()
	b.ResetTimer()
	var hash string
	for i := 0; i < b.N; i++ {
		hash = projectionHash(projection)
	}
	b.StopTimer()
	if hash == "" {
		b.Fatal("empty projection hash")
	}
}

func BenchmarkProjectionHashFragment(b *testing.B) {
	fragment := RenderedFragment{
		Kind:  FragmentFramedDoc,
		HTML:  strings.Repeat(`<article class="entry"><h2>Rendered synthetic panel</h2><p>Substantial HTML with &amp; escaped entities and a stable body.</p><pre><code>const value = "warm projection";</code></pre></article>\n`, 96),
		Frame: &FramedDocSpec{Key: "frame-synthetic", Topic: "synthetic-plan", Entry: "e64", Sandbox: "allow-scripts", Relay: []string{"/assets/one.css", "/assets/two.js"}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var hash string
	for i := 0; i < b.N; i++ {
		hash = renderedFragment(fragment.Kind, fragment.HTML, fragment.Frame).Hash
	}
	b.StopTimer()
	if hash == "" {
		b.Fatal("empty fragment hash")
	}
}
