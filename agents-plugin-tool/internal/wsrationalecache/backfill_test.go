package wsrationalecache

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWarmChunkedColdBuildResumesAfterCancel(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{ChunkSize: 3, DeltaLimit: 1})
	root := makeRepo(t, 10)
	want := expectedCommits(t, root)
	all := hashes(want)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &hookRunner{after: func(call int) {
		if call == 1 {
			cancel() // chunk 1 is committed inside its git log stream
		}
	}}
	if err := m.Warm(ctx, r, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Warm: %v, want context.Canceled", err)
	}
	if got := fedOIDs(r.logStdins()); len(r.logStdins()) != 1 || !reflect.DeepEqual(got, all[:3]) {
		t.Fatalf("first run fed %v in %d calls, want the newest 3 %v in one", got, len(r.logStdins()), all[:3])
	}
	dir := cloneDir(t, cacheHome, root)
	if n := leaseRows(t, m, dir); n != 0 || machineLeasePresent(t, cacheHome) {
		t.Fatalf("leases after cancel: rows=%d machine=%v", n, machineLeasePresent(t, cacheHome))
	}
	if n := tipCount(t, m, dir); n != 0 {
		t.Fatalf("canceled build recorded %d tips", n)
	}

	r2 := &countingRunner{}
	if err := m.Warm(context.Background(), r2, root); err != nil {
		t.Fatalf("resumed Warm: %v", err)
	}
	stdins := r2.logStdins()
	if got := fedOIDs(stdins); len(stdins) != 3 || !reflect.DeepEqual(got, all[3:]) {
		t.Fatalf("resume fed %v in %d calls, want only the remaining %v in chunks of 3", got, len(stdins), all[3:])
	}
	for i, s := range stdins {
		if n := lineCount(s); n > 3 {
			t.Fatalf("chunk %d fed %d OIDs, over ChunkSize 3", i, n)
		}
	}
	if n := tipCount(t, m, dir); n != 1 {
		t.Fatalf("complete tips = %d, want 1", n)
	}
	r2.reset()
	if err := m.Warm(context.Background(), r2, root); err != nil {
		t.Fatalf("Warm on a complete cache: %v", err)
	}
	mustServe(t, m.Source(r2), root, wsrationale.CommitQuery{}, want)
	if n := len(r2.logStdins()); n != 0 {
		t.Fatalf("complete cache ran git log %d times", n)
	}
}

// TestLeasesExcludeOtherManagers runs one Manager's Warm held inside chunk 1
// and checks that another owner can backfill neither the same clone nor a
// second clone (machine-wide lease) until it finishes.
func TestLeasesExcludeOtherManagers(t *testing.T) {
	cacheHome := t.TempDir()
	a := newTestManager(t, cacheHome, Options{Owner: "a", ChunkSize: 2, DeltaLimit: 1})
	b := newTestManager(t, cacheHome, Options{Owner: "b", ChunkSize: 2, DeltaLimit: 1})
	root1, root2 := makeRepo(t, 5), makeRepo(t, 4)
	g := newGate()
	t.Cleanup(g.release)
	ra := &hookRunner{before: blockFirst(g)}
	var errA error
	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		errA = a.Warm(context.Background(), ra, root1)
	}()
	wstestutil.WaitSignal(t, "a holds both leases in chunk 1", g.entered)

	rb := &countingRunner{}
	if err := b.Warm(context.Background(), rb, root1); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("b on a's clone: %v, want ErrLeaseHeld", err)
	}
	if err := b.Warm(context.Background(), rb, root2); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("b on another clone during a's backfill: %v, want ErrLeaseHeld (machine lease)", err)
	}
	if n := len(rb.logStdins()); n != 0 {
		t.Fatalf("excluded Warm fetched %d times", n)
	}

	g.release()
	wstestutil.WaitSignal(t, "a's Warm returns", doneA)
	if errA != nil {
		t.Fatalf("a's Warm: %v", errA)
	}
	if err := b.Warm(context.Background(), rb, root1); err != nil {
		t.Fatalf("b on a's completed clone: %v", err)
	}
	if n := len(rb.logStdins()); n != 0 {
		t.Fatalf("Warm on a complete clone fetched %d times", n)
	}
	if err := b.Warm(context.Background(), rb, root2); err != nil {
		t.Fatalf("b on the second clone after a finished: %v", err)
	}
	mustServe(t, b.Source(nil), root2, wsrationale.CommitQuery{}, expectedCommits(t, root2))
}

