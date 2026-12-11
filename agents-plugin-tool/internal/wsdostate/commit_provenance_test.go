package wsdostate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func provenanceStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCommitProvenanceMigrationAndLookup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	p := wsprovenance.Provenance{Harness: "codex", Model: "first", Provider: "p", Effort: "high", Tier: "small", Playbook: "implementer", WT: "wt", ReplyID: "reply", Branch: "branch", Kind: "commit", CreatedAt: "now"}
	for _, model := range []string{"first", "latest"} {
		p.Model = model
		if err := s.RecordCommitProvenance(ctx, "sha", p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.LookupCommitProvenance(ctx, []string{"sha", "missing", "sha", ""})
	if err != nil || len(got) != 1 || got["sha"] != p {
		t.Fatalf("%+v %v", got, err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM commit_provenance").Scan(&count); err != nil || count != 1 {
		t.Fatalf("count %d: %v", count, err)
	}
	got, err = s.LookupCommitProvenance(ctx, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	s.Close()
	// Reopen a populated v1 database (T0: no schema version boundary).
	s = provenanceStore(t, dir)
	got, err = ReadCommitProvenance(ctx, nil, dir, []string{"sha"})
	if err != nil || got["sha"] != p {
		t.Fatalf("%v %v", got, err)
	}
	if _, err = s.db.Exec("DROP TABLE commit_provenance"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	got, err = ReadCommitProvenance(ctx, nil, dir, []string{"sha"})
	if err != nil || len(got) != 0 {
		t.Fatalf("legacy read: %v %v", got, err)
	}
	s = provenanceStore(t, dir)
	var version string
	if err = s.db.QueryRow("SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version != "1" {
		t.Fatalf("version %s: %v", version, err)
	}
	if err = s.RecordCommitProvenance(ctx, "new", p); err != nil {
		t.Fatal(err)
	}
}

func TestReadCommitProvenanceNoCreationAndReuse(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "absent")
	for _, shas := range [][]string{nil, {"sha"}} {
		got, err := ReadCommitProvenance(ctx, nil, dir, shas)
		if err != nil || len(got) != 0 {
			t.Fatalf("%v %v", got, err)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created directory: %v", err)
	}
	r := NewDoStateStores(Options{})
	defer r.Close()
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordCommitProvenance(ctx, "sha", wsprovenance.Provenance{Model: "held"}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCommitProvenance(ctx, r, dir, []string{"sha"})
	if err != nil || got["sha"].Model != "held" {
		t.Fatalf("%v %v", got, err)
	}
	var timeout int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("timeout %d: %v", timeout, err)
	}

}

func holdProvenanceWriter(t *testing.T, path string) func() {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN IMMEDIATE"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Exec returning establishes the lock before the competing operation starts.
	release := onceRelease(func() { db.Exec("ROLLBACK"); db.Close() })
	t.Cleanup(release)
	return release
}

func onceRelease(fn func()) func() {
	var once sync.Once
	return func() { once.Do(fn) }
}

// Completion under a held lock proves one bounded attempt, rather than eventual
// success after release. The helper budget includes a generous CI-scaled margin.
func boundedProvenanceCall(t *testing.T, release func(), fn func() error) error {
	return boundedProvenanceCallWithRelease(t, release, fn, true)
}

func boundedProvenanceCallKeepLock(t *testing.T, release func(), fn func() error) error {
	return boundedProvenanceCallWithRelease(t, release, fn, false)
}

func boundedProvenanceCallWithRelease(t *testing.T, release func(), fn func() error, releaseOnReturn bool) error {
	t.Helper()
	if releaseOnReturn {
		defer release()
	}
	done := make(chan struct{})
	var err error
	go func() { defer close(done); err = fn() }()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "provenance call joined", done) })
	wstestutil.WaitFor(t, CommitProvenanceBusyTimeout+2*time.Second, "bounded provenance completion", func() (bool, string) {
		select {
		case <-done:
			return true, "completed"
		default:
			return false, "lock still held"
		}
	})
	return err
}

func TestCommitProvenanceBoundedContention(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	release := holdProvenanceWriter(t, s.Path())
	err := boundedProvenanceCall(t, release, func() error { return s.RecordCommitProvenance(ctx, "blocked", wsprovenance.Provenance{}) })
	if err == nil || !isSQLiteBusyOrLocked(err) {
		t.Fatalf("want busy: %v", err)
	}
	release()
	got, err := s.LookupCommitProvenance(ctx, []string{"blocked"})
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	var timeout int
	if err = s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("timeout %d: %v", timeout, err)
	}
}

