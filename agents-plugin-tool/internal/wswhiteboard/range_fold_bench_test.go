package wswhiteboard

import (
	"fmt"
	"html/template"
	"strings"
	"testing"
	"time"
)

// fold800Board is one topic of 800 foldable entries in time order, each its
// own update as in a long-lived log, and one newer live log. It returns that
// log's entry number: the cursor whose page scans all 800 rows.
func fold800Board() (*State, int) {
	s := &State{Seq: rangeScanBudget + 1, LoadedAt: "2026-12-28T00:00:00.000Z"}
	doc := TopicDoc{Name: "t"}
	for i := 0; i <= rangeScanBudget; i++ {
		s.EntrySeq += 3
		e := Entry{ID: fmt.Sprint("e", s.EntrySeq), Kind: EntryAgent, Seq: i + 1, At: stateNow.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
			Text: fmt.Sprintf("Step %d: checked `module-%d` and moved on. %s", i, i%17, strings.Repeat("routine status text ", 6))}
		if i%5 == 4 && i < rangeScanBudget {
			e.Kind, e.Text = EntrySystem, fmt.Sprint("Topic state changed, step ", i)
		}
		doc.Entries = append(doc.Entries, e)
	}
	s.Topics = []TopicDoc{doc}
	return s, s.EntrySeq
}

func readFold800(b *testing.B, board *BoardDB, live int) (*TopicRangeRows, template.HTML) {
	rows, _, _, err := board.TopicRangeStubs("t", live, RangeLimitMax, true)
	if err != nil {
		b.Fatal(err)
	}
	markup, err := RenderRangeRows(rows, ViewInput{Location: time.UTC}, "en")
	if err != nil {
		b.Fatal(err)
	}
	return rows, markup
}

func checkFold800(b *testing.B, rows *TopicRangeRows, markup template.HTML) {
	b.Helper()
	raw := len(rows.projection.topics[0].Entries)
	stubs, full := strings.Count(string(markup), ` data-stub="1"`), strings.Count(string(markup), fmt.Sprintf(` data-count="%d" data-log-count="160"`, foldStubMax))
	if raw != rangeScanBudget || rows.Remaining != 0 || stubs != 4 || full != 4 || strings.Contains(string(markup), "wb-entry") {
		b.Fatalf("raw=%d remaining=%d stubs=%d full=%d", raw, rows.Remaining, stubs, full)
	}
}

// BenchmarkTopicRangeFold800 reads and renders one page of four full stubs
// from 800 raw rows. Cold reopens the database for every iteration, so rows
// and facts are decoded from SQLite; the operating system may still cache the
// file. Resident reads the fully loaded board. Opening, loading, closing and
// checking are not timed.
func BenchmarkTopicRangeFold800(b *testing.B) {
	state, live := fold800Board()
	dir := b.TempDir()
	board, err := CreateBoardDB(dir, state, BoardDBOptions{})
	if err != nil {
		b.Fatal(err)
	}
	// Parse the page templates before either mode is timed.
	rows, markup := readFold800(b, board, live)
	checkFold800(b, rows, markup)
	if err := board.Close(); err != nil {
		b.Fatal(err)
	}
	b.Run("Cold", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		b.StopTimer()
		for i := 0; i < b.N; i++ {
			var seen displayObserver
			board, err := OpenBoardDB(dir, nil, seen.options())
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			rows, markup := readFold800(b, board, live)
			b.StopTimer()
			checkFold800(b, rows, markup)
			seen.mu.Lock()
			decoded := seen.rows["entry-range-read"]
			seen.mu.Unlock()
			if board.full || seen.count("entries-full-load") != 0 || decoded != rangeScanBudget {
				b.Fatalf("not a bounded cold read: full=%t decoded=%d", board.full, decoded)
			}
			if err := board.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Resident", func(b *testing.B) {
		var seen displayObserver
		board, err := OpenBoardDB(dir, nil, seen.options())
		if err != nil {
			b.Fatal(err)
		}
		defer board.Close()
		if state, _ := board.Snapshot(); state == nil || !board.full {
			b.Fatal("board is not resident")
		}
		rows, markup := readFold800(b, board, live)
		start := seen.readRows()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rows, markup = readFold800(b, board, live)
		}
		b.StopTimer()
		checkFold800(b, rows, markup)
		if seen.readRows() != start {
			b.Fatal("resident read used SQLite")
		}
	})
}
