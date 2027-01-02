package wswhiteboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type displayObserver struct {
	mu     sync.Mutex
	stages map[string]int
	rows   map[string]int
}

func (o *displayObserver) options() BoardDBOptions {
	o.stages, o.rows = map[string]int{}, map[string]int{}
	return BoardDBOptions{Observe: func(s string) { o.mu.Lock(); defer o.mu.Unlock(); o.stages[s]++ }, ObserveRows: func(s string, n int) { o.mu.Lock(); defer o.mu.Unlock(); o.rows[s] += n }}
}
func (o *displayObserver) count(s string) int { o.mu.Lock(); defer o.mu.Unlock(); return o.stages[s] }
func (o *displayObserver) readRows() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, v := range o.rows {
		n += v
	}
	return n
}

func displayDBFixture(large bool) State {
	s := projectionFixture()
	s.PanelCounter, s.Counter = 3, 5
	s.LoadedAt = "2026-12-06T00:00:00.000Z"
	if large {
		for i := 0; i < 12; i++ {
			d := TopicDoc{Name: fmt.Sprintf("long-%02d", i)}
			for j := 0; j < 450; j++ {
				s.EntrySeq += 3
				d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntrySystem, Seq: 900, Text: fmt.Sprintf("history %d/%d", i, j), At: stateNow.Format(time.RFC3339Nano)})
			}
			s.Topics = append(s.Topics, d)
		}
	}
	return s
}

func createDisplayDB(t *testing.T, state State) string {
	t.Helper()
	dir := t.TempDir()
	b, err := CreateBoardDB(dir, &state, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}
func assertDBProjection(t *testing.T, p *BoardDisplayProjection, state *State, held []int) {
	t.Helper()
	assertDBProjectionAt(t, p, state, held, time.UTC)
}

func assertDBProjectionAt(t *testing.T, p *BoardDisplayProjection, state *State, held []int, loc *time.Location) {
	t.Helper()
	in := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held, Location: loc}
	want := BuildView(state, in)
	got := BuildProjectedView(p, in)
	wr, wu, err := RenderRegionsWithTopics(want, nil)
	if err != nil {
		t.Fatal(err)
	}
	gr, gu, err := RenderRegionsWithTopics(got, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wr, gr) || !reflect.DeepEqual(wu, gu) {
		for _, w := range wu.Topics {
			for _, g := range gu.Topics {
				if w.ID == g.ID && w.HTML != g.HTML {
					a, b := string(w.HTML), string(g.HTML)
					i := 0
					for i < min(len(a), len(b)) && a[i] == b[i] {
						i++
					}
					t.Fatalf("topic %s at %d\nwant %s\ngot %s", w.ID, i, a[max(0, i-80):min(len(a), i+250)], b[max(0, i-80):min(len(b), i+250)])
				}
			}
		}
		t.Fatal("DB projection differs in units, hashes, shell or regions")
	}
	oracle := ProjectState(*state, DisplayTail)
	byName := map[string]displayTopic{}
	for _, topic := range oracle.topics {
		byName[topic.Metadata.Name] = topic
	}
	for _, topic := range p.topics {
		if !reflect.DeepEqual(topic.Entries, byName[topic.Metadata.Name].Entries) {
			t.Fatalf("selection differs for %s", topic.Metadata.Name)
		}
	}
}

func TestBoardDBDisplayColdBoundedAndWarmCached(t *testing.T) {
	s := displayDBFixture(true)
	dir := createDisplayDB(t, s)
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())
	if b.full {
		t.Fatal("valid-stamp open loaded history")
	}
	if got := b.RelatedAgents(); !slices.Equal(got, []string{"child"}) {
		t.Fatalf("related agents %v", got)
	}
	if got := b.TopicAgentRelations()["a"]; len(got) != 1 || got[0].ReplyID != "child" {
		t.Fatalf("links %v", got)
	}
	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	p, gen, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if gen != 1 || !slices.Equal(held, []int{1}) {
		t.Fatalf("generation/held %d %v", gen, held)
	}
	// Wrefs in selected rows can ask for an arbitrarily old primary-key target.
	assertDBProjection(t, p, &s, held)
	if n := o.readRows(); n > len(s.Topics)*DisplayTail+12 {
		t.Fatalf("cold decoded %d rows for %d topics", n, len(s.Topics))
	}
	if o.count("entries-full-load") != 0 || o.count("display-summary-rebuild") != 0 {
		t.Fatal("cold projection scanned history")
	}
	rows := o.readRows()
	t.Logf("cold projection: %d historical entries, %d decoded rows, %d topics; warm projection: zero reads", s.EntrySeq/3, rows, len(s.Topics))
	again, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if again != p || o.readRows() != rows {
		t.Fatal("warm projection read or rebuilt")
	}
	// Atomic publication permits a warm accessor hit while an unrelated full
	// load/write holds the board mutex; channels establish the competing state.
	b.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		q, _, _ := b.DisplayProjection()
		if q != p {
			t.Error("lost published projection")
		}
	}()
	func() { defer b.mu.Unlock(); wstestutil.WaitSignal(t, "cached projection bypasses board lock", done) }()
	if _, err := b.SetHold(1, false); err != nil {
		t.Fatal(err)
	}
	next, _, ids := b.DisplayProjection()
	if next == p || len(ids) > 0 {
		t.Fatal("hold change reused stale projection")
	}
	if o.readRows() != rows {
		t.Fatal("hold-only change reread entries")
	}
}

func TestBoardDBDisplaySummaryRebuildCompatibility(t *testing.T) {
	for _, mode := range []string{"missing", "generation", "format", "format-10", "format-11", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			s := displayDBFixture(false)
			// Retain the broad projection fixture and add ordering boundaries far
			// outside both display tails, including a real reopen.
			order := topicOrderLongHistoryFixture(t)
			offset := s.EntrySeq
			for _, doc := range order.Topics {
				for i := range doc.Entries {
					doc.Entries[i].ID = fmt.Sprintf("e%d", offset+folderNumber(doc.Entries[i].ID, "e"))
				}
				s.Topics = append(s.Topics, doc)
			}
			s.EntrySeq += order.EntrySeq
			dir := createDisplayDB(t, s)
			raw, err := openBoardDBHandle(dir, BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing":
				_, err = raw.db.Exec(`DROP TABLE display_summary`)
			case "format-10":
				// Model the previous derived format: no ordering scalars in facts.
				rows, e := raw.db.Query("SELECT topic_dir,payload FROM display_summary WHERE topic_dir NOT LIKE '$%'")
				if e != nil {
					t.Fatal(e)
				}
				updates := map[string][]byte{}
				for rows.Next() {
					var dir string
					var payload []byte
					if e := rows.Scan(&dir, &payload); e != nil {
						t.Fatal(e)
					}
					var summary map[string]json.RawMessage
					if e := json.Unmarshal(payload, &summary); e != nil {
						t.Fatal(e)
					}
					if facts, ok := summary["Facts"]; ok {
						var fields map[string]json.RawMessage
						if e := json.Unmarshal(facts, &fields); e != nil {
							t.Fatal(e)
						}
						delete(fields, "OrderSeq")
						delete(fields, "OrderAt")
						summary["Facts"] = folderJSON(fields)
					}
					updates[dir] = folderJSON(summary)
				}
				if e := rows.Err(); e != nil {
					t.Fatal(e)
				}
				if e := rows.Close(); e != nil {
					t.Fatal(e)
				}
				for dir, payload := range updates {
					if _, e := raw.db.Exec("UPDATE display_summary SET payload=? WHERE topic_dir=?", payload, dir); e != nil {
						t.Fatal(e)
					}
				}
				_, err = raw.db.Exec("UPDATE display_summary SET payload=? WHERE topic_dir='$stamp'", folderJSON(boardDisplayStamp{1, 10}))
			case "format-11":
				_, err = raw.db.Exec("UPDATE display_summary SET payload=? WHERE topic_dir='$stamp'", folderJSON(boardDisplayStamp{1, 11}))
			case "format":
				_, err = raw.db.Exec(`UPDATE display_summary SET payload=? WHERE topic_dir='$stamp'`, folderJSON(boardDisplayStamp{1, summaryFormat + 1}))
			case "corrupt":
				_, err = raw.db.Exec(`UPDATE display_summary SET payload='bad' WHERE topic_dir=''`)
			case "generation":
				// An older binary's explicit table writes leave unknown side tables alone.
				// Rewrite a panel body and append an event, then bump the authority stamp.
				tx, e := raw.db.Begin()
				if e != nil {
					t.Fatal(e)
				}
				defer tx.Rollback()
				if _, e = tx.Exec(`UPDATE panels SET body='old writer revised body' WHERE entry_id='e6'`); e != nil {
					t.Fatal(e)
				}
				s.EntrySeq++
				entry := Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Seq: 902, Kind: EntrySystem, Text: "old writer append", At: stateNow.Format(time.RFC3339Nano)}
				if _, e = tx.Exec(`INSERT INTO entries(entry_id,entry_seq,topic_dir,entry_json) VALUES(?,?,?,?)`, entry.ID, s.EntrySeq, "t1", folderJSON(entry)); e != nil {
					t.Fatal(e)
				}
				var data []byte
				if e = tx.QueryRow(`SELECT state_json FROM board_meta WHERE id=1`).Scan(&data); e != nil {
					t.Fatal(e)
				}
				var meta State
				if e = json.Unmarshal(data, &meta); e != nil {
					t.Fatal(e)
				}
				meta.EntrySeq = s.EntrySeq
				if _, e = tx.Exec(`UPDATE board_meta SET generation=generation+1,state_json=? WHERE id=1`, folderJSON(meta)); e != nil {
					t.Fatal(e)
				}
				err = tx.Commit()
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
			var o displayObserver
			b := openTestBoardDB(t, dir, nil, o.options())
			if o.count("display-summary-rebuild") != 1 || o.count("entries-full-load") != 1 {
				t.Fatalf("rebuild stages %v", o.stages)
			}
			p, _, held, err := b.DisplayProjectionErr()
			if err != nil {
				t.Fatal(err)
			}
			state := b.State()
			assertDBProjection(t, p, state, held)
			assertTopicOrderProjectionParity(t, b, state)
			var stampRaw []byte
			if err := b.db.QueryRow("SELECT payload FROM display_summary WHERE topic_dir='$stamp'").Scan(&stampRaw); err != nil {
				t.Fatal(err)
			}
			var stamp boardDisplayStamp
			if err := json.Unmarshal(stampRaw, &stamp); err != nil || stamp.Format != summaryFormat {
				t.Fatalf("ordering summaries did not rebuild to format %d: %+v, %v", summaryFormat, stamp, err)
			}
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			var next displayObserver
			reopened := openTestBoardDB(t, dir, nil, next.options())
			if reopened.full || next.count("display-summary-rebuild") != 0 || next.readRows() != 0 {
				t.Fatal("summary rebuilt more than once")
			}
			p, _, held, err = reopened.DisplayProjectionErr()
			if err != nil {
				t.Fatal(err)
			}
			assertDBProjection(t, p, state, held)
			assertTopicOrderProjectionParity(t, reopened, state)
			rows := next.readRows()
			again, _, _, err := reopened.DisplayProjectionErr()
			if err != nil || again != p || next.readRows() != rows {
				t.Fatalf("warm order projection reread/rebuilt: %v", err)
			}
			if reopened.full || next.count("entries-full-load") != 0 || next.count("display-summary-rebuild") != 0 {
				t.Fatalf("valid format-%d reopen loaded full history or rebuilt", summaryFormat)
			}
		})
	}
}

