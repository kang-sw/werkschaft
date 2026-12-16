package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// session_lineage_test.go is the lineage index's regression coverage
// (ticket 261214-bug-session-children-full-key-store-scan, Phase 1 item 3):
// I/O bounds, root-stat dedup, mint concurrency with a cold build,
// cross-process accuracy, steady-state counters, index placement, newer /
// damaged index handling, pending retry, the racy stamp rule and children
// semantics over the index. Wiring into claim/prune/Close lives in
// session_lineage_wiring_test.go, the SQLite file's own behavior in
// session_lineage_db_test.go.

// lineageNoiseKeys is the unrelated-key population of the I/O-bound tests:
// large enough that an O(store) walk is unmistakable next to a six-key
// subtree.
const lineageNoiseKeys = 2000

// lineageCacheHome points WS_CACHE_HOME at a fresh cache root.
func lineageCacheHome(t *testing.T) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
}

// parallelLineageCacheHome is lineageCacheHome for t.Parallel tests: it
// returns a fresh cache root for lineageStoreAt instead of setting
// WS_CACHE_HOME.
func parallelLineageCacheHome(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "cache")
}

// lineageStore returns a store on the current WS_CACHE_HOME sharing records
// (nil: standalone), its dirs and its lineage. A nonzero skew runs the
// lineage clock that far ahead, so fresh root mtimes never make the stamp
// racy; zero keeps the real clock.
func lineageStore(t *testing.T, records *SessionRecordCaches, skew time.Duration) (*sessionStore, sessionDirs, *sessionLineage) {
	t.Helper()
	return lineageStoreAt(t, "", records, skew)
}

// lineageStoreAt is lineageStore on cacheHome (empty: the process
// WS_CACHE_HOME), the store's own cache root rather than the environment.
func lineageStoreAt(t *testing.T, cacheHome string, records *SessionRecordCaches, skew time.Duration) (*sessionStore, sessionDirs, *sessionLineage) {
	t.Helper()
	s := newSessionStore()
	s.cacheHome = cacheHome
	s.records = records
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	l := s.lineage(d)
	if skew != 0 {
		l.now = func() time.Time { return time.Now().Add(skew) }
	}
	return s, d, l
}

// sharedLineageRecords returns daemon-shared records closed at cleanup.
func sharedLineageRecords(t *testing.T) *SessionRecordCaches {
	t.Helper()
	records := NewSessionRecordCaches()
	t.Cleanup(func() { _ = records.Close() })
	return records
}

// writeLineageNoise writes n unrelated records under root: every fourth key
// is parentless and heads the next three, so the index holds edges that no
// subtree query should visit.
func writeLineageNoise(t *testing.T, s *sessionStore, n int, root string) {
	t.Helper()
	for i := 0; i < n; i++ {
		parent := ""
		if i%4 != 0 {
			parent = fmt.Sprintf("noise-%05d", i-i%4)
		}
		writeSessionRecordForTest(t, s, fmt.Sprintf("noise-%05d", i), root, roleDelegate, parent)
	}
}

// lineageSubtree is the small subtree of the I/O tests: lead -> a, b, c and
// a -> a1, a2, all bound to one root.
type lineageSubtree struct {
	lead    string
	members []string // sorted by depth, then key
}

func writeLineageSubtree(t *testing.T, s *sessionStore, root string) lineageSubtree {
	t.Helper()
	sub := lineageSubtree{lead: "sub-lead-00"}
	writeSessionRecordForTest(t, s, sub.lead, root, roleLead, "")
	for _, e := range []struct{ key, parent string }{
		{"sub-a-00", sub.lead}, {"sub-b-00", sub.lead}, {"sub-c-00", sub.lead},
		{"sub-a1-00", "sub-a-00"}, {"sub-a2-00", "sub-a-00"},
	} {
		writeSessionRecordForTest(t, s, e.key, root, roleDelegate, e.parent)
		sub.members = append(sub.members, e.key)
	}
	return sub
}

// allowed reports the keys a subtree walk may read: the lead and members.
func (sub lineageSubtree) allowed() map[string]bool {
	out := map[string]bool{sub.lead: true}
	for _, key := range sub.members {
		out[key] = true
	}
	return out
}

func mustChildren(t *testing.T, s *sessionStore, parent string, depth int) []sessionChild {
	t.Helper()
	got, err := s.children(parent, depth)
	if err != nil {
		t.Fatalf("children(%s, %d): %v", parent, depth, err)
	}
	return got
}

func assertChildKeys(t *testing.T, got []sessionChild, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if keys := childKeys(got); !reflect.DeepEqual(keys, want) {
		t.Fatalf("children = %v, want %v", keys, want)
	}
}

func lineageEdge(l *sessionLineage, key string) (lineageRow, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.edges[key]
	return row, ok
}

func fileIODelta(before, after map[string]int64, key string) int64 {
	return after[key] - before[key]
}

// liveStatCount sums the stat counter sites in session_auth.go: the per-root
// live check is that file's only wsstate.Stat.
func liveStatCount() int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:mcp/session_auth.go:") && strings.HasSuffix(site, ":stat") {
			n += count
		}
	}
	return n
}

// recordingReader is a readFile seam recording which keys' files were read.
type recordingReader struct {
	mu   sync.Mutex
	keys map[string]int
}

func (r *recordingReader) read(path string, newValue func() any) ([]byte, any, error) {
	key := filepath.Base(filepath.Dir(path))
	if strings.HasSuffix(path, ".json") && filepath.Base(filepath.Dir(path)) == legacyKeysDirName {
		key = strings.TrimSuffix(filepath.Base(path), ".json")
	}
	r.mu.Lock()
	if r.keys == nil {
		r.keys = map[string]int{}
	}
	r.keys[key]++
	r.mu.Unlock()
	return readRecordFile(path, newValue)
}

func (r *recordingReader) unexpected(allowed map[string]bool) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for key := range r.keys {
		if !allowed[key] {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

// Over a store of thousands of unrelated keys, children's file operations
// scale with the subtree and its roots, not the store: a warm call lists
// nothing and reads no unrelated key file, and a cold store (fresh process)
// over the populated index merges its rows and lists once instead of reading
// every key file. One fixture serves both halves: writing and removing the
// unrelated keys dominates the test's wall time.
func TestLineageChildrenFileIOScalesWithSubtree(t *testing.T) {
	lineageCacheHome(t)
	s, d, l := lineageStore(t, nil, time.Hour)
	writeLineageNoise(t, s, lineageNoiseKeys, t.TempDir())
	sub := writeLineageSubtree(t, s, t.TempDir())

	assertChildKeys(t, mustChildren(t, s, sub.lead, 0), sub.members...)
	if st := l.stats(); st.discoverReads < lineageNoiseKeys {
		t.Fatalf("cold build read %d records, want the whole store (>= %d)", st.discoverReads, lineageNoiseKeys)
	}
	if _, err := os.Stat(lineageDBPath(d)); err != nil {
		t.Fatalf("cold build left no index: %v", err)
	}

	t.Run("warm", func(t *testing.T) {
		beforeStats := l.stats()
		before := wsstate.FileIOCounters()
		assertChildKeys(t, mustChildren(t, s, sub.lead, 0), sub.members...)
		after := wsstate.FileIOCounters()
		total := fileIODelta(before, after, "file_io_total")
		// Per member: one cached record read (a stat while unchanged, a read
		// once changed). Plus the parent's read and touch, the two root
		// stamps, and one live stat for the subtree's single root.
		bound := int64(2*(len(sub.members)+1) + 2 + 2 + 1)
		if total > bound {
			t.Fatalf("warm children did %d file operations, want <= %d (subtree %d, store %d): %v",
				total, bound, len(sub.members), lineageNoiseKeys, after)
		}
		if dirs := fileIODelta(before, after, "file_io_read_dir"); dirs != 0 {
			t.Fatalf("warm children listed %d directories, want 0", dirs)
		}
		if st := l.stats(); st.listings != beforeStats.listings || st.discoverReads != beforeStats.discoverReads {
			t.Fatalf("warm children refreshed: before %+v after %+v", beforeStats, st)
		}

		rec := &recordingReader{}
		s.readFile = rec.read
		defer func() { s.readFile = nil }()
		assertChildKeys(t, mustChildren(t, s, sub.lead, 0), sub.members...)
		if extra := rec.unexpected(sub.allowed()); len(extra) != 0 {
			t.Fatalf("warm children read unrelated keys: %v", extra)
		}
	})

	t.Run("cold store over populated index", func(t *testing.T) {
		cold, _, cl := lineageStore(t, nil, time.Hour)
		rec := &recordingReader{}
		cold.readFile = rec.read
		before := wsstate.FileIOCounters()
		assertChildKeys(t, mustChildren(t, cold, sub.lead, 0), sub.members...)
		after := wsstate.FileIOCounters()

		st := cl.stats()
		wantRows := int64(lineageNoiseKeys + 1 + len(sub.members))
		if st.dbLoads != 1 || st.dbRowsRead != wantRows || st.discoverReads != 0 || st.listings != 1 {
			t.Fatalf("cold store stats %+v; want one load of %d rows, one listing, no discovery reads", st, wantRows)
		}
		if extra := rec.unexpected(sub.allowed()); len(extra) != 0 {
			t.Fatalf("cold children read unrelated keys (%d): %v", len(extra), extra[:min(len(extra), 5)])
		}
		if dirs := fileIODelta(before, after, "file_io_read_dir"); dirs > 2 {
			t.Fatalf("cold children read %d directories, want the one listing (<= 2)", dirs)
		}
		if reads := fileIODelta(before, after, "file_io_read_file"); reads > int64(len(sub.members)+1) {
			t.Fatalf("cold children read %d files, want <= %d (subtree + parent)", reads, len(sub.members)+1)
		}
	})
}

// Count failed opens as well as successful reads. A missing marker is the
// common case on ordinary lead-scoped workers, even with the feature off.
func sidecarMarkerIO() int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:mcp/whiteboard_sidecar.go:") {
			n += count
		}
	}
	return n
}