func TestCommitProvenanceBoundedOpen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	s.Close()
	release := holdProvenanceWriter(t, filepath.Join(dir, DBName))
	r := NewDoStateStores(Options{})
	defer r.Close()
	err := boundedProvenanceCall(t, release, func() error { _, err := r.GetOrOpenBounded(ctx, dir); return err })
	if err == nil {
		t.Fatal("contended open succeeded")
	}
	if r.Existing(dir) != nil {
		t.Fatal("failed store registered")
	}
	release()
	opened, err := r.GetOrOpenBounded(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.GetOrOpenBounded(ctx, dir)
	if err != nil || opened != again || r.Existing(dir) != opened {
		t.Fatal("registry reuse failed")
	}
	var timeout int
	if err = opened.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatal(fmt.Sprint(timeout, err))
	}
}

func TestCommitProvenanceRejectedWrites(t *testing.T) {
	ctx := context.Background()
	s := provenanceStore(t, t.TempDir())
	if err := s.RecordCommitProvenance(ctx, "", wsprovenance.Provenance{}); err == nil {
		t.Fatal("empty SHA accepted")
	}
	ro, err := OpenReadOnly(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err = ro.RecordCommitProvenance(ctx, "sha", wsprovenance.Provenance{}); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
	s.Close()
	if err = s.RecordCommitProvenance(ctx, "sha", wsprovenance.Provenance{}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// The external writer keeps the ordinary open pending until every assertion
// completes; completion watchdogs include a CI-scaled scheduling margin.
func TestRegistryOrdinaryOpenDoesNotBlockBoundedOrExisting(t *testing.T) {
	for _, closeDuringOpen := range []bool{false, true} {
		t.Run(fmt.Sprint("close=", closeDuringOpen), func(t *testing.T) {
			dir := t.TempDir()
			s := provenanceStore(t, dir)
			s.Close()
			release := holdProvenanceWriter(t, filepath.Join(dir, DBName))
			r := NewDoStateStores(Options{})
			done := make(chan struct{})
			var closed, bounded, checked chan struct{}
			defer func() {
				release()
				wstestutil.WaitSignal(t, "ordinary open joined", done)
				if closed != nil {
					wstestutil.WaitSignal(t, "registry close while open blocked", closed)
				}
				if bounded != nil {
					wstestutil.WaitSignal(t, "bounded waiter joined", bounded)
				}
				if checked != nil {
					wstestutil.WaitSignal(t, "other project joined", checked)
				}
				if err := r.Close(); err != nil {
					t.Error(err)
				}
			}()
			var opened *Store
			var openErr error
			go func() {
				defer close(done)
				opened, openErr = r.GetOrOpen(dir)
			}()
			wstestutil.Wait(t, "ordinary open registered", func() (bool, string) {
				r.mu.Lock()
				defer r.mu.Unlock()
				return r.opening[dir] != nil, "waiting for in-flight map entry"
			})
			if closeDuringOpen {
				closed = make(chan struct{})
				go func() { r.Close(); close(closed) }()
				wstestutil.WaitSignal(t, "registry close while open blocked", closed)
			} else {
				ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 300*time.Millisecond))
				defer cancel()
				bounded = make(chan struct{})
				var err error
				go func() { _, err = r.GetOrOpenBounded(ctx, dir); close(bounded) }()
				wstestutil.WaitFor(t, 2300*time.Millisecond, "bounded waiter deadline", func() (bool, string) {
					select {
					case <-bounded:
						return true, "returned"
					default:
						return false, "waiting under held writer"
					}
				})
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("bounded waiter: %v", err)
				}
				other := t.TempDir()
				checked = make(chan struct{})
				var otherStore, existingA, existingB *Store
				go func() {
					otherStore, err = r.GetOrOpenBounded(context.Background(), other)
					existingA, existingB = r.Existing(dir), r.Existing(other)
					close(checked)
				}()
				wstestutil.WaitSignal(t, "other project and registry reads under held writer", checked)
				if err != nil || otherStore == nil || existingB != otherStore || existingA != nil {
					t.Fatalf("other=%p existingA=%p existingB=%p err=%v", otherStore, existingA, existingB, err)
				}
			}
			release()
			wstestutil.WaitSignal(t, "ordinary open completes after release", done)
			if closeDuringOpen {
				if !errors.Is(openErr, ErrClosed) || opened != nil || r.Existing(dir) != nil {
					t.Fatalf("late open: %p %v", opened, openErr)
				}
			} else if openErr != nil || opened == nil || r.Existing(dir) != opened {
				t.Fatalf("ordinary open: %p %v", opened, openErr)
			}
		})
	}
}

func TestRegistryClosesLateOpenedStore(t *testing.T) {
	r := NewDoStateStores(Options{})
	defer r.Close()
	dir := t.TempDir()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var late *Store
	var err error
	go func() {
		defer close(done)
		_, err = r.getOrOpen(context.Background(), context.Background(), dir, func(dir string) (*Store, error) {
			s, openErr := Open(dir, Options{})
			late = s
			close(entered)
			<-release
			return s, openErr
		})
	}()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "late opener joined", done)
	})
	wstestutil.WaitSignal(t, "store opened before publication", entered)
	r.Close()
	close(release)
	wstestutil.WaitSignal(t, "late store disposed", done)
	if !errors.Is(err, ErrClosed) || late == nil || r.Existing(dir) != nil {
		t.Fatalf("late open: %p %v", late, err)
	}
	if err := late.db.Ping(); err == nil {
		t.Fatal("late SQLite handle leaked")
	}
}