func TestLeaseExpiryTakeoverStopsOriginalHolder(t *testing.T) {
	cacheHome := t.TempDir()
	clk := newFakeClock()
	a := newTestManager(t, cacheHome, Options{Owner: "a", Now: clk.Now, ChunkSize: 2, DeltaLimit: 1, LeaseTTL: time.Minute})
	b := newTestManager(t, cacheHome, Options{Owner: "b", Now: clk.Now, ChunkSize: 2, DeltaLimit: 1, LeaseTTL: time.Minute})
	root := makeRepo(t, 6)
	g := newGate()
	t.Cleanup(g.release)
	ra := &hookRunner{before: blockFirst(g)}
	var errA error
	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		errA = a.Warm(context.Background(), ra, root)
	}()
	wstestutil.WaitSignal(t, "a holds both leases in chunk 1", g.entered)

	rb := &countingRunner{}
	if err := b.Warm(context.Background(), rb, root); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("b before expiry: %v, want ErrLeaseHeld", err)
	}
	clk.Advance(time.Minute + time.Second)
	if err := b.Warm(context.Background(), rb, root); err != nil {
		t.Fatalf("b takes over expired leases: %v", err)
	}
	if got := fedOIDs(rb.logStdins()); len(got) != 6 {
		t.Fatalf("takeover fed %d OIDs, want 6", len(got))
	}

	g.release()
	wstestutil.WaitSignal(t, "a's Warm returns", doneA)
	if !errors.Is(errA, ErrLeaseHeld) {
		t.Fatalf("a after takeover: %v, want ErrLeaseHeld from renewal", errA)
	}
	if n := len(ra.logStdins()); n != 1 {
		t.Fatalf("a ran %d chunks, want to stop after its held chunk", n)
	}
	dir := cloneDir(t, cacheHome, root)
	if n := leaseRows(t, b, dir); n != 0 || machineLeasePresent(t, cacheHome) {
		t.Fatalf("leases after both exits: rows=%d machine=%v", n, machineLeasePresent(t, cacheHome))
	}
	mustServe(t, b.Source(nil), root, wsrationale.CommitQuery{}, expectedCommits(t, root))
}

// TestDaemonWarmBlocksStandaloneLazyBackfill: a daemon-mode Manager
// (LazyBackfill=false) holding Warm makes a standalone Manager's lazy
// backfill give up with ErrLeaseHeld, without fetching anything.
func TestDaemonWarmBlocksStandaloneLazyBackfill(t *testing.T) {
	cacheHome := t.TempDir()
	daemon := newTestManager(t, cacheHome, Options{Owner: "daemon", ChunkSize: 2, DeltaLimit: 1})
	logs := &syncBuffer{}
	standalone := newTestManager(t, cacheHome, Options{Owner: "standalone", LazyBackfill: true, DeltaLimit: 1, Log: logs})
	root := makeRepo(t, 5)
	g := newGate()
	t.Cleanup(g.release)
	var errD error
	doneD := make(chan struct{})
	go func() {
		defer close(doneD)
		errD = daemon.Warm(context.Background(), &hookRunner{before: blockFirst(g)}, root)
	}()
	wstestutil.WaitSignal(t, "daemon Warm holds the leases", g.entered)

	rs := &countingRunner{}
	if got, ok, err := standalone.Source(rs).Commits(context.Background(), root, wsrationale.CommitQuery{}); err != nil || ok || got.Commits != nil || got.TruncatedAt != 0 {
		t.Fatalf("standalone query during daemon backfill: n=%d truncatedAt=%d ok=%v err=%v", len(got.Commits), got.TruncatedAt, ok, err)
	}
	wstestutil.Wait(t, "standalone lazy backfill gives up", func() (bool, string) {
		out := logs.String()
		return !standalone.backfillRunning() && strings.Contains(out, ErrLeaseHeld.Error()), out
	})
	if n := len(rs.logStdins()); n != 0 {
		t.Fatalf("standalone fetched %d times while the daemon held the lease", n)
	}

	g.release()
	wstestutil.WaitSignal(t, "daemon Warm returns", doneD)
	if errD != nil {
		t.Fatalf("daemon Warm: %v", errD)
	}
	rs.reset()
	mustServe(t, standalone.Source(rs), root, wsrationale.CommitQuery{}, expectedCommits(t, root))
	if n := len(rs.logStdins()); n != 0 {
		t.Fatalf("served query after daemon Warm fetched %d times", n)
	}
}

