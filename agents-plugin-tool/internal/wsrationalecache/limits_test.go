package wsrationalecache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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

func commitOversizedBody(t *testing.T, root string) {
	t.Helper()
	commitOn(t, root, "2026-09-04", nil, "large commit\n\n"+strings.Repeat("x", 256<<10))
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
	defer func() {
		g.release()
		wstestutil.WaitSignal(t, "join foreground query", done)
	}()
	wstestutil.WaitSignal(t, "foreground Git barrier", g.entered)
	write()
	g.release()
	wstestutil.WaitSignal(t, "foreground query returned", done)
	if err != nil || ok || set.Commits != nil || set.TruncatedAt != 0 {
		t.Fatalf("foreground rows=%d truncatedAt=%d ok=%v err=%v", len(set.Commits), set.TruncatedAt, ok, err)
	}
}

func TestTerminalResetDuringInlineFetch(t *testing.T) {
	for _, chunk := range []int{1, 3} {
		t.Run(fmt.Sprintf("chunk_%d", chunk), func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			root := makeRepo(t, 1)
			commitOversizedBody(t, root)
			// Two missing OIDs exercise either a streamed flush or only
			// the final partial flush after git log returns.
			m := newTestManager(t, "", Options{ChunkSize: chunk, MaxDBBytes: 128 << 10})
			dir := cloneDir(t, m.opts.State.CacheHome, root)
			h, err := m.acquire(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { m.release(h) })

			// Pin the open handle before installing Now so neither caller
			// consults the negative-cache clock under m.mu. Pause only the
			// second reset, at its first lease renewal inside the gate.
			reset := newGate()
			clock := newFakeClock()
			m.opts.Now = func() time.Time {
				m.mu.Lock()
				resetting := h.resetDrain != nil
				m.mu.Unlock()
				if resetting && m.wasReset(dir) {
					_ = reset.wait(ctx)
				}
				return clock.Now()
			}
			inline := func(whileFetching func()) {
				t.Helper()
				g := newGate()
				r := &hookRunner{before: blockFirst(g)}
				requireRefusalAcrossGate(t, ctx, m.Source(r), root, wsrationale.CommitQuery{}, g, whileFetching)
				if oids := fedOIDs(r.logStdins()); len(oids) != 2 {
					t.Fatalf("foreground git log received %v, want both OIDs", oids)
				}
			}

			// Both queries have already observed a cold cache. Release the
			// inner one during reset and the outer one after publication.
			inline(func() {
				var warmErr error
				done := make(chan struct{})
				inline(func() {
					go func() {
						defer close(done)
						warmErr = m.Warm(ctx, nil, root)
					}()
					t.Cleanup(func() {
						reset.release()
						wstestutil.WaitSignal(t, "join Warm", done)
					})
					wstestutil.WaitSignal(t, "terminal reset before renewal", reset.entered)
					// Duplicate writes would otherwise be ignored and the
					// page limit alone could produce the same refusal.
					if _, err := h.st.db.ExecContext(ctx, `CREATE TRIGGER reject_insert BEFORE INSERT ON commits
						BEGIN SELECT RAISE(ABORT, 'insert during terminal reset'); END`); err != nil {
						t.Fatal(err)
					}
				})
				if ctx.Err() != nil || m.oversized(dir) {
					t.Fatalf("foreground missed reset gate: ctx=%v oversized=%v", ctx.Err(), m.oversized(dir))
				}
				reset.release()
				wstestutil.WaitSignal(t, "terminal reset published", done)
				if !errors.Is(warmErr, ErrRepoTooLarge) || !m.wasReset(dir) || !m.oversized(dir) {
					t.Fatalf("Warm=%v reset=%v oversized=%v", warmErr, m.wasReset(dir), m.oversized(dir))
				}
				limitEmpty(t, h.st, m.opts.MaxDBBytes)
			})
			limitEmpty(t, h.st, m.opts.MaxDBBytes)
		})
	}
}

