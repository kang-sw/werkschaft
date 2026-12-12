// Tests for board database mockup-bundle retention.
package wswhiteboard

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var gcNow = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

func gcClock() func() time.Time { return func() time.Time { return gcNow } }

// gcZip is a real one-file mockup zip whose bytes are incompressible, so its
// stored size is about size.
func gcZip(t *testing.T, seed int64, size int) MockupBundle {
	t.Helper()
	data := make([]byte, size)
	rand.New(rand.NewSource(seed)).Read(data)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "index.html", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return MockupBundle{RootFile: "index.html", SHA256: hex.EncodeToString(sum[:]), Zip: buf.Bytes(), ByteSize: int64(size), FileCount: 1}
}

type gcPanelVersion struct {
	panel int           // p<panel>
	age   time.Duration // entry age at gcNow
}

type gcTopic struct {
	name      string
	versions  []gcPanelVersion // in append (oldest-first) order
	closedAgo time.Duration    // > 0 closes the topic this long ago
}

// gcBoard builds a board with one mockup bundle per version and returns the
// entry IDs per topic version, in build order.
func gcBoard(t *testing.T, dir string, topics []gcTopic, size int, opts BoardDBOptions) (*BoardDB, map[string][]string) {
	t.Helper()
	state := &State{Seq: 1}
	var bundles []MockupBundle
	ids := map[string][]string{}
	seq := 0
	for _, topic := range topics {
		doc := TopicDoc{Name: topic.name}
		for _, v := range topic.versions {
			seq++
			id := fmt.Sprintf("e%d", seq)
			bundle := gcZip(t, int64(seq), size)
			bundle.EntryID = id
			bundle.CreatedAt = gcNow.Add(-v.age).Format(time.RFC3339Nano)
			bundles = append(bundles, bundle)
			doc.Entries = append(doc.Entries, Entry{
				ID: id, Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", v.panel), PanelName: "mock",
				Recap: "r", Text: "fallback text " + id, At: bundle.CreatedAt,
				Mockup: &MockupMeta{Root: "index.html", SHA256: bundle.SHA256},
			})
			state.PanelCounter = max(state.PanelCounter, v.panel)
			ids[topic.name] = append(ids[topic.name], id)
		}
		if topic.closedAgo > 0 {
			seq++
			doc.Entries = append(doc.Entries, Entry{
				ID: fmt.Sprintf("e%d", seq), Kind: EntrySystem, Text: "Topic closed.",
				At: gcNow.Add(-topic.closedAgo).Format(time.RFC3339Nano),
			})
			state.ClosedTopics = append(state.ClosedTopics, topic.name)
		}
		state.Topics = append(state.Topics, doc)
	}
	state.EntrySeq = seq
	if opts.Now == nil {
		opts.Now = gcClock()
	}
	b, err := CreateBoardDBWithBundles(dir, state, bundles, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b, ids
}

func gcCount(t *testing.T, b *BoardDB, table string) int {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func gcKept(b *BoardDB) []string {
	var out []string
	for id := range b.MockupIndex() {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

const day = 24 * time.Hour

func TestMockupGCOpenTopicKeepsLatestTwoAndPrunesOldSuperseded(t *testing.T) {
	dir := t.TempDir()
	var pruned atomic.Value
	var observed atomic.Int32
	b, ids := gcBoard(t, dir, []gcTopic{{name: "design", versions: []gcPanelVersion{
		// p1: 5 versions; ranks (newest first) 0:1d 1:6d 2:10d 3:20d 4:30d.
		{1, 30 * day}, {1, 20 * day}, {1, 10 * day}, {1, 6 * day}, {1, 1 * day},
		// p2: all old; only ranks 0 and 1 survive.
		{2, 40 * day}, {2, 35 * day}, {2, 31 * day},
		// p3: rank 2 is younger than 7d, so nothing is pruned.
		{3, 3 * day}, {3, 2 * day}, {3, 1 * day},
	}}}, 4<<10, BoardDBOptions{
		OnMockupPrune: func(dir string) { pruned.Store(dir) },
		Observe: func(stage string) {
			if stage == "mockup-prune" {
				observed.Add(1)
			}
		},
	})
	e := ids["design"]
	entriesBefore, panelsBefore := gcCount(t, b, "entries"), gcCount(t, b, "panels")
	stateBefore := b.State()

	n, err := b.PruneMockups()
	if err != nil || n != 4 {
		t.Fatalf("PruneMockups = %d, %v; want 4", n, err)
	}
	// p1 prunes e0-e2 (30d, 20d, 10d) and keeps e3 (6d) and e4 (1d); p2 prunes
	// only its rank-2 version e5 (40d); p3 keeps all three.
	want := []string{e[3], e[4], e[6], e[7], e[8], e[9], e[10]}
	slices.Sort(want)
	if got := gcKept(b); !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	if got := gcCount(t, b, "mockup_bundles"); got != len(want) {
		t.Fatalf("mockup_bundles rows = %d, want %d", got, len(want))
	}
	if gcCount(t, b, "entries") != entriesBefore || gcCount(t, b, "panels") != panelsBefore {
		t.Fatal("pruning touched entries or panels")
	}
	if got := b.State(); string(folderJSON(got)) != string(folderJSON(stateBefore)) {
		t.Fatal("pruning changed the in-memory board state")
	}
	if dirNotified, _ := pruned.Load().(string); dirNotified != dir {
		t.Fatalf("OnMockupPrune dir = %q, want %q", dirNotified, dir)
	}
	if observed.Load() == 0 {
		t.Fatal("no prune batch observed")
	}
	// The in-memory index and the table agree, and a pruned bundle reads as absent.
	if _, _, ok := b.LookupMockupMeta(e[0]); ok {
		t.Fatal("pruned bundle still in the index")
	}
	if _, found, err := b.ReadMockupBundle(e[0]); found || err != nil {
		t.Fatalf("ReadMockupBundle(pruned) = %v, %v", found, err)
	}
	if _, _, ok := b.LookupMockupMeta(e[4]); !ok {
		t.Fatal("kept bundle left the index")
	}
	// Idempotent, and durable across a reopen.
	if n, err := b.PruneMockups(); err != nil || n != 0 {
		t.Fatalf("second prune = %d, %v", n, err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	re := openTestBoardDB(t, dir, nil, BoardDBOptions{Now: gcClock()})
	if got := gcKept(re); !slices.Equal(got, want) {
		t.Fatalf("after reopen kept %v, want %v", got, want)
	}
}

func TestMockupGCClosedTopicPrunesAfterFourteenDaysWithFallbackAndExport(t *testing.T) {
	dir := t.TempDir()
	b, ids := gcBoard(t, dir, []gcTopic{
		{name: "old-closed", closedAgo: 15 * day, versions: []gcPanelVersion{{1, 16 * day}, {1, 15*day + time.Hour}}},
		{name: "fresh-closed", closedAgo: 13 * day, versions: []gcPanelVersion{{2, 20 * day}}},
		{name: "open", versions: []gcPanelVersion{{3, 1 * day}}},
	}, 2<<10, BoardDBOptions{})
	n, err := b.PruneMockups()
	if err != nil || n != 2 {
		t.Fatalf("PruneMockups = %d, %v; want the two bundles of the topic closed 15d ago", n, err)
	}
	want := []string{ids["fresh-closed"][0], ids["open"][0]}
	slices.Sort(want)
	if got := gcKept(b); !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}

	// The page falls back to the panel text for a pruned bundle.
	state, _ := b.Snapshot()
	index := b.MockupIndex()
	src := func(entryID, sha string) string {
		if _, ok := index[entryID]; ok {
			return "/s/rid/board/mockup?entry=" + entryID
		}
		return ""
	}
	closed, err := RenderClosedTopics(BuildView(state, ViewInput{
		Layout: LayoutFull, Closed: &ClosedWindow{From: 0, N: len(state.ClosedTopics)}, MockupSrc: src,
	}))
	if err != nil {
		t.Fatal(err)
	}
	// The fallback sits inside the frame's escaped srcdoc.
	if !bytes.Contains([]byte(closed), []byte(`mockup-missing`)) || !bytes.Contains([]byte(closed), []byte("data-mockup-src=")) {
		t.Fatalf("closed topics must show the fallback for the pruned bundle and the frame for the kept one: %s", closed)
	}

	// ExportArchive skips the pruned bundles and the archive round-trips.
	archive, err := b.ExportArchive()
	if err != nil {
		t.Fatalf("ExportArchive after prune: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var mockupMembers []string
	for _, f := range zr.File {
		if len(f.Name) > len(mockupArchivePrefix) && f.Name[:len(mockupArchivePrefix)] == mockupArchivePrefix {
			mockupMembers = append(mockupMembers, f.Name)
		}
	}
	slices.Sort(mockupMembers)
	wantMembers := []string{mockupArchivePrefix + want[0] + ".zip", mockupArchivePrefix + want[1] + ".zip"}
	slices.Sort(wantMembers)
	if !slices.Equal(mockupMembers, wantMembers) {
		t.Fatalf("archive mockups %v, want %v", mockupMembers, wantMembers)
	}
	zipPath := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(zipPath, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, _, err := LoadNewBoardDB(filepath.Join(t.TempDir(), "loaded"), zipPath, BoardDBOptions{})
	if err != nil {
		t.Fatalf("round-trip load: %v", err)
	}
	defer loaded.Close()
	if got := gcKept(loaded); !slices.Equal(got, want) {
		t.Fatalf("round-trip kept %v, want %v", got, want)
	}
	entries := 0
	for _, topic := range loaded.State().Topics {
		entries += len(topic.Entries)
	}
	if entries != 6 { // 2+close, 1+close, 1: pruned bundles keep their entries
		t.Fatalf("round-trip entries = %d, want 6", entries)
	}
}

func TestMockupGCExportFitsArchiveLimitOnlyAfterPrune(t *testing.T) {
	b, _ := gcBoard(t, t.TempDir(), []gcTopic{
		{name: "gone", closedAgo: 20 * day, versions: []gcPanelVersion{{1, 21 * day}, {1, 20*day + time.Hour}, {2, 22 * day}}},
		{name: "open", versions: []gcPanelVersion{{3, day}}},
	}, 32<<10, BoardDBOptions{})
	prev := archiveMaxBytes
	archiveMaxBytes = 64 << 10 // above one bundle plus the board, below four bundles
	t.Cleanup(func() { archiveMaxBytes = prev })
	if _, err := b.ExportArchive(); err == nil {
		t.Fatal("export of four bundles fit the limit; the fixture does not exercise it")
	}
	if n, err := b.PruneMockups(); err != nil || n != 3 {
		t.Fatalf("PruneMockups = %d, %v", n, err)
	}
	if _, err := b.ExportArchive(); err != nil {
		t.Fatalf("export after prune: %v", err)
	}
}

func TestMockupGCBudgetEvictionOrder(t *testing.T) {
	const size = 64 << 10
	topics := []gcTopic{
		{name: "closed", closedAgo: 2 * day, versions: []gcPanelVersion{{1, 5 * day}, {1, 4 * day}}},
		{name: "open", versions: []gcPanelVersion{{2, 3 * day}, {2, 2 * day}, {2, 1 * day}}},
	}
	live := func(b *BoardDB) int64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		n, err := b.liveBytesLocked()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	cases := []struct {
		name string
		over int   // budget = live - over*bundle size
		keep []int // indexes into the five bundle ids [c0 c1 o0 o1 o2]
	}{
		{"under budget keeps all", 0, []int{0, 1, 2, 3, 4}},
		{"one over evicts the oldest closed", 1, []int{1, 2, 3, 4}},
		{"two over evicts the closed topic", 2, []int{2, 3, 4}},
		{"three over reaches the oldest superseded open", 3, []int{3, 4}},
		{"far over keeps only the newest open version", 100, []int{4}},
	}
	for _, tc := range cases {
		for _, hydrated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hydrated=%v", tc.name, hydrated), func(t *testing.T) {
				dir := t.TempDir()
				b, ids := gcBoard(t, dir, topics, size, BoardDBOptions{})
				if err := b.Close(); err != nil {
					t.Fatal(err)
				}
				b = openTestBoardDB(t, dir, nil, BoardDBOptions{Now: gcClock()})
				if b.full {
					t.Fatal("reopen unexpectedly hydrated history")
				}
				if hydrated {
					b.State()
				}
				all := []string{ids["closed"][0], ids["closed"][1], ids["open"][0], ids["open"][1], ids["open"][2]}
				b.opts.MockupBudgetBytes = max(1, live(b)-int64(tc.over)*size)
				entries, panels := gcCount(t, b, "entries"), gcCount(t, b, "panels")
				if _, err := b.PruneMockups(); err != nil {
					t.Fatal(err)
				}
				var want []string
				for _, i := range tc.keep {
					want = append(want, all[i])
				}
				slices.Sort(want)
				if got := gcKept(b); !slices.Equal(got, want) {
					t.Fatalf("kept %v, want %v", got, want)
				}
				if gcCount(t, b, "entries") != entries || gcCount(t, b, "panels") != panels {
					t.Fatal("budget eviction touched entries or panels")
				}
			})
		}
	}
}

func TestMockupGCBudgetEnvOverride(t *testing.T) {
	b, ids := gcBoard(t, t.TempDir(), []gcTopic{
		{name: "closed", closedAgo: day, versions: []gcPanelVersion{{1, 2 * day}}},
		{name: "open", versions: []gcPanelVersion{{2, day}}},
	}, 32<<10, BoardDBOptions{})
	if got := b.budgetBytes(); got != 256<<20 {
		t.Fatalf("default budget = %d, want 256 MiB", got)
	}
	t.Setenv(BoardDBBudgetEnv, "1")
	if got := b.budgetBytes(); got != 1 {
		t.Fatalf("env budget = %d", got)
	}
	if _, err := b.PruneMockups(); err != nil {
		t.Fatal(err)
	}
	if got := gcKept(b); !slices.Equal(got, ids["open"]) {
		t.Fatalf("kept %v, want only the open topic's newest %v", got, ids["open"])
	}
}

func TestMockupGCNeverRunsOnInteractiveCalls(t *testing.T) {
	var batches atomic.Int32
	b, ids := gcBoard(t, t.TempDir(), []gcTopic{
		{name: "old", closedAgo: 30 * day, versions: []gcPanelVersion{{1, 31 * day}}},
		{name: "live", versions: []gcPanelVersion{{2, 20 * day}, {2, 19 * day}, {2, 18 * day}}},
	}, 2<<10, BoardDBOptions{Observe: func(stage string) {
		if stage == "mockup-prune" {
			batches.Add(1)
		}
	}})
	before := gcKept(b)
	for i := 0; i < 3; i++ {
		if err := b.Update(func(s *State) error {
			s.EntrySeq++
			s.Seq++
			s.Topics[1].Entries = append(s.Topics[1].Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryAgent, Text: "note", At: gcNow.Format(time.RFC3339Nano)})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		b.Snapshot()
		b.State()
		b.MockupIndex()
		if _, found, err := b.ReadMockupBundle(ids["live"][2]); !found || err != nil {
			t.Fatalf("read: %v %v", found, err)
		}
	}
	if batches.Load() != 0 || !slices.Equal(gcKept(b), before) {
		t.Fatalf("interactive calls pruned: batches=%d kept=%v want=%v", batches.Load(), gcKept(b), before)
	}
	// A freshly armed idle deadline defers maintenance; an elapsed one runs it.
	b.backgroundCheckpoint()
	if batches.Load() != 0 {
		t.Fatal("idle maintenance ran before the board was idle")
	}
	b.mu.Lock()
	b.checkpointDue = time.Now().Add(-time.Second)
	b.mu.Unlock()
	b.backgroundCheckpoint()
	if batches.Load() == 0 || len(gcKept(b)) != 2 {
		t.Fatalf("idle maintenance did not prune: batches=%d kept=%v", batches.Load(), gcKept(b))
	}
}

// An interactive update arriving mid-pass moves the idle deadline: background
// pruning stops at the next batch boundary, skips the trailing checkpoint and
// leaves the remaining victims for the next idle pass.
func TestMockupGCBackgroundPassYieldsToInteractiveUpdate(t *testing.T) {
	var versions []gcPanelVersion
	for i := 0; i < 20; i++ {
		versions = append(versions, gcPanelVersion{1, time.Duration(40+i) * day})
	}
	var b *BoardDB
	var batches atomic.Int32
	b, _ = gcBoard(t, t.TempDir(), []gcTopic{{name: "old", closedAgo: 30 * day, versions: versions}}, 1<<10, BoardDBOptions{
		Observe: func(stage string) {
			if stage == "mockup-prune" && batches.Add(1) == 1 {
				// Observe runs under b.mu inside the batch: model the update that
				// lands right after it, which pushes the idle deadline out.
				b.checkpointDue = time.Now().Add(time.Hour)
			}
		},
	})
	b.mu.Lock()
	b.checkpointDue = time.Now().Add(-time.Second)
	b.mu.Unlock()

	n, err := b.pruneMockups(true)
	if err != nil {
		t.Fatal(err)
	}
	if n != mockupPruneBatch || batches.Load() != 1 {
		t.Fatalf("yielding pass removed %d bundles in %d batches, want %d in 1", n, batches.Load(), mockupPruneBatch)
	}
	if got := len(gcKept(b)); got != 20-mockupPruneBatch {
		t.Fatalf("kept %d bundles, want %d left for the next idle pass", got, 20-mockupPruneBatch)
	}
	// The next idle pass (deadline elapsed again) finishes the rest.
	b.mu.Lock()
	b.checkpointDue = time.Now().Add(-time.Second)
	b.mu.Unlock()
	if n, err := b.pruneMockups(true); err != nil || n != 20-mockupPruneBatch || len(gcKept(b)) != 0 {
		t.Fatalf("second idle pass removed %d (err %v), kept %d", n, err, len(gcKept(b)))
	}
}

func TestMockupGCConcurrentWithUpdatesAndReads(t *testing.T) {
	b, ids := gcBoard(t, t.TempDir(), []gcTopic{
		{name: "closed", closedAgo: 30 * day, versions: []gcPanelVersion{{1, 31 * day}, {1, 32 * day}, {1, 33 * day}}},
		{name: "live", versions: []gcPanelVersion{{2, 20 * day}, {2, 19 * day}, {2, 18 * day}, {2, 17 * day}, {2, 16 * day}}},
	}, 2<<10, BoardDBOptions{})
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 5; i++ {
			if _, err := b.PruneMockups(); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			if err := b.Update(func(s *State) error {
				s.EntrySeq++
				s.Seq++
				s.Topics[1].Entries = append(s.Topics[1].Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryAgent, Text: "n", At: gcNow.Format(time.RFC3339Nano)})
				return nil
			}); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			b.MockupIndex()
			for _, id := range ids["live"] {
				if _, _, err := b.ReadMockupBundle(id); err != nil {
					errs <- err
					return
				}
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got, want := gcKept(b), []string{ids["live"][3], ids["live"][4]}; !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
}

// Reopen both variants from durable data; only the hydrated variant may load
// history. Exact IDs catch parity bugs even when victim counts happen to match.
func TestMockupGCColdHydratedParity(t *testing.T) {
	for _, budget := range []bool{false, true} {
		for _, hydrated := range []bool{false, true} {
			t.Run(fmt.Sprintf("budget=%v/hydrated=%v", budget, hydrated), func(t *testing.T) {
				dir := t.TempDir()
				b, ids := gcBoard(t, dir, []gcTopic{
					{name: "open-a", versions: []gcPanelVersion{{1, 30 * day}, {1, 20 * day}, {1, 7 * day}, {1, day}, {2, 30 * day}}},
					// Multiple topics and panels each keep their own newest bundles.
					{name: "open-b", versions: []gcPanelVersion{{3, 40 * day}, {3, 30 * day}, {3, 20 * day}}},
					{name: "old-close", closedAgo: 15 * day, versions: []gcPanelVersion{{4, 40 * day}}},
					{name: "recent-close", closedAgo: day, versions: []gcPanelVersion{{5, 40 * day}}},
					{name: "fallback", versions: []gcPanelVersion{{6, 20 * day}}},
					{name: "boundary", closedAgo: 14 * day, versions: []gcPanelVersion{{7, 40 * day}}},
					{name: "unknown", versions: []gcPanelVersion{{8, day}}},
				}, 4096, BoardDBOptions{})
				// Imported closed topics need not contain a close event. The last valid
				// timestamp can precede arbitrarily many malformed timestamps.
				if err := b.Update(func(s *State) error {
					s.ClosedTopics = append(s.ClosedTopics, "fallback", "unknown")
					for i := range s.Topics {
						doc := &s.Topics[i]
						appendEntry := func(kind string, text, at string) {
							s.EntrySeq++
							doc.Entries = append(doc.Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: kind, Text: text, At: at})
						}
						switch doc.Name {
						case "old-close":
							// A newer non-close entry must not replace the actual close time.
							appendEntry(EntryAgent, "after close", gcNow.Format(time.RFC3339Nano))
							appendEntry(EntrySystem, "Topic closed.", "invalid")
						case "recent-close":
							// Latest valid close in append order wins, even with a malformed close.
							appendEntry(EntrySystem, "Topic closed.", gcNow.Add(-2*day).Format(time.RFC3339Nano))
							appendEntry(EntrySystem, "Topic closed.", "invalid")
						case "fallback":
							for j := 0; j < 12; j++ {
								appendEntry(EntryAgent, "invalid tail", "invalid")
							}
						}
					}
					s.Seq++
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				// Entry JSON is a format, not a compact-byte substring contract. A pretty
				// printed close event must have the same meaning as a compact one.
				for _, doc := range b.State().Topics {
					for _, e := range doc.Entries {
						if doc.Name == "unknown" {
							e.At = "invalid"
						} else if e.Kind != EntrySystem {
							continue
						}
						raw, err := json.MarshalIndent(e, "", "  ")
						if err != nil {
							t.Fatal(err)
						}
						if _, err := b.db.Exec(`UPDATE entries SET entry_json=? WHERE entry_id=?`, raw, e.ID); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := b.Close(); err != nil {
					t.Fatal(err)
				}
				b = openTestBoardDB(t, dir, nil, BoardDBOptions{Now: gcClock()})
				if b.full {
					t.Fatal("reopen unexpectedly hydrated history")
				}
				if hydrated {
					b.State()
					if !b.full {
						t.Fatal("State did not hydrate")
					}
				}
				all := gcKept(b)
				entries, panels := gcCount(t, b, "entries"), gcCount(t, b, "panels")
				var want []string
				if budget {
					b.opts.MockupBudgetBytes = 1
					want = []string{ids["open-a"][3], ids["open-a"][4], ids["open-b"][2]}
				} else {
					want = []string{ids["open-a"][2], ids["open-a"][3], ids["open-a"][4], ids["open-b"][1], ids["open-b"][2], ids["recent-close"][0], ids["boundary"][0], ids["unknown"][0]}
				}
				slices.Sort(want)
				var wantPruned []string
				for _, id := range all {
					if !slices.Contains(want, id) {
						wantPruned = append(wantPruned, id)
					}
				}
				n, err := b.PruneMockups()
				if err != nil || n != len(wantPruned) {
					t.Fatalf("prune=%d,%v want IDs %v", n, err, wantPruned)
				}
				if got := gcKept(b); !slices.Equal(got, want) {
					t.Fatalf("kept=%v want=%v", got, want)
				}
				for _, id := range all {
					_, found, err := b.ReadMockupBundle(id)
					if err != nil || found != slices.Contains(want, id) {
						t.Fatalf("bundle %s found=%v err=%v; pruned IDs=%v", id, found, err, wantPruned)
					}
				}
				if b.full != hydrated {
					t.Fatal("GC changed hydration state")
				}
				if gcCount(t, b, "entries") != entries || gcCount(t, b, "panels") != panels {
					t.Fatal("GC changed history")
				}
				if n, err := b.PruneMockups(); err != nil || n != 0 {
					t.Fatalf("second prune=%d,%v", n, err)
				}
				if err := b.Close(); err != nil {
					t.Fatal(err)
				}
				re := openTestBoardDB(t, dir, nil, BoardDBOptions{Now: gcClock()})
				if got := gcKept(re); !slices.Equal(got, want) {
					t.Fatalf("durable kept=%v want=%v", got, want)
				}
			})
		}
	}
}

func TestMockupGCColdQueriesBoundedByBatchNotTopics(t *testing.T) {
	var topics []gcTopic
	for i := 0; i < 80; i++ {
		topics = append(topics, gcTopic{name: fmt.Sprintf("history-%d", i), closedAgo: 30 * day})
	}
	topics = append(topics, gcTopic{name: "expired", closedAgo: 30 * day, versions: []gcPanelVersion{{1, 40 * day}}}, gcTopic{name: "recent", closedAgo: day, versions: []gcPanelVersion{{2, 40 * day}}})
	dir := t.TempDir()
	b, ids := gcBoard(t, dir, topics, 128, BoardDBOptions{})
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	queries := map[string]int{}
	b = openTestBoardDB(t, dir, nil, BoardDBOptions{Now: gcClock(), Observe: func(stage string) { queries[stage]++ }})
	b.mu.Lock()
	victims, err := b.mockupVictimsLocked(gcNow)
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(victims, ids["expired"]) {
		t.Fatalf("victims=%v want=%v", victims, ids["expired"])
	}
	if queries["mockup-bundles-query"] != 1 || queries["mockup-close-query"] != 1 {
		t.Fatalf("bulk query counts=%v want one of each", queries)
	}
	if b.full {
		t.Fatal("bulk GC hydrated historical topics")
	}
}

func TestMockupGCColdLatestSeeksAndExactFallback(t *testing.T) {
	dir := t.TempDir()
	topics := []gcTopic{
		{name: "normal", versions: []gcPanelVersion{{1, 40 * day}}},
		{name: "tail", versions: []gcPanelVersion{{2, 40 * day}}},
		{name: "malformed", versions: []gcPanelVersion{{3, 40 * day}}},
		{name: "fallback", versions: []gcPanelVersion{{4, 40 * day}}},
	}
	b, _ := gcBoard(t, dir, topics, 128, BoardDBOptions{})
	if err := b.Update(func(s *State) error {
		for i := range s.Topics {
			doc := &s.Topics[i]
			add := func(kind, text, at string) {
				s.EntrySeq++
				doc.Entries = append(doc.Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: kind, Text: text, At: at})
			}
			// Only the normal topic has long history. Its latest close must be
			// obtained by a point seek, not a drain of these 500 prior rows.
			if doc.Name == "normal" {
				for range 500 {
					add(EntryAgent, "history", gcNow.Add(-40*day).Format(time.RFC3339Nano))
				}
			}
			if doc.Name != "fallback" {
				add(EntrySystem, "Topic closed.", gcNow.Add(-20*day).Format(time.RFC3339Nano))
			}
			switch doc.Name {
			case "tail":
				add(EntryAgent, "after close", gcNow.Format(time.RFC3339Nano))
			case "malformed":
				add(EntrySystem, "Topic closed.", "invalid")
			case "fallback":
				add(EntryAgent, "imported timestamp", gcNow.Add(-19*day).Format(time.RFC3339Nano))
				add(EntrySystem, "Topic closed.", "invalid")
			}
			s.ClosedTopics = append(s.ClosedTopics, doc.Name)
		}
		s.Seq++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{}
	for i := range b.state.Topics {
		doc := &b.state.Topics[i]
		at, err := topicClosedAt(b.mockupEntries(doc))
		if err != nil {
			t.Fatal(err)
		}
		want[doc.Name] = at
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	rowCounts := map[string]int{}
	b = openTestBoardDB(t, dir, nil, BoardDBOptions{Now: gcClock(), ObserveRows: func(stage string, n int) { rowCounts[stage] += n }})
	// Inspect the actual SQL plan, including both the covering MAX seek and
	// the exact outer row seek. A scan or a temporary sort invalidates the
	// bounded fast path even when the application sees only one returned row.
	var dirs []string
	for _, topic := range topics {
		dirs = append(dirs, b.topicDirs[topic.name])
	}
	rawDirs, _ := json.Marshal(dirs)
	plan, err := b.db.Query("EXPLAIN QUERY PLAN "+mockupLatestEntriesSQL, string(rawDirs))
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for plan.Next() {
		var id, parent, unused int
		var detail string
		if err := plan.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	if err := plan.Err(); err != nil {
		t.Fatal(err)
	}
	plan.Close()
	joined := strings.Join(details, "\n")
	if !strings.Contains(joined, "SEARCH e USING INDEX entries_topic_seq (topic_dir=? AND entry_seq=?)") || !strings.Contains(joined, "SEARCH e2 USING COVERING INDEX entries_topic_seq (topic_dir=?)") || strings.Contains(joined, "SCAN e") || strings.Contains(joined, "TEMP B-TREE") {
		t.Fatalf("latest query is not two indexed seeks per target:\n%s", joined)
	}
	b.mu.Lock()
	sources, err := b.mockupSourcesLocked()
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != len(topics) {
		t.Fatalf("sources=%d", len(sources))
	}
	for key, source := range sources {
		at, err := topicClosedAt(source.entries)
		if err != nil || !at.Equal(want[key]) {
			t.Fatalf("%s close=%s,%v want=%s", key, at, err, want[key])
		}
	}
	// Four latest rows, then two rows for each exceptional tail and all
	// three entries of the imported topic lacking any valid close event.
	// Normal's 500 older entries are never returned or decoded by either path.
	if rowCounts["mockup-close-latest"] != 4 || rowCounts["mockup-close-fallback"] != 7 {
		t.Fatalf("actual decoded SQL rows=%v want latest=4 fallback=7", rowCounts)
	}
	if b.full {
		t.Fatal("cold close seeks hydrated history")
	}
}