func TestLazyBackfillDisabledThenEnabled(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{DeltaLimit: 1})
	root := makeRepo(t, 4)
	r := &countingRunner{}
	if _, ok, err := m.Source(r).Commits(context.Background(), root, wsrationale.CommitQuery{}); err != nil || ok {
		t.Fatalf("large-gap query: ok=%v err=%v", ok, err)
	}
	// onIncomplete decides synchronously inside the query, so the slot is
	// already taken here if a backfill had started.
	if m.backfillRunning() || len(r.logStdins()) != 0 {
		t.Fatalf("daemon-mode query started a backfill (running=%v, log calls=%d)", m.backfillRunning(), len(r.logStdins()))
	}

	m.EnableLazyBackfill()
	if _, ok, err := m.Source(r).Commits(context.Background(), root, wsrationale.CommitQuery{}); err != nil || ok {
		t.Fatalf("large-gap query after EnableLazyBackfill: ok=%v err=%v", ok, err)
	}
	dir := cloneDir(t, cacheHome, root)
	wstestutil.Wait(t, "lazy backfill completes", func() (bool, string) {
		if m.backfillRunning() {
			return false, "backfill running"
		}
		n := tipCount(t, m, dir)
		return n == 1, fmt.Sprintf("tips %d", n)
	})
	r.reset()
	mustServe(t, m.Source(r), root, wsrationale.CommitQuery{}, expectedCommits(t, root))
	if n := len(r.logStdins()); n != 0 {
		t.Fatalf("served query fetched %d times", n)
	}
}

// TestLazyBackfillNeverDelaysQuery holds the lazy backfill's first git log
// and requires the triggering query (and a second, dropped trigger) to
// complete before the backfill is released.
func TestLazyBackfillNeverDelaysQuery(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{LazyBackfill: true, DeltaLimit: 1, ChunkSize: 2})
	root := makeRepo(t, 5)
	want := expectedCommits(t, root)
	g := newGate()
	t.Cleanup(g.release)
	r := &hookRunner{before: blockFirst(g)}
	for i := 0; i < 2; i++ {
		if got, ok, err := m.Source(r).Commits(context.Background(), root, wsrationale.CommitQuery{}); err != nil || ok || got.Commits != nil || got.TruncatedAt != 0 {
			t.Fatalf("query %d during blocked backfill: n=%d truncatedAt=%d ok=%v err=%v", i, len(got.Commits), got.TruncatedAt, ok, err)
		}
		if i == 0 {
			wstestutil.WaitSignal(t, "lazy backfill reaches its first chunk", g.entered)
		}
	}
	if !m.backfillRunning() {
		t.Fatal("backfill not running while held")
	}
	g.release()
	dir := cloneDir(t, cacheHome, root)
	wstestutil.Wait(t, "lazy backfill completes", func() (bool, string) {
		if m.backfillRunning() {
			return false, "backfill running"
		}
		n := tipCount(t, m, dir)
		return n == 1, fmt.Sprintf("tips %d", n)
	})
	if got := fedOIDs(r.logStdins()); !reflect.DeepEqual(got, hashes(want)) {
		t.Fatalf("backfill fed %v, want each OID once %v (single flight)", got, hashes(want))
	}
	r.reset()
	mustServe(t, m.Source(r), root, wsrationale.CommitQuery{}, want)
	if n := len(r.logStdins()); n != 0 {
		t.Fatalf("served query fetched %d times", n)
	}
}