func TestLineageChildrenSidecarMarkerIO(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			lineageCacheHome(t)
			var records *SessionRecordCaches
			if shared {
				records = sharedLineageRecords(t)
			}
			s, d, index := lineageStore(t, records, time.Hour)
			root := t.TempDir()
			const lead = "default-off-lead"
			writeSessionRecordForTest(t, s, lead, root, roleLead, "")
			writeSessionRecordForTest(t, s, "worker", root, roleLead, lead)
			writeSessionRecordForTest(t, s, "sublead", root, roleLead, lead)
			backdateMtime(t, d.sessions, time.Minute)
			check := func(want int64) {
				t.Helper()
				before := sidecarMarkerIO()
				total := wsstate.FileIOTotal()
				assertChildKeys(t, mustChildren(t, s, lead, 0), "sublead", "worker")
				got := sidecarMarkerIO() - before
				t.Logf("listing marker operations=%d total=%d", got, wsstate.FileIOTotal()-total)
				if got != want {
					t.Errorf("marker operations = %d, want %d", got, want)
				}
			}
			check(2)
			check(0)

			// Both immutable identities stay private after the binding moves.
			keys := NewAgentKeyStore()
			keys.ShareSessionRecords(records)
			h := &executeHost{}
			h.lead.WSKey, h.lead.BoardSidecarEnabled = lead, true
			var previous string
			for range 2 {
				child, _, err := keys.MintBoardSidecarChild(root, lead)
				if err != nil {
					t.Fatal(err)
				}
				if err := h.BindBoardSidecar(lead, previous, child); err != nil {
					t.Fatal(err)
				}
				writeSessionRecordForTest(t, s, child+"-leaf", root, roleLeaf, child)
				previous = child
			}
			assertChildKeys(t, mustChildren(t, s, lead, 0), "sublead", "worker")
			if _, ok := lineageEdge(index, previous); !ok {
				t.Fatal("listing never saw the executor")
			}
			if shared {
				// The daemon serves the next listing on a fresh connection.
				s, _, _ = lineageStore(t, records, time.Hour)
			}
			check(0)
		})
	}
}

func TestLineageChildrenSidecarPublication(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			lineageCacheHome(t)
			var records *SessionRecordCaches
			if shared {
				records = sharedLineageRecords(t)
			}
			reader, d, _ := lineageStore(t, records, time.Hour)
			writer, _, _ := lineageStore(t, records, time.Hour)
			const lead, key = "lead", "worker"
			root := t.TempDir()
			writeSessionRecordForTest(t, reader, lead, root, roleLead, "")
			payload, err := json.Marshal(sessionKeyRecord{Root: root, Scope: string(roleLead), Parent: lead})
			if err != nil {
				t.Fatal(err)
			}
			claim := func(before func(string) error) {
				t.Helper()
				if ok, err := writer.claimSession(d, key, payload, "", before); err != nil || !ok {
					t.Fatalf("claim = %v, %v", ok, err)
				}
			}
			claim(nil)
			assertChildKeys(t, mustChildren(t, reader, lead, 0), key)
			// A private host can issue after an ordinary key was observed.
			if err := writer.writeBoardSidecarMarker(key, lead); err != nil {
				t.Fatal(err)
			}
			assertChildKeys(t, mustChildren(t, reader, lead, 0))
			if owner, marked := reader.boardSidecarBoardKey(key); !marked || owner != lead {
				t.Fatal("late issuance masked by cached absence")
			}

			backdateMtime(t, d.partPath(key, partKey), keyRetentionAge+time.Hour)
			writer.maybePrune()
			if _, marked := reader.boardSidecarBoardKey(key); marked {
				t.Fatal("pruned marker remained cached")
			}
			claim(nil)
			assertChildKeys(t, mustChildren(t, reader, lead, 0), key)
			// Model another process removing the ordinary key. Probe from
			// the reader at the precise point between mkdir and issuance.
			if err := os.RemoveAll(d.keyDir(key)); err != nil {
				t.Fatal(err)
			}
			claim(func(child string) error {
				if _, marked := reader.boardSidecarBoardKey(child); marked {
					t.Fatal("unpublished child marked before issuance")
				}
				before := sidecarMarkerIO()
				if _, marked := reader.boardSidecarBoardKey(child); marked || sidecarMarkerIO() == before {
					t.Fatal("unpublished marker miss cached")
				}
				return writer.writeBoardSidecarMarker(child, lead)
			})
			assertChildKeys(t, mustChildren(t, reader, lead, 0))
			if owner, marked := reader.boardSidecarBoardKey(key); !marked || owner != lead {
				t.Fatal("claim-time miss masked the published identity")
			}
		})
	}
}

func TestLineageChildrenSidecarExternalReclaim(t *testing.T) {
	lineageCacheHome(t)
	s, d, _ := lineageStore(t, sharedLineageRecords(t), time.Hour)
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "lead", root, roleLead, "")
	writeSessionRecordForTest(t, s, "worker", root, roleLead, "lead")
	backdateMtime(t, d.sessions, time.Minute)
	assertChildKeys(t, mustChildren(t, s, "lead", 0), "worker")

	// Replace the directory as another process would, without notifying
	// the reader. Even the bytes of key.json are identical.
	dir := d.keyDir("worker")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// A stale shared record must not expose the claim or cache a miss.
	assertChildKeys(t, mustChildren(t, s, "lead", 0))
	if err := os.WriteFile(filepath.Join(dir, boardSidecarMarkerName), []byte(`{"child_key":"worker","board_key":"lead"}`), 0600); err != nil {
		t.Fatal(err)
	}
	writeSessionRecordForTest(t, s, "worker", root, roleLead, "lead")
	assertChildKeys(t, mustChildren(t, s, "lead", 0))
}

func TestLineageChildrenSidecarMarkerRetry(t *testing.T) {
	lineageCacheHome(t)
	s, d, _ := lineageStore(t, sharedLineageRecords(t), time.Hour)
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "lead", root, roleLead, "")
	writeSessionRecordForTest(t, s, "worker", root, roleLead, "lead")
	path := filepath.Join(d.keyDir("worker"), boardSidecarMarkerName)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	assertChildKeys(t, mustChildren(t, s, "lead", 0))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	assertChildKeys(t, mustChildren(t, s, "lead", 0), "worker")
	broken, err := s.mint(root, roleLead, "lead")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.keyDir(broken), boardSidecarMarkerName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	assertChildKeys(t, mustChildren(t, s, "lead", 0), "worker")
}