func TestTerminalResetCallerCancellation(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 1)
	m := newTestManager(t, "", Options{ChunkSize: 3})
	h, err := m.acquire(ctx, cloneDir(t, m.opts.State.CacheHome, root))
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	reset := newGate()
	done := make(chan struct{})
	var resetErr error
	go func() {
		defer close(done)
		resetErr = m.withResetGate(ctx, h, func() error { return reset.wait(ctx) })
	}()
	defer func() {
		reset.release()
		wstestutil.WaitSignal(t, "join held reset", done)
		if resetErr != nil {
			t.Errorf("reset: %v", resetErr)
		}
	}()
	wstestutil.WaitSignal(t, "reset closed admission", reset.entered)

	// Cancel after Git succeeds but before the final partial flush.
	// The busy gate must not turn caller cancellation into a cache miss.
	caller, stop := context.WithCancel(ctx)
	defer stop()
	r := &hookRunner{after: func(int) { stop() }}
	set, ok, err := m.Source(r).Commits(caller, root, wsrationale.CommitQuery{})
	if !errors.Is(err, context.Canceled) || ok || set.Commits != nil || set.TruncatedAt != 0 || ctx.Err() != nil {
		t.Fatalf("canceled flush: rows=%d truncatedAt=%d ok=%v err=%v ctx=%v", len(set.Commits), set.TruncatedAt, ok, err, ctx.Err())
	}
}

func TestTerminalResetDrainsAdmittedInsert(t *testing.T) {
	for _, cancelReset := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel_%v", cancelReset), func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			m := newTestManager(t, "", Options{})
			h := &handle{dir: "clone"}
			done := make(chan struct{})
			var resetErr error
			var ran bool
			err := m.withInsertGate(ctx, h, func() error {
				go func() {
					defer close(done)
					resetErr = m.withResetGate(ctx, h, func() error {
						m.mu.Lock()
						defer m.mu.Unlock()
						if h.activeInserts != 0 {
							return errors.New("reset overtook an admitted insert")
						}
						ran = true
						return nil
					})
				}()
				t.Cleanup(func() { wstestutil.WaitSignal(t, "join reset", done) })
				wstestutil.Wait(t, "reset waiting for admitted batch", func() (bool, string) {
					m.mu.Lock()
					defer m.mu.Unlock()
					return h.resetDrain != nil, "reset has not closed admission"
				})
				err := m.withInsertGate(ctx, h, func() error { return errors.New("late insert admitted") })
				if !errors.Is(err, errResetBusy) {
					t.Fatalf("insert while draining: %v", err)
				}
				if cancelReset {
					cancel()
					wstestutil.WaitSignal(t, "reset canceled before insert returns", done)
				}
				return nil
			})
			wstestutil.WaitSignal(t, "reset finished", done)
			var want error
			if cancelReset {
				want = context.Canceled
			}
			if err != nil || !errors.Is(resetErr, want) || ran == cancelReset || h.resetDrain != nil {
				t.Fatalf("insert=%v reset=%v ran=%v drain=%v", err, resetErr, ran, h.resetDrain)
			}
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
			commitOversizedBody(t, b)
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

// Use real Git paths shared by many commits. Each path costs one dictionary
// entry on disk but a decoded reference for every commit that touched it.
// Fast-import avoids thousands of filesystem writes on Windows.
func payloadRepo(t *testing.T, ctx context.Context) (root string, m *Manager, st *store, dir string, want []wsrationale.Commit) {
	t.Helper()
	const commits, paths = 48, 768
	root = initRepo(t)
	var stream strings.Builder
	base := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC).Unix()
	for i := 0; i < commits; i++ {
		ts := base + int64(i)
		if i == commits-1 {
			ts += 9 * 86400 // a later date can select HEAD alone
		}
		fmt.Fprintf(&stream, "blob\nmark :%d\ndata 2\n%02d\n", i+1, i)
		msg := fmt.Sprintf("shared paths %d\n\n## AI Context\n- cache decision %d\n", i, i)
		fmt.Fprintf(&stream, "commit refs/heads/main\ncommitter T <t@example.com> %d +0000\ndata %d\n%s", ts, len(msg), msg)
		for j := 0; j < paths; j++ {
			fmt.Fprintf(&stream, "M 644 :%d f%d\n", i+1, j)
		}
	}
	runGitInput(t, root, nil, strings.NewReader(stream.String()), "fast-import", "--quiet")
	want = expectedCommits(t, root)
	if len(want) != commits {
		t.Fatalf("imported %d commits, want %d", len(want), commits)
	}
	m = newTestManager(t, "", Options{TrimBatch: 2})
	mustServe(t, m.Source(nil), root, wsrationale.CommitQuery{}, want)
	st, dir = limitStore(t, m, root)
	live, _, err := st.pageBytes(ctx)
	// A repaired row can occupy a fresh SQLite page even when the number
	// of commits stays fixed. Keep that growth below the page threshold.
	m.opts.MaxDBBytes = live + 32<<10
	if err != nil || live <= 1 || m.opts.MaxDBBytes >= (commits-2)*paths*8 {
		t.Fatalf("expected live pages below decoded path bytes, live=%d err=%v", live, err)
	}
	return root, m, st, dir, want
}

