package wsrationalecache

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// trimRows observes state only after synchronous query/background completion.
func trimRows(t *testing.T, m *Manager, root string) int {
	t.Helper()
	h, err := m.acquire(context.Background(), cloneDir(t, m.opts.State.CacheHome, root))
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	var n int
	if err := h.st.db.QueryRow("SELECT COUNT(*) FROM commits").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func trimSync(t *testing.T, m *Manager, r *countingRunner, root string) headState {
	t.Helper()
	st, release, err := m.syncHead(context.Background(), r, root, 100)
	if err != nil {
		t.Fatal(err)
	}
	if release == nil {
		t.Fatal("sync did not acquire store")
	}
	release()
	return st
}

func trimWarm(t *testing.T, m *Manager, r *countingRunner, root string) {
	t.Helper()
	if err := m.Warm(context.Background(), r, root); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyTipIsolation(t *testing.T) {
	for _, maintenance := range []string{"trim", "reset"} {
		t.Run(maintenance, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			root := makeRepo(t, 4)
			want := expectedCommits(t, root)
			head := want[0].Hash
			m := newTestManager(t, "", Options{MaxDBBytes: 128 << 10})
			dir := cloneDir(t, m.opts.State.CacheHome, root)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			// Keep a schema-v1 writer open on the original filename throughout
			// maintenance, paused after its coverage check.
			path := filepath.Join(dir, "rationale-cache.db")
			db, err := sql.Open("sqlite", storeDSN(path))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			legacy := &store{path: path, db: db}
			if err := legacy.init(ctx); err != nil {
				t.Fatal(err)
			}
			if version, err := readSchemaVersion(ctx, db); err != nil || version != 1 {
				t.Fatalf("legacy version=%d err=%v", version, err)
			}
			if err := legacy.syncShallow(ctx, noShallow); err != nil {
				t.Fatal(err)
			}
			if err := legacy.insert(ctx, noShallow, want); err != nil {
				t.Fatal(err)
			}
			// Even a legacy store larger than v3's entire allowance must
			// neither consume that allowance nor be reclaimed by v3.
			other := wsrationale.Commit{Hash: strings.Repeat("a", 40), Body: strings.Repeat("x", 256<<10)}
			if err := legacy.insert(ctx, noShallow, []wsrationale.Commit{other}); err != nil {
				t.Fatal(err)
			}
			if live, _, err := legacy.pageBytes(ctx); err != nil || live <= m.opts.MaxDBBytes {
				t.Fatalf("expected legacy size above v3 cap, live=%d err=%v", live, err)
			}
			order := hashes(want)
			if gap, err := legacy.missing(ctx, order, orderIndex(order)); err != nil || len(gap) != 0 {
				t.Fatalf("legacy gap=%v err=%v", gap, err)
			}
			readFile := func(name string) []byte {
				t.Helper()
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			before, wal := readFile(path), readFile(path+"-wal")
			trimWarm(t, m, &countingRunner{}, root)
			st, _ := limitStore(t, m, root)
			if st.path != filepath.Join(dir, "rationale-cache-v3.db") {
				t.Fatalf("unexpected store path %s", st.path)
			}
			checkTip := func(s *store, want bool) {
				t.Helper()
				if got, err := s.tipComplete(ctx, head, noShallow); err != nil || got != want {
					t.Fatalf("%s tip for %s=%v want %v err=%v", s.path, head, got, want, err)
				}
			}
			checkTip(st, true)
			wantRows := 0
			if maintenance == "trim" {
				wantRows = 2
				capped := newTestManager(t, m.opts.State.CacheHome, Options{MaxHistoryCommits: wantRows, TrimBatch: 1})
				trimWarm(t, capped, &countingRunner{}, root)
			} else if err := st.resetCache(ctx, noShallow); err != nil {
				t.Fatal(err)
			}
			if n := trimRows(t, m, root); n != wantRows {
				t.Fatalf("after %s rows=%d want %d", maintenance, n, wantRows)
			}
			checkTip(st, false)
			if !bytes.Equal(before, readFile(path)) || !bytes.Equal(wal, readFile(path+"-wal")) {
				t.Fatal("v3 maintenance changed the legacy database or WAL")
			}
			checkTip(legacy, false)
			// The old writer rechecked only the shallow fingerprint.
			if err := legacy.write(ctx, func(conn *sql.Conn) error {
				if same, err := checkShallow(ctx, conn, noShallow); err != nil || !same {
					return err
				}
				_, err := conn.ExecContext(ctx, "INSERT OR REPLACE INTO complete_tips(head, shallow, commit_count, verified_at) VALUES(?, ?, ?, ?)", head, noShallow, len(want), m.opts.Now().Unix())
				return err
			}); err != nil {
				t.Fatal(err)
			}
			checkTip(legacy, true)
			checkTip(st, false)
			// Include the oldest deleted commit exactly at the boundary. A
			// poisoned tip would skip refill and serve a partial filtered set.
			oldest := want[len(want)-1]
			q := wsrationale.CommitQuery{Since: oldest.Date, SinceUnix: oldest.CommitterUnix}
			mustServe(t, m.Source(nil), root, q, want)
		})
	}
}

func TestRecordTipRechecksGapAcrossHandles(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 4)
	m := newTestManager(t, "", Options{})
	trimWarm(t, m, &countingRunner{}, root)
	st, dir := limitStore(t, m, root)
	order := hashes(expectedCommits(t, root))
	pos := orderIndex(order)
	if gap, err := st.missing(ctx, order, pos); err != nil || len(gap) != 0 {
		t.Fatalf("before trim gap=%v err=%v", gap, err)
	}
	// Interleave another v3 handle's trim between verification and publication.
	capped := newTestManager(t, m.opts.State.CacheHome, Options{MaxHistoryCommits: 3, TrimBatch: 1})
	trimWarm(t, capped, &countingRunner{}, root)
	if gap, err := st.missing(ctx, order, pos); err != nil || len(gap) != 1 || gap[0] != order[3] {
		t.Fatalf("after trim gap=%v err=%v", gap, err)
	}
	if err := st.recordTip(ctx, order[0], noShallow, pos, m.opts.Now()); err != nil {
		t.Fatal(err)
	}
	if n := tipCount(t, capped, dir); n != 0 {
		t.Fatalf("late v3 writer published over gap, tips=%d", n)
	}
}

func TestTrimHysteresisSkewAndOldReader(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 4)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 4, TrimBatch: 2, DeltaLimit: 10})
	r := &countingRunner{}
	m.EnableLazyBackfill()
	src := m.Source(r)
	mustServe(t, src, root, wsrationale.CommitQuery{}, expectedCommits(t, root))
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	if tipCount(t, m, dir) != 1 {
		t.Fatal("initial full history must record a tip")
	}
	// Neither the initial single stale row nor a single stale row on
	// top of the protected count should start another HEAD resolution.
	belowThreshold := func() {
		t.Helper()
		r.reset()
		assertServedWindow(t, src, root, wsrationale.CommitQuery{}, expectedCommits(t, root)[:4], 4)
		waitLazyIdle(t, m)
		if n := trimRows(t, m, root); n != 5 {
			t.Fatalf("below threshold rows=%d", n)
		}
		resolves := 0
		for _, args := range r.calls {
			if args[0] == "rev-parse" {
				resolves++
			}
		}
		if resolves != 1 {
			t.Fatalf("expected only foreground resolution below threshold, calls=%v", r.calls)
		}
	}
	commitOn(t, root, "2026-09-05", nil, "fifth")
	belowThreshold()
	skew := commitOn(t, root, "2026-08-01", nil, "skew pinned")
	want := wsrationale.CommitSet{Commits: expectedCommits(t, root)[:4], TruncatedAt: 4}
	requireLazyQuery(t, ctx, m, root, wsrationale.CommitQuery{}, want, func(r *lazyGateRunner) {
		if got := fedOIDs(r.logStdins()); len(got) != 1 || got[0] != skew {
			t.Fatalf("inline insert fetched %v, want only %s", got, skew)
		}
		if n := trimRows(t, m, root); n != 6 {
			t.Fatalf("before lazy trim rows=%d, want 6", n)
		}
		if tipCount(t, m, dir) != 1 {
			t.Fatal("query cleared tips")
		}
	})
	if n := trimRows(t, m, root); n != 4 {
		t.Fatalf("trim rows=%d, want 4", n)
	}
	if tipCount(t, m, dir) != 0 {
		t.Fatal("trim retained complete tips")
	}
	if p := m.protectedCount(dir, root); p != 1 {
		t.Fatalf("skew P=%d, want 1", p)
	}
	st := trimSync(t, m, r, root)
	if _, ok := st.pos[skew]; !ok {
		t.Fatal("fixture lost pinned skew")
	}
	assertServedWindow(t, m.Source(r), root, wsrationale.CommitQuery{}, expectedCommits(t, root)[:4], 4)
	// Model the pre-cap reader: no truncation, no scan budget, full rev-list order.
	full := hashes(expectedCommits(t, root))
	old := headState{head: st.head, fp: st.fp, order: full, pos: orderIndex(full)}
	h, err := m.acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	old.store = h.st
	if complete, err := h.st.tipComplete(context.Background(), old.head, old.fp); err != nil || complete {
		t.Fatalf("old tip trust: %v %v", complete, err)
	}
	for _, filter := range []bool{false, true} {
		if _, ok, err := h.st.load(context.Background(), old, filter, 0); err != nil || ok {
			t.Fatalf("old load filter=%v served=%v err=%v", filter, ok, err)
		}
	}
	// One more insert sees one deletable row plus the pinned row, below P+batch.
	commitOn(t, root, "2026-09-07", nil, "seventh")
	belowThreshold()
}