// The live check stats each unique root once per call, however many
// children share it.
func TestLineageLiveStatDedupedPerUniqueRoot(t *testing.T) {
	lineageCacheHome(t)
	s, _, _ := lineageStore(t, nil, time.Hour)
	rootA, rootB := t.TempDir(), t.TempDir()
	deadRoot := filepath.Join(t.TempDir(), "missing")
	writeSessionRecordForTest(t, s, "dedup-lead-00", rootA, roleLead, "")
	want := map[string]bool{}
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("dedup-a%d-00", i)
		writeSessionRecordForTest(t, s, key, rootA, roleDelegate, "dedup-lead-00")
		want[key] = true
	}
	for i := 0; i < 3; i++ {
		key := fmt.Sprintf("dedup-b%d-00", i)
		writeSessionRecordForTest(t, s, key, rootB, roleDelegate, "dedup-lead-00")
		want[key] = true
	}
	writeSessionRecordForTest(t, s, "dedup-a0x-00", rootA, roleLeaf, "dedup-a0-00")
	want["dedup-a0x-00"] = true
	for _, key := range []string{"dedup-dead0-00", "dedup-dead1-00"} {
		writeSessionRecordForTest(t, s, key, deadRoot, roleDelegate, "dedup-lead-00")
		want[key] = false
	}

	for _, call := range []string{"cold", "warm"} {
		before := liveStatCount()
		got := mustChildren(t, s, "dedup-lead-00", 0)
		if stats := liveStatCount() - before; stats != 3 {
			t.Fatalf("%s call: %d root stats for %d children over 3 unique roots, want 3", call, stats, len(got))
		}
		if len(got) != len(want) {
			t.Fatalf("%s call: children = %v", call, childKeys(got))
		}
		for _, child := range got {
			if live, ok := want[child.key]; !ok || child.live != live {
				t.Fatalf("%s call: %s live = %v, want %v (known %v)", call, child.key, child.live, live, ok)
			}
		}
	}
}

// Mint and record mutations complete while a cold lineage build is held
// mid-flight inside a discovery read; the build then lands, and the next call
// sees the minted child.
func TestLineageMintNotBlockedByColdBuild(t *testing.T) {
	t.Parallel()
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%v", shared), func(t *testing.T) {
			cache := parallelLineageCacheHome(t)
			var records *SessionRecordCaches
			if shared {
				records = sharedLineageRecords(t)
			}
			s, _, l := lineageStoreAt(t, cache, records, time.Hour)
			root := t.TempDir()
			const lead = "block-lead-00"
			writeSessionRecordForTest(t, s, lead, root, roleLead, "")
			oob := []string{"block-kid0-00", "block-kid1-00", "block-kid2-00"}
			for _, key := range oob {
				writeSessionRecordForTest(t, s, key, root, roleDelegate, lead)
			}

			entered := make(chan struct{})
			release := make(chan struct{})
			var enteredOnce, releaseOnce sync.Once
			l.beforeRead = func(string) {
				enteredOnce.Do(func() { close(entered) })
				<-release
			}
			done := make(chan struct{})
			var got []sessionChild
			var childrenErr error
			go func() {
				defer close(done)
				got, childrenErr = s.children(lead, 0)
			}()
			// Cleanups run last-registered first: release, then join.
			t.Cleanup(func() { <-done })
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			wstestutil.WaitSignal(t, "cold build entered a discovery read", entered)

			mintDone := make(chan struct{})
			var minted string
			var mintErr error
			go func() {
				defer close(mintDone)
				if minted, mintErr = s.mint(root, roleDelegate, lead); mintErr != nil {
					return
				}
				if mintErr = s.mutateRecord(minted, partKey, func(r *sessionRecord) error {
					r.Note = "minted mid-build"
					return nil
				}); mintErr != nil {
					return
				}
				mintErr = s.mutateRecord(lead, partKey, func(r *sessionRecord) error {
					r.Note = "lead noted mid-build"
					return nil
				})
			}()
			// The build is still held in beforeRead (release is not closed),
			// so mint finishing here proves it does not wait on the build.
			wstestutil.WaitSignal(t, "mint and record mutations finish while the cold build is held", mintDone)
			if mintErr != nil {
				t.Fatalf("mint/mutate during build: %v", mintErr)
			}
			l.mu.Lock()
			inFlight := l.refreshing != nil
			l.mu.Unlock()
			if !inFlight {
				t.Fatal("cold build was not in flight while mint ran")
			}

			releaseOnce.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "cold build lands after release", done)
			if childrenErr != nil {
				t.Fatalf("children during build: %v", childrenErr)
			}
			byKey := childrenByKey(got)
			for _, key := range oob {
				if _, ok := byKey[key]; !ok {
					t.Fatalf("build's children = %v, missing %s", childKeys(got), key)
				}
			}

			next := mustChildren(t, s, lead, 0)
			want := append(append([]string{}, oob...), minted)
			sort.Strings(want)
			assertChildKeys(t, next, want...)
			if note := childrenByKey(next)[minted].note; note != "minted mid-build" {
				t.Fatalf("minted child's note = %q", note)
			}
		})
	}
}

// Two standalone stores sharing no records over the same key store observe
// each other's mints and prunes, and a standalone mint creates no index.
func TestLineageStandaloneStoresObserveEachOther(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	// Real clocks: fresh stamps are racy, so correctness here never depends
	// on mtime granularity.
	a, d, _ := lineageStoreAt(t, cache, nil, 0)
	b, _, _ := lineageStoreAt(t, cache, nil, 0)
	root := t.TempDir()
	lead, err := a.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	c1, err := a.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint c1: %v", err)
	}
	if _, err := os.Stat(lineageDBPath(d)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("standalone mints created the index (stat err %v)", err)
	}

	assertChildKeys(t, mustChildren(t, a, lead, 0), c1)
	assertChildKeys(t, mustChildren(t, b, lead, 0), c1)

	c2, err := b.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint c2 in b: %v", err)
	}
	both := []string{c1, c2}
	sort.Strings(both)
	assertChildKeys(t, mustChildren(t, a, lead, 0), both...)
	assertChildKeys(t, mustChildren(t, b, lead, 0), both...)

	backdateMtime(t, d.partPath(c1, partKey), keyRetentionAge+time.Hour)
	a.maybePrune()
	if _, err := os.Stat(filepath.Join(d.sessions, c1)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("prune kept %s (stat err %v)", c1, err)
	}
	assertChildKeys(t, mustChildren(t, b, lead, 0), c2)
	assertChildKeys(t, mustChildren(t, a, lead, 0), c2)

	// An out-of-band removal (another process's prune or an older binary).
	if err := os.RemoveAll(filepath.Join(d.sessions, c2)); err != nil {
		t.Fatal(err)
	}
	assertChildKeys(t, mustChildren(t, a, lead, 0))
	assertChildKeys(t, mustChildren(t, b, lead, 0))
}

// With root stamps unchanged, steady-state children does no listing, no
// discovery read and no index open, load or write, standalone or shared.
func TestLineageSteadyStateSkipsListingAndIndexLoads(t *testing.T) {
	t.Parallel()
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%v", shared), func(t *testing.T) {
			cache := parallelLineageCacheHome(t)
			var records *SessionRecordCaches
			if shared {
				records = sharedLineageRecords(t)
			}
			s, _, l := lineageStoreAt(t, cache, records, time.Hour)
			root := t.TempDir()
			lead, err := s.mint(root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			kid, err := s.mint(root, roleDelegate, lead)
			if err != nil {
				t.Fatal(err)
			}
			assertChildKeys(t, mustChildren(t, s, lead, 0), kid)
			first := l.stats()
			if first.dbLoads != 1 || first.listings != 1 {
				t.Fatalf("cold call stats %+v; want one index load and one listing", first)
			}
			const calls = 3
			for i := 0; i < calls; i++ {
				assertChildKeys(t, mustChildren(t, s, lead, 0), kid)
			}
			st := l.stats()
			if st.validations-first.validations != calls {
				t.Fatalf("validations +%d, want %d", st.validations-first.validations, calls)
			}
			first.validations = st.validations
			if st != first {
				t.Fatalf("steady state moved counters: cold %+v steady %+v", first, st)
			}
		})
	}
}

