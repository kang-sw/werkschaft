package wsrationalecache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func limitStore(t *testing.T, m *Manager, root string) (*store, string) {
	t.Helper()
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	h, err := m.acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.release(h) })
	return h.st, dir
}

func limitEmpty(t *testing.T, st *store, cap int64) {
	t.Helper()
	for _, table := range []string{"commits", "paths", "complete_tips"} {
		var n int
		if err := st.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s rows=%d err=%v", table, n, err)
		}
	}
	live, _, err := st.pageBytes(context.Background())
	if err != nil || live > cap {
		t.Fatalf("empty live=%d cap=%d err=%v", live, cap, err)
	}
}

// An oversized commit body must never travel through argv.
func commitOversizedBody(t *testing.T, ctx context.Context, root string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, "git", "commit", "-q", "--allow-empty", "--cleanup=verbatim", "-F", "-")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader("large commit\n\n" + strings.Repeat("x", 256<<10))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit oversized body: %v\n%s", err, out)
	}
}

// Run the competing write after the foreground reader reaches its Git
// barrier. The reader must then give control back to the Git fallback.
func requireRefusalAcrossGate(t *testing.T, ctx context.Context, src wsrationale.CommitSource, root string, q wsrationale.CommitQuery, g *gate, write func()) {
	t.Helper()
	var set wsrationale.CommitSet
	var ok bool
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		set, ok, err = src.Commits(ctx, root, q)
	}()
	defer g.release()
	wstestutil.WaitSignal(t, "foreground Git barrier", g.entered)
	write()
	g.release()
	wstestutil.WaitSignal(t, "foreground query returned", done)
	if err != nil || ok || len(set.Commits) != 0 || set.TruncatedAt != 0 {
		t.Fatalf("foreground rows=%d truncatedAt=%d ok=%v err=%v", len(set.Commits), set.TruncatedAt, ok, err)
	}
}

func TestTerminalResetDuringInlineFetch(t *testing.T) {
	for _, chunk := range []int{1, 3} {
		t.Run(fmt.Sprintf("chunk_%d", chunk), func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			root := makeRepo(t, 1)
			commitOversizedBody(t, ctx, root)
			// Two missing OIDs exercise either a streamed flush or only
			// the final partial flush after git log returns.
			m := newTestManager(t, "", Options{ChunkSize: chunk, MaxDBBytes: 128 << 10})
			st, dir := limitStore(t, m, root)
			g := newGate()
			r := &hookRunner{before: blockFirst(g)}
			requireRefusalAcrossGate(t, ctx, m.Source(r), root, wsrationale.CommitQuery{}, g, func() {
				if err := m.Warm(ctx, &countingRunner{}, root); !errors.Is(err, ErrRepoTooLarge) {
					t.Fatalf("Warm during foreground git log: %v", err)
				}
				if !m.wasReset(dir) || !m.oversized(dir) {
					t.Fatal("Warm returned before publishing terminal cleanup")
				}
				limitEmpty(t, st, m.opts.MaxDBBytes)
			})
			if oids := fedOIDs(r.logStdins()); len(oids) != 2 {
				t.Fatalf("foreground git log received %v, want both OIDs", oids)
			}
			limitEmpty(t, st, m.opts.MaxDBBytes)
		})
	}
}

type revListGateRunner struct {
	countingRunner
	g *gate
}

func (r *revListGateRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	if len(args) > 0 && args[0] == "rev-list" {
		if err := r.g.wait(ctx); err != nil {
			return err
		}
	}
	return r.countingRunner.StreamGit(ctx, root, consume, args...)
}