func TestLoadLimitsPayloadBytes(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	_, m, st, dir, want := payloadRepo(t, ctx)
	order := hashes(want)
	state := headState{store: st, head: order[0], fp: noShallow, order: order, pos: orderIndex(order)}
	live, _, err := st.pageBytes(ctx)
	if err != nil {
		t.Fatal(err)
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
			state.complete = truncatedAt == 0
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

func requireChecked(t *testing.T, m *Manager, key refusalKey, want bool) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.checkedRefusals.get(key); ok != want {
		t.Fatalf("checked refusal %+v=%v, want %v", key, ok, want)
	}
}

// Admission takes the slot synchronously. After it drains, every started
// lazy check would have resolved HEAD again, even if it finished very fast.
func requireRefusalWithoutJob(t *testing.T, ctx context.Context, m *Manager, root string, q wsrationale.CommitQuery) {
	t.Helper()
	r := &countingRunner{}
	got, ok, err := m.Source(r).Commits(ctx, root, q)
	if err != nil || ok || got.Commits != nil || got.TruncatedAt != 0 {
		t.Fatalf("Commits(%+v): rows=%d truncatedAt=%d ok=%v err=%v", q, len(got.Commits), got.TruncatedAt, ok, err)
	}
	waitLazyIdle(t, m)
	if len(r.calls) != 2 || r.calls[0][0] != "rev-parse" || r.calls[1][0] != "rev-list" {
		t.Fatalf("expected only a foreground cache read, got %v", r.calls)
	}
}

func TestLoadLimitsLazyRefusal(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root, m, st, dir, want := payloadRepo(t, ctx)
	head := want[0].Hash
	requireTip := func() {
		t.Helper()
		if complete, err := st.tipComplete(ctx, head, noShallow); err != nil || !complete {
			t.Fatalf("lost complete tip for %s: complete=%v err=%v", head, complete, err)
		}
		if m.wasReset(dir) || m.oversized(dir) {
			t.Fatal("decoded refusal triggered clone-wide size valve")
		}
	}
	requireTip()
	q := wsrationale.CommitQuery{}
	full := m.refusalKey(dir, head, q.Since)
	requireRefusalWithoutJob(t, ctx, m, root, q)
	requireChecked(t, m, full, false)
	m.EnableLazyBackfill()
	func() {
		if !m.claim() {
			t.Fatal("expected idle slot")
		}
		defer m.unclaim()
		if set, ok, err := m.Source(nil).Commits(ctx, root, q); err != nil || ok || set.Commits != nil || set.TruncatedAt != 0 {
			t.Fatalf("busy refusal rows=%d truncatedAt=%d ok=%v err=%v", len(set.Commits), set.TruncatedAt, ok, err)
		}
		requireChecked(t, m, full, false)
	}()

	// The first nonempty date has its own check even if the full window
	// was checked already. Neither refusal may invalidate the complete tip.
	check := func(q wsrationale.CommitQuery) {
		t.Helper()
		key := m.refusalKey(dir, head, q.Since)
		r := requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(*lazyGateRunner) {
			requireChecked(t, m, key, false)
			requireTip()
		})
		requireChecked(t, m, key, true)
		requireTip()
		if len(r.logStdins()) != 0 {
			t.Fatal("complete tip caused a refetch")
		}
	}
	check(q)
	requireRefusalWithoutJob(t, ctx, m, root, q)

	// Check the actual bounded Git invocation as well as the entire result.
	opts := wsrationale.Options{Query: "cache decision"}
	uncached := runQuery(t, root, opts)
	src, fallback := &countingRunner{}, &countingRunner{}
	opts.CommitSource = m.Source(src)
	got, err := wsrationale.Query(ctx, fallback, root, opts)
	waitLazyIdle(t, m)
	if err != nil || len(got.Threads) == 0 || got.ScannedCommits != len(want) || !reflect.DeepEqual(got, uncached) {
		t.Fatalf("fallback differs from Git: threads=%d scanned=%d err=%v", len(got.Threads), got.ScannedCommits, err)
	}
	if len(src.calls) != 2 || len(fallback.calls) != 1 || fallback.calls[0][0] != "log" {
		t.Fatalf("expected one cache read then bounded Git fallback, source=%v fallback=%v", src.calls, fallback.calls)
	}
	args := fallback.calls[0]
	if i := slices.Index(args, "-n"); i < 0 || i+1 >= len(args) || args[i+1] != "20001" {
		t.Fatalf("expected Git scan cap plus one, got %v", args)
	}

	oldest := want[len(want)-1].CommitterUnix
	check(wsrationale.CommitQuery{Since: "2026-09-07", SinceUnix: oldest - 86400})
	q = wsrationale.CommitQuery{Since: "2026-09-08", SinceUnix: oldest}
	check(q)
	q.SinceUnix++
	requireRefusalWithoutJob(t, ctx, m, root, q)
	requireTip()

	// A sibling trim drops all tips, including this checked, filtered
	// target. Its rows survive, so one lazy check can restore just the tip.
	filtered := m.refusalKey(dir, head, q.Since)
	requireChecked(t, m, filtered, true)
	if err := st.dropTip(ctx, head); err != nil {
		t.Fatal(err)
	}
	repair := requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(*lazyGateRunner) {
		if complete, err := st.tipComplete(ctx, head, noShallow); err != nil || complete {
			t.Fatalf("before tip repair: complete=%v err=%v", complete, err)
		}
	})
	if len(repair.logStdins()) != 0 {
		t.Fatal("tip repair refetched retained rows")
	}
	requireTip()
	requireChecked(t, m, filtered, true)
	requireRefusalWithoutJob(t, ctx, m, root, q)

	// Later the same day this scope fits. The memo must only suppress
	// scheduling, never the cache read or its current timestamp predicate.
	q.SinceUnix = want[1].CommitterUnix + 1
	mustServe(t, m.Source(nil), root, q, want[:1])
	mustServe(t, m.Source(nil), root, wsrationale.CommitQuery{Since: "2026-09-09", SinceUnix: q.SinceUnix + 86400}, want[:1])
	requireTip()

	// Add page pressure between syncHead and load under the checked key.
	// The snapshot refusal must schedule real reclamation anyway.
	q.SinceUnix = oldest
	requireChecked(t, m, m.refusalKey(dir, head, q.Since), true)
	g := newGate()
	r := &revListGateRunner{g: g}
	requireRefusalAcrossGate(t, ctx, m.Source(r), root, q, g, func() {
		if _, err := st.db.ExecContext(ctx, "UPDATE commits SET body = ? WHERE oid = ?", strings.Repeat("x", 256<<10), head); err != nil {
			t.Fatal(err)
		}
		if live, _, err := st.pageBytes(ctx); err != nil || live <= m.opts.MaxDBBytes {
			t.Fatalf("expected page pressure, live=%d err=%v", live, err)
		}
	})
	waitLazyIdle(t, m)
	if !m.wasReset(dir) || m.oversized(dir) || !reflect.DeepEqual(fedOIDs(r.logStdins()), hashes(want)) {
		t.Fatal("page pressure did not bypass suppression and rebuild the window")
	}
}

