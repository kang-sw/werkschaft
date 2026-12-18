package wsrationalecache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestColdSyncThenWarmReadsCache(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{DeltaLimit: 100, ChunkSize: 2})
	root := initRepo(t)
	commitOn(t, root, "2026-01-01", map[string]string{"a.txt": "1", "dir/b.txt": "2"}, "root\n\n## AI Context\n- one\n")
	runGit(t, root, nil, "checkout", "-q", "-b", "side")
	commitOn(t, root, "2026-01-02", map[string]string{"side.txt": "s"}, "side\n")
	runGit(t, root, nil, "checkout", "-q", "main")
	commitOn(t, root, "2026-01-03", map[string]string{"a.txt": "3"}, "main\n")
	runGit(t, root, dateEnv("2026-01-04T12:00:00", "2026-01-04T12:00:00"), "merge", "-q", "--no-ff", "-m", "merge side", "side")
	commitOn(t, root, "2026-01-05", nil, "empty\n")

	r := &countingRunner{}
	src := m.Source(r)
	want := expectedCommits(t, root)
	mustServe(t, src, root, wsrationale.CommitQuery{}, want)
	if stdins := r.logStdins(); len(stdins) != 1 || lineCount(stdins[0]) != len(want) {
		t.Fatalf("cold sync log calls = %d %q, want one feeding %d OIDs", len(stdins), stdins, len(want))
	}
	for _, c := range r.calls {
		for _, a := range c {
			if len(a) == 40 && isOID(a) && c[0] == "log" {
				t.Fatalf("OID passed on git log argv: %v", c)
			}
		}
	}

	r.reset()
	mustServe(t, src, root, wsrationale.CommitQuery{}, want)
	since := want[2].CommitterUnix
	mustServe(t, src, root, wsrationale.CommitQuery{Since: "2026-01-10", SinceUnix: since}, filterSince(want, since))
	if stdins := r.logStdins(); len(stdins) != 0 {
		t.Fatalf("warm calls ran git log %d times", len(stdins))
	}
	if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 1 {
		t.Fatalf("complete tips = %d, want 1", n)
	}
}