// session-lineage.db and its sidecars sit at the cache root, outside
// sessions/ and keys/, and index writes and checkpoints leave the root
// stamps alone.
func TestLineageIndexPlacementLeavesRootStampsUnchanged(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	records := sharedLineageRecords(t)
	s, d, l := lineageStoreAt(t, cache, records, time.Hour)
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	kid, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	assertChildKeys(t, mustChildren(t, s, lead, 0), kid)

	path := lineageDBPath(d)
	if filepath.Dir(path) != filepath.Dir(d.sessions) {
		t.Fatalf("index %s is not a sibling of %s", path, d.sessions)
	}
	for _, dir := range []string{d.sessions, d.legacy} {
		if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
			t.Fatalf("index %s lies inside %s", path, dir)
		}
	}
	if _, err := os.Stat(path + "-wal"); err != nil {
		t.Fatalf("open WAL index has no -wal beside it: %v", err)
	}
	for _, dir := range []string{d.sessions, d.legacy} {
		err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if strings.HasPrefix(e.Name(), lineageDBName) {
				t.Errorf("index file %s inside the key store", p)
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	mods, err := keyStoreMods(d)
	if err != nil {
		t.Fatal(err)
	}
	// An index-only write: re-queue a known edge and force a refresh.
	l.mu.Lock()
	l.unsynced[kid] = lineageOp{row: l.edges[kid]}
	db := l.db
	l.mu.Unlock()
	l.invalidate()
	before := l.stats()
	assertChildKeys(t, mustChildren(t, s, lead, 0), kid)
	if writes := l.stats().dbWrites - before.dbWrites; writes != 1 {
		t.Fatalf("forced refresh committed %d index writes, want 1", writes)
	}
	// A compaction pass (age-due) with its TRUNCATE checkpoint.
	if db == nil {
		t.Fatal("persistent lineage has no open handle")
	}
	res, err := db.compact(context.Background(), time.Now().Add(2*lineageCompactMaxAge))
	if err != nil || !(res.ran || res.skipped) {
		t.Fatalf("compact = %+v, %v", res, err)
	}
	// Close: final flush and the WAL's closing checkpoint.
	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}
	after, err := keyStoreMods(d)
	if err != nil {
		t.Fatal(err)
	}
	if after != mods {
		t.Fatalf("index writes moved keyStoreMods: before %v after %v", mods, after)
	}
}

// A newer-schema index is left byte-identical; children degrades to listing
// plus key reads and stays correct, including for later out-of-band keys.
func TestLineageNewerSchemaIndexUntouchedAndChildrenCorrect(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	builder, d, _ := lineageStoreAt(t, cache, nil, time.Hour)
	root := t.TempDir()
	writeLineageNoise(t, builder, 20, root)
	sub := writeLineageSubtree(t, builder, root)
	assertChildKeys(t, mustChildren(t, builder, sub.lead, 0), sub.members...)

	path := lineageDBPath(d)
	raw := rawLineageDB(t, path)
	rawExec(t, raw, `UPDATE meta SET value = '3' WHERE key = 'schema_version'`)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	assertNoLineageSidecars(t, path)
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	assertUnchanged := func(when string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: newer-schema index bytes changed", when)
		}
		assertNoLineageSidecars(t, path)
	}

	s, _, l := lineageStoreAt(t, cache, nil, time.Hour)
	// Backdate sessions/ before s warms so the out-of-band mkdir below always
	// advances its mtime past coarse filesystem ticks.
	backdateMtime(t, d.sessions, time.Minute)
	assertChildKeys(t, mustChildren(t, s, sub.lead, 0), sub.members...)
	st := l.stats()
	if st.dbOpens != 0 || st.dbLoads != 0 || st.dbUnavailable == 0 {
		t.Fatalf("newer index stats %+v; want unavailable, never opened", st)
	}
	if all := int64(20 + 1 + len(sub.members)); st.discoverReads != all {
		t.Fatalf("fallback read %d records, want all %d", st.discoverReads, all)
	}
	assertUnchanged("after the first fallback call")

	writeSessionRecordForTest(t, s, "sub-late-00", root, roleDelegate, sub.lead)
	got := mustChildren(t, s, sub.lead, 1)
	assertChildKeys(t, got, "sub-a-00", "sub-b-00", "sub-c-00", "sub-late-00")
	assertUnchanged("after an out-of-band key")
}

// A deleted, corrupt or older-schema index met by a later call is rebuilt:
// children stays correct, and the next fresh store reads the rebuilt rows
// instead of key files.
func TestLineageDamagedIndexRebuilt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, path string)
	}{
		{"deleted", func(t *testing.T, path string) {
			if err := discardLineageDB(path, nil); err != nil {
				t.Fatal(err)
			}
		}},
		{"corrupt", func(t *testing.T, path string) {
			if err := os.WriteFile(path, bytes.Repeat([]byte("not a sqlite index "), 256), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"older", func(t *testing.T, path string) {
			if err := discardLineageDB(path, nil); err != nil {
				t.Fatal(err)
			}
			raw := rawLineageDB(t, path)
			rawExec(t, raw,
				`PRAGMA journal_mode=WAL`,
				`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
				`CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL)`,
				`INSERT INTO meta VALUES ('schema_version', '0')`,
				`INSERT INTO edges VALUES ('sub-a-00', 'noise-00000')`,
			)
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
		}},
		{"older-v1", func(t *testing.T, path string) {
			if err := discardLineageDB(path, nil); err != nil {
				t.Fatal(err)
			}
			raw := rawLineageDB(t, path)
			rawExec(t, raw,
				`PRAGMA auto_vacuum=INCREMENTAL`,
				`PRAGMA journal_mode=WAL`,
				`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
				`CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL, legacy INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID`,
				`INSERT INTO meta VALUES ('schema_version', '1'), ('last_compact', '0')`,
				`INSERT INTO edges VALUES ('sub-a-00', 'noise-00000', 0)`,
			)
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := parallelLineageCacheHome(t)
			builder, d, _ := lineageStoreAt(t, cache, nil, time.Hour)
			root := t.TempDir()
			writeLineageNoise(t, builder, 12, root)
			sub := writeLineageSubtree(t, builder, root)
			assertChildKeys(t, mustChildren(t, builder, sub.lead, 0), sub.members...)
			path := lineageDBPath(d)
			tc.damage(t, path)

			s, _, _ := lineageStoreAt(t, cache, nil, time.Hour)
			assertChildKeys(t, mustChildren(t, s, sub.lead, 0), sub.members...)

			fresh, _, l := lineageStoreAt(t, cache, nil, time.Hour)
			assertChildKeys(t, mustChildren(t, fresh, sub.lead, 0), sub.members...)
			all := int64(12 + 1 + len(sub.members))
			if st := l.stats(); st.discoverReads != 0 || st.dbRowsRead != all {
				t.Fatalf("store after rebuild: %+v; want %d rows and no key reads", st, all)
			}
			raw := rawLineageDB(t, path)
			if got := lineagePragmaInt(t, raw, "auto_vacuum"); got != 2 {
				t.Fatalf("rebuilt auto_vacuum = %d, want 2", got)
			}
			if got := lineageMeta(t, raw, "schema_version"); got != "2" {
				t.Fatalf("rebuilt schema_version = %q", got)
			}
			for _, want := range []lineageRow{
				{key: sub.lead, parent: "", scope: string(roleLead), root: root},
				{key: "sub-a-00", parent: sub.lead, scope: string(roleDelegate), root: root},
			} {
				var got lineageRow
				if err := raw.QueryRow(`SELECT key, parent, scope, root FROM edges WHERE key = ?`, want.key).
					Scan(&got.key, &got.parent, &got.scope, &got.root); err != nil {
					t.Fatalf("rebuilt row %s: %v", want.key, err)
				}
				if got != want {
					t.Fatalf("rebuilt row %s = %+v, want %+v", want.key, got, want)
				}
			}
		})
	}
}