func TestLoadLimitsRefusalEligibility(t *testing.T) {
	for _, change := range []string{"lease", "error", "cancel", "head", "tip", "repair", "trim", "reset"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			root, m, st, dir, want := payloadRepo(t, ctx)
			head := want[0].Hash
			// Keep two commits outside the cap so even HEAD^ is capped.
			// Only the trim case reaches its stale-row threshold.
			if change != "tip" {
				m.opts.MaxHistoryCommits = len(want) - 2
			}
			if change != "trim" {
				m.opts.TrimBatch = 3
			}
			log := &syncBuffer{}
			m.opts.Log = log
			m.EnableLazyBackfill()
			key := m.refusalKey(dir, head, "")
			r := requireLazyQuery(t, ctx, m, root, wsrationale.CommitQuery{}, wsrationale.CommitSet{}, func(r *lazyGateRunner) {
				requireChecked(t, m, key, false)
				switch change {
				case "lease":
					if ok, err := st.acquireLease(ctx, cloneLeaseName, "other", m.opts.Now(), m.opts.LeaseTTL); err != nil || !ok {
						t.Fatalf("competing lease ok=%v err=%v", ok, err)
					}
				case "error":
					r.err = errors.New("injected lazy git error")
				case "cancel":
					m.bgCancel()
				case "head":
					runGit(t, root, nil, "update-ref", "HEAD", want[1].Hash)
				case "tip":
					if err := st.dropTip(ctx, head); err != nil {
						t.Fatal(err)
					}
				case "repair":
					if _, err := st.db.ExecContext(ctx, "DELETE FROM commits WHERE oid = ?", head); err != nil {
						t.Fatal(err)
					}
				case "reset":
					if _, err := st.db.ExecContext(ctx, "UPDATE commits SET body = ? WHERE oid = ?", strings.Repeat("x", 256<<10), head); err != nil {
						t.Fatal(err)
					}
				}
			})
			requireChecked(t, m, key, false)
			if m.oversized(dir) || m.wasReset(dir) != (change == "reset") {
				t.Fatalf("unexpected size valve state: reset=%v oversized=%v", m.wasReset(dir), m.oversized(dir))
			}
			if change != "lease" && change != "error" && log.String() != "" {
				t.Fatal(log.String())
			}
			switch change {
			case "lease":
				if !strings.Contains(log.String(), ErrLeaseHeld.Error()) {
					t.Fatalf("expected clone lease miss, log=%q", log.String())
				}
				if err := st.releaseLease(ctx, cloneLeaseName, "other"); err != nil {
					t.Fatal(err)
				}
			case "error":
				if !strings.Contains(log.String(), r.err.Error()) {
					t.Fatalf("missing Git error, log=%q", log.String())
				}
			case "head":
				requireChecked(t, m, m.refusalKey(dir, want[1].Hash, ""), false)
				requireRevListMaxCount(t, r.calls, m.opts.MaxHistoryCommits+1)
				if last := r.calls[len(r.calls)-1]; last[0] != "rev-list" || last[len(last)-1] != want[1].Hash {
					t.Fatalf("lazy check missed changed HEAD: %v", r.calls)
				}
			case "tip":
				if complete, err := st.tipComplete(ctx, head, noShallow); err != nil || !complete {
					t.Fatalf("tip creation complete=%v err=%v", complete, err)
				}
			case "repair":
				if got := fedOIDs(r.logStdins()); len(got) != 1 || got[0] != head || trimRows(t, m, root) != len(want) {
					t.Fatalf("missing row not repaired: fetched %v", got)
				}
			case "trim", "reset":
				if n := trimRows(t, m, root); n != m.opts.MaxHistoryCommits {
					t.Fatalf("after %s rows=%d, want %d", change, n, m.opts.MaxHistoryCommits)
				}
			}
		})
	}
}