func TestIncrementalDeltaAfterNewCommits(t *testing.T) {
	m := newTestManager(t, "", Options{DeltaLimit: 5})
	root := initRepo(t)
	for i := 1; i <= 4; i++ {
		commitOn(t, root, fmt.Sprintf("2026-02-%02d", i), map[string]string{"a.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
	}
	r := &countingRunner{}
	src := m.Source(r)
	mustServe(t, src, root, wsrationale.CommitQuery{}, expectedCommits(t, root))

	commitOn(t, root, "2026-02-10", map[string]string{"b.txt": "x"}, "c5\n")
	commitOn(t, root, "2026-02-11", map[string]string{"a.txt": "y"}, "c6\n")
	r.reset()
	mustServe(t, src, root, wsrationale.CommitQuery{}, expectedCommits(t, root))
	if stdins := r.logStdins(); len(stdins) != 1 || lineCount(stdins[0]) != 2 {
		t.Fatalf("delta log calls = %q, want one feeding 2 OIDs", stdins)
	}
}

func TestBranchSwitchAndForcePush(t *testing.T) {
	m := newTestManager(t, "", Options{DeltaLimit: 50})
	root := initRepo(t)
	c1 := commitOn(t, root, "2026-03-01", map[string]string{"a.txt": "1"}, "c1\n")
	commitOn(t, root, "2026-03-02", map[string]string{"a.txt": "2"}, "c2\n")
	commitOn(t, root, "2026-03-03", map[string]string{"b.txt": "3"}, "c3\n")
	r := &countingRunner{}
	src := m.Source(r)
	mustServe(t, src, root, wsrationale.CommitQuery{}, expectedCommits(t, root))

	runGit(t, root, nil, "checkout", "-q", "-b", "feature", c1)
	// Older committer date than main's tip: order must follow rev-list.
	commitOn(t, root, "2026-02-01", map[string]string{"f.txt": "f"}, "f1\n")
	commitOn(t, root, "2026-03-05", map[string]string{"f.txt": "g"}, "f2\n")
	featureWant := expectedCommits(t, root)
	mustServe(t, src, root, wsrationale.CommitQuery{}, featureWant)

	runGit(t, root, nil, "checkout", "-q", "main")
	runGit(t, root, nil, "reset", "-q", "--hard", c1)
	commitOn(t, root, "2026-03-04", map[string]string{"n.txt": "n"}, "rewritten\n")
	mustServe(t, src, root, wsrationale.CommitQuery{}, expectedCommits(t, root))

	runGit(t, root, nil, "checkout", "-q", "feature")
	r.reset()
	mustServe(t, src, root, wsrationale.CommitQuery{}, featureWant)
	if stdins := r.logStdins(); len(stdins) != 0 {
		t.Fatalf("returning to a complete tip ran git log %d times", len(stdins))
	}
}

func TestTwoWorktreesOnDivergentHeads(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{DeltaLimit: 50})
	root := initRepo(t)
	base := commitOn(t, root, "2026-04-01", map[string]string{"a.txt": "1"}, "base\n")
	wt := filepath.Join(t.TempDir(), "wt2")
	runGit(t, root, nil, "worktree", "add", "-q", "-b", "other", wt, base)
	t.Cleanup(func() { runGit(t, root, nil, "worktree", "remove", "--force", wt) })
	commitOn(t, root, "2026-04-02", map[string]string{"main.txt": "m"}, "main work\n")
	commitOn(t, wt, "2026-04-03", map[string]string{"other.txt": "o"}, "other work\n")

	if a, b := cloneDir(t, cacheHome, root), cloneDir(t, cacheHome, wt); a != b {
		t.Fatalf("worktrees resolve different clone dirs: %s vs %s", a, b)
	}
	r := &countingRunner{}
	src := m.Source(r)
	wantMain, wantOther := expectedCommits(t, root), expectedCommits(t, wt)
	mustServe(t, src, root, wsrationale.CommitQuery{}, wantMain)
	mustServe(t, src, wt, wsrationale.CommitQuery{}, wantOther)
	r.reset()
	for i := 0; i < 3; i++ {
		mustServe(t, src, root, wsrationale.CommitQuery{}, wantMain)
		mustServe(t, src, wt, wsrationale.CommitQuery{}, wantOther)
	}
	if stdins := r.logStdins(); len(stdins) != 0 {
		t.Fatalf("alternating worktrees thrashed: %d git log calls", len(stdins))
	}
	if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 2 {
		t.Fatalf("complete tips = %d, want one per HEAD", n)
	}
}

func TestUnshallowInvalidatesBoundaryRows(t *testing.T) {
	m := newTestManager(t, "", Options{DeltaLimit: 50})
	srcRepo := initRepo(t)
	commitOn(t, srcRepo, "2026-05-01", map[string]string{"a.txt": "1", "b.txt": "1"}, "c1\n")
	commitOn(t, srcRepo, "2026-05-02", map[string]string{"a.txt": "2"}, "c2\n")
	boundary := commitOn(t, srcRepo, "2026-05-03", map[string]string{"b.txt": "3"}, "c3\n")
	commitOn(t, srcRepo, "2026-05-04", map[string]string{"c.txt": "4"}, "c4\n")

	url := filepath.ToSlash(srcRepo)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	clone := filepath.Join(t.TempDir(), "clone")
	runGit(t, srcRepo, nil, "clone", "-q", "--depth", "2", "file://"+url, clone)

	r := &countingRunner{}
	src := m.Source(r)
	shallowWant := expectedCommits(t, clone)
	if len(shallowWant) != 2 || shallowWant[1].Hash != boundary || len(shallowWant[1].Paths) != 2 {
		t.Fatalf("shallow fixture unexpected: %+v", shallowWant)
	}
	mustServe(t, src, clone, wsrationale.CommitQuery{}, shallowWant)

	runGit(t, clone, nil, "fetch", "-q", "--unshallow")
	fullWant := expectedCommits(t, clone)
	if len(fullWant) != 4 || fullWant[1].Hash != boundary || len(fullWant[1].Paths) != 1 || fullWant[1].Paths[0] != "b.txt" {
		t.Fatalf("unshallowed fixture unexpected: %+v", fullWant)
	}
	r.reset()
	mustServe(t, src, clone, wsrationale.CommitQuery{}, fullWant)
	if stdins := r.logStdins(); len(stdins) != 1 || lineCount(stdins[0]) != 4 {
		t.Fatalf("unshallow resync = %q, want one call refetching all 4 OIDs", stdins)
	}
}

func TestGapOverDeltaLimitIsNotServed(t *testing.T) {
	m := newTestManager(t, "", Options{DeltaLimit: 2})
	root := initRepo(t)
	for i := 1; i <= 4; i++ {
		commitOn(t, root, fmt.Sprintf("2026-06-%02d", i), map[string]string{"a.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
	}
	r := &countingRunner{}
	got, ok, err := m.Source(r).Commits(context.Background(), root, wsrationale.CommitQuery{})
	if err != nil || ok || got.Commits != nil || got.TruncatedAt != 0 {
		t.Fatalf("gap > DeltaLimit: got=%d truncatedAt=%d ok=%v err=%v, want not served", len(got.Commits), got.TruncatedAt, ok, err)
	}
	if stdins := r.logStdins(); len(stdins) != 0 {
		t.Fatalf("not-served query fetched %d times", len(stdins))
	}
	if err := m.Warm(context.Background(), r, root); err != nil {
		t.Fatal(err)
	}
	r.reset()
	mustServe(t, m.Source(r), root, wsrationale.CommitQuery{}, expectedCommits(t, root))
	if stdins := r.logStdins(); len(stdins) != 0 {
		t.Fatalf("query after Warm fetched %d times", len(stdins))
	}
}

func TestUnbornHeadIsAnError(t *testing.T) {
	m := newTestManager(t, "", Options{})
	root := initRepo(t)
	if _, ok, err := m.Source(nil).Commits(context.Background(), root, wsrationale.CommitQuery{}); err == nil || ok {
		t.Fatalf("unborn HEAD: ok=%v err=%v", ok, err)
	}
}

// TestConcurrentManagersShareWAL runs two Managers (separate SQLite handles,
// as two processes would hold) syncing and reading one clone concurrently.
func TestConcurrentManagersShareWAL(t *testing.T) {
	cacheHome := t.TempDir()
	m1 := newTestManager(t, cacheHome, Options{DeltaLimit: 500, ChunkSize: 7})
	m2 := newTestManager(t, cacheHome, Options{DeltaLimit: 500, ChunkSize: 5})
	root := initRepo(t)
	for i := 1; i <= 40; i++ {
		commitOn(t, root, fmt.Sprintf("2026-07-%02d", i%28+1), map[string]string{fmt.Sprintf("f%d.txt", i%6): fmt.Sprint(i)},
			fmt.Sprintf("c%d\n\n## AI Context\n- decision %d\n", i, i))
	}
	want := expectedCommits(t, root)
	since := want[len(want)/2].CommitterUnix
	wantSince := filterSince(want, since)

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			src := m1.Source(nil)
			if g%2 == 1 {
				src = m2.Source(nil)
			}
			for i := 0; i < 3; i++ {
				q, w := wsrationale.CommitQuery{}, want
				if (g+i)%2 == 1 {
					q, w = wsrationale.CommitQuery{Since: "x", SinceUnix: since}, wantSince
				}
				got, ok, err := src.Commits(context.Background(), root, q)
				if err != nil || !ok || got.TruncatedAt != 0 {
					errs <- fmt.Errorf("goroutine %d: ok=%v truncatedAt=%d err=%v", g, ok, got.TruncatedAt, err)
					return
				}
				if strings.Join(hashes(got.Commits), ",") != strings.Join(hashes(w), ",") {
					errs <- fmt.Errorf("goroutine %d: order mismatch", g)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestHandlePoolBoundAndIdleClose(t *testing.T) {
	m := newTestManager(t, "", Options{MaxHandles: 2, IdleClose: 3600e9})
	var roots []string
	for i := 0; i < 3; i++ {
		root := initRepo(t)
		commitOn(t, root, "2026-08-01", map[string]string{"a.txt": fmt.Sprint(i)}, "c\n")
		roots = append(roots, root)
	}
	for _, root := range roots {
		mustServe(t, m.Source(nil), root, wsrationale.CommitQuery{}, expectedCommits(t, root))
		if n := m.openHandles(); n > 2 {
			t.Fatalf("open handles = %d, cap 2", n)
		}
	}
	if n := m.openHandles(); n != 2 {
		t.Fatalf("open handles = %d, want 2 after LRU eviction", n)
	}

	ctx := context.Background()
	idle := newTestManager(t, "", Options{IdleClose: 1e6})
	mustServe(t, idle.Source(nil), roots[0], wsrationale.CommitQuery{}, expectedCommits(t, roots[0]))
	wstestutil.Wait(t, "idle handle closed", func() (bool, string) {
		n := idle.openHandles()
		return n == 0, fmt.Sprintf("open handles %d", n)
	})

	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, _, err := m.Source(nil).Commits(ctx, roots[0], wsrationale.CommitQuery{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: err=%v, want ErrClosed", err)
	}
}

func TestHandlePoolRefusesWhenAllBusy(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{MaxHandles: 1})
	ctx := context.Background()
	h, err := m.acquire(ctx, filepath.Join(cacheHome, "one"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.acquire(ctx, filepath.Join(cacheHome, "two")); !errors.Is(err, errPoolFull) {
		t.Fatalf("second clone with the only handle busy: err=%v, want errPoolFull", err)
	}
	m.release(h)
	h2, err := m.acquire(ctx, filepath.Join(cacheHome, "two"))
	if err != nil {
		t.Fatalf("after release the idle handle is evicted: %v", err)
	}
	m.release(h2)
	if n := m.openHandles(); n != 1 {
		t.Fatalf("open handles = %d, want 1", n)
	}
}

// TestSinceLoadResolvesOnlyMatchedPaths: a cold since-filtered query (no tip
// yet, so the OID index proves completeness) that matches under half of the
// history resolves its paths through batched id lookups and still equals git.
func TestSinceLoadResolvesOnlyMatchedPaths(t *testing.T) {
	m := newTestManager(t, "", Options{})
	root := initRepo(t)
	for i := 1; i <= 6; i++ {
		commitOn(t, root, fmt.Sprintf("2026-04-%02d", i), map[string]string{fmt.Sprintf("f%d.txt", i): "x", "shared.txt": fmt.Sprint(i)}, fmt.Sprintf("c%d\n", i))
	}
	want := expectedCommits(t, root)
	since := want[1].CommitterUnix // the newest two of six
	src := m.Source(nil)
	mustServe(t, src, root, wsrationale.CommitQuery{Since: "2026-04-05", SinceUnix: since}, filterSince(want, since))
	mustServe(t, src, root, wsrationale.CommitQuery{}, want)
	mustServe(t, src, root, wsrationale.CommitQuery{Since: "2026-04-05", SinceUnix: since}, filterSince(want, since))
}

// TestQueryReadsWhileWriteTransactionOpen: with a write transaction held open
// on one pooled connection (as a backfill chunk does), a query on a complete
// tip is served from another connection instead of queueing on the pool.
func TestQueryReadsWhileWriteTransactionOpen(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	root := makeRepo(t, 3)
	src := m.Source(nil)
	want := expectedCommits(t, root)
	mustServe(t, src, root, wsrationale.CommitQuery{}, want) // cold sync records the tip

	h, err := m.acquire(context.Background(), cloneDir(t, cacheHome, root))
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(h)
	entered, unblock, writeDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var unblockOnce sync.Once
	open := func() { unblockOnce.Do(func() { close(unblock) }) }
	t.Cleanup(open)
	var writeErr error
	go func() {
		defer close(writeDone)
		writeErr = h.st.write(context.Background(), func(conn *sql.Conn) error {
			if _, err := conn.ExecContext(context.Background(), "INSERT INTO leases(name, owner, expires_at) VALUES('probe', 'test', 0)"); err != nil {
				return err
			}
			close(entered)
			<-unblock
			return nil
		})
	}()
	wstestutil.WaitSignal(t, "write transaction open", entered)

	served := make(chan struct{})
	var got wsrationale.CommitSet
	var ok bool
	var qerr error
	go func() {
		defer close(served)
		got, ok, qerr = src.Commits(context.Background(), root, wsrationale.CommitQuery{})
	}()
	wstestutil.WaitSignal(t, "query served while the write transaction is open", served)
	if qerr != nil || !ok || got.TruncatedAt != 0 || !reflect.DeepEqual(got.Commits, want) {
		t.Fatalf("query during write: ok=%v truncatedAt=%d err=%v got %v want %v", ok, got.TruncatedAt, qerr, hashes(got.Commits), hashes(want))
	}
	open()
	wstestutil.WaitSignal(t, "write transaction committed", writeDone)
	if writeErr != nil {
		t.Fatalf("write: %v", writeErr)
	}
}

// TestCloseWaitsForForegroundHold: Close never closes a store a foreground
// caller still holds; it returns once the hold is released.
func TestCloseWaitsForForegroundHold(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	h, err := m.acquire(context.Background(), filepath.Join(cacheHome, "one"))
	if err != nil {
		t.Fatal(err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			m.release(h)
		}
	})
	closed := make(chan struct{})
	var closeErr error
	go func() {
		defer close(closed)
		closeErr = m.Close()
	}()
	wstestutil.Wait(t, "Close marked the manager closed", func() (bool, string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.closed, "manager not yet closed"
	})
	// Close cannot finish while h is held (deterministic, not timing-based).
	select {
	case <-closed:
		t.Fatal("Close returned while a foreground handle was held")
	default:
	}
	if _, err := h.st.db.Exec("SELECT 1"); err != nil {
		t.Fatalf("held store closed under its holder: %v", err)
	}
	if _, err := m.acquire(context.Background(), filepath.Join(cacheHome, "one")); !errors.Is(err, ErrClosed) {
		t.Fatalf("acquire during Close: %v, want ErrClosed", err)
	}
	released = true
	m.release(h)
	wstestutil.WaitSignal(t, "Close returned after the hold was released", closed)
	if closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}
	if _, err := h.st.db.Exec("SELECT 1"); err == nil {
		t.Fatal("store still open after Close")
	}
}
