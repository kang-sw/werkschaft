package mcp

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestDashboardSourceIndexedLookupConcurrentAndMutexFree verifies concurrent
// known/missing indexed reply-id lookups on the bound shared sessions.db,
// proves DashboardSessionSource.mu stays free while a DB query is in flight,
// and confirms zero legacy directory re-scans after import completes (even with
// stale legacy files on disk).
func TestDashboardSourceIndexedLookupConcurrentAndMutexFree(t *testing.T) {
	root, d := newSessionDBTestDirs(t)
	t.Setenv("WS_CACHE_HOME", root)

	knownSplitKey := "source-known-split"
	knownSingleKey := "source-known-single"
	staleSplitKey := "source-stale-split"
	staleSingleKey := "source-stale-single"
	missingReply := "nonexistent-reply-id"

	now := time.Now()
	writeSplitFixtureFile(t, d, knownSplitKey, "key.json", []byte(`{"schema_version":2,"root":"/w/split","scope":"lead"}`), now)
	writeSingleLegacyFixtureFile(t, d, knownSingleKey, []byte(`{"schema_version":1,"root":"/w/single","scope":"lead"}`), now)

	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(root); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	if err := caches.ImportSessions(context.Background()); err != nil {
		t.Fatalf("ImportSessions: %v", err)
	}

	// Stale legacy files remaining or appearing after import_complete = 1 must
	// never trigger a legacy re-scan or surface on reply-id lookups.
	writeSplitFixtureFile(t, d, staleSplitKey, "key.json", []byte(`{"schema_version":2,"root":"/w/stale-split","scope":"lead"}`), now)
	writeSingleLegacyFixtureFile(t, d, staleSingleKey, []byte(`{"schema_version":1,"root":"/w/stale-single","scope":"lead"}`), now)

	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)

	knownSplitReply := wsmailbox.ReplyID(knownSplitKey)
	knownSingleReply := wsmailbox.ReplyID(knownSingleKey)
	staleSplitReply := wsmailbox.ReplyID(staleSplitKey)
	staleSingleReply := wsmailbox.ReplyID(staleSingleKey)

	beforeIO := wsstate.FileIOCounters()
	const workers = 8
	const iters = 4
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters*5)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				retry := i%2 == 1
				if keys, err := src.keysFor(d, knownSplitReply, retry); err != nil || !reflect.DeepEqual(keys, []string{knownSplitKey}) {
					errCh <- fmt.Errorf("keysFor(knownSplit, retry=%v) = (%v, %v)", retry, keys, err)
					return
				}
				if keys, err := src.keysFor(d, knownSingleReply, retry); err != nil || !reflect.DeepEqual(keys, []string{knownSingleKey}) {
					errCh <- fmt.Errorf("keysFor(knownSingle, retry=%v) = (%v, %v)", retry, keys, err)
					return
				}
				if keys, err := src.keysFor(d, missingReply, retry); err != nil || len(keys) != 0 {
					errCh <- fmt.Errorf("keysFor(missing, retry=%v) = (%v, %v)", retry, keys, err)
					return
				}
				if keys, err := src.keysFor(d, staleSplitReply, retry); err != nil || len(keys) != 0 {
					errCh <- fmt.Errorf("keysFor(staleSplit, retry=%v) = (%v, %v)", retry, keys, err)
					return
				}
				if keys, err := src.keysFor(d, staleSingleReply, retry); err != nil || len(keys) != 0 {
					errCh <- fmt.Errorf("keysFor(staleSingle, retry=%v) = (%v, %v)", retry, keys, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	assertKeysForLeavesSourceMutexFree(t, caches, src, d, knownSplitReply, []string{knownSplitKey})
	assertKeysForLeavesSourceMutexFree(t, caches, src, d, missingReply, nil)

	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("post-import keysFor touched legacy session files: delta=%d", delta)
	}
}