func TestLoadSnapshotLimitAcrossWorktrees(t *testing.T) {
	for _, filter := range []bool{false, true} {
		t.Run(fmt.Sprintf("filter_%v", filter), func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			a := makeRepo(t, 3)
			b := filepath.Join(t.TempDir(), "other")
			runGit(t, a, nil, "worktree", "add", "--detach", b, "HEAD~1")
			commitOversizedBody(t, ctx, b)
			m := newTestManager(t, "", Options{MaxDBBytes: 128 << 10})
			writer := newTestManager(t, m.opts.State.CacheHome, Options{})
			st, dir := limitStore(t, m, a)
			if cloneDir(t, m.opts.State.CacheHome, b) != dir {
				t.Fatal("worktrees must share one cache")
			}
			want := expectedCommits(t, a)
			q := wsrationale.CommitQuery{}
			if filter {
				q = wsrationale.CommitQuery{Since: want[1].Date, SinceUnix: want[1].CommitterUnix}
				want = filterSince(want, q.SinceUnix)
			}
			mustServe(t, m.Source(nil), a, q, want)
			// A has passed syncHead's page check and needs no insert. B
			// commits an unrelated body before A opens its load snapshot.
			g := newGate()
			r := &revListGateRunner{g: g}
			requireRefusalAcrossGate(t, ctx, m.Source(r), a, q, g, func() {
				if err := writer.Warm(ctx, nil, b); err != nil {
					t.Fatal(err)
				}
				if live, _, err := st.pageBytes(ctx); err != nil || live <= m.opts.MaxDBBytes {
					t.Fatalf("expected over-limit shared snapshot, live=%d err=%v", live, err)
				}
			})
			if len(r.logStdins()) != 0 || m.oversized(dir) || m.wasReset(dir) {
				t.Fatal("reader refetched commits or performed maintenance")
			}
			if complete, err := st.tipComplete(ctx, want[0].Hash, noShallow); err != nil || !complete {
				t.Fatalf("page pressure invalidated A's complete tip: complete=%v err=%v", complete, err)
			}
		})
	}
}

func TestSizeValveOversizedResetRefillMemo(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := initRepo(t)
	for i := 0; i < 4; i++ {
		commitOn(t, root, fmt.Sprintf("2026-09-%02d", i+1), nil, strings.Repeat("large body ", 16384))
	}
	m := newTestManager(t, "", Options{MaxHistoryCommits: 3, MaxDBBytes: 128 << 10, ChunkSize: 1})
	st, dir := limitStore(t, m, root)
	live, _, err := st.pageBytes(ctx)
	if err != nil || live >= m.opts.MaxDBBytes {
		t.Fatalf("empty fixture bytes=%d err=%v", live, err)
	}
	r := &countingRunner{}
	if err := m.Warm(ctx, r, root); !errors.Is(err, ErrRepoTooLarge) {
		t.Fatalf("Warm: %v", err)
	}
	if !m.wasReset(dir) || !m.oversized(dir) {
		t.Fatal("missing reset or terminal memo")
	}
	if n := len(r.logStdins()); n != 2 {
		t.Fatalf("fetches=%d, want initial chunk and one refill", n)
	}
	limitEmpty(t, st, m.opts.MaxDBBytes)
	commitOn(t, root, "2026-09-05", nil, "new HEAD")
	r.reset()
	if _, ok, err := m.Source(r).Commits(ctx, root, wsrationale.CommitQuery{}); err != nil || ok {
		t.Fatalf("memo query ok=%v err=%v", ok, err)
	}
	if err := m.Warm(ctx, r, root); !errors.Is(err, ErrRepoTooLarge) {
		t.Fatalf("memo Warm: %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("memo ran git: %v", r.calls)
	}
}

func TestSizeValveResetReclaimsAndServes(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 4)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 3, TrimBatch: 1, ChunkSize: 1})
	r := &countingRunner{}
	if err := m.Warm(ctx, r, root); err != nil {
		t.Fatal(err)
	}
	st, dir := limitStore(t, m, root)
	// Bloat protected rows: stale trimming cannot relieve this pressure.
	if _, err := st.db.ExecContext(ctx, "UPDATE commits SET body = ?", strings.Repeat("x", 256<<10)); err != nil {
		t.Fatal(err)
	}
	m.opts.MaxDBBytes = 128 << 10
	if _, ok, err := m.Source(r).Commits(ctx, root, wsrationale.CommitQuery{}); err != nil || ok {
		t.Fatalf("pressure query ok=%v err=%v", ok, err)
	}
	if m.wasReset(dir) || m.oversized(dir) || trimRows(t, m, root) != 3 {
		t.Fatal("foreground performed maintenance")
	}
	r.reset()
	if err := m.Warm(ctx, r, root); err != nil {
		t.Fatal(err)
	}
	if !m.wasReset(dir) || m.oversized(dir) {
		t.Fatal("expected successful reset without memo")
	}
	if len(r.logStdins()) != 3 {
		t.Fatalf("expected three refill chunks: %v", r.logStdins())
	}
	assertServedWindow(t, m.Source(r), root, wsrationale.CommitQuery{}, expectedCommits(t, root)[:3], 3)
}