func TestBoardDBDisplayLazyAccessorsAndArchive(t *testing.T) {
	for _, accessor := range []string{"Snapshot", "SnapshotWithHolds", "State", "Update", "ExportArchive", "BackupLegacy"} {
		t.Run(accessor, func(t *testing.T) {
			s := displayDBFixture(false)
			dir := createDisplayDB(t, s)
			var o displayObserver
			b := openTestBoardDB(t, dir, nil, o.options())
			var got *State
			switch accessor {
			case "Snapshot":
				got, _ = b.Snapshot()
			case "SnapshotWithHolds":
				got, _, _ = b.SnapshotWithHolds()
			case "State":
				got = b.State()
			case "Update":
				if err := b.Update(func(work *State) error { got = work.clone(); return nil }); err != nil {
					t.Fatal(err)
				}
			case "ExportArchive":
				data, err := b.ExportArchive()
				if err != nil {
					t.Fatal(err)
				}
				zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range zr.File {
					if strings.Contains(f.Name, "display_summary") || strings.Contains(f.Name, "sqlite") {
						t.Fatalf("summary in archive: %s", f.Name)
					}
				}
				zipPath := filepath.Join(t.TempDir(), "board.zip")
				if err := os.WriteFile(zipPath, data, 0600); err != nil {
					t.Fatal(err)
				}
				got, _, err = readBoardArchive(zipPath)
				if err != nil {
					t.Fatal(err)
				}
			case "BackupLegacy":
				backup := filepath.Join(t.TempDir(), "backup")
				if err := b.BackupLegacy(backup); err != nil {
					t.Fatal(err)
				}
				var err error
				got, err = (FolderStore{Dir: backup}).Open(nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			want := s.clone()
			if accessor == "ExportArchive" || accessor == "BackupLegacy" {
				// Legacy archive readers intentionally migrate old body/close metadata.
				want.migrateLegacyContent()
				want.migrateCloseResults()
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s state differs", accessor)
			}
			if o.count("entries-full-load") != 1 {
				t.Fatalf("loads %d", o.count("entries-full-load"))
			}
		})
	}
}

func TestBoardDBDisplayWriteIncrementalAndReopen(t *testing.T) {
	s := displayDBFixture(false)
	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	old, _, _ := b.DisplayProjection()
	oldLookup := old.lookup([]string{"e3"})
	untouched := b.display.Topics["b"]
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("a", Entry{Kind: EntryAgent, Text: "new line", Inputs: json.RawMessage(`[{"inbox_id":"new","excerpt":"new input"}]`)}, stateNow)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if b.display.Topics["b"] != untouched {
		t.Fatal("untouched summary recomputed")
	}
	p, _, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p, b.State(), held)
	if !reflect.DeepEqual(old.lookup([]string{"e3"}), oldLookup) {
		t.Fatal("old lookup drifted")
	}
	want := b.State()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var o displayObserver
	reopened := openTestBoardDB(t, dir, nil, o.options())
	if o.count("display-summary-rebuild") != 0 || reopened.full {
		t.Fatal("new writer left invalid stamp")
	}
	p, _, held, err = reopened.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p, want, held)
}