func TestLoadLimitsCappedRefusal(t *testing.T) {
	for _, block := range []string{"idle", "busy", "lease"} {
		t.Run(block, func(t *testing.T) { testCappedRefusal(t, block) })
	}
}

func testCappedRefusal(t *testing.T, block string) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root, m, st, dir, want := payloadRepo(t, ctx)
	m.opts.MaxHistoryCommits = len(want) - 1
	m.opts.DeltaLimit = 1
	m.EnableLazyBackfill()
	head := want[0].Hash
	q := wsrationale.CommitQuery{}
	key := m.refusalKey(dir, head, "")
	requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(*lazyGateRunner) {
		requireChecked(t, m, key, false)
	})
	requireChecked(t, m, key, true)
	requireRefusalWithoutJob(t, ctx, m, root, q)

	// A larger gap must still trigger backfill for the checked scope.
	if _, err := st.db.ExecContext(ctx, "DELETE FROM commits WHERE oid IN (?, ?)", head, want[1].Hash); err != nil {
		t.Fatal(err)
	}
	r := requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(*lazyGateRunner) {
		if n := trimRows(t, m, root); n != len(want)-2 {
			t.Fatalf("foreground repaired large gap: rows=%d", n)
		}
	})
	if got := fedOIDs(r.logStdins()); !reflect.DeepEqual(got, hashes(want[:2])) || trimRows(t, m, root) != len(want) {
		t.Fatalf("gap bypass fetched %v", got)
	}

	// Inline repair sees two stale rows. Even though decoding refuses
	// again for the checked key, trim must still be scheduled.
	if _, err := st.db.ExecContext(ctx, "DELETE FROM commits WHERE oid = ?", head); err != nil {
		t.Fatal(err)
	}
	if err := st.insert(ctx, noShallow, []wsrationale.Commit{{Hash: strings.Repeat("a", 40)}}); err != nil {
		t.Fatal(err)
	}
	requireChecked(t, m, key, true)
	trim := newStaleKey(dir, root, head, noShallow, want[m.opts.MaxHistoryCommits-1].Hash)
	repaired := func(r *countingRunner) {
		t.Helper()
		got := fedOIDs(r.logStdins())
		n := trimRows(t, m, root)
		if !slices.Equal(got, []string{head}) || n != len(want)+1 || m.staleGeneration(trim) == 0 {
			t.Fatalf("inline repair fetched %v, rows=%d, pending=%d", got, n, m.staleGeneration(trim))
		}
		requireChecked(t, m, key, true)
	}
	switch block {
	case "idle":
		requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(r *lazyGateRunner) {
			repaired(&r.countingRunner)
		})
	case "busy":
		func() {
			if !m.claim() {
				t.Fatal("expected idle slot")
			}
			defer m.unclaim()
			r := &countingRunner{}
			set, ok, err := m.Source(r).Commits(ctx, root, q)
			if err != nil || ok || set.Commits != nil || set.TruncatedAt != 0 {
				t.Fatalf("busy refusal rows=%d truncatedAt=%d ok=%v err=%v", len(set.Commits), set.TruncatedAt, ok, err)
			}
			repaired(r)
		}()
	case "lease":
		log := &syncBuffer{}
		m.opts.Log = log
		if ok, err := st.acquireLease(ctx, cloneLeaseName, "other", m.opts.Now(), m.opts.LeaseTTL); err != nil || !ok {
			t.Fatalf("competing lease ok=%v err=%v", ok, err)
		}
		r := requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(r *lazyGateRunner) {
			repaired(&r.countingRunner)
		})
		if !strings.Contains(log.String(), ErrLeaseHeld.Error()) {
			t.Fatalf("expected clone lease miss, log=%q", log.String())
		}
		repaired(&r.countingRunner)
		if err := st.releaseLease(ctx, cloneLeaseName, "other"); err != nil {
			t.Fatal(err)
		}
	}

	if block != "idle" {
		// With every window OID present this identical query cannot
		// rediscover staleness through an inline insertion.
		generation := m.staleGeneration(trim)
		if generation == 0 {
			t.Fatalf("%s attempt lost pending trim", block)
		}
		retry := requireLazyQuery(t, ctx, m, root, q, wsrationale.CommitSet{}, func(*lazyGateRunner) {
			requireChecked(t, m, key, true)
			if got := m.staleGeneration(trim); got != generation {
				t.Fatalf("idle retry changed pending generation from %d to %d", generation, got)
			}
		})
		if got := retry.logStdins(); len(got) != 0 {
			t.Fatalf("idle retry refetched commits: %v", got)
		}
	}
	if n := trimRows(t, m, root); n != m.opts.MaxHistoryCommits || m.wasReset(dir) || m.oversized(dir) || m.staleGeneration(trim) != 0 {
		t.Fatalf("expected stale trim only, rows=%d pending=%d", n, m.staleGeneration(trim))
	}
	requireRefusalWithoutJob(t, ctx, m, root, q)
}

