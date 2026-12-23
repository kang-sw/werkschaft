package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// session_lineage_test.go covers the sessions.db-backed lineage contract:
// subtree-bounded I/O without directory scans once import is complete, damaged
// leftover session-lineage.db immunity, root stat deduplication, BFS order and
// depth bounds, cycle guards, parent-only activity touches, session.children
// filters, and incomplete-import DB + legacy union without duplicates.

// lineageNoiseKeys is the unrelated-key population of the I/O-bound tests:
// large enough that an O(store) fallback or scan is unmistakable next to a
// six-key subtree.
const lineageNoiseKeys = 2000

// lineageCacheHome points WS_CACHE_HOME at a fresh canonical cache root and
// returns its root and sessionDirs.
func lineageCacheHome(t *testing.T) (string, sessionDirs) {
	t.Helper()
	root, d := newSessionDBTestDirs(t)
	t.Setenv("WS_CACHE_HOME", root)
	return root, d
}

// boundLineageRecords returns daemon-shared records bound to cacheRoot and
// closed before TempDir cleanup.
func boundLineageRecords(t *testing.T, cacheRoot string) *SessionRecordCaches {
	t.Helper()
	records := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, records.Close)
	if err := records.BindSessions(cacheRoot); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	return records
}

// writeLineageNoise inserts n unrelated records under root in a single
// sessions.db transaction: every fourth key is parentless and heads the next
// three, so the table holds edges that no subtree query should traverse.
func writeLineageNoise(t *testing.T, s *sessionStore, n int, root string) {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	now := s.clock()
	if now.IsZero() {
		now = time.Now()
	}
	nowNS := now.UnixNano()
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		ctx := context.Background()
		db.mu.Lock()
		defer db.mu.Unlock()
		tx, err := db.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		stmt, err := tx.PrepareContext(ctx, `
INSERT INTO sessions (
    key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity
) VALUES (?, ?, ?, '', ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := 0; i < n; i++ {
			key := fmt.Sprintf("noise-%05d", i)
			parent := ""
			if i%4 != 0 {
				parent = fmt.Sprintf("noise-%05d", i-i%4)
			}
			payload, err := json.Marshal(sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          root,
				Scope:         string(roleDelegate),
				Parent:        parent,
			})
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, key, wsmailbox.ReplyID(key), parent, string(roleDelegate), root, nowNS, payload); err != nil {
				return err
			}
		}
		return tx.Commit()
	}); err != nil {
		t.Fatalf("writeLineageNoise(%d): %v", n, err)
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

// Over a sessions.db store of thousands of unrelated keys and a damaged leftover
// session-lineage.db, children performs zero directory listings and zero legacy
// file reads once import is complete, stats only the subtree's unique root, and
// works identically from both a bound store and a cold unbound store.
func TestLineageChildrenFileIOScalesWithSubtree(t *testing.T) {
	root, _ := lineageCacheHome(t)
	noiseRoot := t.TempDir()
	subRoot := t.TempDir()
	records := boundLineageRecords(t, root)
	bound := newSessionStore()
	bound.records = records

	writeLineageNoise(t, bound, lineageNoiseKeys, noiseRoot)
	sub := writeLineageSubtree(t, bound, subRoot)

	// Plant a damaged leftover session-lineage.db and sidecars; sessions.db
	// ignores and leaves them untouched.
	legacyLineage := filepath.Join(root, "session-lineage.db")
	corruptBytes := bytes.Repeat([]byte("corrupt-session-lineage-"), 128)
	if err := os.WriteFile(legacyLineage, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyLineage+"-wal", []byte("corrupt-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyLineage+"-shm", []byte("corrupt-shm"), 0o600); err != nil {
		t.Fatal(err)
	}

	assertChildKeys(t, mustChildren(t, bound, sub.lead, 0), sub.members...)

	t.Run("warm_bound", func(t *testing.T) {
		beforeIO := wsstate.FileIOCounters()
		beforeStats := liveStatCount()
		assertChildKeys(t, mustChildren(t, bound, sub.lead, 0), sub.members...)
		if stats := liveStatCount() - beforeStats; stats != 1 {
			t.Fatalf("warm bound children did %d root stats, want 1", stats)
		}
		for _, op := range []string{"read_dir", "read_file"} {
			if delta := recordIODelta(beforeIO, op); delta != 0 {
				t.Fatalf("warm bound children %s delta = %d, want 0", op, delta)
			}
		}
	})

	// Release the exclusive bound handle so an independent unbound store can open
	// the same sessions.db and verify cold-process interop.
	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}

	t.Run("cold_unbound_over_populated_db", func(t *testing.T) {
		cold := newSessionStore()
		beforeIO := wsstate.FileIOCounters()
		beforeStats := liveStatCount()
		assertChildKeys(t, mustChildren(t, cold, sub.lead, 0), sub.members...)
		if stats := liveStatCount() - beforeStats; stats != 1 {
			t.Fatalf("cold unbound children did %d root stats, want 1", stats)
		}
		for _, op := range []string{"read_dir", "read_file"} {
			if delta := recordIODelta(beforeIO, op); delta != 0 {
				t.Fatalf("cold unbound children %s delta = %d, want 0", op, delta)
			}
		}
		gotCorrupt, err := os.ReadFile(legacyLineage)
		if err != nil || !bytes.Equal(gotCorrupt, corruptBytes) {
			t.Fatalf("damaged leftover session-lineage.db was modified or removed (err=%v)", err)
		}
	})
}

// The live check stats each unique child root once per call, however many
// children share it.
func TestLineageLiveStatDedupedPerUniqueRoot(t *testing.T) {
	lineageCacheHome(t)
	s := newSessionStore()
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

	for _, call := range []string{"first", "second"} {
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

// children keeps BFS depth order, the depth bound, subtree roots, dead-root
// and note fields, and terminates on self-parent and multi-node cycles.
func TestLineageChildrenBFSOrderAndFields(t *testing.T) {
	lineageCacheHome(t)
	s := newSessionStore()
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
		{"bfs-cyc1-00", "bfs-cyc2-00", root, roleDelegate},
		{"bfs-cyc2-00", "bfs-cyc1-00", root, roleDelegate},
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
	assertChildKeys(t, mustChildren(t, s, "bfs-cyc1-00", 0), "bfs-cyc2-00")
}

// A children walk over sessions.db touches only the queried parent's
// last_touched_at, never the visited children's.
func TestLineageWarmWalkTouchesOnlyParent(t *testing.T) {
	for _, bound := range []bool{false, true} {
		name := "unbound"
		if bound {
			name = "bound"
		}
		t.Run(name, func(t *testing.T) {
			rootCache, _ := lineageCacheHome(t)
			root := t.TempDir()
			now := time.Now().Truncate(time.Second)
			s := newSessionStore()
			if bound {
				s.records = boundLineageRecords(t, rootCache)
			}
			s.now = func() time.Time { return now }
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
			stale := now.Add(-(touchGuardWindow + time.Minute))
			for _, key := range []string{lead, kid, grandkid} {
				sessionTestSetTouched(t, s, key, stale)
			}

			assertChildKeys(t, mustChildren(t, s, lead, 0), kid, grandkid)
			if got := sessionTestTouched(t, s, lead); !got.Equal(now) {
				t.Fatalf("parent last_touched_at = %v, want %v", got, now)
			}
			for _, key := range []string{kid, grandkid} {
				if got := sessionTestTouched(t, s, key); !got.Equal(stale) {
					t.Fatalf("visited %s last_touched_at = %v, want untouched %v", key, got, stale)
				}
			}
		})
	}
}

// session.children's scope, include_dead and unnoted_only filters hold over a
// bound sessions.db store after subsequent mutations.
func TestLineageChildrenFiltersOverBoundStore(t *testing.T) {
	useLeadProfile(t)
	cacheRoot, _ := lineageCacheHome(t)
	root := t.TempDir()
	deadRoot := filepath.Join(t.TempDir(), "missing")
	initGit(t, root)
	server := NewServer(root, "test")
	server.sessions.records = boundLineageRecords(t, cacheRoot)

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
	if got := call(1, nil); !reflect.DeepEqual(got, []string{"filt-ctl-00"}) {
		t.Fatalf("initial children = %v", got)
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

// While legacy import is incomplete, children returns the union of sessions.db
// rows and unimported split/single legacy files without duplicates; once
// ImportSessions completes, children queries sessions.db alone with zero
// legacy listings or file reads.
func TestLineageChildrenIncompleteImportUnionNoDuplicates(t *testing.T) {
	cacheRoot, d := lineageCacheHome(t)
	workRoot := t.TempDir()
	mtime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	splitID := func(scope toolRole, parent string) []byte {
		b, _ := json.Marshal(sessionKeyRecord{
			SchemaVersion: sessionRecordSchemaVersion,
			Root:          workRoot,
			Scope:         string(scope),
			Parent:        parent,
		})
		return b
	}
	singleID := func(scope toolRole, parent string) []byte {
		b, _ := json.Marshal(sessionKeyRecord{
			SchemaVersion: 1,
			Root:          workRoot,
			Scope:         string(scope),
			Parent:        parent,
		})
		return b
	}

	// Seed legacy keys before BindSessions so sessions.db opens incomplete.
	writeSplitFixtureFile(t, d, "union-lead-00", "key.json", splitID(roleLead, ""), mtime)
	writeSplitFixtureFile(t, d, "union-both-00", "key.json", splitID(roleDelegate, "union-lead-00"), mtime)
	writeSplitFixtureFile(t, d, "union-split-00", "key.json", splitID(roleDelegate, "union-lead-00"), mtime)
	writeSplitFixtureFile(t, d, "union-dual-00", "key.json", splitID(roleDelegate, "union-lead-00"), mtime)
	writeSingleLegacyFixtureFile(t, d, "union-dual-00", singleID(roleDelegate, "union-lead-00"), mtime)
	writeSingleLegacyFixtureFile(t, d, "union-legacy-00", singleID(roleLeaf, "union-both-00"), mtime)
	writeSplitFixtureFile(t, d, "union-other-00", "key.json", splitID(roleLead, ""), mtime)

	records := boundLineageRecords(t, cacheRoot)
	s := newSessionStore()
	s.records = records

	// Import union-both-00 into sessions.db and mint a fresh DB-only child while
	// leaving union-split-00, union-dual-00, and union-legacy-00 unimported.
	if _, ok := s.lookup("union-both-00"); !ok {
		t.Fatal("read-through lookup(union-both-00) failed")
	}
	dbKid, err := s.mint(workRoot, roleDelegate, "union-lead-00")
	if err != nil {
		t.Fatalf("mint dbKid: %v", err)
	}

	depth1 := []string{"union-both-00", "union-dual-00", "union-split-00", dbKid}
	sort.Strings(depth1)
	want := append(depth1, "union-legacy-00")
	got := mustChildren(t, s, "union-lead-00", 0)
	if len(got) != len(want) {
		t.Fatalf("union children len = %d, want %d (%v)", len(got), len(want), childKeys(got))
	}
	assertChildKeys(t, got, want...)

	// Completing import stops all legacy filesystem access on subsequent calls.
	if err := records.ImportSessions(context.Background()); err != nil {
		t.Fatalf("ImportSessions: %v", err)
	}
	writeSingleLegacyFixtureFile(t, d, "union-late-00", singleID(roleDelegate, "union-lead-00"), mtime)

	beforeIO := wsstate.FileIOCounters()
	assertChildKeys(t, mustChildren(t, s, "union-lead-00", 0), want...)
	for _, op := range []string{"read_dir", "read_file"} {
		if delta := recordIODelta(beforeIO, op); delta != 0 {
			t.Fatalf("completed children %s delta = %d, want 0", op, delta)
		}
	}
}

func TestLineageChildrenSidecar(t *testing.T) {
	t.Run("warm_cache_and_invalidation", func(t *testing.T) {
		cacheRoot, _ := lineageCacheHome(t)
		records := boundLineageRecords(t, cacheRoot)
		store := newSessionStore()
		store.records = records
		keys := NewAgentKeyStore()
		keys.ShareSessionRecords(records)
		root := t.TempDir()
		board, err := keys.store.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		executor, _, err := keys.MintBoardSidecarChild(root, board)
		if err != nil {
			t.Fatal(err)
		}
		ordinary, err := store.mint(root, roleLead, board)
		if err != nil {
			t.Fatal(err)
		}
		d := mustSessionDirs(t, store)
		cached := func(key string) bool {
			_, ok := records.sidecar.load(sidecarCacheKey(d.cacheRoot(), key), sidecarGeneration(key).Load())
			return ok
		}

		// Warm children hides the executor and caches its classification.
		assertChildKeys(t, mustChildren(t, store, board, 0), ordinary)
		if !cached(executor) || !cached(ordinary) {
			t.Fatal("children did not warm sidecar classifications")
		}
		// A second warm walk reuses the same classification.
		genBefore := sidecarGeneration(executor).Load()
		assertChildKeys(t, mustChildren(t, store, board, 0), ordinary)
		if sidecarGeneration(executor).Load() != genBefore || !cached(executor) {
			t.Fatal("warm children did not reuse sidecar cache")
		}

		// Mutating the marker invalidates the warm cache in both directions.
		_, marker, _ := sidecarSQLState(t, store, executor)
		sessionTestExec(t, store, executor, `UPDATE sessions SET board_sidecar = NULL WHERE key = ?`, executor)
		if cached(executor) {
			t.Fatal("marker mutation left stale cache entry")
		}
		want := []string{executor, ordinary}
		sort.Strings(want)
		assertChildKeys(t, mustChildren(t, store, board, 0), want...)
		sessionTestExec(t, store, executor, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, marker, executor)
		if cached(executor) {
			t.Fatal("marker restore left stale cache entry")
		}
		assertChildKeys(t, mustChildren(t, store, board, 0), ordinary)

		// A malformed marker is hidden just like a valid sidecar marker.
		sessionTestExec(t, store, ordinary, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{bad`), ordinary)
		assertChildKeys(t, mustChildren(t, store, board, 0))
		sessionTestExec(t, store, ordinary, `UPDATE sessions SET board_sidecar = NULL WHERE key = ?`, ordinary)
		assertChildKeys(t, mustChildren(t, store, board, 0), ordinary)

		// A real sidecar claim fences the generation and stays hidden.
		claimKey := "sidecar-claim-00"
		claimPayload, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: root, Scope: string(roleLead), Parent: board})
		if err != nil {
			t.Fatal(err)
		}
		claimGen := sidecarGeneration(claimKey).Load()
		if claimed, err := store.claimSession(d, claimKey, claimPayload, board, board); err != nil || !claimed {
			t.Fatalf("claimSession = (%v, %v)", claimed, err)
		}
		if sidecarGeneration(claimKey).Load() == claimGen {
			t.Fatal("sidecar claim did not invalidate generation")
		}
		assertChildKeys(t, mustChildren(t, store, board, 0), ordinary)

		// GC deletion invalidates a warm classification for the deleted key.
		gcChild, err := store.mint(root, roleLead, board)
		if err != nil {
			t.Fatal(err)
		}
		remaining := []string{gcChild, ordinary}
		sort.Strings(remaining)
		assertChildKeys(t, mustChildren(t, store, board, 0), remaining...)
		if !cached(gcChild) {
			t.Fatal("gc child classification was not cached")
		}
		now := time.Now()
		sessionTestSetTouched(t, store, gcChild, now.Add(-2*time.Hour))
		deleted, err := records.sessionDB.pruneSessionRows(context.Background(), records, now, time.Hour, sessionGCApprove)
		if err != nil || len(deleted) != 1 || deleted[0] != gcChild {
			t.Fatalf("prune = (%v, %v), want [%s]", deleted, err, gcChild)
		}
		if cached(gcChild) || sessionGCCount(t, records.sessionDB, gcChild) != 0 {
			t.Fatal("GC deletion left stale sidecar cache or row")
		}

		// Closing the shared registry clears the classification cache.
		assertChildKeys(t, mustChildren(t, store, board, 0), ordinary)
		if !cached(ordinary) {
			t.Fatal("ordinary classification was not cached before close")
		}
		if err := records.Close(); err != nil {
			t.Fatal(err)
		}
		if len(records.sidecar.entries) != 0 {
			t.Fatalf("records.Close left %d sidecar cache entries", len(records.sidecar.entries))
		}
	})

	t.Run("legacy_marker_hidden", func(t *testing.T) {
		cacheRoot, d := lineageCacheHome(t)
		root := t.TempDir()
		board := "legacy-side-board"
		child := "legacy-side-child"
		mtime := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		writeSplitFixtureFile(t, d, board, "key.json", []byte(mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: 2, Root: root, Scope: string(roleLead)})), mtime)
		writeSplitFixtureFile(t, d, child, "key.json", []byte(mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: 2, Root: root, Scope: string(roleLead), Parent: board})), mtime)
		writeSplitFixtureFile(t, d, child, boardSidecarMarkerName, []byte(`{"child_key":"`+child+`","board_key":"`+board+`"}`), mtime)
		records := boundLineageRecords(t, cacheRoot)
		store := newSessionStore()
		store.records = records
		assertChildKeys(t, mustChildren(t, store, board, 0))
	})
}