// Persisted v2 rows with an empty scope are ignored on merge so the listing
// diff refetches their key.json and rewrites full identity to the index.
func TestLineageEmptyScopeRowRefetchedFromKeyJSON(t *testing.T) {
	lineageCacheHome(t)
	builder, d, _ := lineageStore(t, nil, time.Hour)
	root := t.TempDir()
	const noiseCount = 8
	writeLineageNoise(t, builder, noiseCount, root)
	sub := writeLineageSubtree(t, builder, root)
	assertChildKeys(t, mustChildren(t, builder, sub.lead, 0), sub.members...)

	raw := rawLineageDB(t, lineageDBPath(d))
	rawExec(t, raw,
		fmt.Sprintf(`UPDATE edges SET scope = '', root = '' WHERE key IN ('%s', 'sub-a-00')`, sub.lead),
	)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	s, _, l := lineageStore(t, nil, time.Hour)
	assertChildKeys(t, mustChildren(t, s, sub.lead, 0), sub.members...)
	st := l.stats()
	wantRows := int64(noiseCount + 1 + len(sub.members))
	if st.dbLoads != 1 || st.dbRowsRead != wantRows || st.listings != 1 || st.discoverReads != 2 || st.dbWrites != 1 {
		t.Fatalf("refetch stats = %+v; want dbLoads=1 dbRowsRead=%d listings=1 discoverReads=2 dbWrites=1", st, wantRows)
	}
	for _, want := range []lineageRow{
		{key: sub.lead, parent: "", scope: string(roleLead), root: root},
		{key: "sub-a-00", parent: sub.lead, scope: string(roleDelegate), root: root},
	} {
		got, ok := lineageEdge(l, want.key)
		if !ok || got != want {
			t.Fatalf("refetched edge %s = %+v (ok=%v), want %+v", want.key, got, ok, want)
		}
	}

	fresh, _, fl := lineageStore(t, nil, time.Hour)
	assertChildKeys(t, mustChildren(t, fresh, sub.lead, 0), sub.members...)
	if fst := fl.stats(); fst.discoverReads != 0 || fst.dbRowsRead != wantRows {
		t.Fatalf("fresh store after empty-scope repair = %+v; want discoverReads=0 dbRowsRead=%d", fst, wantRows)
	}
	if got, ok := lineageEdge(fl, sub.lead); !ok || got.scope != string(roleLead) || got.root != root {
		t.Fatalf("fresh lead edge = %+v (ok=%v)", got, ok)
	}
}

// In-process claims via mint / claimKeyWithPolicyParent write parent, scope,
// and root straight through to RAM and persist them without re-reading key.json.
func TestLineageClaimWriteThroughCarriesIdentity(t *testing.T) {
	lineageCacheHome(t)
	s, d, l := lineageStore(t, nil, time.Hour)
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	kid, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	leafPayload, err := json.Marshal(sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Root:          root,
		Scope:         string(roleLeaf),
		Parent:        kid,
	})
	if err != nil {
		t.Fatal(err)
	}
	const leaf = "claim-leaf-00"
	claimed, err := s.claimKeyWithPolicyParent(d, leaf, leafPayload, kid)
	if err != nil || !claimed {
		t.Fatalf("claimKeyWithPolicyParent = %v, %v", claimed, err)
	}
	if _, err := os.Stat(lineageDBPath(d)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("claim created index prematurely (stat err %v)", err)
	}

	wantEdges := []lineageRow{
		{key: lead, parent: "", scope: string(roleLead), root: root},
		{key: kid, parent: lead, scope: string(roleDelegate), root: root},
		{key: leaf, parent: kid, scope: string(roleLeaf), root: root},
	}
	for _, want := range wantEdges {
		if got, ok := lineageEdge(l, want.key); !ok || got != want {
			t.Fatalf("RAM edge after claim %s = %+v (ok=%v), want %+v", want.key, got, ok, want)
		}
	}

	assertChildKeys(t, mustChildren(t, s, lead, 0), kid, leaf)
	if st := l.stats(); st.discoverReads != 0 || st.dbWrites != 1 {
		t.Fatalf("children after claim = %+v; want discoverReads=0 dbWrites=1", st)
	}

	fresh, _, fl := lineageStore(t, nil, time.Hour)
	assertChildKeys(t, mustChildren(t, fresh, lead, 0), kid, leaf)
	if fst := fl.stats(); fst.discoverReads != 0 || fst.dbRowsRead != 3 {
		t.Fatalf("fresh store after claim = %+v; want discoverReads=0 dbRowsRead=3", fst)
	}
	for _, want := range wantEdges {
		if got, ok := lineageEdge(fl, want.key); !ok || got != want {
			t.Fatalf("persisted edge %s = %+v (ok=%v), want %+v", want.key, got, ok, want)
		}
	}
}