func TestLoadLimitsPendingTrimGeneration(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root := makeRepo(t, 4)
	sibling := filepath.Join(t.TempDir(), "other")
	runGit(t, root, nil, "worktree", "add", "--detach", sibling, "HEAD~1")
	m := newTestManager(t, "", Options{MaxHistoryCommits: 3, TrimBatch: 2})
	want := expectedCommits(t, root)
	mustServe(t, m.Source(nil), sibling, wsrationale.CommitQuery{}, want[1:])
	dir := cloneDir(t, m.opts.State.CacheHome, root)
	key := newStaleKey(dir, root, want[0].Hash, noShallow, want[2].Hash)

	// Warm has taken its generation snapshot by the time it fetches
	// HEAD. Simulate another positive probe before that fill completes.
	m.markStale(key)
	old := m.staleGeneration(key)
	r := &hookRunner{after: func(int) { m.markStale(key) }}
	if err := m.Warm(ctx, r, root); err != nil {
		t.Fatal(err)
	}
	next := m.staleGeneration(key)
	if old == 0 || next == 0 || old == next {
		t.Fatalf("older fill lost newer probe: old=%d pending=%d", old, next)
	}

	// The sibling can take its complete-tip fast path even with the
	// slot occupied. Then check it at the very same capped HEAD.
	func() {
		if !m.claim() {
			t.Fatal("expected idle slot")
		}
		defer m.unclaim()
		if err := m.Warm(ctx, nil, sibling); err != nil {
			t.Fatalf("sibling complete tip: %v", err)
		}
	}()
	if m.staleGeneration(key) != next {
		t.Fatal("sibling fast path consumed pending trim")
	}
	runGit(t, sibling, nil, "update-ref", "HEAD", key.head)
	if err := m.Warm(ctx, nil, sibling); err != nil {
		t.Fatal(err)
	}
	if m.staleGeneration(key) != next {
		t.Fatal("sibling capped fill consumed pending trim")
	}

	// A served read without inserts still schedules the matching check.
	m.EnableLazyBackfill()
	window := wsrationale.CommitSet{Commits: want[:3], TruncatedAt: 3}
	check := requireLazyQuery(t, ctx, m, root, wsrationale.CommitQuery{}, window, func(*lazyGateRunner) {
		if m.staleGeneration(key) != next {
			t.Fatal("admission cleared pending trim before the check")
		}
	})
	if m.staleGeneration(key) != 0 || len(check.logStdins()) != 0 {
		t.Fatal("matching check left work pending or refetched commits")
	}
}