func TestSizeValveSchedulesBackground(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 4)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 3, MaxDBBytes: 128 << 10, ChunkSize: 1})
	r := &countingRunner{}
	if err := m.Warm(ctx, r, root); err != nil {
		t.Fatal(err)
	}
	st, dir := limitStore(t, m, root)
	if _, err := st.db.ExecContext(ctx, "UPDATE commits SET body = ?", strings.Repeat("x", 256<<10)); err != nil {
		t.Fatal(err)
	}
	m.EnableLazyBackfill()
	if _, ok, err := m.Source(r).Commits(ctx, root, wsrationale.CommitQuery{}); err != nil || ok {
		t.Fatalf("query ok=%v err=%v", ok, err)
	}
	wstestutil.Wait(t, "background reset completed", func() (bool, string) { return m.wasReset(dir) && !m.backfillRunning(), "waiting for size recovery" })
	assertServedWindow(t, m.Source(r), root, wsrationale.CommitQuery{}, expectedCommits(t, root)[:3], 3)
}

func TestSizeValveSecondTripAcrossWorktrees(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	a := makeRepo(t, 4)
	// Each individual window fits; the disjoint protected union does not.
	for i := 0; i < 3; i++ {
		commitOn(t, a, fmt.Sprintf("2026-10-%02d", i+1), nil, strings.Repeat("a", 48<<10))
	}
	b := filepath.Join(t.TempDir(), "other")
	runGit(t, a, nil, "worktree", "add", "--detach", b, "HEAD~3")
	for i := 0; i < 3; i++ {
		commitOn(t, b, fmt.Sprintf("2026-11-%02d", i+1), nil, strings.Repeat("b", 48<<10))
	}
	m := newTestManager(t, "", Options{MaxHistoryCommits: 3, TrimBatch: 1, ChunkSize: 1, MaxDBBytes: 256 << 10})
	r := &countingRunner{}
	if err := m.Warm(ctx, r, a); err != nil {
		t.Fatal(err)
	}
	st, dir := limitStore(t, m, a)
	// Force the first reset, then refill A successfully.
	if _, err := st.db.ExecContext(ctx, "UPDATE commits SET body = ?", strings.Repeat("x", 300<<10)); err != nil {
		t.Fatal(err)
	}
	if err := m.Warm(ctx, r, a); err != nil {
		t.Fatal(err)
	}
	if !m.wasReset(dir) || m.oversized(dir) {
		t.Fatal("first reset must recover")
	}
	r.reset()
	if err := m.Warm(ctx, r, b); !errors.Is(err, ErrRepoTooLarge) {
		t.Fatalf("second trip: %v", err)
	}
	if n := len(r.logStdins()); n >= 3 {
		t.Fatalf("second trip repeated refill: %d fetches", n)
	}
	if !m.oversized(dir) {
		t.Fatal("missing clone memo")
	}
	limitEmpty(t, st, m.opts.MaxDBBytes)
}

