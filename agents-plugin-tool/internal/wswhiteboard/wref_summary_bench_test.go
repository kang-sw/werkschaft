package wswhiteboard

import (
	"fmt"
	"testing"
)

// Each topic has 8 items, 24 historical entries and two distinct panels.
// A full lookup sees 33 sources per topic, a non-entry lookup only 11.
func summaryBenchmarkState(n int) *State {
	s := &State{}
	for i := 0; i < n; i++ {
		d := TopicDoc{Name: fmt.Sprintf("topic%d", i), Recap: fmt.Sprintf("<b>Topic %d</b>", i)}
		for j := 0; j < 8; j++ {
			id := len(s.Items) + 1
			s.Items = append(s.Items, Item{ID: id, Topic: d.Name, Class: ClassTechnical, Status: StatusOpen, Title: fmt.Sprintf("Decision %d", id), Rationale: "<b>Review</b> the plan &amp; alternatives"})
		}
		for j := 0; j < 24; j++ {
			s.EntrySeq++
			e := Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Seq: s.EntrySeq, Kind: EntryAgent, Text: fmt.Sprintf("<p>Update %d &amp; follow-up with <code>details</code></p>", s.EntrySeq)}
			if j%3 == 0 {
				e.Kind = EntryPanel
				e.PanelID = fmt.Sprintf("p%d", 2*i+j%2+1)
				e.PanelName = fmt.Sprintf("panel%d", j%2)
				e.Recap = fmt.Sprintf("Revision %d", j)
			}
			d.Entries = append(d.Entries, e)
		}
		s.Topics = append(s.Topics, d)
	}
	s.Seq = s.EntrySeq
	return s
}

var summaryKeySink string

func BenchmarkReferenceSummaries(b *testing.B) {
	for _, n := range []int{12, 48} {
		b.Run(fmt.Sprintf("topics%d", n), func(b *testing.B) {
			s := summaryBenchmarkState(n)
			facts := collectTopicFacts(s)
			item := map[string]any{"id": 1.0}
			discovery := map[string]any{"topic": "topic0", "last": 1.0}
			for _, tc := range []struct {
				name string
				run  func()
			}{
				{"NewReferenceLookup", func() { NewReferenceLookup(s) }},
				{"projectState", func() { projectState(*s, DisplayTail, facts) }},
				{"buildBoardDisplayWithFacts", func() { buildBoardDisplayWithFacts(s, nil, nil, facts) }},
				{"queryItems", func() {
					if _, errs := queryItems(s, item, QueryOptions{}); len(errs) > 0 {
						b.Fatal(errs)
					}
				}},
				{"queryDiscovery", func() {
					if _, errs := queryDiscovery(s, discovery, QueryOptions{}); len(errs) > 0 {
						b.Fatal(errs)
					}
				}},
				// Isolate the temporary concatenated inputs still needed on a hit.
				{"fullSourceJoins", func() {
					for _, item := range s.Items {
						summaryKeySink = item.Title + " " + item.Rationale
					}
					for _, d := range s.Topics {
						for _, e := range d.Entries {
							summaryKeySink = e.Recap + " " + e.Text
						}
					}
				}},
				{"nonEntrySourceJoins", func() {
					for _, item := range s.Items {
						summaryKeySink = item.Title + " " + item.Rationale
					}
					for _, d := range s.Topics {
						for _, j := range []int{18, 21} {
							e := d.Entries[j]
							summaryKeySink = e.Recap + " " + e.Text
						}
					}
				}},
			} {
				b.Run(tc.name, func(b *testing.B) {
					// Each serial sub-benchmark starts with its own working set.
					saved := referenceSummaries
					referenceSummaries = newReferenceSummaryCache(saved.maxEntries, saved.maxBytes, saved.maxSourceBytes)
					b.Cleanup(func() { referenceSummaries = saved })
					tc.run()
					before := referenceSummaries.stats()
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						tc.run()
					}
					b.StopTimer()
					after := referenceSummaries.stats()
					b.ReportMetric(float64(after.Entries), "entries")
					b.ReportMetric(float64(after.Bytes), "retained-B")
					b.ReportMetric(float64(after.Hits-before.Hits)/float64(b.N), "hits/op")
					b.ReportMetric(float64(after.Misses-before.Misses)/float64(b.N), "misses/op")
					b.ReportMetric(float64(after.Evictions-before.Evictions)/float64(b.N), "evictions/op")
					b.ReportMetric(float64(after.Skipped-before.Skipped)/float64(b.N), "skipped/op")
				})
			}
		})
	}
}
