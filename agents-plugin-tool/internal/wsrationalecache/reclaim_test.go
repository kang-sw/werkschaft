package wsrationalecache

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestReclaimMissingBoundaryUsesOtherWorktree(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	const window = 3
	a := makeRepo(t, 10)
	b := filepath.Join(t.TempDir(), "cold")
	runGit(t, a, nil, "worktree", "add", "--detach", b, "HEAD")
	for _, date := range []string{"2026-10-01", "2026-10-02", "2026-10-03"} {
		commitOn(t, b, date, nil, "cold worktree")
	}
	m := newTestManager(t, "", Options{MaxHistoryCommits: 20, TrimBatch: 1})
	r := &countingRunner{}
	if err := m.Warm(ctx, r, a); err != nil {
		t.Fatal(err)
	}
	dir := cloneDir(t, m.opts.State.CacheHome, a)
	h, err := m.acquire(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	// Model an old full-history cache with large stale bodies behind A's
	// retained window. B's entire window (including its boundary) is cold.
	aCommits := expectedCommits(t, a)
	for _, c := range aCommits[window:] {
		if _, err := h.st.db.ExecContext(ctx, "UPDATE commits SET body = ? WHERE oid = ?", strings.Repeat("stale", 1<<16), c.Hash); err != nil {
			t.Fatal(err)
		}
	}
	m.opts.MaxHistoryCommits = window
	m.opts.MaxDBBytes = 128 << 10
	before, _, err := h.st.pageBytes(ctx)
	if err != nil || before <= m.opts.MaxDBBytes {
		t.Fatalf("fixture live bytes=%d cap=%d err=%v", before, m.opts.MaxDBBytes, err)
	}
	bCommits := expectedCommits(t, b)
	var count int
	if err := h.st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM commits WHERE oid = ?", bCommits[window-1].Hash).Scan(&count); err != nil || count != 0 {
		t.Fatalf("B boundary count=%d err=%v", count, err)
	}
	// A reset would delete A's protected rows too. Reject even an attempted
	// deletion so a reset followed by a refill cannot conceal the regression.
	if _, err := h.st.db.ExecContext(ctx, "CREATE TRIGGER protect_a BEFORE DELETE ON commits WHEN old.oid = '"+aCommits[0].Hash+"' BEGIN SELECT RAISE(ABORT, 'protected A deleted'); END"); err != nil {
		t.Fatal(err)
	}
	if err := m.Warm(ctx, r, b); err != nil {
		t.Fatal(err)
	}
	if m.wasReset(dir) || m.oversized(dir) {
		t.Fatal("reclaim entered reset/oversized ladder")
	}
	after, _, err := h.st.pageBytes(ctx)
	if err != nil || after > m.opts.MaxDBBytes || after >= before {
		t.Fatalf("reclaim bytes before=%d after=%d cap=%d err=%v", before, after, m.opts.MaxDBBytes, err)
	}
	if n := trimRows(t, m, a); n != 2*window {
		t.Fatalf("rows=%d, want both protected windows (%d)", n, 2*window)
	}
	r.reset()
	for _, wt := range []struct {
		root    string
		commits []wsrationale.Commit
	}{{a, aCommits}, {b, bCommits}} {
		assertServedWindow(t, m.Source(r), wt.root, wsrationale.CommitQuery{}, wt.commits[:window], window)
	}
	if len(r.logStdins()) != 0 {
		t.Fatal("protected windows required refetch after reclaim")
	}
}