func TestProtectedWorktreesLongTailAndZeroProgress(t *testing.T) {
	const window = 6
	root := makeRepo(t, 18)
	older := filepath.Join(t.TempDir(), "older")
	runGit(t, root, nil, "worktree", "add", "--detach", older, "HEAD~10")
	m := newTestManager(t, "", Options{MaxHistoryCommits: window, TrimBatch: 2, DeltaLimit: 20})
	r := &countingRunner{}
	trimWarm(t, m, r, older)
	trimWarm(t, m, r, root)
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	if got := cloneDir(t, m.opts.State.CacheHome, older); got != dir {
		t.Fatalf("different clone dirs: %s %s", dir, got)
	}
	if n := trimRows(t, m, root); n != 2*window {
		t.Fatalf("zero-progress pass deleted protected rows: %d", n)
	}
	// The older tail is six rows, exceeding two batches. Both roots need P.
	if p := m.protectedCount(dir, root); p != window {
		t.Fatalf("newer P=%d, want %d", p, window)
	}
	if p := m.protectedCount(dir, older); p != 0 {
		t.Fatalf("older P=%d, want 0", p)
	}
	r.reset()
	for i := 0; i < 2; i++ {
		for _, wt := range []string{root, older} {
			assertServedWindow(t, m.Source(r), wt, wsrationale.CommitQuery{}, expectedCommits(t, wt)[:window], window)
		}
	}
	if got := r.logStdins(); len(got) != 0 {
		t.Fatalf("protected windows refetched: %v", got)
	}
	commitOn(t, root, "2026-10-01", nil, "advance one")
	if st := trimSync(t, m, r, root); st.stale {
		t.Fatal("one insert rescheduled protected zero-progress pass")
	}
	r.reset()
	trimWarm(t, m, r, root)
	r.mu.Lock()
	calls := append([][]string(nil), r.calls...)
	r.mu.Unlock()
	for _, args := range calls {
		if len(args) > 0 && args[0] == "worktree" {
			t.Fatalf("backoff ran trim enumeration: %v", args)
		}
	}
	if n := trimRows(t, m, root); n != 13 {
		t.Fatalf("backoff rows=%d", n)
	}
	// Crossing a full batch now removes only the newer root's two stale rows.
	commitOn(t, root, "2026-10-02", nil, "advance two")
	if st := trimSync(t, m, r, root); !st.stale {
		t.Fatal("second insert did not reach P+batch")
	}
	trimWarm(t, m, r, root)
	r.reset()
	for _, wt := range []string{root, older} {
		assertServedWindow(t, m.Source(r), wt, wsrationale.CommitQuery{}, expectedCommits(t, wt)[:window], window)
	}
	if len(r.logStdins()) != 0 {
		t.Fatal("trim evicted a live window")
	}
	if n := trimRows(t, m, root); n != 12 {
		t.Fatalf("batched trim rows=%d", n)
	}
}