func TestReadCommitProvenanceOccupiedPool(t *testing.T) {
	r := NewDoStateStores(Options{})
	defer r.Close()
	dir := t.TempDir()
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release := onceRelease(func() { conn.Close() })
	defer release()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 300*time.Millisecond))
	defer cancel()
	err = boundedProvenanceCall(t, release, func() error {
		_, err := ReadCommitProvenance(ctx, r, dir, []string{"sha"})
		return err
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("pool acquisition: %v", err)
	}
	var timeout int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("timeout %d: %v", timeout, err)
	}
}

func TestReadCommitProvenanceColdLockedSchema(t *testing.T) {
	dir := t.TempDir()
	s := provenanceStore(t, dir)
	s.Close()
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// DELETE journal plus an exclusive transaction blocks schema reads.
	for _, stmt := range []string{"PRAGMA journal_mode=DELETE", "BEGIN EXCLUSIVE"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	// Force the ordinary read-only mode rather than immutable (which ignores locks).
	if err := os.WriteFile(filepath.Join(dir, DBName)+"-shm", nil, 0600); err != nil {
		t.Fatal(err)
	}
	release := onceRelease(func() { db.Exec("ROLLBACK") })
	defer release()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 300*time.Millisecond))
	defer cancel()
	err = boundedProvenanceCall(t, release, func() error {
		_, err := ReadCommitProvenance(ctx, nil, dir, []string{"sha"})
		return err
	})
	if err == nil {
		t.Fatal("locked schema read unexpectedly succeeded")
	}
}

func TestGetOrOpenBoundedWaitSplitsWaitAndInitBudgets(t *testing.T) {
	t.Run("self_owned_cold_open_ignores_wait_budget", func(t *testing.T) {
		r := NewDoStateStores(Options{})
		defer func() {
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		}()
		dir := t.TempDir()
		waitCtx, waitCancel := context.WithCancel(context.Background())
		waitCancel()
		openCtx, openCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer openCancel()
		s, err := r.GetOrOpenBoundedWait(waitCtx, openCtx, dir)
		if err != nil {
			t.Fatalf("self-owned cold open failed with cancelled waitCtx: %v", err)
		}
		if r.Existing(dir) != s {
			t.Fatalf("Existing=%p, want %p", r.Existing(dir), s)
		}
		// Verify getOrOpen checks openCtx rather than waitCtx when no open is in flight.
		dir2 := t.TempDir()
		var observedDeadline bool
		s2, err := r.getOrOpen(waitCtx, openCtx, dir2, func(d string) (*Store, error) {
			_, observedDeadline = openCtx.Deadline()
			return openStore(openCtx, d, r.opts, CommitProvenanceBusyTimeout, singleAttempt)
		})
		if err != nil || !observedDeadline || s2 == nil {
			t.Fatalf("getOrOpen s2=%p observedDeadline=%v err=%v", s2, observedDeadline, err)
		}
	})

	t.Run("concurrent_ordinary_open_uses_wait_budget", func(t *testing.T) {
		dir := t.TempDir()
		s := provenanceStore(t, dir)
		s.Close()
		release := holdProvenanceWriter(t, filepath.Join(dir, DBName))
		r := NewDoStateStores(Options{})
		t.Cleanup(func() { r.Close() })
		done := make(chan struct{})
		var opened *Store
		var openErr error
		go func() {
			defer close(done)
			opened, openErr = r.GetOrOpen(dir)
		}()
		t.Cleanup(func() {
			release()
			wstestutil.WaitSignal(t, "ordinary open joined", done)
		})
		wstestutil.Wait(t, "ordinary open registered", func() (bool, string) {
			return r.Opening(dir), "waiting for in-flight open"
		})
		waitCtx, waitCancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 300*time.Millisecond))
		defer waitCancel()
		openCtx, openCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer openCancel()
		err := boundedProvenanceCallKeepLock(t, release, func() error {
			_, err := r.GetOrOpenBoundedWait(waitCtx, openCtx, dir)
			return err
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("wait behind ordinary open = %v, want %v", err, context.DeadlineExceeded)
		}
		if r.Existing(dir) != nil || !r.Opening(dir) {
			t.Fatalf("ordinary open should remain in flight: existing=%p opening=%v", r.Existing(dir), r.Opening(dir))
		}
		release()
		wstestutil.WaitSignal(t, "ordinary open completes after release", done)
		if openErr != nil || opened == nil || r.Existing(dir) != opened {
			t.Fatalf("ordinary open: %p %v", opened, openErr)
		}
	})
}