func TestBoardDBDisplayConcurrentReadersAndWriter(t *testing.T) {
	s := displayDBFixture(false)
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 8; j++ {
				p, _, _, err := b.DisplayProjectionErr()
				if err != nil {
					t.Error(err)
					return
				}
				v := BuildProjectedView(p, ViewInput{LazyHistory: true})
				if len(v.Topics) == 0 {
					t.Error("empty view")
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for j := 0; j < 8; j++ {
			if err := b.Update(func(s *State) error {
				s.Seq++
				s.appendEntry("a", Entry{Kind: EntryAgent, Text: "concurrent"}, stateNow)
				return nil
			}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	close(start)
	wg.Wait()
}

func TestBoardDBDisplayTopicsScopeAndLookup(t *testing.T) {
	s := displayDBFixture(true)
	var o displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, o.options())
	p, _, _, err := b.DisplayTopics([]string{"b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.topics) != 1 || p.topics[0].Metadata.Name != "b" || o.readRows() != 1 {
		t.Fatalf("scope read %d topics, %d rows", len(p.topics), o.readRows())
	}
	target := b.LookupEntries([]string{"e3", "e6", "missing"})
	if len(target) != 2 || target["e3"].Topic != "a" || target["e6"].Entry.Text != "Old ![image](old.png)" {
		t.Fatalf("targets %+v", target)
	}
	rows := o.readRows()
	b.LookupEntries([]string{"e3", "e6", "missing"})
	if o.readRows() != rows {
		t.Fatal("point cache missed")
	}
	meta, _, _ := b.TopicMetadata()
	for _, doc := range meta.Topics {
		if len(doc.Entries) > 0 {
			t.Fatal("metadata contains entries")
		}
	}
	if b.full || o.count("entries-full-load") > 0 {
		t.Fatal("scoped lookup loaded board")
	}
}

// Build the small driver from v0.55.1 in a temporary git archive and pass its
// path to exercise the real old reader/writer against the added side table.
func TestBoardDBDisplayOldBinaryCompatibility(t *testing.T) {
	binary := os.Getenv("WS_COMPAT_BOARD_0551")
	if binary == "" {
		t.Skip("set WS_COMPAT_BOARD_0551 to a v0.55.1 BoardDB driver")
	}
	s := displayDBFixture(false)
	dir := createDisplayDB(t, s)
	run := func(mode string) []byte {
		t.Helper()
		data, err := exec.Command(binary, dir, mode).CombinedOutput()
		if err != nil {
			t.Fatalf("old binary %s: %v %s", mode, err, data)
		}
		return data
	}
	var old State
	if err := json.Unmarshal(run("read"), &old); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&old, &s) {
		t.Fatal("old binary cannot read new DB")
	}
	if err := json.Unmarshal(run("update"), &old); err != nil {
		t.Fatal(err)
	}
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())
	if o.count("display-summary-rebuild") != 1 || o.count("entries-full-load") != 1 {
		t.Fatal("old writer did not invalidate summary")
	}
	if !reflect.DeepEqual(b.State(), &old) {
		t.Fatal("old writer state changed on new reopen")
	}
	p, _, held := b.DisplayProjection()
	assertDBProjection(t, p, &old, held)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var next displayObserver
	reopened := openTestBoardDB(t, dir, nil, next.options())
	if reopened.full || next.count("display-summary-rebuild") != 0 {
		t.Fatal("old binary rebuild repeated")
	}
}

func BenchmarkBoardDBDisplayProjection(b *testing.B) {
	s := displayDBFixture(true)
	dir := b.TempDir()
	created, err := CreateBoardDB(dir, &s, BoardDBOptions{})
	if err != nil {
		b.Fatal(err)
	}
	if err := created.Close(); err != nil {
		b.Fatal(err)
	}
	b.Run("cold", func(b *testing.B) {
		rows := 0
		opts := BoardDBOptions{ObserveRows: func(_ string, n int) { rows += n }}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			board, err := OpenBoardDB(dir, nil, opts)
			if err != nil {
				b.Fatal(err)
			}
			if _, _, _, err := board.DisplayProjectionErr(); err != nil {
				b.Fatal(err)
			}
			if err := board.Close(); err != nil {
				b.Fatal(err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(rows)/float64(b.N), "entry-rows/op")
	})
	b.Run("warm", func(b *testing.B) {
		rows := 0
		board, err := OpenBoardDB(dir, nil, BoardDBOptions{ObserveRows: func(_ string, n int) { rows += n }})
		if err != nil {
			b.Fatal(err)
		}
		defer board.Close()
		board.DisplayProjection()
		rows = 0
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			board.DisplayProjection()
		}
		b.StopTimer()
		b.ReportMetric(float64(rows)/float64(b.N), "entry-rows/op")
	})
}

func TestBoardDBDisplayOwnsSelectedPayloads(t *testing.T) {
	s := displayDBFixture(false)
	b, err := CreateBoardDB(t.TempDir(), &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	initial := append([]byte(nil), s.Topics[1].Entries[0].Inputs...)
	s.Topics[1].Entries[0].Inputs[0] = 'x'
	p, _, _ := b.DisplayProjection()
	for _, topic := range p.topics {
		if topic.Metadata.Name == "b" && !bytes.Equal(topic.Entries[0].Inputs, initial) {
			t.Fatal("Create selected payload aliases caller state")
		}
	}
	var retained *State
	var id string
	if err := b.Update(func(work *State) error {
		retained = work
		work.Seq++
		work.appendEntry("a", Entry{Kind: EntryAgent, Text: "owned", Inputs: json.RawMessage(`[{"excerpt":"owned input"}]`)}, stateNow)
		id = work.Topics[0].Entries[len(work.Topics[0].Entries)-1].ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	expected := append([]byte(nil), retained.Topics[0].Entries[len(retained.Topics[0].Entries)-1].Inputs...)
	retained.Topics[0].Entries[len(retained.Topics[0].Entries)-1].Inputs[0] = 'x'
	p, _, _ = b.DisplayProjection()
	for _, topic := range p.topics {
		for _, entry := range topic.Entries {
			if entry.ID == id && !bytes.Equal(entry.Inputs, expected) {
				t.Fatal("Update selected payload aliases callback state")
			}
		}
	}
	if target := p.lookup([]string{id})[id]; !bytes.Equal(target.Entry.Inputs, expected) {
		t.Fatal("point lookup aliases callback state")
	}
}

func display500TopicFixture() State {
	const totalTopics = 500
	s := State{
		Seq:          10,
		LoadedAt:     "2026-12-14T00:00:00.000Z",
		Labels:       map[string]string{},
		CloseResults: map[string]string{},
	}
	baseTime := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	nextEntry := func() string {
		s.EntrySeq++
		return fmt.Sprintf("e%d", s.EntrySeq)
	}
	for i := 0; i < totalTopics; i++ {
		name := fmt.Sprintf("t%03d", i)
		at := baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		doc := TopicDoc{
			Name:      name,
			Changed:   1,
			ChangedAt: at,
		}
		seq := 1 + (i % 8)
		e1 := Entry{
			ID:   nextEntry(),
			Seq:  seq,
			Kind: EntryAgent,
			Text: fmt.Sprintf("Initial update for %s", name),
			At:   at,
		}
		if i == 5 {
			e1.Seq = 9
			e1.Inputs = json.RawMessage(`[{"inbox_id":"in-shared","sent_at":1797210000000,"excerpt":"shared batch input"}]`)
		} else if i == 6 {
			e1.Seq = 9
		}
		doc.Entries = append(doc.Entries, e1)

		if i%25 == 0 {
			s.PanelCounter++
			pid := fmt.Sprintf("p%d", s.PanelCounter)
			doc.Entries = append(doc.Entries, Entry{
				ID:        nextEntry(),
				Seq:       seq,
				Kind:      EntryPanel,
				PanelID:   pid,
				PanelName: fmt.Sprintf("Panel %03d", i),
				Text:      fmt.Sprintf("Panel body for %s", name),
				At:        at,
			})
		}

		if i < 10 {
			s.Counter++
			id := s.Counter
			cls := ClassPolicy
			opts := []string{"Option A", "Option B"}
			if i%3 == 1 {
				cls = ClassCheck
				opts = nil
			} else if i%3 == 2 {
				cls = ClassTechnical
				opts = nil
			}
			status := StatusOpen
			answer := ""
			if i == 8 || i == 9 {
				status = StatusAnswered
				answer = "a"
			}
			s.Items = append(s.Items, Item{
				ID:        id,
				Topic:     name,
				Class:     cls,
				Status:    status,
				Title:     fmt.Sprintf("Ask %d on %s", id, name),
				Options:   opts,
				Answer:    answer,
				Asked:     1,
				Changed:   1,
				ChangedAt: at,
			})
			doc.Entries = append(doc.Entries, Entry{
				ID:     nextEntry(),
				Seq:    seq,
				Kind:   EntrySystem,
				ItemID: id,
				Text:   fmt.Sprintf("Item {{%d}} added [%s]", id, cls),
				At:     at,
			})
		}

		if i%50 == 0 {
			s.Labels[name] = fmt.Sprintf("Topic %03d", i)
		}
		// 50 open plus the 30-topic closed window shows 80 topics, within the
		// timeline cache budget; the other 420 closed topics stay deferred.
		if i >= 50 {
			s.ClosedTopics = append(s.ClosedTopics, name)
			s.CloseResults[name] = "Done."
		}
		s.Topics = append(s.Topics, doc)
	}
	return s
}

func TestBoardDBDisplay500TopicIncrementalAndTimelineCache(t *testing.T) {
	s := display500TopicFixture()
	dir := t.TempDir()
	b, err := CreateBoardDB(dir, &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })

	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}

	rebuilds := func() uint64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.displayTopicRebuilds
	}
	tlComputes := func() uint64 {
		return b.timelineViewComputes.Load()
	}

	// 1. Initial DisplayProjection builds all 500 topics once; BuildProjectedView
	// computes and caches timelines only for the 80 shown topics.
	p0, _, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if got := rebuilds(); got != 500 {
		t.Fatalf("initial displayTopicRebuilds = %d, want 500", got)
	}
	assertDBProjection(t, p0, b.State(), held0)
	if got := tlComputes(); got != 80 {
		t.Fatalf("initial timelineViewComputes = %d, want 80", got)
	}

	// Repeat BuildProjectedView on the same projection hits warm cache (0 computes).
	_ = BuildProjectedView(p0, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held0, Location: time.UTC})
	if got := tlComputes(); got != 80 {
		t.Fatalf("warm repeat timelineViewComputes = %d, want 80", got)
	}
	if all := assertTimelineCacheBudget(t, p0); len(all) != 80 {
		t.Fatalf("cached timelines = %d, want the 80 shown topics", len(all))
	}

	// 2. Single-topic entry update rebuilds ONLY 1 displayTopic and computes ONLY 1 timeline.
	prevRebuilds, prevTL := rebuilds(), tlComputes()
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("t000", Entry{Kind: EntryAgent, Text: "Single topic delta"}, stateNow)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p1, _, held1, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 1 {
		t.Fatalf("single-topic entry update displayTopicRebuilds delta = %d, want 1", delta)
	}
	assertDBProjection(t, p1, b.State(), held1)
	if delta := tlComputes() - prevTL; delta != 1 {
		t.Fatalf("single-topic entry update timelineViewComputes delta = %d, want 1", delta)
	}

	// 3. Single-topic pure item-only update (without appending an entry) bumps
	// topicItemsRev ONLY, invalidating that 1 topic's timeline facts.
	b.mu.Lock()
	entryRevBefore := b.topicEntryRev["t002"]
	itemsRevBefore := b.topicItemsRev["t002"]
	b.mu.Unlock()
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	if err := b.Update(func(work *State) error {
		work.Seq++
		for i := range work.Items {
			if work.Items[i].Topic == "t002" {
				work.Items[i].Title = "Updated item-only title on t002"
				work.Items[i].Changed = work.Seq
				work.Items[i].ChangedAt = stateNow.Add(time.Minute).Format(time.RFC3339Nano)
				break
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	entryRevAfter := b.topicEntryRev["t002"]
	itemsRevAfter := b.topicItemsRev["t002"]
	b.mu.Unlock()
	if entryRevAfter != entryRevBefore {
		t.Fatalf("item-only update bumped topicEntryRev from %d to %d", entryRevBefore, entryRevAfter)
	}
	if itemsRevAfter == itemsRevBefore {
		t.Fatalf("item-only update did not advance topicItemsRev (%d)", itemsRevAfter)
	}
	p2, _, held2, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 1 {
		t.Fatalf("item-only update displayTopicRebuilds delta = %d, want 1", delta)
	}
	assertDBProjection(t, p2, b.State(), held2)
	if delta := tlComputes() - prevTL; delta != 1 {
		t.Fatalf("item-only update timelineViewComputes delta = %d, want 1", delta)
	}

	// 4. Multiple commits before DisplayProjection() accumulate dirty topics cleanly.
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	for _, target := range []string{"t011", "t012"} {
		if err := b.Update(func(work *State) error {
			work.Seq++
			work.appendEntry(target, Entry{Kind: EntryAgent, Text: "Batch commit on " + target}, stateNow.Add(2*time.Minute))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	p3, _, held3, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 2 {
		t.Fatalf("two-topic update displayTopicRebuilds delta = %d, want 2", delta)
	}
	assertDBProjection(t, p3, b.State(), held3)
	if delta := tlComputes() - prevTL; delta != 2 {
		t.Fatalf("two-topic update timelineViewComputes delta = %d, want 2", delta)
	}

	// 5. Structural changes: topic create, rename/adopt, delete, and LoadArchive
	// each force a full rebuild and preserve byte-for-byte parity.
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.Topics = append(work.Topics, TopicDoc{Name: "t-temp-empty", Body: "temporary empty topic", Changed: work.Seq})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pCreate, _, heldCreate, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 501 {
		t.Fatalf("topic create displayTopicRebuilds delta = %d, want 501", delta)
	}
	assertDBProjection(t, pCreate, b.State(), heldCreate)
	if delta := tlComputes() - prevTL; delta != 81 {
		t.Fatalf("topic create timelineViewComputes delta = %d, want 81", delta)
	}

	// Delete the empty topic.
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.Topics = slices.DeleteFunc(work.Topics, func(d TopicDoc) bool { return d.Name == "t-temp-empty" })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pDelete, _, heldDelete, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 500 {
		t.Fatalf("topic delete displayTopicRebuilds delta = %d, want 500", delta)
	}
	assertDBProjection(t, pDelete, b.State(), heldDelete)
	if delta := tlComputes() - prevTL; delta != 80 {
		t.Fatalf("topic delete timelineViewComputes delta = %d, want 80", delta)
	}

	// Rename/adopt t020 -> t020-renamed while preserving its entry history.
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	if err := b.Update(func(work *State) error {
		work.Seq++
		for i := range work.Topics {
			if work.Topics[i].Name == "t020" {
				work.Topics[i].Name = "t020-renamed"
				break
			}
		}
		if work.Labels == nil {
			work.Labels = map[string]string{}
		}
		work.Labels["t020-renamed"] = "t020"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pRename, _, heldRename, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 500 {
		t.Fatalf("topic rename displayTopicRebuilds delta = %d, want 500", delta)
	}
	assertDBProjection(t, pRename, b.State(), heldRename)
	if delta := tlComputes() - prevTL; delta != 80 {
		t.Fatalf("topic rename timelineViewComputes delta = %d, want 80", delta)
	}

	// LoadArchive forces full rebuild and resets holds.
	archiveBytes, err := b.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "board500.zip")
	if err := os.WriteFile(zipPath, archiveBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	if _, _, err := b.LoadArchive(zipPath, stateNow); err != nil {
		t.Fatal(err)
	}
	pLoaded, _, heldLoaded, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if len(heldLoaded) != 0 {
		t.Fatalf("held after LoadArchive = %v, want empty", heldLoaded)
	}
	if delta := rebuilds() - prevRebuilds; delta != 500 {
		t.Fatalf("LoadArchive displayTopicRebuilds delta = %d, want 500", delta)
	}
	assertDBProjection(t, pLoaded, b.State(), heldLoaded)
	if delta := tlComputes() - prevTL; delta != 80 {
		t.Fatalf("LoadArchive timelineViewComputes delta = %d, want 80", delta)
	}
}

func TestBoardDBHoldRevAdvancesWithoutGenerationBumpAndRefreshesTimeline(t *testing.T) {
	b, _ := createHoldTestBoard(t, `
<wb:topic name="alpha">
  <wb:add class="policy"><wb:title>Pick DB</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>
  <wb:add class="check"><wb:title>Verify backup</wb:title></wb:add>
</wb:topic>
<wb:topic name="beta">
  <wb:add class="technical"><wb:title>Ack note</wb:title></wb:add>
</wb:topic>
`)

	holdRev := func() uint64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.holdRev
	}
	rebuilds := func() uint64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.displayTopicRebuilds
	}

	// Warm initial projection and timeline cache.
	p0, gen0, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p0, b.State(), held0)
	baseRebuilds := rebuilds()
	baseHoldRev := holdRev()

	// 1. SetHold(1, true): bumps holdRev, does NOT bump generation, 0 displayTopicRebuilds.
	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	if b.Revision() != gen0 {
		t.Fatalf("SetHold(1, true) bumped generation from %d to %d", gen0, b.Revision())
	}
	if hr := holdRev(); hr != baseHoldRev+1 {
		t.Fatalf("SetHold(1, true) holdRev = %d, want %d", hr, baseHoldRev+1)
	}
	p1, gen1, held1, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if gen1 != gen0 || !slices.Equal(held1, []int{1}) {
		t.Fatalf("after SetHold(1, true): gen=%d held=%v", gen1, held1)
	}
	if rebuilds() != baseRebuilds {
		t.Fatalf("SetHold(1, true) rebuilt displayTopics: got %d, want %d", rebuilds(), baseRebuilds)
	}
	assertDBProjection(t, p1, b.State(), held1)

	// No-op SetHold(1, true) does NOT bump holdRev or invalidate p1.
	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	if hr := holdRev(); hr != baseHoldRev+1 {
		t.Fatalf("no-op SetHold bumped holdRev to %d", hr)
	}
	p1Again, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if p1Again != p1 {
		t.Fatal("no-op SetHold invalidated cached DisplayProjection")
	}

	// Caller in.Held override bypasses cache without poisoning p1's cached timeline.
	overrideView := BuildProjectedView(p1, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: []int{2}, Location: time.UTC})
	wantOverride := BuildView(b.State(), ViewInput{ReplyID: "fixture", LazyHistory: true, Held: []int{2}, Location: time.UTC})
	or1, ou1, err := RenderRegionsWithTopics(wantOverride, nil)
	if err != nil {
		t.Fatal(err)
	}
	or2, ou2, err := RenderRegionsWithTopics(overrideView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(or1, or2) || !reflect.DeepEqual(ou1, ou2) {
		t.Fatal("Held override did not match BuildView")
	}
	assertDBProjection(t, p1, b.State(), held1)

	// 2. SetHold(1, false): bumps holdRev, does NOT bump generation, 0 displayTopicRebuilds.
	if _, err := b.SetHold(1, false); err != nil {
		t.Fatal(err)
	}
	if b.Revision() != gen0 {
		t.Fatalf("SetHold(1, false) bumped generation from %d to %d", gen0, b.Revision())
	}
	if hr := holdRev(); hr != baseHoldRev+2 {
		t.Fatalf("SetHold(1, false) holdRev = %d, want %d", hr, baseHoldRev+2)
	}
	p2, _, held2, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if rebuilds() != baseRebuilds {
		t.Fatalf("SetHold(1, false) rebuilt displayTopics: got %d, want %d", rebuilds(), baseRebuilds)
	}
	assertDBProjection(t, p2, b.State(), held2)

	// 3. SetHolds([1, 2, 3], true) and SetHolds([2], false): bump holdRev without generation bump.
	if changed, _, err := b.SetHolds([]int{1, 2, 3}, true); err != nil || !slices.Equal(changed, []int{1, 2, 3}) {
		t.Fatalf("SetHolds true = %v, %v", changed, err)
	}
	if b.Revision() != gen0 {
		t.Fatalf("SetHolds(true) bumped generation from %d to %d", gen0, b.Revision())
	}
	if hr := holdRev(); hr != baseHoldRev+3 {
		t.Fatalf("SetHolds(true) holdRev = %d, want %d", hr, baseHoldRev+3)
	}
	p3, _, held3, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if rebuilds() != baseRebuilds {
		t.Fatalf("SetHolds(true) rebuilt displayTopics: got %d, want %d", rebuilds(), baseRebuilds)
	}
	assertDBProjection(t, p3, b.State(), held3)

	if changed, _, err := b.SetHolds([]int{2}, false); err != nil || !slices.Equal(changed, []int{2}) {
		t.Fatalf("SetHolds false = %v, %v", changed, err)
	}
	if b.Revision() != gen0 {
		t.Fatalf("SetHolds(false) bumped generation from %d to %d", gen0, b.Revision())
	}
	if hr := holdRev(); hr != baseHoldRev+4 {
		t.Fatalf("SetHolds(false) holdRev = %d, want %d", hr, baseHoldRev+4)
	}
	p4, _, held4, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if rebuilds() != baseRebuilds {
		t.Fatalf("SetHolds(false) rebuilt displayTopics: got %d, want %d", rebuilds(), baseRebuilds)
	}
	assertDBProjection(t, p4, b.State(), held4)

	// 4. Commit-time hold clear via Update answering held item 1 bumps holdRev.
	hrBefore := holdRev()
	if err := b.Update(func(st *State) error {
		mustApply(t, st, `<wb:answer id="1" value="a">1=a</wb:answer>`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if hr := holdRev(); hr != hrBefore+1 {
		t.Fatalf("commit-time item answer clear holdRev = %d, want %d", hr, hrBefore+1)
	}
	p5, _, held5, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(held5, []int{3}) {
		t.Fatalf("held after answering item 1 = %v, want [3]", held5)
	}
	assertDBProjection(t, p5, b.State(), held5)

	// 5. Commit-time clearAllHolds via LoadedAt change bumps holdRev and clears remaining holds.
	hrBefore = holdRev()
	if err := b.Update(func(st *State) error {
		st.LoadedAt = "2026-12-15T00:00:00.000Z"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if hr := holdRev(); hr != hrBefore+1 {
		t.Fatalf("LoadedAt clearAllHolds holdRev = %d, want %d", hr, hrBefore+1)
	}
	p6, _, held6, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if len(held6) != 0 {
		t.Fatalf("held after LoadedAt change = %v, want empty", held6)
	}
	assertDBProjection(t, p6, b.State(), held6)

	// 6. LoadArchive resets holds and bumps holdRev.
	if _, err := b.SetHold(2, true); err != nil {
		t.Fatal(err)
	}
	pHeld, _, heldBeforeArchive, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, pHeld, b.State(), heldBeforeArchive)

	archiveBytes, err := b.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "holds-archive.zip")
	if err := os.WriteFile(zipPath, archiveBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	hrBefore = holdRev()
	if _, _, err := b.LoadArchive(zipPath, stateNow); err != nil {
		t.Fatal(err)
	}
	if hr := holdRev(); hr != hrBefore+1 {
		t.Fatalf("LoadArchive holdRev = %d, want %d", hr, hrBefore+1)
	}
	pAfterArchive, _, heldAfterArchive, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if len(heldAfterArchive) != 0 {
		t.Fatalf("held after LoadArchive = %v, want empty", heldAfterArchive)
	}
	assertDBProjection(t, pAfterArchive, b.State(), heldAfterArchive)
}

func TestBoardDBDisplayCrossTopicBatchSeqInvalidationAndRollback(t *testing.T) {
	at := stateNow.Format(time.RFC3339Nano)
	initial := State{
		Seq:      5,
		EntrySeq: 3,
		LoadedAt: "2026-12-14T00:00:00.000Z",
		Topics: []TopicDoc{
			{Name: "alpha", Entries: []Entry{{ID: "e1", Seq: 5, Kind: EntryAgent, Text: "alpha shared batch", At: at}}},
			{Name: "beta", Entries: []Entry{{ID: "e2", Seq: 5, Kind: EntryAgent, Text: "beta shared batch", At: at}}},
			{Name: "gamma", Entries: []Entry{{ID: "e3", Seq: 4, Kind: EntryAgent, Text: "gamma unrelated batch", At: at}}},
		},
	}
	dir := t.TempDir()
	var failBeforeCommit atomic.Bool
	b, err := CreateBoardDB(dir, &initial, BoardDBOptions{
		Fault: func(stage string) error {
			if failBeforeCommit.Load() && stage == "transaction-before-commit" {
				return folderCrash
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })

	rebuilds := func() uint64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.displayTopicRebuilds
	}
	tlComputes := func() uint64 {
		return b.timelineViewComputes.Load()
	}

	// Warm initial projection and timeline cache (3 topics).
	p0, _, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p0, b.State(), held0)

	// 1. Rollback a cross-topic input stamp BEFORE commit (Fault at transaction-before-commit)
	// and via callback error; verify indexes and caches are NOT poisoned.
	failBeforeCommit.Store(true)
	err = b.Update(func(work *State) error {
		work.EntrySeq++
		work.Topics[0].Entries = append(work.Topics[0].Entries, Entry{
			ID:     fmt.Sprintf("e%d", work.EntrySeq),
			Seq:    5,
			Kind:   EntryAgent,
			Text:   "rolled back input stamp",
			Inputs: json.RawMessage(`[{"inbox_id":"bad","sent_at":1797210000000,"excerpt":"rolled back header"}]`),
			At:     stateNow.Add(time.Second).Format(time.RFC3339Nano),
		})
		return nil
	})
	failBeforeCommit.Store(false)
	if !errors.Is(err, folderCrash) {
		t.Fatalf("expected folderCrash rollback, got %v", err)
	}
	cbErr := errors.New("callback abort")
	err = b.Update(func(work *State) error {
		work.EntrySeq++
		work.Topics[0].Entries = append(work.Topics[0].Entries, Entry{
			ID:     fmt.Sprintf("e%d", work.EntrySeq),
			Seq:    5,
			Kind:   EntryAgent,
			Text:   "callback abort input stamp",
			Inputs: json.RawMessage(`[{"inbox_id":"bad2","sent_at":1797210000000,"excerpt":"aborted header"}]`),
			At:     stateNow.Add(2 * time.Second).Format(time.RFC3339Nano),
		})
		return cbErr
	})
	if !errors.Is(err, cbErr) {
		t.Fatalf("expected callback abort, got %v", err)
	}
	// Committed state and projection must NOT contain any rolled-back header.
	pAfterRollback, _, heldRollback, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, pAfterRollback, b.State(), heldRollback)
	if len(b.display.Topics["beta"].Facts.Inputs) != 0 {
		t.Fatalf("rollback poisoned beta Facts.Inputs: %+v", b.display.Topics["beta"].Facts.Inputs)
	}

	// 2. Commit a real entry on alpha stamping Inputs on shared batch Seq=5.
	// Neither alpha nor beta previously had Inputs, so ONLY batchSeqTopics knows beta shares Seq=5!
	b.mu.Lock()
	betaRevBefore := b.topicEntryRev["beta"]
	gammaRevBefore := b.topicEntryRev["gamma"]
	b.mu.Unlock()
	prevRebuilds, prevTL := rebuilds(), tlComputes()

	if err := b.Update(func(work *State) error {
		work.EntrySeq++
		work.Topics[0].Entries = append(work.Topics[0].Entries, Entry{
			ID:     fmt.Sprintf("e%d", work.EntrySeq),
			Seq:    5,
			Kind:   EntryAgent,
			Text:   "alpha stamps shared seq 5",
			Inputs: json.RawMessage(`[{"inbox_id":"in-5","sent_at":1797210000000,"excerpt":"cross-topic header v1"}]`),
			At:     stateNow.Add(3 * time.Second).Format(time.RFC3339Nano),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	b.mu.Lock()
	betaRevAfter := b.topicEntryRev["beta"]
	gammaRevAfter := b.topicEntryRev["gamma"]
	b.mu.Unlock()
	if betaRevAfter == betaRevBefore {
		t.Fatalf("cross-topic batch Seq=5 did not advance beta topicEntryRev (%d)", betaRevAfter)
	}
	if gammaRevAfter != gammaRevBefore {
		t.Fatalf("unrelated gamma topicEntryRev changed from %d to %d", gammaRevBefore, gammaRevAfter)
	}

	p1, _, held1, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	// Only alpha (changed) and beta (crossDirty) rebuilt; gamma reused!
	if delta := rebuilds() - prevRebuilds; delta != 2 {
		t.Fatalf("cross-topic displayTopicRebuilds delta = %d, want 2 (alpha + beta)", delta)
	}
	assertDBProjection(t, p1, b.State(), held1)
	if delta := tlComputes() - prevTL; delta != 2 {
		t.Fatalf("cross-topic timelineViewComputes delta = %d, want 2 (alpha + beta)", delta)
	}
	// Verify beta's rendered HTML actually shows the propagated cross-topic header.
	v1 := BuildProjectedView(p1, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held1, Location: time.UTC})
	_, units1, err := RenderRegionsWithTopics(v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	betaHTML := ""
	for _, u := range units1.Topics {
		if u.ID == "beta" {
			betaHTML = string(u.HTML)
		}
	}
	if !strings.Contains(betaHTML, "cross-topic header v1") {
		t.Fatalf("beta HTML missing propagated cross-topic input header:\n%s", betaHTML)
	}
	// Verify beta's Range facts also picked up the new header.
	if got := b.display.Topics["beta"].Range["e2"].Inputs; len(got) != 1 || got[0].Excerpt != "cross-topic header v1" {
		t.Fatalf("beta Range[e2].Inputs = %+v, want cross-topic header v1", got)
	}

	// 3. Beta (later topic index) stamps Seq=5 with a newer header; last-topic-wins
	// must propagate back to alpha (earlier topic index) while leaving gamma untouched!
	prevRebuilds, prevTL = rebuilds(), tlComputes()
	if err := b.Update(func(work *State) error {
		work.EntrySeq++
		work.Topics[1].Entries = append(work.Topics[1].Entries, Entry{
			ID:     fmt.Sprintf("e%d", work.EntrySeq),
			Seq:    5,
			Kind:   EntryAgent,
			Text:   "beta overrides shared seq 5",
			Inputs: json.RawMessage(`[{"inbox_id":"in-5b","sent_at":1797210060000,"excerpt":"cross-topic header v2"}]`),
			At:     stateNow.Add(4 * time.Second).Format(time.RFC3339Nano),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p2, _, held2, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - prevRebuilds; delta != 2 {
		t.Fatalf("reverse cross-topic displayTopicRebuilds delta = %d, want 2 (alpha + beta)", delta)
	}
	assertDBProjection(t, p2, b.State(), held2)
	if delta := tlComputes() - prevTL; delta != 2 {
		t.Fatalf("reverse cross-topic timelineViewComputes delta = %d, want 2 (alpha + beta)", delta)
	}
	if got := b.display.Topics["alpha"].Facts.Inputs[5]; len(got) != 1 || got[0].Excerpt != "cross-topic header v2" {
		t.Fatalf("alpha Facts.Inputs[5] = %+v, want cross-topic header v2", got)
	}
}

func TestBoardDBDisplayTopicsFiltersWarmCacheAndReusesTimeline(t *testing.T) {
	s := displayDBFixture(false)
	dir := createDisplayDB(t, s)
	var o displayObserver
	b := openTestBoardDB(t, dir, nil, o.options())

	rebuilds := func() uint64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.displayTopicRebuilds
	}
	tlComputes := func() uint64 {
		return b.timelineViewComputes.Load()
	}

	// Warm full DisplayProjection and its timelineViewFacts cache.
	fullP, fullGen, fullHeld, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	in := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: fullHeld, Location: time.UTC}
	fullView := BuildProjectedView(fullP, in)
	_, fullUnits, err := RenderRegionsWithTopics(fullView, nil)
	if err != nil {
		t.Fatal(err)
	}

	rowsBefore := o.readRows()
	rebuildsBefore := rebuilds()
	tlBefore := tlComputes()

	// Warm DisplayTopics filters cached projection: 0 SQL reads, 0 displayTopicRebuilds, 0 timelineViewComputes!
	// Verify warm DisplayTopics(["b", "a"]) matches a freshly opened cold DisplayTopics(["b", "a"])
	// byte-for-byte across all rendered units (and topic "b" matches the full projection too).
	filtered, gen, held, err := b.DisplayTopics([]string{"b", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if gen != fullGen || !slices.Equal(held, fullHeld) {
		t.Fatalf("filtered gen/held = %d %v, want %d %v", gen, held, fullGen, fullHeld)
	}
	if len(filtered.topics) != 2 || filtered.topics[0].Metadata.Name != "a" || filtered.topics[1].Metadata.Name != "b" {
		t.Fatalf("filtered topics = %v, want [a b] in board order", filtered.topics)
	}
	if o.readRows() != rowsBefore {
		t.Fatalf("warm DisplayTopics read %d extra SQL rows", o.readRows()-rowsBefore)
	}
	if rebuilds() != rebuildsBefore {
		t.Fatalf("warm DisplayTopics rebuilt %d displayTopics, want 0", rebuilds()-rebuildsBefore)
	}
	filteredView := BuildProjectedView(filtered, in)
	if tlComputes() != tlBefore {
		t.Fatalf("warm filtered BuildProjectedView recomputed %d timelines, want 0", tlComputes()-tlBefore)
	}
	_, filteredUnits, err := RenderRegionsWithTopics(filteredView, nil)
	if err != nil {
		t.Fatal(err)
	}
	coldB := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	coldFiltered, _, coldHeld, err := coldB.DisplayTopics([]string{"b", "a"})
	if err != nil {
		t.Fatal(err)
	}
	coldView := BuildProjectedView(coldFiltered, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: coldHeld, Location: time.UTC})
	_, coldUnits, err := RenderRegionsWithTopics(coldView, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(filteredUnits, coldUnits) {
		t.Fatal("warm DisplayTopics([b a]) differs from cold DisplayTopics([b a])")
	}
	fullByID := map[string]TopicUnit{}
	for _, u := range fullUnits.Topics {
		fullByID[u.ID] = u
	}
	foundB := false
	for _, u := range filteredUnits.Topics {
		if u.ID == "b" {
			foundB = true
			if u.HTML != fullByID["b"].HTML {
				t.Fatal("filtered topic b HTML differs from full projection")
			}
		}
	}
	if !foundB {
		t.Fatal("filtered view missing topic b")
	}

	// Single-topic update followed directly by DisplayTopics (without intermediate DisplayProjection):
	// incrementally rebuilds ONLY the 1 dirty topic ("a"), reuses "b"'s cached timeline!
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("a", Entry{Kind: EntryAgent, Text: "direct DisplayTopics after update"}, stateNow.Add(5*time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rebuildsBefore = rebuilds()
	tlBefore = tlComputes()
	filtered2, _, held2, err := b.DisplayTopics([]string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if delta := rebuilds() - rebuildsBefore; delta != 1 {
		t.Fatalf("incremental DisplayTopics displayTopicRebuilds delta = %d, want 1", delta)
	}
	in2 := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held2, Location: time.UTC}
	filteredView2 := BuildProjectedView(filtered2, in2)
	if delta := tlComputes() - tlBefore; delta != 1 {
		t.Fatalf("incremental filtered BuildProjectedView timelineViewComputes delta = %d, want 1 (only topic a)", delta)
	}
	_, gotUnits2, err := RenderRegionsWithTopics(filteredView2, nil)
	if err != nil {
		t.Fatal(err)
	}
	updatedState := b.State()
	coldB2 := openTestBoardDB(t, createDisplayDB(t, *updatedState), nil, BoardDBOptions{})
	coldFiltered2, _, coldHeld2, err := coldB2.DisplayTopics([]string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	coldView2 := BuildProjectedView(coldFiltered2, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: coldHeld2, Location: time.UTC})
	_, coldUnits2, err := RenderRegionsWithTopics(coldView2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotUnits2, coldUnits2) {
		t.Fatal("post-update incremental DisplayTopics([a b]) differs from cold DisplayTopics([a b])")
	}

	// Following DisplayProjection reuses the already-refreshed full projection with 0 extra rebuilds
	// and matches full BuildView byte-for-byte.
	rebuildsAfterFilter := rebuilds()
	fullP2, _, heldFull2, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if rebuilds() != rebuildsAfterFilter {
		t.Fatalf("DisplayProjection after incremental DisplayTopics rebuilt %d topics, want 0", rebuilds()-rebuildsAfterFilter)
	}
	assertDBProjection(t, fullP2, updatedState, heldFull2)
}

func TestBoardDBDisplayTimelineCacheConcurrentRace(t *testing.T) {
	s := displayDBFixture(false)
	dir := t.TempDir()
	b, err := CreateBoardDB(dir, &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })

	// 6 distinct *time.Location pointers to exercise the maxCachedTimelineLocs = 4 cap.
	locs := []*time.Location{
		time.UTC,
		time.FixedZone("Z1", 1*3600),
		time.FixedZone("Z2", 2*3600),
		time.FixedZone("Z3", 3*3600),
		time.FixedZone("Z4", 4*3600),
		time.FixedZone("Z5", 5*3600),
	}

	var wg sync.WaitGroup
	start := make(chan struct{})

	// 6 concurrent readers across all 6 locations using DisplayProjection & DisplayTopics.
	for r := 0; r < len(locs); r++ {
		loc := locs[r]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 20; i++ {
				p, _, held, err := b.DisplayProjectionErr()
				if err != nil {
					t.Errorf("DisplayProjectionErr: %v", err)
					return
				}
				v := BuildProjectedView(p, ViewInput{ReplyID: "race", LazyHistory: true, Held: held, Location: loc})
				if len(v.Topics) == 0 {
					t.Errorf("empty projected view")
					return
				}
				if i%3 == 0 {
					fp, _, fheld, err := b.DisplayTopics([]string{"a", "b"})
					if err != nil {
						t.Errorf("DisplayTopics: %v", err)
						return
					}
					fv := BuildProjectedView(fp, ViewInput{ReplyID: "race", LazyHistory: true, Held: fheld, Location: loc})
					if len(fv.Topics) == 0 {
						t.Errorf("empty filtered view")
						return
					}
				}
			}
		}()
	}

	// Concurrent writer: entry appends, positive-Seq cross-topic input batch
	// stamps, and intentional rollbacks. committed is read only after wg.Wait.
	committed := map[int]string{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 15; i++ {
			if i%4 == 0 {
				_ = b.Update(func(work *State) error {
					work.Seq++
					work.appendEntry("a", Entry{Kind: EntryAgent, Seq: work.Seq, Text: "rollback", Inputs: json.RawMessage(`[{"excerpt":"rolled"}]`)}, stateNow)
					return errors.New("intentional rollback")
				})
				continue
			}
			var seq int
			if err := b.Update(func(work *State) error {
				work.Seq++
				seq = work.Seq
				work.appendEntry("a", Entry{Kind: EntryAgent, Seq: work.Seq, Text: fmt.Sprintf("race-a-%d", i)}, stateNow.Add(time.Duration(i)*time.Second))
				if i%3 == 0 {
					work.appendEntry("b", Entry{Kind: EntryAgent, Seq: work.Seq, Text: fmt.Sprintf("race-b-%d", i), Inputs: json.RawMessage(fmt.Sprintf(`[{"inbox_id":"r%d","excerpt":"race input %d"}]`, i, i))}, stateNow.Add(time.Duration(i)*time.Second))
				}
				return nil
			}); err != nil {
				t.Errorf("Update: %v", err)
				return
			}
			if i%3 == 0 {
				committed[seq] = fmt.Sprintf("race input %d", i)
			}
		}
	}()

	// Concurrent hold mutator: SetHold and SetHolds toggling open item 1.
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 16; i++ {
			if i%2 == 0 {
				if _, err := b.SetHold(1, i%4 == 0); err != nil {
					t.Errorf("SetHold: %v", err)
					return
				}
			} else {
				if _, _, err := b.SetHolds([]int{1}, i%4 == 1); err != nil {
					t.Errorf("SetHolds: %v", err)
					return
				}
			}
		}
	}()

	close(start)
	wg.Wait()

	// Committed cross-topic headers stamped on "b" reached "a"'s shared batches.
	if len(committed) == 0 {
		t.Fatal("writer committed no cross-topic input stamps")
	}
	if _, _, _, err := b.DisplayProjectionErr(); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	aInputs := b.display.Topics["a"].Facts.Inputs
	b.mu.Unlock()
	for seq, excerpt := range committed {
		if got := aInputs[seq]; len(got) != 1 || got[0].Excerpt != excerpt {
			t.Fatalf("a Facts.Inputs[%d] = %+v, want %q", seq, got, excerpt)
		}
	}

	// Exercise all 6 locations on the settled final projection and assert the 4-location cap + byte-for-byte parity.
	finalP, _, finalHeld, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	finalState := b.State()
	for _, loc := range locs {
		assertDBProjectionAt(t, finalP, finalState, finalHeld, loc)
	}
	distinctLocs := map[*time.Location]bool{}
	for k := range finalP.timelineCache {
		distinctLocs[k.loc] = true
	}
	if warm := finalP.loadWarmSnapshot(); warm != nil {
		for k := range warm.entries {
			distinctLocs[k.loc] = true
		}
		if len(warm.locs) > maxCachedTimelineLocs {
			t.Fatalf("warm.locs len = %d, exceeds cap %d", len(warm.locs), maxCachedTimelineLocs)
		}
	}
	if len(distinctLocs) > maxCachedTimelineLocs {
		t.Fatalf("cached timeline locations = %d, exceeds cap %d", len(distinctLocs), maxCachedTimelineLocs)
	}
}

// countDisplaySummaryUpserts installs temporary triggers on the board's single
// SQLite connection that count every display_summary row inserted or updated.
func countDisplaySummaryUpserts(t *testing.T, b *BoardDB) func() int {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, stmt := range []string{
		`CREATE TEMP TABLE IF NOT EXISTS summary_upserts(topic_dir TEXT NOT NULL)`,
		`CREATE TEMP TRIGGER IF NOT EXISTS summary_upsert_insert AFTER INSERT ON main.display_summary BEGIN INSERT INTO summary_upserts VALUES(NEW.topic_dir); END`,
		`CREATE TEMP TRIGGER IF NOT EXISTS summary_upsert_update AFTER UPDATE ON main.display_summary BEGIN INSERT INTO summary_upserts VALUES(NEW.topic_dir); END`,
	} {
		if _, err := b.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return func() int {
		t.Helper()
		b.mu.Lock()
		defer b.mu.Unlock()
		var n int
		if err := b.db.QueryRow(`SELECT count(*) FROM summary_upserts`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
}

func TestBoardDBDisplayTopicAppendSummaryUpsertsBounded(t *testing.T) {
	s := display500TopicFixture()
	dir := t.TempDir()
	b, err := CreateBoardDB(dir, &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	p0, _, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p0, b.State(), held0)
	// One nonstructural write warms the input indexes too.
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("t001", Entry{Kind: EntryAgent, Seq: work.Seq, Text: "warm write"}, stateNow)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.DisplayProjectionErr(); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	priorSummaries := make(map[string]*topicDisplaySummary, len(b.display.Topics))
	for name, summary := range b.display.Topics {
		priorSummaries[name] = summary
	}
	rebuildsBefore := b.displayTopicRebuilds
	b.mu.Unlock()

	upserts := countDisplaySummaryUpserts(t, b)
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("t-new", Entry{Kind: EntryAgent, Seq: work.Seq, Text: "independent new topic"}, stateNow.Add(time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := upserts(); n > 6 {
		t.Fatalf("topic append upserted %d display_summary rows, want <= 6", n)
	}
	b.mu.Lock()
	for name, summary := range priorSummaries {
		if b.display.Topics[name] != summary {
			b.mu.Unlock()
			t.Fatalf("topic append replaced unchanged summary %s", name)
		}
	}
	if b.display.Topics["t-new"] == nil {
		b.mu.Unlock()
		t.Fatal("new topic has no display summary")
	}
	b.mu.Unlock()

	// Decision (3865): the published projection still rebuilds fully.
	p1, _, held1, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	delta := b.displayTopicRebuilds - rebuildsBefore
	b.mu.Unlock()
	if delta != 501 {
		t.Fatalf("topic append displayTopicRebuilds delta = %d, want 501", delta)
	}
	state := b.State()
	assertDBProjection(t, p1, state, held1)

	// The incrementally written summary rows reopen without a rebuild.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var o displayObserver
	reopened := openTestBoardDB(t, dir, nil, o.options())
	p2, _, held2, err := reopened.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if n := o.count("display-summary-rebuild"); n != 0 {
		t.Fatalf("reopen rebuilt display summaries %d times, want 0", n)
	}
	assertDBProjection(t, p2, state, held2)
}

func TestBoardDBDisplayBatchSeqIndexBoundedWithResidentFallback(t *testing.T) {
	at := stateNow.Format(time.RFC3339Nano)
	initial := State{
		Seq:      5,
		EntrySeq: 3,
		LoadedAt: "2026-12-14T00:00:00.000Z",
		Topics: []TopicDoc{
			{Name: "alpha", Entries: []Entry{{ID: "e1", Seq: 5, Kind: EntryAgent, Text: "alpha shared batch", At: at}}},
			{Name: "beta", Entries: []Entry{{ID: "e2", Seq: 5, Kind: EntryAgent, Text: "beta shared batch", At: at}}},
			{Name: "gamma", Entries: []Entry{{ID: "e3", Seq: 4, Kind: EntryAgent, Text: "gamma first batch", At: at}}},
		},
	}
	var failBeforeCommit atomic.Bool
	b, err := CreateBoardDB(t.TempDir(), &initial, BoardDBOptions{
		Fault: func(stage string) error {
			if failBeforeCommit.Load() && stage == "transaction-before-commit" {
				return folderCrash
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	p0, _, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p0, b.State(), held0)

	const gammaWrites = 420
	for i := 0; i < gammaWrites; i++ {
		if err := b.Update(func(work *State) error {
			work.Seq++
			work.appendEntry("gamma", Entry{Kind: EntryAgent, Seq: work.Seq, Text: fmt.Sprintf("gamma batch %d", i)}, stateNow.Add(time.Duration(i)*time.Second))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	type indexSnapshot struct {
		indexedLen map[string]int
		floor      int
		bytes      int
		seqs       int
		inputs     map[string]map[int][]inputHeader
		merged     map[int][]inputHeader
	}
	snapshot := func() indexSnapshot {
		b.mu.Lock()
		defer b.mu.Unlock()
		inputs := map[string]map[int][]inputHeader{}
		for name, bySeq := range b.inputTopics {
			inputs[name] = maps.Clone(bySeq)
		}
		return indexSnapshot{maps.Clone(b.topicIndexedLen), b.batchSeqFloor, b.batchSeqBytes, len(b.batchSeqTopics), inputs, maps.Clone(b.mergedInputs)}
	}
	b.mu.Lock()
	if n := len(b.batchSeqTopics); n == 0 || n > maxBatchSeqIndexSeqs {
		b.mu.Unlock()
		t.Fatalf("batchSeqTopics holds %d Seqs, want 1..%d", n, maxBatchSeqIndexSeqs)
	}
	if b.batchSeqBytes > maxBatchSeqIndexBytes {
		b.mu.Unlock()
		t.Fatalf("batchSeqBytes = %d, exceeds %d", b.batchSeqBytes, maxBatchSeqIndexBytes)
	}
	if b.batchSeqFloor < 5 {
		b.mu.Unlock()
		t.Fatalf("batchSeqFloor = %d, want >= 5 (shared Seq=5 evicted)", b.batchSeqFloor)
	}
	wantBytes := 0
	for seq, topics := range b.batchSeqTopics {
		if seq <= b.batchSeqFloor {
			b.mu.Unlock()
			t.Fatalf("batch Seq %d retained at or below floor %d", seq, b.batchSeqFloor)
		}
		wantBytes += batchSeqKeyBytes
		for name := range topics {
			wantBytes += batchSeqMemberBytes(name)
			if !b.topicBatchSeqs[name][seq] {
				b.mu.Unlock()
				t.Fatalf("reverse index lacks %s@%d", name, seq)
			}
		}
	}
	if wantBytes != b.batchSeqBytes {
		b.mu.Unlock()
		t.Fatalf("batchSeqBytes = %d, recomputed %d", b.batchSeqBytes, wantBytes)
	}
	for i := range b.state.Topics {
		doc := &b.state.Topics[i]
		if got := b.topicIndexedLen[doc.Name]; got != len(doc.Entries) {
			b.mu.Unlock()
			t.Fatalf("topicIndexedLen[%s] = %d, want %d", doc.Name, got, len(doc.Entries))
		}
	}
	b.mu.Unlock()

	// A rolled-back write mutates no index.
	before := snapshot()
	failBeforeCommit.Store(true)
	err = b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("gamma", Entry{Kind: EntryAgent, Seq: work.Seq, Text: "rolled back batch"}, stateNow)
		work.appendEntry("alpha", Entry{Kind: EntryAgent, Seq: 5, Text: "rolled back stamp", Inputs: json.RawMessage(`[{"inbox_id":"bad","sent_at":1797210000000,"excerpt":"rolled back header"}]`)}, stateNow)
		return nil
	})
	failBeforeCommit.Store(false)
	if !errors.Is(err, folderCrash) {
		t.Fatalf("expected folderCrash rollback, got %v", err)
	}
	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatalf("rolled-back write mutated indexes:\nbefore %+v\nafter  %+v", before, after)
	}

	// Stamping the evicted Seq=5 still invalidates beta through resident State.
	b.mu.Lock()
	betaRevBefore := b.topicEntryRev["beta"]
	b.mu.Unlock()
	if err := b.Update(func(work *State) error {
		work.appendEntry("alpha", Entry{Kind: EntryAgent, Seq: 5, Text: "alpha stamps evicted seq 5", Inputs: json.RawMessage(`[{"inbox_id":"in-5","sent_at":1797210000000,"excerpt":"evicted batch header"}]`)}, stateNow.Add(time.Hour))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	betaRevAfter := b.topicEntryRev["beta"]
	betaInputs := b.display.Topics["beta"].Facts.Inputs[5]
	betaRange := b.display.Topics["beta"].Range["e2"].Inputs
	alphaInputs := b.display.Topics["alpha"].Facts.Inputs[5]
	b.mu.Unlock()
	if betaRevAfter == betaRevBefore {
		t.Fatal("evicted Seq=5 stamp did not invalidate beta")
	}
	if len(betaInputs) != 1 || betaInputs[0].Excerpt != "evicted batch header" {
		t.Fatalf("beta Facts.Inputs[5] = %+v, want evicted batch header", betaInputs)
	}
	if len(betaRange) != 1 || betaRange[0].Excerpt != "evicted batch header" {
		t.Fatalf("beta Range[e2].Inputs = %+v, want evicted batch header", betaRange)
	}
	if len(alphaInputs) != 1 || alphaInputs[0].Excerpt != "evicted batch header" {
		t.Fatalf("alpha Facts.Inputs[5] = %+v, want evicted batch header", alphaInputs)
	}
	p1, _, held1, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p1, b.State(), held1)
}

// mutateViewTimelines scribbles over every nested timeline and ask field a
// caller can reach and reports how many rows, items and asks it touched.
// rawEntryBytes also overwrites the entry's raw input bytes in place; a
// freshly computed (cache-miss) view shares those immutable bytes with the
// projection exactly as BuildView shares them with State, so only cache-hit
// clones own them.
func mutateViewTimelines(v *View, rawEntryBytes bool) (rows, items, asks int) {
	mutItem := func(iv *ItemView) {
		items++
		iv.Title = "MUTATED"
		if len(iv.Options) > 0 {
			iv.Options[0].Text = "MUTATED"
		}
		if len(iv.Links) > 0 {
			iv.Links[0] = "MUTATED"
		}
		if iv.AnswerClock != nil {
			iv.AnswerClock.Clock = "MUTATED"
		}
		if iv.ReaskClock != nil {
			iv.ReaskClock.Clock = "MUTATED"
		}
	}
	var mutRows func([]timelineRow)
	mutRows = func(rs []timelineRow) {
		for i := range rs {
			r := &rs[i]
			rows++
			r.Key += "-mutated"
			if r.Item != nil {
				mutItem(r.Item)
			}
			for j := range r.Inputs {
				r.Inputs[j].Excerpt = "MUTATED"
				if len(r.Inputs[j].ChipIDs) > 0 {
					r.Inputs[j].ChipIDs[0] = "999"
				}
				if len(r.Inputs[j].Chips) > 0 {
					r.Inputs[j].Chips[0].Answer = "MUTATED"
				}
			}
			for j := range r.Page.Runs {
				run := &r.Page.Runs[j]
				run.Entry.Text = "MUTATED"
				if rawEntryBytes && len(run.Entry.Inputs) > 0 {
					run.Entry.Inputs[0] = 'X'
				}
				if run.Entry.Item != nil {
					mutItem(run.Entry.Item)
				}
				if run.Entry.PairedReply != nil {
					run.Entry.PairedReply.Text = "MUTATED"
				}
				for k := range run.Systems {
					run.Systems[k].Text = "MUTATED"
				}
				run.Systems = append(run.Systems, EntryView{})
			}
			mutRows(r.Created)
			r.Created = append(r.Created, timelineRow{Key: "injected"})
		}
	}
	for ti := range v.Topics {
		topic := &v.Topics[ti]
		for pi := range topic.Timeline {
			mutRows(topic.Timeline[pi].Rows)
			topic.Timeline[pi].Rows = append(topic.Timeline[pi].Rows, timelineRow{Key: "injected"})
		}
		topic.Timeline = append(topic.Timeline, timelinePart{Gap: true, Count: 99})
		for gi := range topic.Asks {
			g := &topic.Asks[gi]
			for ai := range g.Asks {
				asks++
				mutItem(&g.Asks[ai].Item)
				g.Asks[ai].Clock = "MUTATED"
			}
			g.Asks = append(g.Asks, openAsk{Entry: "injected"})
		}
		topic.Asks = append(topic.Asks, askGroup{Kind: "injected"})
	}
	return rows, items, asks
}

func TestBoardDBProjectedViewMutationIsolatedFromTimelineCache(t *testing.T) {
	s := display500TopicFixture()
	b, err := CreateBoardDB(t.TempDir(), &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	p0, _, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	in := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held0, Location: time.UTC}
	state := b.State()

	// Miss: the returned view must not alias the admitted cache entries.
	missView := BuildProjectedView(p0, in)
	rows, items, asks := mutateViewTimelines(&missView, false)
	if rows == 0 || items == 0 || asks == 0 {
		t.Fatalf("fixture exercised rows=%d items=%d asks=%d, want all > 0", rows, items, asks)
	}
	for _, topic := range missView.Topics {
		if len(topic.Asks) > 0 && len(topic.Asks[0].Asks) > 0 {
			if topic.Asks[0].Asks[0].Item.Title != "MUTATED" {
				t.Fatal("mutation did not reach the first ask")
			}
			break
		}
	}
	// (a) Warm repeat hits the cache and still matches BuildView.
	assertDBProjection(t, p0, state, held0)
	// Hit: a returned clone must not alias the cache either.
	hitView := BuildProjectedView(p0, in)
	mutateViewTimelines(&hitView, true)
	assertDBProjection(t, p0, state, held0)

	// (b) DisplayTopics filters the same cache entries.
	tlBefore := b.timelineViewComputes.Load()
	filtered, _, fheld, err := b.DisplayTopics([]string{"t000", "t005"})
	if err != nil {
		t.Fatal(err)
	}
	fin := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: fheld, Location: time.UTC}
	fview := BuildProjectedView(filtered, fin)
	if got := b.timelineViewComputes.Load() - tlBefore; got != 0 {
		t.Fatalf("filtered view recomputed %d timelines, want 0 (cache hits)", got)
	}
	_, fUnits, err := RenderRegionsWithTopics(fview, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, wantUnits, err := RenderRegionsWithTopics(BuildView(state, in), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantHTML := map[string]string{}
	for _, u := range wantUnits.Topics {
		wantHTML[u.ID] = string(u.HTML)
	}
	ids := make([]string, 0, len(fUnits.Topics))
	for _, u := range fUnits.Topics {
		ids = append(ids, u.ID)
	}
	if !slices.Contains(ids, "t000") || !slices.Contains(ids, "t005") {
		t.Fatalf("filtered units %v miss t000/t005", ids)
	}
	for _, u := range fUnits.Topics {
		if u.ID != "t000" && u.ID != "t005" {
			continue // range neighbours render in the filtered context
		}
		if string(u.HTML) != wantHTML[u.ID] {
			t.Fatalf("filtered topic %s differs from BuildView after mutations", u.ID)
		}
	}
	mutateViewTimelines(&fview, true)

	// (c) The next generation inherits the cache through harvestTimelineCache.
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("t011", Entry{Kind: EntryAgent, Seq: work.Seq, Text: "other topic update"}, stateNow.Add(time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p1, _, held1, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	tlBefore = b.timelineViewComputes.Load()
	nextView := BuildProjectedView(p1, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held1, Location: time.UTC})
	if got := b.timelineViewComputes.Load() - tlBefore; got != 1 {
		t.Fatalf("next generation recomputed %d timelines, want 1 (only t011)", got)
	}
	// t011 was a fresh miss and shares raw entry bytes with the projection.
	mutateViewTimelines(&nextView, false)
	assertDBProjection(t, p1, b.State(), held1)
}

// timelineCacheResidency returns the authoritative combined residency:
// once warmSnap is published, it holds the complete combined cache;
// otherwise the inherited immutable base map is authoritative.
func timelineCacheResidency(p *BoardDisplayProjection) map[timelineTopicLocKey]*cachedTimelineView {
	if warm := p.loadWarmSnapshot(); warm != nil {
		if warm.entries == nil {
			return map[timelineTopicLocKey]*cachedTimelineView{}
		}
		return maps.Clone(warm.entries)
	}
	if p.timelineCache == nil {
		return map[timelineTopicLocKey]*cachedTimelineView{}
	}
	return maps.Clone(p.timelineCache)
}

func assertTimelineCacheBudget(t *testing.T, p *BoardDisplayProjection) map[timelineTopicLocKey]*cachedTimelineView {
	t.Helper()
	all := timelineCacheResidency(p)
	u := timelineUsageOf(all)
	if u.entries > maxCachedTimelineEntries || u.closed > maxCachedClosedTimelineEntries || u.bytes > maxCachedTimelineBytes {
		t.Fatalf("timeline cache residency %+v exceeds budgets entries=%d closed=%d bytes=%d", u, maxCachedTimelineEntries, maxCachedClosedTimelineEntries, maxCachedTimelineBytes)
	}
	return all
}

func TestBoardDBTimelineCacheBudgetAndClosedRetirement(t *testing.T) {
	const closedTopics = 230
	at := stateNow.Format(time.RFC3339Nano)
	s := State{Seq: 1, LoadedAt: "2026-12-14T00:00:00.000Z", CloseResults: map[string]string{}}
	s.EntrySeq++
	s.Topics = append(s.Topics, TopicDoc{Name: "live", Entries: []Entry{{ID: fmt.Sprintf("e%d", s.EntrySeq), Seq: 1, Kind: EntryAgent, Text: "live start", At: at}}})
	for i := 0; i < closedTopics; i++ {
		name := fmt.Sprintf("c%03d", i)
		s.EntrySeq++
		s.Topics = append(s.Topics, TopicDoc{Name: name, Entries: []Entry{{ID: fmt.Sprintf("e%d", s.EntrySeq), Seq: 1, Kind: EntryAgent, Text: "closed work " + name, At: at}}})
		s.ClosedTopics = append(s.ClosedTopics, name)
		s.CloseResults[name] = "Done."
	}
	b, err := CreateBoardDB(t.TempDir(), &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	liveKey := timelineTopicLocKey{topic: "live", loc: time.UTC}

	const rounds = 210
	for r := 0; r < rounds; r++ {
		recent := fmt.Sprintf("c%03d", r)
		if err := b.Update(func(work *State) error {
			work.Seq++
			work.appendEntry("live", Entry{Kind: EntryAgent, Seq: work.Seq, Text: fmt.Sprintf("live round %d", r)}, stateNow.Add(time.Duration(r)*time.Second))
			work.appendEntry(recent, Entry{Kind: EntryAgent, Seq: work.Seq, Text: fmt.Sprintf("closed round %d", r)}, stateNow.Add(time.Duration(r)*time.Second))
			// Re-closing moves the topic to the front of the closed window.
			work.ClosedTopics = append(slices.DeleteFunc(work.ClosedTopics, func(n string) bool { return n == recent }), recent)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		p, _, held, err := b.DisplayProjectionErr()
		if err != nil {
			t.Fatal(err)
		}
		_ = BuildProjectedView(p, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held, Location: time.UTC})
		all := assertTimelineCacheBudget(t, p)
		if v := all[liveKey]; v == nil || v.closedIdle {
			t.Fatalf("round %d: active topic not cached as active (%v)", r, v)
		}
		if r >= 32 {
			retired := timelineTopicLocKey{topic: fmt.Sprintf("c%03d", r-32), loc: time.UTC}
			if all[retired] != nil {
				t.Fatalf("round %d: %s left the closed window but stays cached", r, retired.topic)
			}
		}
	}
	p, _, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p, b.State(), held)
	assertTimelineCacheBudget(t, p)
}

func TestTimelineCacheBudgetEvictionOrderAndClosedTransition(t *testing.T) {
	entry := func(seq uint64, closed bool, size int) *cachedTimelineView {
		return &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: size, closedIdle: closed, admitSeq: seq}
	}
	key := func(name string) timelineTopicLocKey { return timelineTopicLocKey{topic: name, loc: time.UTC} }

	// Byte budget: large entries evict oldest first; a single oversized entry
	// is never admitted.
	p := &BoardDisplayProjection{warm: &timelineWarmCache{}}
	p.storeWarmedTimeline(time.UTC, []timelineAdmission{
		{topic: "big1", view: entry(1, false, 1500<<10)},
		{topic: "big2", view: entry(2, false, 1500<<10)},
		{topic: "big3", view: entry(3, false, 1500<<10)},
		{topic: "big4", view: entry(4, false, 1500<<10)},
		{topic: "giant", view: entry(5, false, maxCachedTimelineBytes+1)},
	})
	all := timelineCacheResidency(p)
	if u := timelineUsageOf(all); u.bytes > maxCachedTimelineBytes {
		t.Fatalf("byte budget exceeded: %+v", u)
	}
	if all[key("giant")] != nil || all[key("big1")] != nil || all[key("big2")] != nil || all[key("big3")] == nil || all[key("big4")] == nil {
		t.Fatalf("byte eviction kept %v, want big3 and big4", slices.Sorted(maps.Keys(topicsOf(all))))
	}

	// A base already at the entry cap evicts its oldest entry in the combined
	// warm snapshot to admit a new active entry, without mutating full.timelineCache.
	base := newTimelineCacheSet()
	for i := 0; i < maxCachedTimelineEntries; i++ {
		base.add(key(fmt.Sprintf("base%03d", i)), entry(uint64(10+i), false, 100))
	}
	full := &BoardDisplayProjection{warm: &timelineWarmCache{}}
	full.setTimelineBase(base)
	baseBefore := maps.Clone(full.timelineCache)
	full.storeWarmedTimeline(time.UTC, []timelineAdmission{{topic: "late", view: entry(1000, false, 100)}})
	res := timelineCacheResidency(full)
	if got := len(res); got != maxCachedTimelineEntries {
		t.Fatalf("full base residency = %d, want %d", got, maxCachedTimelineEntries)
	}
	if res[key("late")] == nil {
		t.Fatal("late entry was not admitted when base was full")
	}
	if res[key("base000")] != nil {
		t.Fatal("oldest base entry base000 was not evicted when admitting late")
	}
	if !maps.Equal(full.timelineCache, baseBefore) {
		t.Fatal("storeWarmedTimeline mutated immutable full.timelineCache")
	}

	// Harvest: closed idle entries retire first (oldest first), then active.
	prevCache := newTimelineCacheSet()
	revs := map[string]topicRevision{}
	meta := &State{}
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("closed%03d", i)
		prevCache.add(key(name), entry(uint64(i), false, 100))
		revs[name] = topicRevision{1, 1}
		meta.ClosedTopics = append(meta.ClosedTopics, name)
	}
	for i := 0; i < 110; i++ {
		name := fmt.Sprintf("active%03d", i)
		prevCache.add(key(name), entry(uint64(100+i), false, 100))
		revs[name] = topicRevision{1, 1}
	}
	// An open item keeps a closed topic waiting, so it is not closed idle.
	meta.Items = []Item{{ID: 1, Topic: "closed049", Status: StatusOpen}}
	prev := &BoardDisplayProjection{}
	prev.setTimelineBase(prevCache)
	next, _ := harvestTimelineCache(prev, meta, revs, 0)
	u := next.usage
	if u.entries > maxCachedTimelineEntries || u.closed > maxCachedClosedTimelineEntries {
		t.Fatalf("harvest residency %+v exceeds budgets", u)
	}
	if v := next.entries[key("closed049")]; v == nil || v.closedIdle {
		t.Fatalf("waiting closed topic = %v, want retained as active", v)
	}
	if v := next.entries[key("closed048")]; v == nil || !v.closedIdle {
		t.Fatalf("newest closed idle topic = %v, want retained as closed idle", v)
	}
	if prevCache.entries[key("closed048")].closedIdle {
		t.Fatal("harvest mutated the previous generation's entry")
	}
	if next.entries[key("closed000")] != nil {
		t.Fatal("oldest closed idle topic survived the closed cap")
	}
	if next.entries[key("active000")] == nil {
		t.Fatal("active topic evicted before closed idle topics")
	}
}

func topicsOf(m map[timelineTopicLocKey]*cachedTimelineView) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k.topic] = true
	}
	return out
}

func TestBoardDBTimelineCacheByteBudgetWithLargeTopics(t *testing.T) {
	at := stateNow.Format(time.RFC3339Nano)
	s := State{Seq: 1, LoadedAt: "2026-12-14T00:00:00.000Z"}
	big := strings.Repeat("x", 40_000)
	for i := 0; i < 3; i++ {
		doc := TopicDoc{Name: fmt.Sprintf("big%d", i)}
		for j := 0; j < DisplayTail; j++ {
			s.EntrySeq++
			doc.Entries = append(doc.Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Seq: 1, Kind: EntryAgent, Text: fmt.Sprintf("%d %s", j, big), At: at})
		}
		s.Topics = append(s.Topics, doc)
	}
	b, err := CreateBoardDB(t.TempDir(), &s, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	p, _, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	_ = BuildProjectedView(p, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held, Location: time.UTC})
	all := assertTimelineCacheBudget(t, p)
	if len(all) == 0 || len(all) >= 3 {
		t.Fatalf("large topics cached %d entries, want 1..2 under the byte budget", len(all))
	}
	assertDBProjection(t, p, b.State(), held)
}

// Compare both builders without State(), which would hide an eager cold load.
func assertTopicOrderProjectionParity(t *testing.T, b *BoardDB, state *State) {
	t.Helper()
	in := ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: true}
	full := BuildView(state, in)
	check := func(view View) {
		t.Helper()
		if len(view.Topics) != len(full.Topics) {
			t.Fatal("projection topic count differs")
		}
		for i, got := range view.Topics {
			want := full.Topics[i]
			if got.Name != want.Name || got.Closed != want.Closed || got.OrderSeq != want.OrderSeq || got.OrderMs != want.OrderMs {
				t.Fatalf("topic %d: got %s (%d,%d), want %s (%d,%d)", i, got.Name, got.OrderSeq, got.OrderMs, want.Name, want.OrderSeq, want.OrderMs)
			}
		}
	}
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	check(BuildProjectedView(p, in))
	var names []string
	for _, topic := range full.Topics {
		names = append(names, topic.Name)
	}
	slices.Reverse(names)
	for _, tail := range []int{0, 1} {
		history, _, _, err := b.HistoryTopics(names, tail)
		if err != nil {
			t.Fatal(err)
		}
		check(BuildProjectedView(history, in))
	}
}

func TestBoardDBTopicOrderColdWarm(t *testing.T) {
	s := topicOrderLongHistoryFixture(t)
	dir := createDisplayDB(t, s)
	var observer displayObserver
	b := openTestBoardDB(t, dir, nil, observer.options())
	assertTopicOrderProjectionParity(t, b, &s)
	p, _, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p, &s, held)
	rows := observer.readRows()
	again, _, _, err := b.DisplayProjectionErr()
	if err != nil || again != p || observer.readRows() != rows {
		t.Fatalf("warm ordering projection reread: %v", err)
	}
	if b.full || observer.count("display-summary-rebuild") != 0 || observer.count("entries-full-load") != 0 {
		t.Fatal("cold/warm ordering projection hydrated full history")
	}
}