// Cancellation at the trim's Git boundary occurs after fill acquired both leases.
type cancelTrimRunner struct {
	countingRunner
	cancel  context.CancelFunc
	entered bool
}

func (r *cancelTrimRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	if len(args) > 0 && args[0] == "worktree" {
		r.entered = true
		r.cancel()
		return ctx.Err()
	}
	return r.countingRunner.StreamGit(ctx, root, consume, args...)
}

func TestTrimCanceledPreservesRowsAndTips(t *testing.T) {
	root := makeRepo(t, 8)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 20, TrimBatch: 2})
	trimWarm(t, m, &countingRunner{}, root)
	m.opts.MaxHistoryCommits = 3
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	before := trimRows(t, m, root)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &cancelTrimRunner{cancel: cancel}
	err := m.Warm(ctx, r, root)
	if !r.entered || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled trim entered=%v err=%v", r.entered, err)
	}
	if got := trimRows(t, m, root); got != before {
		t.Fatalf("canceled trim rows=%d want=%d", got, before)
	}
	if got := tipCount(t, m, dir); got != 1 {
		t.Fatalf("canceled trim tips=%d", got)
	}
	if n := leaseRows(t, m, dir); n != 0 || machineLeasePresent(t, m.opts.State.CacheHome) {
		t.Fatal("canceled trim leaked leases")
	}
	trimWarm(t, m, &countingRunner{}, root)
	if got := trimRows(t, m, root); got != 4 {
		t.Fatalf("resumed trim rows=%d want=4 (one residual)", got)
	}
}