func assertKeysForLeavesSourceMutexFree(t *testing.T, caches *SessionRecordCaches, src *DashboardSessionSource, d sessionDirs, replyID string, wantKeys []string) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	connHeld := make(chan struct{})
	releaseConn := make(chan struct{})
	holderDone := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseConn) }) }
	t.Cleanup(func() {
		release()
		cancel()
		<-holderDone
	})

	var holderErr error
	go func() {
		defer close(holderDone)
		holderErr = caches.withSessionDB(d, func(db *sessionDB) error {
			conn, err := db.db.Conn(ctx)
			if err != nil {
				return err
			}
			defer conn.Close()
			close(connHeld)
			select {
			case <-releaseConn:
			case <-ctx.Done():
			}
			return nil
		})
	}()
	wstestutil.WaitSignal(t, "hold shared sessionDB connection", connHeld)

	var beforeWait int64
	if err := caches.withSessionDB(d, func(db *sessionDB) error {
		beforeWait = db.db.Stats().WaitCount
		return nil
	}); err != nil {
		release()
		t.Fatalf("read sessionDB WaitCount: %v", err)
	}

	lookupDone := make(chan struct{})
	t.Cleanup(func() {
		release()
		cancel()
		<-lookupDone
	})
	var gotKeys []string
	var gotErr error
	go func() {
		defer close(lookupDone)
		gotKeys, gotErr = src.keysFor(d, replyID, false)
	}()

	wstestutil.Wait(t, "keysFor blocked on shared sessionDB query", func() (bool, string) {
		var waitCount int64
		if err := caches.withSessionDB(d, func(db *sessionDB) error {
			waitCount = db.db.Stats().WaitCount
			return nil
		}); err != nil {
			return false, err.Error()
		}
		return waitCount > beforeWait, fmt.Sprintf("waitCount=%d before=%d", waitCount, beforeWait)
	})

	if !src.mu.TryLock() {
		release()
		t.Fatalf("DashboardSessionSource.mu held during DB query for %q", replyID)
	}
	src.mu.Unlock()
	src.ForgetSession("unrelated-reply")

	release()
	wstestutil.WaitSignal(t, "shared sessionDB connection release", holderDone)
	if holderErr != nil {
		t.Fatalf("sessionDB holder: %v", holderErr)
	}
	wstestutil.WaitSignal(t, "keysFor completion after DB release", lookupDone)
	if gotErr != nil {
		t.Fatalf("keysFor(%q): %v", replyID, gotErr)
	}
	if !reflect.DeepEqual(gotKeys, wantKeys) {
		t.Fatalf("keysFor(%q) = %v, want %v", replyID, gotKeys, wantKeys)
	}
}

// TestDashboardSourceReadsSessionsConcurrently runs the daemon index's
// re-reads of two sessions through the real source at once (the index
// re-reads sessions in parallel), for the race detector.
func TestDashboardSourceReadsSessionsConcurrently(t *testing.T) {
	dir := dashboardSessionEnv(t)
	startFakeDaemon(t, dir, http.StatusNoContent, false)
	var projects []string
	var ids []string
	for i := 0; i < 2; i++ {
		s, key, loginRoot := dashboardSessionServer(t, dashboardGitRoot(t), true)
		if resp := dashCall(t, s, "todo.add", map[string]any{"session_key": key, "key": "step", "title": "a step"}); isToolError(resp) {
			t.Fatalf("todo.add: %s", resp)
		}
		projects = append(projects, loginRoot)
		ids = append(ids, wsmailbox.ReplyID(key))
	}
	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: dir, Source: NewDashboardSessionSource()})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			idx.Refresh()
		}()
		for j := range ids {
			idx.Nudge(ids[j], projects[j])
		}
	}
	wg.Wait()
	idx.Settle()
	if got := idx.Sessions(); len(got) != 2 {
		t.Fatalf("index = %+v, want both sessions", got)
	}
}