func TestLoadLimitsPendingTrimFIFO(t *testing.T) {
	m := newTestManager(t, "", Options{})
	key := func(i int) staleKey {
		return newStaleKey("dir", "root", fmt.Sprint(i), noShallow, "boundary")
	}
	first := key(0)
	refusal := m.refusalKey(first.dir, first.head, "2026-09-01")
	m.mu.Lock()
	m.checkedRefusals.set(refusal, struct{}{})
	m.mu.Unlock()
	for i := 0; i < maxNegativeEntries; i++ {
		m.markStale(key(i))
	}
	// Completing a non-head slot makes room without evicting pending
	// work or invalidating suppression.
	completed := key(2)
	m.clearStale(completed, m.staleGeneration(completed))
	m.markStale(key(maxNegativeEntries))
	if m.staleGeneration(completed) != 0 || m.staleGeneration(first) == 0 {
		t.Fatal("completed trim did not free its slot")
	}
	requireChecked(t, m, refusal, true)

	// A fresh probe keeps the oldest target at the head of the FIFO.
	// Overflow must let evicted decoded refusals retry.
	initial := m.staleGeneration(first)
	m.markStale(first)
	old := m.staleGeneration(first)
	m.markStale(key(maxNegativeEntries + 1))
	if old == 0 || m.staleGeneration(first) != 0 || m.staleGeneration(key(1)) == 0 {
		t.Fatal("overflow did not evict the oldest pending trim")
	}
	requireChecked(t, m, refusal, false)
	m.markStale(first)
	m.clearStale(first, initial)
	m.clearStale(first, old)
	if m.staleGeneration(first) == 0 || m.staleGeneration(key(1)) != 0 {
		t.Fatal("obsolete completion or FIFO eviction lost reentered target")
	}
}

func TestLoadLimitsRefusalFIFO(t *testing.T) {
	m := newTestManager(t, "", Options{})
	first := m.refusalKey("dir", "head", "")
	m.mu.Lock()
	m.checkedRefusals.set(first, struct{}{})
	for i := 1; i < maxNegativeEntries; i++ {
		m.checkedRefusals.set(m.refusalKey("dir", fmt.Sprint(i), ""), struct{}{})
	}
	m.checkedRefusals.set(first, struct{}{})
	m.checkedRefusals.set(m.refusalKey("dir", "last", ""), struct{}{})
	m.mu.Unlock()
	requireChecked(t, m, first, false)
	requireChecked(t, m, m.refusalKey("dir", "1", ""), true)
	requireChecked(t, m, m.refusalKey("other", "1", ""), false)
	requireChecked(t, m, m.refusalKey("dir", "1", "2026-09-01"), false)
	m.opts.MaxHistoryCommits++
	requireChecked(t, m, m.refusalKey("dir", "1", ""), false)
	m.opts.MaxHistoryCommits--
	m.opts.MaxDBBytes++
	requireChecked(t, m, m.refusalKey("dir", "1", ""), false)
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