// A listed key whose key.json is not readable yet stays pending and is
// re-read on later calls until it lands, though its write moves no root
// stamp.
func TestLineagePendingKeyPickedUpWithoutRootStampMove(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	s, d, l := lineageStoreAt(t, cache, nil, 0)
	// A pinned clock an hour ahead (stamps never racy): every call below
	// lies inside lineagePendingGrace of the key's first failed read, where
	// a pending key is re-read on every validation. A real clock would let
	// a loaded runner drift past the grace into the retry backoff.
	pinned := time.Now().Add(time.Hour)
	l.now = func() time.Time { return pinned }
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "pend-lead-00", root, roleLead, "")
	// Backdate sessions/ before warming so the pending directory mkdir below
	// always advances its mtime past coarse filesystem ticks.
	backdateMtime(t, d.sessions, time.Minute)
	assertChildKeys(t, mustChildren(t, s, "pend-lead-00", 0))

	// A claim in progress: the key directory exists, key.json does not yet.
	if err := os.MkdirAll(filepath.Join(d.sessions, "pend-kid-00"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := l.stats()
	assertChildKeys(t, mustChildren(t, s, "pend-lead-00", 0))
	st := l.stats()
	if st.listings-before.listings != 1 || st.discoverReads-before.discoverReads != 1 {
		t.Fatalf("new directory: %+v -> %+v; want one listing and one read", before, st)
	}
	before = st
	assertChildKeys(t, mustChildren(t, s, "pend-lead-00", 0))
	st = l.stats()
	if st.listings != before.listings || st.pendingReads-before.pendingReads != 1 {
		t.Fatalf("pending retry: %+v -> %+v; want no listing and one pending read", before, st)
	}

	mods, err := keyStoreMods(d)
	if err != nil {
		t.Fatal(err)
	}
	writeSessionRecordForTest(t, s, "pend-kid-00", root, roleDelegate, "pend-lead-00")
	if now, err := keyStoreMods(d); err != nil || now != mods {
		t.Fatalf("key.json write moved root stamps: %v -> %v (%v)", mods, now, err)
	}
	before = l.stats()
	assertChildKeys(t, mustChildren(t, s, "pend-lead-00", 0), "pend-kid-00")
	st = l.stats()
	if st.listings != before.listings || st.pendingReads-before.pendingReads != 1 {
		t.Fatalf("landed key: %+v -> %+v; want no listing and one pending read", before, st)
	}
	before = st
	assertChildKeys(t, mustChildren(t, s, "pend-lead-00", 0), "pend-kid-00")
	if st = l.stats(); st.discoverReads != before.discoverReads {
		t.Fatalf("resolved key still re-read: %+v -> %+v", before, st)
	}
}

// A permanently unreadable listed key (a crash-cut directory, a malformed
// key.json) is re-read on every call only within lineagePendingGrace of its
// first failed read; after that, steady calls take no refresh and read
// nothing, the key is retried once per lineagePendingRetryAfter, and a key
// that becomes readable is picked up at its next due retry.
func TestLineagePendingKeyBacksOffAfterGrace(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	s, _, l := lineageStoreAt(t, cache, nil, 0)
	clock := time.Now().Add(time.Hour)
	l.now = func() time.Time { return clock }
	root := t.TempDir()
	const lead, kid, cut, bad = "back-lead-00", "back-kid-00", "back-cut-00", "back-bad-00"
	writeSessionRecordForTest(t, s, lead, root, roleLead, "")
	writeSessionRecordForTest(t, s, kid, root, roleDelegate, lead)
	cutPath := splitKeyPath(t, s, cut)
	if err := os.MkdirAll(filepath.Dir(cutPath), 0o755); err != nil {
		t.Fatal(err)
	}
	badPath := splitKeyPath(t, s, bad)
	if err := os.MkdirAll(filepath.Dir(badPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := &recordingReader{}
	s.readFile = rec.read
	badReads := func() int {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return rec.keys[cut] + rec.keys[bad]
	}
	call := func(want ...string) lineageStats {
		t.Helper()
		assertChildKeys(t, mustChildren(t, s, lead, 0), want...)
		return l.stats()
	}

	st := call(kid)
	l.mu.Lock()
	pending := len(l.pending)
	l.mu.Unlock()
	if st.listings != 1 || pending != 2 {
		t.Fatalf("cold call: %+v, %d pending; want one listing and both bad keys pending", st, pending)
	}

	// Inside the grace (clock unchanged): each call re-reads both.
	before, reads := st, badReads()
	st = call(kid)
	if st.listings != before.listings || st.pendingReads-before.pendingReads != 2 || badReads() == reads {
		t.Fatalf("within grace: %+v -> %+v, bad-key file reads %d -> %d; want two pending re-reads, no listing",
			before, st, reads, badReads())
	}

	// The grace has passed: the due re-read fails once more and starts the
	// backoff.
	clock = clock.Add(lineagePendingGrace)
	before = st
	st = call(kid)
	if st.pendingReads-before.pendingReads != 2 {
		t.Fatalf("grace boundary: %+v -> %+v; want two pending re-reads", before, st)
	}

	// Steady state inside the backoff: no refresh, no listing, no read.
	before, reads = st, badReads()
	for i := 0; i < 3; i++ {
		st = call(kid)
	}
	clock = clock.Add(lineagePendingRetryAfter - time.Millisecond)
	st = call(kid)
	if st.listings != before.listings || st.discoverReads != before.discoverReads || badReads() != reads {
		t.Fatalf("steady calls in backoff: %+v -> %+v, bad-key file reads %d -> %d; want no refresh or read",
			before, st, reads, badReads())
	}

	// The backoff elapses: one retry of both, still without a listing.
	clock = clock.Add(time.Millisecond)
	before = st
	st = call(kid)
	if st.listings != before.listings || st.pendingReads-before.pendingReads != 2 || badReads() == reads {
		t.Fatalf("due retry: %+v -> %+v; want two pending re-reads, no listing", before, st)
	}

	// The crash-cut key lands: not read before its next due retry, picked
	// up at it.
	writeSessionRecordForTest(t, s, cut, root, roleDelegate, lead)
	before = st
	st = call(kid)
	if st.discoverReads != before.discoverReads {
		t.Fatalf("landed key read before its retry: %+v -> %+v", before, st)
	}
	clock = clock.Add(lineagePendingRetryAfter)
	before = st
	st = call(cut, kid)
	if st.listings != before.listings || st.pendingReads-before.pendingReads != 2 {
		t.Fatalf("landed key's retry: %+v -> %+v; want two pending re-reads, no listing", before, st)
	}
	l.mu.Lock()
	_, cutPending := l.pending[cut]
	_, badPending := l.pending[bad]
	l.mu.Unlock()
	if cutPending || !badPending {
		t.Fatalf("after retry: cut pending %v, bad pending %v; want only the malformed key", cutPending, badPending)
	}
}

// A cold rebuild spanning several read batches against an index another
// connection holds write-locked attempts exactly one write (the first
// batch's flush fails busy and ends index use for the refresh), children
// stays correct, later refreshes inside lineageWriteRetryAfter attempt no
// write, and once the lock is gone and the backoff elapsed a refresh
// commits every queued op.
func TestLineageBusyIndexFailsOncePerRefreshAndBacksOff(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	// A current index already exists, so the cold store's open writes
	// nothing and succeeds under the held lock.
	builder, d, _ := lineageStoreAt(t, cache, nil, time.Hour)
	root := t.TempDir()
	const lead = "busy-lead-00"
	writeSessionRecordForTest(t, builder, lead, root, roleLead, "")
	assertChildKeys(t, mustChildren(t, builder, lead, 0))
	const kids = 2*lineageReadBatch + 10
	want := make([]string, 0, kids)
	for i := 0; i < kids; i++ {
		key := fmt.Sprintf("busy-kid%04d-00", i)
		writeSessionRecordForTest(t, builder, key, root, roleDelegate, lead)
		want = append(want, key)
	}

	s, _, l := lineageStoreAt(t, cache, nil, 0)
	clock := time.Now().Add(time.Hour)
	l.now = func() time.Time { return clock }
	l.dbOptions.writeBusy = 20 * time.Millisecond

	ctx := context.Background()
	holder := rawLineageDB(t, lineageDBPath(d))
	hconn, err := holder.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hconn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_, _ = hconn.ExecContext(ctx, `ROLLBACK`)
			_ = hconn.Close()
		}
	}
	t.Cleanup(release)
	queued := func() int {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.unsynced)
	}

	assertChildKeys(t, mustChildren(t, s, lead, 0), want...)
	st := l.stats()
	if st.dbOpens != 1 || st.dbLoads != 1 || st.discoverReads != kids {
		t.Fatalf("cold rebuild stats %+v; want one open, one load, %d discovery reads", st, kids)
	}
	if st.dbWriteSkips != 1 || st.dbWrites != 0 {
		t.Fatalf("cold rebuild over %d batches: %d failed and %d committed writes, want exactly one failed",
			(kids+lineageReadBatch-1)/lineageReadBatch, st.dbWriteSkips, st.dbWrites)
	}
	if n := queued(); n != kids {
		t.Fatalf("%d ops queued after the failed flush, want %d", n, kids)
	}

	// A forced refresh inside the write backoff: no write attempt, no open.
	l.invalidate()
	before := st
	assertChildKeys(t, mustChildren(t, s, lead, 0), want...)
	st = l.stats()
	if st.listings-before.listings != 1 || st.dbWriteSkips != before.dbWriteSkips ||
		st.dbWrites != before.dbWrites || st.dbOpens != before.dbOpens {
		t.Fatalf("refresh in write backoff: %+v -> %+v; want one listing and no index use", before, st)
	}

	// Lock released, backoff elapsed: the next refresh flushes the queue.
	release()
	clock = clock.Add(lineageWriteRetryAfter)
	l.invalidate()
	before = st
	assertChildKeys(t, mustChildren(t, s, lead, 0), want...)
	st = l.stats()
	if st.dbWrites-before.dbWrites != 1 || st.dbWriteSkips != before.dbWriteSkips {
		t.Fatalf("refresh after backoff: %+v -> %+v; want one committed write", before, st)
	}
	if n := queued(); n != 0 {
		t.Fatalf("%d ops still queued after the flush", n)
	}

	fresh, _, fl := lineageStoreAt(t, cache, nil, time.Hour)
	assertChildKeys(t, mustChildren(t, fresh, lead, 0), want...)
	if st := fl.stats(); st.discoverReads != 0 || st.dbRowsRead != kids+1 {
		t.Fatalf("fresh store: %+v; want %d index rows and no key reads", st, kids+1)
	}
}

// After close, a persistent lineage never reopens the index: a late call
// still finds an out-of-band child through the listing, and no handle is
// left open.
func TestLineageClosedPersistentLineageDoesNotReopenIndex(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	records := sharedLineageRecords(t)
	s, d, l := lineageStoreAt(t, cache, records, time.Hour)
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	kid, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	// Backdate sessions/ before warming so the late out-of-band mkdir below
	// always advances its mtime past coarse filesystem ticks.
	backdateMtime(t, d.sessions, time.Minute)
	assertChildKeys(t, mustChildren(t, s, lead, 0), kid)
	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}

	writeSessionRecordForTest(t, s, "late-kid-00", root, roleDelegate, lead)
	want := []string{kid, "late-kid-00"}
	sort.Strings(want)
	before := l.stats()
	assertChildKeys(t, mustChildren(t, s, lead, 0), want...)
	st := l.stats()
	l.mu.Lock()
	open := l.db != nil
	l.mu.Unlock()
	if open || st.dbOpens != before.dbOpens || st.listings-before.listings != 1 {
		t.Fatalf("late call after close: handle open %v, %+v -> %+v; want one listing and no open", open, before, st)
	}
}

