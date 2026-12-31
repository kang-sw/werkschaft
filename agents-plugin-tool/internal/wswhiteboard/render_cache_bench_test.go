package wswhiteboard

import (
	"strings"
	"testing"
)

func BenchmarkRenderCacheDependencyKey(b *testing.B) {
	state := &State{
		Items:  []Item{{ID: 42, Topic: "plan", Title: "Synthetic question"}},
		Labels: map[string]string{"plan": "Synthetic plan"},
		Topics: []TopicDoc{{Name: "plan", Entries: []Entry{
			{ID: "e7", Kind: EntryPanel, PanelID: "p2", Text: "Synthetic panel"},
			{ID: "e8", Kind: EntryAgent, Text: "Historical **summary** &amp; details"},
		}}},
	}
	page := &pageData{View: View{References: NewReferenceLookup(state)}}
	builder := &projectionBuilder{context: "render-cache-benchmark"}
	source := strings.Repeat("## Synthetic section\n\n"+
		"Paragraph with **emphasis**, [a link](https://example.invalid/), and `inline code`.\n\n"+
		`<section><span>Markup &amp; entities</span> <ws:wref q="42"/> <ws:wref p="2"/> <ws:wref topic="plan"/> <ws:wref e="8"/></section>`+
		"\n\n```xml\n<ws:wref q=\"42\"/>\n```\n\n$<ws:wref e=\"8\"/>$\n\n", 32)
	sources := []string{source}
	want := builder.dependencyKey(page, "entry", "unchanged", sources)
	if want == "" {
		b.Fatal("empty dependency key")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := builder.dependencyKey(page, "entry", "unchanged", sources); got != want {
			b.Fatal("unchanged dependency key differs")
		}
	}
}