func TestCloseCancelsAndWaitsForBackfill(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{LazyBackfill: true, DeltaLimit: 1})
	root := makeRepo(t, 4)
	entered := make(chan struct{})
	var once sync.Once
	var canceled atomic.Bool
	r := &hookRunner{before: func(ctx context.Context, call int) error {
		once.Do(func() { close(entered) })
		<-ctx.Done() // honors cancellation only
		canceled.Store(true)
		return ctx.Err()
	}}
	if _, ok, err := m.Source(r).Commits(context.Background(), root, wsrationale.CommitQuery{}); err != nil || ok {
		t.Fatalf("trigger query: ok=%v err=%v", ok, err)
	}
	wstestutil.WaitSignal(t, "lazy backfill blocked in git log", entered)

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = m.Close()
	}()
	wstestutil.WaitSignal(t, "Close returns after canceling the backfill", closed)
	if !canceled.Load() {
		t.Fatal("Close returned before the backfill observed cancellation")
	}
	if m.backfillRunning() {
		t.Fatal("backfill slot still held after Close")
	}
	calls := r.logCalls.Load()
	m.onIncomplete(root, r)
	if m.backfillRunning() || r.logCalls.Load() != calls {
		t.Fatal("trigger after Close started work")
	}
	if err := m.Warm(context.Background(), r, root); !errors.Is(err, ErrClosed) {
		t.Fatalf("Warm after Close: %v, want ErrClosed", err)
	}
	// The canceled backfill released both leases with its own short context.
	if machineLeasePresent(t, cacheHome) {
		t.Fatal("machine lease left after Close")
	}
	other := newTestManager(t, cacheHome, Options{})
	if n := leaseRows(t, other, cloneDir(t, cacheHome, root)); n != 0 {
		t.Fatalf("clone lease rows after Close = %d", n)
	}
}

func TestNegativeCacheSkipsReopen(t *testing.T) {
	newerSchema := func(t *testing.T, path string) {
		db, err := sql.Open("sqlite", storeDSN(path))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, stmt := range []string{"CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)", "INSERT INTO meta VALUES('schema_version', '99')"} {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatal(err)
			}
		}
	}
	corrupt := func(t *testing.T, path string) {
		if err := os.WriteFile(path, bytes.Repeat([]byte("not a sqlite database\n"), 200), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, setup := range map[string]func(*testing.T, string){"corrupt": corrupt, "newer-schema": newerSchema} {
		t.Run(name, func(t *testing.T) {
			cacheHome := t.TempDir()
			clk := newFakeClock()
			root := makeRepo(t, 2)
			dir := cloneDir(t, cacheHome, root)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			setup(t, filepath.Join(dir, DBName))
			m := newTestManager(t, cacheHome, Options{Now: clk.Now})
			var opens atomic.Int32
			m.open = func(ctx context.Context, dir string) (*store, error) {
				opens.Add(1)
				return openStore(ctx, dir)
			}
			query := func() error {
				_, ok, err := m.Source(nil).Commits(context.Background(), root, wsrationale.CommitQuery{})
				if ok {
					t.Fatal("broken cache served a query")
				}
				return err
			}
			first := query()
			if first == nil || !isPermanentOpenErr(first) {
				t.Fatalf("first query error %v, want a permanent open error", first)
			}
			if name == "newer-schema" && !errors.Is(first, ErrNewerSchema) {
				t.Fatalf("error %v, want ErrNewerSchema", first)
			}
			clk.Advance(negativeCacheTTL - time.Second)
			if err := query(); err == nil || err.Error() != first.Error() || opens.Load() != 1 {
				t.Fatalf("within the window: err=%v opens=%d, want the cached error and 1 open", err, opens.Load())
			}
			clk.Advance(2 * time.Second)
			if err := query(); err == nil || opens.Load() != 2 {
				t.Fatalf("after the window: err=%v opens=%d, want a fresh open", err, opens.Load())
			}
		})
	}

	t.Run("transient-not-cached", func(t *testing.T) {
		m := newTestManager(t, "", Options{})
		root := makeRepo(t, 1)
		var opens atomic.Int32
		m.open = func(context.Context, string) (*store, error) {
			opens.Add(1)
			return nil, context.DeadlineExceeded
		}
		for i := 0; i < 2; i++ {
			if _, _, err := m.Source(nil).Commits(context.Background(), root, wsrationale.CommitQuery{}); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("query %d: %v", i, err)
			}
		}
		if n := opens.Load(); n != 2 {
			t.Fatalf("transient failure opens = %d, want 2 (not cached)", n)
		}
	})
}