// A panic inside a discovery read still releases the refresh slot: the
// next call refreshes (re-listing) and close returns.
func TestLineageRefreshPanicReleasesSlot(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	records := sharedLineageRecords(t)
	s, _, l := lineageStoreAt(t, cache, records, time.Hour)
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "panic-lead-00", root, roleLead, "")
	writeSessionRecordForTest(t, s, "panic-kid-00", root, roleDelegate, "panic-lead-00")
	l.beforeRead = func(string) { panic("discovery read panicked") }
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the discovery read's panic did not reach the caller")
			}
		}()
		_, _ = s.children("panic-lead-00", 0)
	}()
	l.beforeRead = nil
	l.mu.Lock()
	inFlight, dirty := l.refreshing != nil, l.dirty
	l.mu.Unlock()
	if inFlight || !dirty {
		t.Fatalf("after the panic: refreshing %v, dirty %v; want released and dirty", inFlight, dirty)
	}
	assertChildKeys(t, mustChildren(t, s, "panic-lead-00", 0), "panic-kid-00")
	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}
}

// A stamp taken inside FileCacheRacyWindow of a root mtime never validates
// the next call, so a change that keeps the same mtime is still found; once
// a stamp is taken outside the window, steady state stops listing.
func TestLineageRacyStampRevalidatedNextCall(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	s, d, l := lineageStoreAt(t, cache, nil, 0)
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "racy-lead-00", root, roleLead, "")
	writeSessionRecordForTest(t, s, "racy-kid0-00", root, roleDelegate, "racy-lead-00")
	mods, err := keyStoreMods(d)
	if err != nil {
		t.Fatal(err)
	}
	clock := mods[0].Add(wsdashboard.FileCacheRacyWindow / 2)
	l.now = func() time.Time { return clock }

	assertChildKeys(t, mustChildren(t, s, "racy-lead-00", 0), "racy-kid0-00")
	l.mu.Lock()
	racy := l.stamp.racy
	l.mu.Unlock()
	if !racy {
		t.Fatal("stamp taken inside the racy window is not racy")
	}

	// A change within the same mtime tick: the root mtime is restored.
	writeSessionRecordForTest(t, s, "racy-kid1-00", root, roleDelegate, "racy-lead-00")
	if err := os.Chtimes(d.sessions, mods[0], mods[0]); err != nil {
		t.Fatal(err)
	}
	if now, err := keyStoreMods(d); err != nil || now != mods {
		t.Fatalf("root stamp not restored: %v -> %v (%v)", mods, now, err)
	}
	before := l.stats()
	assertChildKeys(t, mustChildren(t, s, "racy-lead-00", 0), "racy-kid0-00", "racy-kid1-00")
	if st := l.stats(); st.listings-before.listings != 1 {
		t.Fatalf("racy stamp did not re-list: %+v -> %+v", before, st)
	}

	clock = mods[0].Add(time.Minute)
	before = l.stats()
	assertChildKeys(t, mustChildren(t, s, "racy-lead-00", 0), "racy-kid0-00", "racy-kid1-00")
	if st := l.stats(); st.listings-before.listings != 1 {
		t.Fatalf("call after a racy stamp did not re-list: %+v -> %+v", before, st)
	}
	before = l.stats()
	assertChildKeys(t, mustChildren(t, s, "racy-lead-00", 0), "racy-kid0-00", "racy-kid1-00")
	if st := l.stats(); st.listings != before.listings {
		t.Fatalf("non-racy steady state re-listed: %+v -> %+v", before, st)
	}
}

