package mcp

import (
	"context"
	"hash/fnv"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sessionKeyShardMu(t *testing.T, d sessionDirs, key string) *sync.Mutex {
	t.Helper()
	root, err := canonicalSessionDirsRoot(d)
	if err != nil {
		t.Fatalf("canonicalSessionDirsRoot: %v", err)
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(root))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(key))
	return &sessionKeyMu[h.Sum32()%sessionKeyLockShards]
}

// TestTouchConcurrentExpiredEntryStatsOnce pins that concurrent unlocked
// callers hitting one expired entry run a single SQLite touch: the first
// claims the window under touchMu, the rest see it warm.
func TestTouchConcurrentExpiredEntryStatsOnce(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }
	key, err := s.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.dirs()
	if err != nil {
		t.Fatal(err)
	}
	old := now.Add(-3 * touchGuardWindow)
	sessionTestSetTouched(t, s, key, old)
	sessionTestExec(t, s, key, `
		CREATE TABLE test_touch_events (seq INTEGER PRIMARY KEY AUTOINCREMENT, touched_at INTEGER);
		CREATE TRIGGER test_touch_counter AFTER UPDATE OF last_touched_at ON sessions
		BEGIN
			INSERT INTO test_touch_events (touched_at) VALUES (NEW.last_touched_at);
		END;`)

	const callers = 16
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(callers)
	done.Add(callers)
	for range callers {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			s.touch(d, key)
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()

	var updates int
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		return db.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM test_touch_events`).Scan(&updates)
	}); err != nil {
		t.Fatalf("count touch updates: %v", err)
	}
	if updates != 1 {
		t.Fatalf("%d concurrent touches of one expired entry ran %d SQLite updates, want 1", callers, updates)
	}
	if got := sessionTestTouched(t, s, key); !got.Equal(now) {
		t.Fatalf("last_touched_at = %v, want %v", got, now)
	}
	// A failed touch (missing row) must not leave a claim that suppresses retry.
	s.clearLastTouched(key)
	missing := "missing-key-00"
	s.touch(d, missing)
	s.touchMu.Lock()
	_, claimed := s.lastTouched[missing]
	s.touchMu.Unlock()
	if claimed {
		t.Fatal("a touch that found no session row left its claim behind")
	}
}

func TestResolveSessionLookupSerializesReadAndTouch(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	old := now.Add(-2 * touchGuardWindow)
	sessionTestSetTouched(t, s.sessions, key, old)

	shardMu := sessionKeyShardMu(t, d, key)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	reads := 0
	s.sessions.now = func() time.Time {
		reads++
		if reads == 1 {
			if shardMu.TryLock() {
				shardMu.Unlock()
				t.Fatal("identity read and touch did not hold per-key mutex")
			}
			close(entered)
			<-release
			return now
		}
		return now.Add(time.Minute)
	}

	type lookupResult struct {
		ctx sessionContext
		err error
	}
	lookupDone := make(chan lookupResult, 1)
	go func() {
		ctx, err := s.resolveSession(sessionAccess{mode: sessionAccessLookup, key: key})
		lookupDone <- lookupResult{ctx: ctx, err: err}
	}()
	wstestutil.WaitSignal(t, "lookup entered serialized touch", entered)

	mutatedDone := make(chan error, 1)
	go func() {
		mutatedDone <- s.sessions.mutateRecord(key, partKey, func(r *sessionRecord) error {
			r.Root = "/mutated"
			return nil
		})
	}()

	unblock()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	var got lookupResult
	select {
	case got = <-lookupDone:
	case <-timer.C:
		t.Fatal("timed out waiting for resolveSession")
	}
	var mutErr error
	select {
	case mutErr = <-mutatedDone:
	case <-timer.C:
		t.Fatal("timed out waiting for mutateRecord")
	}
	if mutErr != nil {
		t.Fatalf("mutateRecord: %v", mutErr)
	}
	if got.err != nil || !got.ctx.found || got.ctx.root != root {
		t.Fatalf("lookup = %+v, %v; want found root %q", got.ctx, got.err, root)
	}
	if row := sessionTestRow(t, s.sessions, key); row.root != "/mutated" {
		t.Fatalf("post-lookup mutation root = %q, want /mutated", row.root)
	}
	if touched := sessionTestTouched(t, s.sessions, key); touched.Before(now) {
		t.Fatalf("serialized read left last_touched_at at %v, want >= %v", touched, now)
	}
}