func TestNegativeCacheBounded(t *testing.T) {
	clk := newFakeClock()
	m := newTestManager(t, "", Options{Now: clk.Now})
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := 0; i < maxNegativeEntries*2; i++ {
		m.rememberFailureLocked(fmt.Sprintf("dir-%d", i), ErrNewerSchema)
		clk.Advance(time.Second)
	}
	if n := len(m.failed); n != maxNegativeEntries {
		t.Fatalf("negative cache size = %d, want cap %d", n, maxNegativeEntries)
	}
	if m.failedLocked("dir-0") != nil || m.failedLocked(fmt.Sprintf("dir-%d", maxNegativeEntries*2-1)) == nil {
		t.Fatal("cap must evict the entry expiring soonest and keep the newest")
	}
}

// TestLazyBackfillConcurrentQueriesAndWarm races lazy triggers and queries on
// one Manager against Warm from another; every served answer must be exact
// and the clone must converge to complete.
func TestLazyBackfillConcurrentQueriesAndWarm(t *testing.T) {
	cacheHome := t.TempDir()
	lazy := newTestManager(t, cacheHome, Options{Owner: "lazy", LazyBackfill: true, DeltaLimit: 2, ChunkSize: 5})
	warm := newTestManager(t, cacheHome, Options{Owner: "warm", DeltaLimit: 2, ChunkSize: 4})
	root := makeRepo(t, 24)
	want := strings.Join(hashes(expectedCommits(t, root)), ",")

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 3; i++ {
				got, ok, err := lazy.Source(nil).Commits(context.Background(), root, wsrationale.CommitQuery{})
				if err != nil {
					errs <- fmt.Errorf("query %d/%d: %w", g, i, err)
					return
				}
				if ok && (got.TruncatedAt != 0 || strings.Join(hashes(got.Commits), ",") != want) {
					errs <- fmt.Errorf("query %d/%d served a wrong order (truncatedAt=%d)", g, i, got.TruncatedAt)
					return
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := warm.Warm(context.Background(), nil, root); err != nil && !errors.Is(err, ErrLeaseHeld) {
			errs <- fmt.Errorf("concurrent Warm: %w", err)
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	wstestutil.Wait(t, "lazy backfill idle", func() (bool, string) {
		return !lazy.backfillRunning(), "backfill running"
	})
	if err := warm.Warm(context.Background(), nil, root); err != nil {
		t.Fatalf("converging Warm: %v", err)
	}
	full := expectedCommits(t, root)
	mustServe(t, lazy.Source(nil), root, wsrationale.CommitQuery{}, full)
	mustServe(t, warm.Source(nil), root, wsrationale.CommitQuery{}, full)
}
