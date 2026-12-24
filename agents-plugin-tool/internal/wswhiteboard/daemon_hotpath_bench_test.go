package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"testing"
)

func BenchmarkDaemonHotPathStateEvents(b *testing.B) {
	const topics, entries = 48, 128
	s := &State{Topics: make([]TopicDoc, topics)}
	want := 0
	for topic := range s.Topics {
		doc := &s.Topics[topic]
		doc.Name = fmt.Sprintf("topic-%02d", topic)
		doc.Entries = make([]Entry, entries)
		for i := range doc.Entries {
			e := &doc.Entries[i]
			// Interleave topics and reverse each history so numeric sorting
			// does real work, independently of the event representation.
			e.ID = fmt.Sprintf("e%d", topics*entries-i*topics-topic)
			e.Kind = EntrySystem
			e.At = "2026-12-24T00:00:00Z"
			e.Text = "Representative retained board history and status metadata."
			switch i % 8 {
			case 0:
				e.Kind = EntryAgent
			case 1:
				e.Kind = EntryPanel
			case 2:
				e.Imported = true
			case 3:
				e.ItemID = topic + 1
			case 4:
				e.TopicState = json.RawMessage(`{"v":1,"op":"set","value":"implementing"}`)
			case 5:
				e.WaitingOn = json.RawMessage(`{"v":1,"target":"dependency"}`)
			case 6:
				e.BoardNotice = json.RawMessage(`{"v":1,"kind":"status"}`)
			}
			if e.Kind == EntrySystem && !e.Imported && e.ItemID == 0 {
				want++
			}
		}
	}
	if got := len(s.stateEvents()); got != want {
		b.Fatalf("warm events=%d, want %d", got, want)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := len(s.stateEvents()); got != want {
			b.Fatalf("events=%d, want %d", got, want)
		}
	}
}
