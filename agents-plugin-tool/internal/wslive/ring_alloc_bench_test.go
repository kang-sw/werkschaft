package wslive

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func BenchmarkRingMemInsertFullCap(b *testing.B) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	var rm ringMem
	seed := make([]RingRecord, RingHistoryCap)
	for i := 0; i < RingHistoryCap; i++ {
		at := base.Add(time.Duration(i) * time.Millisecond).UTC()
		seed[i] = RingRecord{
			RingEntry: RingEntry{Kind: RingUser, Text: "seed message payload for full ring benchmark"},
			Name:      fmt.Sprintf("%s-%08x.json", at.Format(ringStampLayout), i),
			At:        at,
		}
	}
	rm.insertRecordsLocked(seed)

	inputs := make([]RingRecord, b.N)
	for i := 0; i < b.N; i++ {
		seq := RingHistoryCap + i
		at := base.Add(time.Duration(seq) * time.Millisecond).UTC()
		inputs[i] = RingRecord{
			RingEntry: RingEntry{Kind: RingUser, Text: "steady insert message payload"},
			Name:      fmt.Sprintf("%s-%08x.json", at.Format(ringStampLayout), seq),
			At:        at,
		}
	}
	batch := make([]RingRecord, 1)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		batch[0] = inputs[i]
		_ = rm.insertRecordsLocked(batch)
	}
}

func BenchmarkEncodeSegmentLines(b *testing.B) {
	base := time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC)
	prevMax := fmt.Sprintf("%s-%08x.json", base.Format(ringStampLayout), 0)
	longText := strings.Repeat("The quick brown fox jumps over <the> lazy & tired dog. ", 6)
	batch := make([]RingRecord, 16)
	for i := range batch {
		at := base.Add(time.Duration(i+1) * time.Millisecond).UTC()
		rec := RingRecord{
			RingEntry: RingEntry{
				Kind:       RingReply,
				Origin:     "terminal",
				Text:       longText,
				DurationMs: int64(120 + i*10),
				Title:      "turn title",
			},
			Name: fmt.Sprintf("%s-%08x.json", at.Format(ringStampLayout), i+1),
			At:   at,
		}
		if i%4 == 0 {
			rec.Kind = RingTools
			rec.Text = ""
			rec.Tools = &ToolSummary{
				Calls:      3,
				Failed:     0,
				DurationMs: 250,
				Tools: []ToolTally{
					{Name: "fs_read", Calls: 2},
					{Name: "fs_edit", Calls: 1},
				},
			}
		}
		batch[i] = rec
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := encodeSegmentLines(batch, prevMax)
		if err != nil {
			b.Fatal(err)
		}
		if len(raw) == 0 {
			b.Fatal("empty encoded output")
		}
	}
}