// Over the index, children keeps BFS depth order, the depth bound, subtree
// roots, dead-root and note fields, and terminates on a self-parent.
func TestLineageChildrenBFSOrderAndFields(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	s, _, _ := lineageStoreAt(t, cache, nil, time.Hour)
	root := t.TempDir()
	deadRoot := filepath.Join(t.TempDir(), "missing")
	writeSessionRecordForTest(t, s, "bfs-lead-00", root, roleLead, "")
	for _, e := range []struct {
		key, parent, root string
		scope             toolRole
	}{
		{"bfs-b-00", "bfs-lead-00", root, roleLead},
		{"bfs-a-00", "bfs-lead-00", root, roleDelegate},
		{"bfs-a2-00", "bfs-a-00", root, roleLeaf},
		{"bfs-a1-00", "bfs-a-00", root, roleDelegate},
		{"bfs-b1-00", "bfs-b-00", deadRoot, roleDelegate},
		{"bfs-a1x-00", "bfs-a1-00", root, roleLeaf},
		{"bfs-self-00", "bfs-self-00", root, roleDelegate},
	} {
		writeSessionRecordForTest(t, s, e.key, e.root, e.scope, e.parent)
	}
	if err := s.mutateRecord("bfs-a2-00", partKey, func(r *sessionRecord) error {
		r.Note = "done"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	full := mustChildren(t, s, "bfs-lead-00", 0)
	assertChildKeys(t, full, "bfs-a-00", "bfs-b-00", "bfs-a1-00", "bfs-a2-00", "bfs-b1-00", "bfs-a1x-00")
	wantDepth := map[string]int{"bfs-a-00": 1, "bfs-b-00": 1, "bfs-a1-00": 2, "bfs-a2-00": 2, "bfs-b1-00": 2, "bfs-a1x-00": 3}
	wantParent := map[string]string{"bfs-a-00": "bfs-lead-00", "bfs-b-00": "bfs-lead-00", "bfs-a1-00": "bfs-a-00", "bfs-a2-00": "bfs-a-00", "bfs-b1-00": "bfs-b-00", "bfs-a1x-00": "bfs-a1-00"}
	for _, c := range full {
		if c.depth != wantDepth[c.key] || c.parent != wantParent[c.key] {
			t.Fatalf("%s depth/parent = %d/%s, want %d/%s", c.key, c.depth, c.parent, wantDepth[c.key], wantParent[c.key])
		}
		if wantLive := c.key != "bfs-b1-00"; c.live != wantLive {
			t.Fatalf("%s live = %v, want %v", c.key, c.live, wantLive)
		}
		if wantNote := map[bool]string{true: "done"}[c.key == "bfs-a2-00"]; c.note != wantNote {
			t.Fatalf("%s note = %q, want %q", c.key, c.note, wantNote)
		}
	}
	if scope := childrenByKey(full)["bfs-a2-00"].scope; scope != roleLeaf {
		t.Fatalf("bfs-a2-00 scope = %q", scope)
	}
	assertChildKeys(t, mustChildren(t, s, "bfs-lead-00", 2), "bfs-a-00", "bfs-b-00", "bfs-a1-00", "bfs-a2-00", "bfs-b1-00")
	assertChildKeys(t, mustChildren(t, s, "bfs-lead-00", 1), "bfs-a-00", "bfs-b-00")
	sub := mustChildren(t, s, "bfs-a-00", 0)
	assertChildKeys(t, sub, "bfs-a1-00", "bfs-a2-00", "bfs-a1x-00")
	if d := childrenByKey(sub)["bfs-a1x-00"].depth; d != 2 {
		t.Fatalf("subtree-relative depth of bfs-a1x-00 = %d, want 2", d)
	}
	assertChildKeys(t, mustChildren(t, s, "bfs-self-00", 0))
}

// A walk over a warm index touches only the queried parent's record, never
// the visited children's.
func TestLineageWarmWalkTouchesOnlyParent(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	s, d, l := lineageStoreAt(t, cache, nil, time.Hour)
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	kid, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	grandkid, err := s.mint(root, roleLeaf, kid)
	if err != nil {
		t.Fatal(err)
	}
	// Warm the index without a children call, so no touch happened yet.
	if err := l.validate(s); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	stale := map[string]time.Time{}
	for _, key := range []string{lead, kid, grandkid} {
		paths[key] = d.partPath(key, partKey)
		backdateMtime(t, paths[key], touchGuardWindow+time.Minute)
		stale[key] = mtimeOf(t, paths[key])
	}
	before := l.stats()
	assertChildKeys(t, mustChildren(t, s, lead, 0), kid, grandkid)
	if st := l.stats(); st.listings != before.listings {
		t.Fatalf("walk was not over a warm index: %+v -> %+v", before, st)
	}
	if got := mtimeOf(t, paths[lead]); !got.After(stale[lead]) {
		t.Fatalf("parent not touched: %v -> %v", stale[lead], got)
	}
	for _, key := range []string{kid, grandkid} {
		if got := mtimeOf(t, paths[key]); !got.Equal(stale[key]) {
			t.Fatalf("visited %s touched: %v -> %v", key, stale[key], got)
		}
	}
}

// An index edge whose child record names another parent is skipped and
// repaired to the record's parent.
func TestLineageParentMismatchSkipsAndRepairsEdge(t *testing.T) {
	t.Parallel()
	cache := parallelLineageCacheHome(t)
	s, _, l := lineageStoreAt(t, cache, nil, time.Hour)
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "mis-lead-00", root, roleLead, "")
	writeSessionRecordForTest(t, s, "mis-other-00", root, roleLead, "")
	writeSessionRecordForTest(t, s, "mis-own-00", root, roleDelegate, "mis-lead-00")
	writeSessionRecordForTest(t, s, "mis-stray-00", root, roleDelegate, "mis-other-00")
	assertChildKeys(t, mustChildren(t, s, "mis-lead-00", 0), "mis-own-00")

	// A stale edge: the index claims mis-stray-00 under mis-lead-00.
	// Empty scope/root on repairEdge retain previously known identity.
	l.repairEdge("mis-stray-00", "mis-lead-00", "", "")
	if got, ok := lineageEdge(l, "mis-stray-00"); !ok || got != (lineageRow{key: "mis-stray-00", parent: "mis-lead-00", scope: string(roleDelegate), root: root}) {
		t.Fatalf("repairEdge with empty scope/root dropped identity: %+v (ok=%v)", got, ok)
	}
	if kids := l.childrenOf("mis-lead-00"); !reflect.DeepEqual(kids, []string{"mis-own-00", "mis-stray-00"}) {
		t.Fatalf("fixture edge not planted: %v", kids)
	}
	before := l.stats()
	assertChildKeys(t, mustChildren(t, s, "mis-lead-00", 0), "mis-own-00")
	if st := l.stats(); st.listings != before.listings {
		t.Fatalf("mismatch path re-listed: %+v -> %+v", before, st)
	}
	if kids := l.childrenOf("mis-lead-00"); !reflect.DeepEqual(kids, []string{"mis-own-00"}) {
		t.Fatalf("stale edge kept: %v", kids)
	}
	if kids := l.childrenOf("mis-other-00"); !reflect.DeepEqual(kids, []string{"mis-stray-00"}) {
		t.Fatalf("edge not repaired to the record's parent: %v", kids)
	}
	assertChildKeys(t, mustChildren(t, s, "mis-other-00", 0), "mis-stray-00")
	if got, ok := lineageEdge(l, "mis-stray-00"); !ok || got != (lineageRow{key: "mis-stray-00", parent: "mis-other-00", scope: string(roleDelegate), root: root}) {
		t.Fatalf("repaired edge identity = %+v (ok=%v)", got, ok)
	}

	// Non-empty scope/root update identity, partial updates retain the omitted
	// field, and a children walk repairs back to the record's identity.
	otherRoot := t.TempDir()
	l.repairEdge("mis-stray-00", "mis-lead-00", string(roleLeaf), otherRoot)
	if got, ok := lineageEdge(l, "mis-stray-00"); !ok || got != (lineageRow{key: "mis-stray-00", parent: "mis-lead-00", scope: string(roleLeaf), root: otherRoot}) {
		t.Fatalf("repairEdge full identity update = %+v (ok=%v)", got, ok)
	}
	l.repairEdge("mis-stray-00", "mis-lead-00", string(roleLead), "")
	if got, ok := lineageEdge(l, "mis-stray-00"); !ok || got != (lineageRow{key: "mis-stray-00", parent: "mis-lead-00", scope: string(roleLead), root: otherRoot}) {
		t.Fatalf("repairEdge partial identity update = %+v (ok=%v)", got, ok)
	}
	assertChildKeys(t, mustChildren(t, s, "mis-lead-00", 0), "mis-own-00")
	l.invalidate()
	assertChildKeys(t, mustChildren(t, s, "mis-other-00", 0), "mis-stray-00")

	fresh, _, fl := lineageStoreAt(t, cache, nil, time.Hour)
	assertChildKeys(t, mustChildren(t, fresh, "mis-other-00", 0), "mis-stray-00")
	if fst := fl.stats(); fst.discoverReads != 0 {
		t.Fatalf("fresh store after repair re-read %d keys", fst.discoverReads)
	}
	if got, ok := lineageEdge(fl, "mis-stray-00"); !ok || got != (lineageRow{key: "mis-stray-00", parent: "mis-other-00", scope: string(roleDelegate), root: root}) {
		t.Fatalf("persisted repaired edge = %+v (ok=%v)", got, ok)
	}
}

// session.children's scope, include_dead and unnoted_only filters hold over
// a warm shared index after out-of-band additions.
func TestLineageChildrenFiltersOverWarmSharedIndex(t *testing.T) {
	useLeadProfile(t)
	lineageCacheHome(t)
	root := t.TempDir()
	initGit(t, root)
	server := NewServer(root, "test")
	server.sessions.records = sharedLineageRecords(t)
	d, err := server.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	server.sessions.lineage(d).now = func() time.Time { return time.Now().Add(time.Hour) }
	deadRoot := filepath.Join(t.TempDir(), "missing")

	call := func(id int, args map[string]any) []string {
		t.Helper()
		full := map[string]any{"session_key": "filt-lead-00", "format": "json"}
		for k, v := range args {
			full[k] = v
		}
		resp := callToolOnce(t, server, id, "session.children", full)
		if toolIsError(t, resp) {
			t.Fatalf("session.children %v: %s", args, resp)
		}
		var parsed struct {
			Children []sessionChildOutput `json:"children"`
		}
		if err := json.Unmarshal([]byte(toolText(t, resp)), &parsed); err != nil {
			t.Fatal(err)
		}
		keys := make([]string, 0, len(parsed.Children))
		for _, c := range parsed.Children {
			keys = append(keys, c.Key)
		}
		sort.Strings(keys)
		return keys
	}
	writeSessionRecordForTest(t, server.sessions, "filt-lead-00", root, roleLead, "")
	writeSessionRecordForTest(t, server.sessions, "filt-ctl-00", root, roleLead, "filt-lead-00")
	// Backdate sessions/ before warming so the out-of-band mkdirs below always
	// advance its mtime past coarse filesystem ticks.
	backdateMtime(t, d.sessions, time.Minute)
	if got := call(1, nil); !reflect.DeepEqual(got, []string{"filt-ctl-00"}) {
		t.Fatalf("warm-up children = %v", got)
	}

	writeSessionRecordForTest(t, server.sessions, "filt-del-00", root, roleDelegate, "filt-lead-00")
	writeSessionRecordForTest(t, server.sessions, "filt-noted-00", root, roleDelegate, "filt-lead-00")
	if err := server.sessions.mutateRecord("filt-noted-00", partKey, func(r *sessionRecord) error {
		r.Note = "reviewed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	writeSessionRecordForTest(t, server.sessions, "filt-dead-00", deadRoot, roleLead, "filt-lead-00")
	for i, tc := range []struct {
		args map[string]any
		want []string
	}{
		{nil, []string{"filt-ctl-00", "filt-del-00", "filt-noted-00"}},
		{map[string]any{"include_dead": true}, []string{"filt-ctl-00", "filt-dead-00", "filt-del-00", "filt-noted-00"}},
		{map[string]any{"scope": "control", "include_dead": true}, []string{"filt-ctl-00", "filt-dead-00"}},
		{map[string]any{"scope": "delegate"}, []string{"filt-del-00", "filt-noted-00"}},
		{map[string]any{"scope": "delegate", "unnoted_only": true}, []string{"filt-del-00"}},
	} {
		if got := call(i+2, tc.args); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("children %v = %v, want %v", tc.args, got, tc.want)
		}
	}
}
