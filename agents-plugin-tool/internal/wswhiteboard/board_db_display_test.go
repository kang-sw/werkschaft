package wswhiteboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	for _, mode := range []string{"missing", "generation", "format", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			s := displayDBFixture(false)
			dir := createDisplayDB(t, s)
			raw, err := openBoardDBHandle(dir, BoardDBOptions{})
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing":
				_, err = raw.db.Exec(`DROP TABLE display_summary`)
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
			assertDBProjection(t, p, b.State(), held)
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
			assertDBProjection(t, p, reopened.State(), held)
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
		if i >= 450 {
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

	// 1. Initial DisplayProjection + BuildProjectedView builds all 500 topics once.
	p0, _, held0, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	if got := rebuilds(); got != 500 {
		t.Fatalf("initial displayTopicRebuilds = %d, want 500", got)
	}
	assertDBProjection(t, p0, b.State(), held0)
	if got := tlComputes(); got != 500 {
		t.Fatalf("initial timelineViewComputes = %d, want 500", got)
	}

	// Repeat BuildProjectedView on the same projection hits warm cache (0 computes).
	_ = BuildProjectedView(p0, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held0, Location: time.UTC})
	if got := tlComputes(); got != 500 {
		t.Fatalf("warm repeat timelineViewComputes = %d, want 500", got)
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
	if delta := tlComputes() - prevTL; delta != 501 {
		t.Fatalf("topic create timelineViewComputes delta = %d, want 501", delta)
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
	if delta := tlComputes() - prevTL; delta != 500 {
		t.Fatalf("topic delete timelineViewComputes delta = %d, want 500", delta)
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
	if delta := tlComputes() - prevTL; delta != 500 {
		t.Fatalf("topic rename timelineViewComputes delta = %d, want 500", delta)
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
	if delta := tlComputes() - prevTL; delta != 500 {
		t.Fatalf("LoadArchive timelineViewComputes delta = %d, want 500", delta)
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

	// Concurrent writer: entry appends, cross-topic input batch stamps, and intentional rollbacks.
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 15; i++ {
			if i%4 == 0 {
				_ = b.Update(func(work *State) error {
					work.Seq++
					work.appendEntry("a", Entry{Kind: EntryAgent, Text: "rollback", Inputs: json.RawMessage(`[{"excerpt":"rolled"}]`)}, stateNow)
					return errors.New("intentional rollback")
				})
				continue
			}
			if err := b.Update(func(work *State) error {
				work.Seq++
				work.appendEntry("a", Entry{Kind: EntryAgent, Text: fmt.Sprintf("race-a-%d", i)}, stateNow.Add(time.Duration(i)*time.Second))
				if i%3 == 0 {
					work.appendEntry("b", Entry{Kind: EntryAgent, Text: fmt.Sprintf("race-b-%d", i), Inputs: json.RawMessage(fmt.Sprintf(`[{"inbox_id":"r%d","excerpt":"race input %d"}]`, i, i))}, stateNow.Add(time.Duration(i)*time.Second))
				}
				return nil
			}); err != nil {
				t.Errorf("Update: %v", err)
				return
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
