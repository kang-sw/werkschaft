package wswhiteboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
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
	in := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held, Location: time.UTC}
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