func TestLoadLimitsBoundaryScan(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 12)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 20})
	if err := m.Warm(ctx, nil, root); err != nil {
		t.Fatal(err)
	}
	st, _ := limitStore(t, m, root)
	// Pick a middle window so newer and older rows share its snapshot.
	window := expectedCommits(t, root)[4:7]
	order := hashes(window)
	state := headState{store: st, fp: noShallow, order: order, pos: orderIndex(order), truncatedAt: len(order), maxDBBytes: 128 << 10}
	// Fractional timestamps preserve relative age but fail an int64 Scan.
	// Reading and discarding unrelated payloads would fail this test.
	if _, err := st.db.ExecContext(ctx, "UPDATE commits SET committer_ts = committer_ts + 0.5 WHERE oid NOT IN (?, ?, ?)", order[0], order[1], order[2]); err != nil {
		t.Fatal(err)
	}
	since := window[1].CommitterUnix
	for _, filter := range []bool{false, true} {
		want := window
		if filter {
			want = filterSince(window, since)
		}
		out, ok, err := st.load(ctx, state, filter, since)
		if err != nil || !ok || !reflect.DeepEqual(out, want) {
			t.Fatalf("filter=%v got=%v want=%v ok=%v err=%v", filter, hashes(out), hashes(want), ok, err)
		}
	}
	// A missing OID invalidates coverage even when the date excludes it.
	if _, err := st.db.ExecContext(ctx, "DELETE FROM commits WHERE oid = ?", order[2]); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []bool{false, true} {
		if out, ok, err := st.load(ctx, state, filter, since); err != nil || ok || out != nil {
			t.Fatalf("gap filter=%v rows=%d ok=%v err=%v", filter, len(out), ok, err)
		}
	}
}

func TestLoadLimitsPayloadBytes(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 4)
	m := newTestManager(t, "", Options{})
	if err := m.Warm(ctx, nil, root); err != nil {
		t.Fatal(err)
	}
	st, dir := limitStore(t, m, root)
	order := hashes(expectedCommits(t, root))
	state := headState{store: st, fp: noShallow, order: order, pos: orderIndex(order)}
	// Repeated references fit compactly on disk but cost eight bytes each
	// when decoded. Use the fixture's actual path ID.
	const references = 16 << 10
	var ids []byte
	if err := st.db.QueryRowContext(ctx, "SELECT path_ids FROM commits WHERE oid = ?", order[0]).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, "UPDATE commits SET path_ids = ?", bytes.Repeat(ids, references)); err != nil {
		t.Fatal(err)
	}
	live, _, err := st.pageBytes(ctx)
	if err != nil || len(ids) == 0 || live <= 1 || live >= int64(len(order))*references*8 {
		t.Fatalf("expected live pages below decoded path bytes, live=%d err=%v", live, err)
	}
	for _, limit := range []struct {
		maxBytes int64
		want     error
	}{
		{live, errLoadBound},
		{live - 1, errPageBound},
	} {
		state.maxDBBytes = limit.maxBytes
		for _, truncatedAt := range []int{0, len(order)} {
			state.truncatedAt = truncatedAt
			for _, filter := range []bool{false, true} {
				out, ok, err := st.load(ctx, state, filter, 0)
				if !errors.Is(err, limit.want) || ok || out != nil {
					t.Fatalf("truncatedAt=%d filter=%v rows=%d ok=%v err=%v want=%v", state.truncatedAt, filter, len(out), ok, err, limit.want)
				}
			}
		}
	}
	if m.oversized(dir) || m.wasReset(dir) {
		t.Fatal("load recorded maintenance memo")
	}
}

func TestSizeValveMemoFIFO(t *testing.T) {
	m := newTestManager(t, "", Options{})
	for i := 0; i <= maxNegativeEntries; i++ {
		dir := fmt.Sprint(i)
		m.markOversized(dir)
		m.markReset(dir)
		m.setProtectedCount(dir, "root", i+1)
		if i == maxNegativeEntries-1 {
			m.markOversized("0")
			m.markReset("0")
			m.setProtectedCount("0", "root", 99)
		}
	}
	if m.oversized("0") || m.wasReset("0") || m.protectedCount("0", "root") != 0 {
		t.Fatal("updating oldest entry changed FIFO eviction")
	}
	if !m.oversized("1") || !m.wasReset("1") || m.protectedCount("1", "root") != 2 {
		t.Fatal("evicted retained entry")
	}
}