func TestTrimDeletionBatchesClearTipsAtomically(t *testing.T) {
	root := makeRepo(t, 10)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 20, TrimBatch: 2})
	r := &countingRunner{}
	trimWarm(t, m, r, root)
	m.opts.MaxHistoryCommits = 3
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	h, err := m.acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	// Abort the tip deletion: commit deletions must roll back with it.
	if _, err := h.st.db.Exec("CREATE TRIGGER reject_tip_delete BEFORE DELETE ON complete_tips BEGIN SELECT RAISE(ABORT, 'tip deletion barrier'); END"); err != nil {
		t.Fatal(err)
	}
	if err := m.Warm(context.Background(), r, root); err == nil || !strings.Contains(err.Error(), "tip deletion barrier") {
		t.Fatalf("trim did not reach tip deletion barrier: %v", err)
	}
	if n := trimRows(t, m, root); n != 10 {
		t.Fatalf("commit deletion escaped transaction: %d", n)
	}
	if n := tipCount(t, m, dir); n != 1 {
		t.Fatalf("tip deletion escaped transaction: %d", n)
	}
	if _, err := h.st.db.Exec("DROP TRIGGER reject_tip_delete"); err != nil {
		t.Fatal(err)
	}
	// Audit each deletion. Oldest-first full batches leave one residual stale row.
	if _, err := h.st.db.Exec("CREATE TABLE trim_audit(oid TEXT); CREATE TRIGGER audit_trim AFTER DELETE ON commits BEGIN INSERT INTO trim_audit VALUES(old.oid); END"); err != nil {
		t.Fatal(err)
	}
	trimWarm(t, m, r, root)
	if n := trimRows(t, m, root); n != 4 {
		t.Fatalf("three batches plus residual: rows=%d", n)
	}
	if n := tipCount(t, m, dir); n != 0 {
		t.Fatalf("tips after trim=%d", n)
	}
	rows, err := h.st.db.Query("SELECT oid FROM trim_audit ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var deleted []string
	for rows.Next() {
		var oid string
		if err := rows.Scan(&oid); err != nil {
			t.Fatal(err)
		}
		deleted = append(deleted, oid)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	full := hashes(expectedCommits(t, root))
	if len(deleted) != 6 {
		t.Fatalf("deleted %d rows, want three full batches", len(deleted))
	}
	for i, oid := range deleted {
		if oid != full[len(full)-1-i] {
			t.Fatalf("delete %d=%s, want oldest-first %s", i, oid, full[len(full)-1-i])
		}
	}
}

// TestV3CacheLeavesV2FileUntouchedAndRoundTripsParentCounts pins the v3
// filename isolation (SchemaVersion stays 1, a pre-existing v2 file is
// byte-untouched) and the parent_count column round trip through the cache
// for root, regular, merge, and octopus commits.
func TestV3CacheLeavesV2FileUntouchedAndRoundTripsParentCounts(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if DBName != "rationale-cache-v3.db" || SchemaVersion != 1 {
		t.Fatalf("DBName=%q SchemaVersion=%d, want rationale-cache-v3.db at 1", DBName, SchemaVersion)
	}
	root := buildParityRepo(t)
	want := expectedCommits(t, root)
	m := newTestManager(t, "", Options{})
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(dir, "rationale-cache-v2.db")
	legacyBytes := []byte("legacy v2 cache bytes\n")
	if err := os.WriteFile(legacyPath, legacyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	trimWarm(t, m, &countingRunner{}, root)
	mustServe(t, m.Source(nil), root, wsrationale.CommitQuery{}, want) // cold: sync writes v3
	mustServe(t, m.Source(nil), root, wsrationale.CommitQuery{}, want) // warm: load reads v3
	set, ok, err := m.Source(nil).Commits(ctx, root, wsrationale.CommitQuery{})
	if err != nil || !ok {
		t.Fatalf("Commits: ok=%v err=%v", ok, err)
	}
	counts := map[string]int{}
	for _, c := range set.Commits {
		counts[c.Subject] = c.ParentCount
	}
	for subject, wantCount := range map[string]int{"init alpha": 0, "side: cache layer": 1, "Merge side": 2, "Octopus": 3} {
		if counts[subject] != wantCount {
			t.Fatalf("subject %q parent count = %d, want %d (all: %v)", subject, counts[subject], wantCount, counts)
		}
	}
	gotBytes, err := os.ReadFile(legacyPath)
	if err != nil || !bytes.Equal(gotBytes, legacyBytes) {
		t.Fatalf("legacy v2 cache changed: err=%v got=%q", err, gotBytes)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName)); err != nil {
		t.Fatalf("v3 cache missing: %v", err)
	}
}
