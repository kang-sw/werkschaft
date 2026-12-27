package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// eagerRangeOracle re-folds the FULL eager timeline at raw page boundaries.
// Only a system fold cut at a page seam differs from the unsliced eager gap.
// All entry, item, input and panel markup still comes from the original view.
func eagerRangeOracle(t *testing.T, view View, topic string, first, last int, atStart bool) string {
	t.Helper()
	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	p := pageDataBase(view, a)
	var tv TopicView
	for _, v := range append(slices.Clone(view.Topics), view.DeferredTopics...) {
		if v.Name == topic {
			tv = v
		}
	}
	p.prepareTopic(tv, a)
	var out strings.Builder
	for _, part := range tv.Timeline {
		selected := timelinePart{}
		for _, row := range part.Rows {
			if len(row.Page.Runs) > 0 && len(row.Page.Runs[0].Systems) > 0 {
				for i, e := range row.Page.Runs[0].Systems {
					n := folderNumber(e.ID, "e")
					if n < first || n > last {
						continue
					}
					r := row
					r.Key, r.From, r.To = e.ID, e.Clock, e.Clock
					r.Page = EntryPage{Count: 1, Runs: []EntryRun{{Systems: []EntryView{e}}}}
					if len(row.Members) > 0 {
						r.Members = []timelineRow{row.Members[i]}
					}
					if i > 0 {
						r.Inputs = nil
					}
					appendTimelineRow(&selected, r)
				}
			} else {
				n := folderNumber(row.Key, "e")
				if n >= first && n <= last || n == 0 && atStart {
					appendTimelineRow(&selected, row)
				}
			}
		}
		for _, row := range selected.Rows {
			if err := p.tmpl.ExecuteTemplate(&out, "timelinerow", p.TimelineOf(row)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out.String()
}

func TestTopicRangeEagerEqualityWalk(t *testing.T) {
	s := displayDBFixture(false)
	s.Items = append(s.Items, Item{ID: 6, Topic: "a", Class: ClassTechnical, Title: "converted settled", Status: StatusAnswered, Answer: "yes"})
	s.Counter = 6
	// Put hidden events on raw page boundaries and use an external wref.
	d := s.topicDoc("a")
	d.Entries[9].Text = "Panel [p1](#p1) added: hidden panel event"
	d.Entries[12].Text = "Stale topic nudge sent"
	d.Entries[12].BoardNotice = json.RawMessage(`{"stale_revision":"old"}`)
	d.Entries[15].Text = dashboardAnswerRevisionPrefix + "hidden"
	d.Entries[20].Text = `outside <ws:wref e="e3"/>`
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	eager := BuildView(&s, in)
	for _, lang := range []string{"en", "ko"} {
		eager.Lang = lang
		for _, limit := range []int{1, 7, 13, 50, 200} {
			for _, before := range []bool{false, true} {
				t.Run(fmt.Sprint(lang, "/", limit, "/", before), func(t *testing.T) {
					cursor := 0
					if before {
						cursor = s.EntrySeq + 1
					}
					var walked []string
					for i := 0; i < 1000; i++ {
						rows, _, _, err := b.TopicRange("a", cursor, limit, before)
						if err != nil {
							t.Fatal(err)
						}
						if rows.FirstSeq == nil {
							break
						}
						got, err := RenderRangeRows(rows, in, lang)
						if err != nil {
							t.Fatal(err)
						}
						want := eagerRangeOracle(t, eager, "a", *rows.FirstSeq, *rows.LastSeq, rows.atStart)
						if string(got) != want {
							n := 0
							for n < min(len(got), len(want)) && got[n] == want[n] {
								n++
							}
							t.Fatalf("slice %d..%d diff at %d\nwant %.500s\ngot %.500s", *rows.FirstSeq, *rows.LastSeq, n, want[max(0, n-100):], string(got)[max(0, n-100):])
						}
						var ids []string
						for _, e := range rows.projection.topics[0].Entries {
							ids = append(ids, e.ID)
						}
						if before {
							walked = append(ids, walked...)
							cursor = *rows.FirstSeq
						} else {
							walked = append(walked, ids...)
							cursor = *rows.LastSeq
						}
						if rows.Remaining == 0 {
							break
						}
					}
					var wantIDs []string
					for _, e := range d.Entries {
						wantIDs = append(wantIDs, e.ID)
					}
					if !reflect.DeepEqual(walked, wantIDs) {
						t.Fatal("duplicates or holes in raw walk")
					}
				})
			}
		}
	}
	// Walk every gap independently, with a page crossing the exclusive after
	// bound. The sum of row Counts includes folded systems and converted heads.
	lazy := BuildView(&s, ViewInput{LazyHistory: true})
	leading, middle := false, false
	for _, tv := range lazy.Topics {
		if tv.Name != "a" {
			continue
		}
		for _, gap := range tv.Timeline {
			if !gap.Gap {
				continue
			}
			leading = leading || gap.After == 0
			middle = middle || gap.After > 0
			cursor, count := gap.Before, 0
			for {
				rows, _, _, err := b.TopicRange("a", cursor, 7, true)
				if err != nil {
					t.Fatal(err)
				}
				if rows.FirstSeq == nil {
					break
				}
				_, part := rows.rangeView(in)
				for _, p := range part.Timeline {
					if p.After != gap.After || p.Before != gap.Before || !p.Gap {
						continue
					}
					for _, row := range p.Rows {
						count += row.Count()
					}
				}
				if rows.Remaining == 0 || *rows.FirstSeq <= gap.After {
					break
				}
				cursor = *rows.FirstSeq
			}
			if count != gap.Count {
				t.Fatalf("gap %d..%d count %d want %d", gap.After, gap.Before, count, gap.Count)
			}
		}
	}
	if !leading || !middle {
		t.Fatal("fixture must have leading and middle gaps")
	}
}

func TestTopicRangeBoundedColdAndWarm(t *testing.T) {
	s := displayDBFixture(true) // >5,400 entries, mostly hidden behind folds.
	var o displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, o.options())
	for _, test := range []struct {
		topic         string
		cursor, limit int
		before        bool
	}{
		{"long-00", s.EntrySeq + 1, 17, true}, {"long-00", 0, 17, false}, {"a", 200, 13, true},
		{"a", 0, -5, false}, {"long-01", 0, 1000, false}, {"absent", 100, 13, true}, {"a", 0, 50, true},
	} {
		start := o.readRows()
		rows, _, _, err := b.TopicRange(test.topic, test.cursor, test.limit, test.before)
		if err != nil {
			t.Fatal(err)
		}
		_, err = RenderRangeRows(rows, ViewInput{}, "en")
		if err != nil {
			t.Fatal(err)
		}
		decoded := o.readRows() - start
		t.Logf("cold %s before=%t cursor=%d limit=%d decoded=%d", test.topic, test.before, test.cursor, test.limit, decoded)
		if decoded > ClampDisplayLimit(test.limit)+3 || o.count("entries-full-load") != 0 {
			t.Fatal("range decoded unbounded history")
		}
		if rows.FirstSeq == nil && (rows.LastSeq != nil || rows.Remaining != 0) {
			t.Fatal("empty range envelope")
		}
	}
	b.Snapshot()
	start := o.readRows()
	rows, _, _, err := b.TopicRange("long-00", 0, 17, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenderRangeRows(rows, ViewInput{}, "en"); err != nil {
		t.Fatal(err)
	}
	if o.readRows() != start {
		t.Fatal("resident range read SQLite")
	}
}

func TestTopicRangeCurrentPanelsAndCrossTopicInputs(t *testing.T) {
	s := State{Seq: 99, PanelCounter: 6}
	d := TopicDoc{Name: "panels"}
	for version := 1; version <= 3; version++ {
		for panel := 1; panel <= 6; panel++ {
			s.EntrySeq++
			d.Entries = append(d.Entries, Entry{ID: fmt.Sprint("e", s.EntrySeq), Seq: version, At: stateNow.Format(time.RFC3339Nano), Kind: EntryPanel, PanelID: fmt.Sprint("p", panel), PanelName: fmt.Sprint("named", panel), Text: fmt.Sprint("body version ", version)})
		}
	}
	s.Topics = []TopicDoc{d, {Name: "input", Entries: []Entry{{ID: "e19", Seq: 1, Kind: EntryAgent, Text: "input", Inputs: json.RawMessage(`[{"excerpt":"cross-topic input","sent_at":1234567890000}]`)}}}}
	s.EntrySeq = 19
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	eager := BuildView(&s, in)
	for cursor := 0; cursor < 18; cursor++ {
		rows, _, _, err := b.TopicRange("panels", cursor, 1, false)
		if err != nil {
			t.Fatal(err)
		}
		html, err := RenderRangeRows(rows, in, "en")
		if err != nil {
			t.Fatal(err)
		}
		want := eagerRangeOracle(t, eager, "panels", *rows.FirstSeq, *rows.LastSeq, rows.atStart)
		if string(html) != want {
			t.Fatalf("panel cursor%d\nwant %.600s\ngot %.600s", cursor, want, html)
		}
	}
}

func TestTopicRangeSummaryColdIsolationAndFormatUpgrade(t *testing.T) {
	s := displayDBFixture(true)
	entries := 0
	for i := range s.Topics {
		for j := range s.Topics[i].Entries {
			s.Topics[i].Entries[j].Seq = j + 1
			entries++
		}
	}
	dir := createDisplayDB(t, s)
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())
	if _, _, _, err := b.DisplayProjectionErr(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.DisplayTopics([]string{"long-00"}); err != nil {
		t.Fatal(err)
	}
	if o.count("range-facts-read") != 0 {
		t.Fatal("live cold open decoded range facts")
	}
	for _, summary := range b.display.Topics {
		if summary.Range != nil {
			t.Fatal("live cold open hydrated per-entry facts")
		}
	}
	var factRows, factBytes, liveBytes int
	if err := b.db.QueryRow(`SELECT COUNT(*),COALESCE(SUM(length(payload)),0) FROM display_summary WHERE topic_dir GLOB '$range:*'`).Scan(&factRows, &factBytes); err != nil {
		t.Fatal(err)
	}
	if err := b.db.QueryRow(`SELECT COALESCE(SUM(length(payload)),0) FROM display_summary WHERE topic_dir='' OR topic_dir IN (SELECT topic_dir FROM topics)`).Scan(&liveBytes); err != nil {
		t.Fatal(err)
	}
	t.Logf("entries=%d live_summary_bytes=%d separately_keyed_range_rows=%d range_payload_bytes=%d bytes_per_entry=%.2f", entries, liveBytes, factRows, factBytes, float64(factBytes)/float64(entries))
	if factRows < 5000 {
		t.Fatal("fixture did not exercise per-entry facts")
	}
	start := o.readRows()
	rows, _, _, err := b.TopicRange("long-00", 0, 17, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenderRangeRows(rows, ViewInput{}, "en"); err != nil {
		t.Fatal(err)
	}
	o.mu.Lock()
	facts := o.rows["range-facts-read"]
	o.mu.Unlock()
	decoded := o.readRows() - start
	if facts != 17 || decoded != 35 || o.count("entries-full-load") != 0 {
		t.Fatalf("facts=%d all_decoded=%d", facts, decoded)
	}
	// The board-wide item rationale references e3 outside this topic: one
	// indexed reference read is expected in addition to raw rows and facts.
	t.Logf("range decoded raw=17 facts=%d reference_points=1 full_loads=0", facts)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	// A Phase-1 format-1 side table is disposable. The authoritative schema
	// stays 1 and the first format-2 open rebuilds exactly once.
	raw, err := openBoardDBHandle(dir, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.db.Exec(`UPDATE display_summary SET payload=? WHERE topic_dir='$stamp'`, folderJSON(boardDisplayStamp{1, 1})); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	var first displayObserver
	upgraded := openTestBoardDB(t, dir, nil, first.options())
	if first.count("display-summary-rebuild") != 1 || first.count("entries-full-load") != 1 {
		t.Fatal("format1 did not rebuild once")
	}
	if err := upgraded.Close(); err != nil {
		t.Fatal(err)
	}
	var next displayObserver
	reopened := openTestBoardDB(t, dir, nil, next.options())
	if next.count("display-summary-rebuild") != 0 || next.count("entries-full-load") != 0 || next.count("range-facts-read") != 0 {
		t.Fatal("valid stamp reread history")
	}
	rows, _, _, err = reopened.TopicRange("long-00", 0, 7, false)
	if err != nil {
		t.Fatal(err)
	}
	html, err := RenderRangeRows(rows, ViewInput{}, "en")
	if err != nil || html == "" {
		t.Fatal("rebuilt range lost facts", err)
	}
}

func TestTopicRangeHiddenAccumulation(t *testing.T) {
	for _, test := range []struct {
		name       string
		total      int
		visible    []int // Positions after the two raw entries excluded by the cursor.
		allVisible bool
		span       int
		rendered   int
		reads      []int
	}{
		{"ordinary", 32, nil, true, 3, 3, []int{3}},
		{"hidden-first-page", 32, []int{9, 10, 11, 12}, false, 11, 3, []int{3, 27}},
		{"hidden-budget", rangeScanBudget + 32, []int{rangeScanBudget + 1}, false, rangeScanBudget, 0, []int{3, 200, 200, 200, 197}},
		{"mixed-trim", 652, []int{2, 205, 410, 411}, false, 410, 3, []int{3, 200, 200, 200}},
		{"mixed-exhausted", 13, []int{2, 10}, false, 11, 2, []int{3, 8}},
		{"hidden-exhausted", 13, nil, false, 11, 0, []int{3, 8}},
	} {
		for _, full := range []bool{false, true} {
			for _, before := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/full=%t/before=%t", test.name, full, before), func(t *testing.T) {
					doc := TopicDoc{Name: "range"}
					for i := 1; i <= test.total; i++ {
						position := i - 2
						if before {
							position = test.total - i - 1
						}
						e := Entry{ID: fmt.Sprint("e", 3*i), Seq: i, Kind: EntryAgent, Text: fmt.Sprint("visible ", i), At: stateNow.Format(time.RFC3339Nano)}
						if !test.allVisible && !slices.Contains(test.visible, position) {
							e.Kind = EntrySystem
							switch i % 3 {
							case 0:
								e.Text = "Panel [p1](#p1) added: hidden panel event"
							case 1:
								e.Text = "Stale topic nudge sent"
								e.BoardNotice = json.RawMessage(`{"stale_revision":"old"}`)
							case 2:
								e.Text = dashboardAnswerRevisionPrefix + "hidden"
							}
						}
						doc.Entries = append(doc.Entries, e)
					}
					state := State{Seq: test.total, EntrySeq: 3 * test.total, Topics: []TopicDoc{doc}}
					b := openTestBoardDB(t, createDisplayDB(t, state), nil, BoardDBOptions{})
					if full {
						b.Snapshot()
					}
					// Observe only the request, after cold open / full hydration.
					var calls int
					var reads []int
					b.opts.Observe = func(stage string) {
						if stage == "entry-range-read" {
							calls++
						}
					}
					b.opts.ObserveRows = func(stage string, n int) {
						if stage == "entry-range-read" {
							reads = append(reads, n)
						}
					}
					cursor := 6
					first, last := 9, 3*(2+test.span)
					if before {
						cursor = 3 * (test.total - 1)
						first, last = 3*(test.total-2-test.span+1), 3*(test.total-2)
					}
					rows, _, _, err := b.TopicRange("range", cursor, 3, before)
					if err != nil {
						t.Fatal(err)
					}
					if rows.FirstSeq == nil || rows.LastSeq == nil {
						t.Fatal("missing raw span")
					}
					if *rows.FirstSeq != first || *rows.LastSeq != last || rows.Remaining != test.total-2-test.span || rows.atStart != (first == 3) {
						t.Fatalf("span=%d..%d remaining=%d atStart=%t; want %d..%d remaining=%d atStart=%t",
							*rows.FirstSeq, *rows.LastSeq, rows.Remaining, rows.atStart, first, last, test.total-2-test.span, first == 3)
					}
					entries := rows.projection.topics[0].Entries
					rendered := 0
					for _, e := range entries {
						if renderableEntry(e) {
							rendered++
						}
					}
					if len(entries) != test.span || rendered != test.rendered {
						t.Fatalf("raw=%d rendered=%d; want %d/%d", len(entries), rendered, test.span, test.rendered)
					}
					if calls != len(test.reads) {
						t.Fatalf("raw reads=%d want %d", calls, len(test.reads))
					}
					if full {
						if len(reads) != 0 {
							t.Fatalf("resident request read SQLite: %v", reads)
						}
					} else if !slices.Equal(reads, test.reads) {
						t.Fatalf("decoded raw rows per read=%v want %v", reads, test.reads)
					}
					html, err := RenderRangeRows(rows, ViewInput{Location: time.UTC}, "en")
					if err != nil {
						t.Fatal(err)
					}
					want := eagerRangeOracle(t, BuildView(&state, ViewInput{Location: time.UTC}), "range", first, last, rows.atStart)
					if string(html) != want || (html != "") != (test.rendered > 0) {
						t.Fatalf("rendered HTML differs from eager span or has wrong emptiness: rendered=%d bytes=%d want=%d", rendered, len(html), len(want))
					}
				})
			}
		}
	}
}
