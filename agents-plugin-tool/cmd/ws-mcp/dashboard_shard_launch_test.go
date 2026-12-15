package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func mustShardTest(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func runConcurrentShardPins(t *testing.T, ctx context.Context, launch holderLaunch, want wsholdergo.ExecutableIdentity, n int, whilePinned func()) {
	t.Helper()
	var wg sync.WaitGroup
	wg.Add(n)
	ready := make(chan struct{}, n)
	release := make(chan struct{})
	var closeOnce sync.Once
	closeAll := func() { closeOnce.Do(func() { close(release) }) }
	t.Cleanup(func() { closeAll(); wg.Wait() })
	errs := make([]error, n)
	for i := range n {
		go func() {
			defer wg.Done()
			id, rel, err := launch(ctx)
			if err != nil {
				errs[i] = err
				ready <- struct{}{}
				return
			}
			defer rel()
			if id != want {
				errs[i] = fmt.Errorf("got identity %+v, want %+v", id, want)
			}
			ready <- struct{}{}
			<-release
		}()
	}
	for range n {
		wstestutil.WaitSignal(t, "concurrent pin ready", ready)
	}
	if whilePinned != nil {
		whilePinned()
	}
	closeAll()
	wg.Wait()
	for _, err := range errs {
		mustShardTest(t, err)
	}
}

func TestCachedShardLaunchReuseAndInvalidation(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	exePath := filepath.Join(dir, "ws-mcp.exe")
	mustShardTest(t, os.WriteFile(exePath, []byte("v1-payload"), 0o600))

	var curID atomic.Pointer[wsholdergo.ExecutableIdentity]
	curID.Store(&wsholdergo.ExecutableIdentity{Path: exePath, Hash: "h1"})
	var prepareCalls, pinOpens atomic.Int32
	var pubReleased atomic.Bool
	launch := cachedShardLaunch(
		func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
			prepareCalls.Add(1)
			pubReleased.Store(false)
			return *curID.Load(), func() { pubReleased.Store(true) }, nil
		},
		func(path string) (*os.File, error) { pinOpens.Add(1); return os.Open(path) },
	)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	checkLaunch := func(wantHash string, wantPrep, wantPins int32, wantReleased bool) (wsholdergo.ExecutableIdentity, func()) {
		t.Helper()
		id, rel, err := launch(ctx)
		mustShardTest(t, err)
		if id.Hash != wantHash || pubReleased.Load() != wantReleased || prepareCalls.Load() != wantPrep || pinOpens.Load() != wantPins {
			rel()
			t.Fatalf("launch(%s): id=%+v released=%v prepare=%d/%d pin=%d/%d", wantHash, id, pubReleased.Load(), prepareCalls.Load(), wantPrep, pinOpens.Load(), wantPins)
		}
		return id, rel
	}

	// Cold publication stays excluded through the handshake; warm readers share after release.
	id1, rel1 := checkLaunch("h1", 1, 1, false)
	t.Cleanup(rel1)
	rel1()
	if !pubReleased.Load() {
		t.Fatal("cold release retained publisher")
	}
	const workers = 6
	runConcurrentShardPins(t, ctx, launch, id1, workers, nil)
	rel1()
	if prepareCalls.Load() != 1 || pinOpens.Load() != 1+workers {
		t.Fatalf("warm reuse counts: prepare=%d pin=%d, want 1,%d", prepareCalls.Load(), pinOpens.Load(), 1+workers)
	}
	t.Logf("cold+warm(x%d) ops: prepare=%d pin_opens=%d", workers, prepareCalls.Load(), pinOpens.Load())

	// Invalidate on in-place modification and confirm subsequent warm reuse.
	v1Info, err := os.Stat(exePath)
	mustShardTest(t, err)
	mustShardTest(t, os.WriteFile(exePath, []byte("v2-in-place-modified"), 0o600))
	mustShardTest(t, os.Chtimes(exePath, v1Info.ModTime().Add(2*time.Second), v1Info.ModTime().Add(2*time.Second)))
	curID.Store(&wsholdergo.ExecutableIdentity{Path: exePath, Hash: "h2"})
	_, rel2 := checkLaunch("h2", 2, 3+workers, false)
	rel2()
	_, rel2b := checkLaunch("h2", 2, 4+workers, true)
	rel2b()

	// Invalidate on replacement with identical size/mtime but distinct file ID (retired-v2 stays on disk to block inode reuse).
	v2File, err := os.Open(exePath)
	mustShardTest(t, err)
	v2Info, err := v2File.Stat()
	mustShardTest(t, err)
	mustShardTest(t, v2File.Close())
	mustShardTest(t, os.Rename(exePath, filepath.Join(dir, "retired-v2.exe")))
	staging := filepath.Join(dir, "staging-v3.exe")
	mustShardTest(t, os.WriteFile(staging, []byte("v3-in-place-modified"), 0o600))
	mustShardTest(t, os.Chtimes(staging, v2Info.ModTime(), v2Info.ModTime()))
	mustShardTest(t, os.Rename(staging, exePath))
	v3Info, err := os.Stat(exePath)
	mustShardTest(t, err)
	if v3Info.Size() != v2Info.Size() || !v3Info.ModTime().Equal(v2Info.ModTime()) || os.SameFile(v2Info, v3Info) {
		t.Fatalf("replacement setup invalid: size %d/%d mtime %v/%v same=%v", v3Info.Size(), v2Info.Size(), v3Info.ModTime(), v2Info.ModTime(), os.SameFile(v2Info, v3Info))
	}
	curID.Store(&wsholdergo.ExecutableIdentity{Path: exePath, Hash: "h3"})
	_, rel3 := checkLaunch("h3", 3, 6+workers, false)
	rel3()
}

func TestCachedShardLaunchFailuresAndCancellation(t *testing.T) {
	if cachedShardLaunch(nil, os.Open) != nil {
		t.Fatal("cachedShardLaunch(nil, os.Open) != nil")
	}
	dir := wstestutil.CanonicalTempDir(t)
	exePath := filepath.Join(dir, "ws-mcp.exe")
	mustShardTest(t, os.WriteFile(exePath, []byte("ok"), 0o600))
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	boom := errors.New("verify failed")
	var attempt, pinOpens atomic.Int32
	var pubReleased atomic.Bool
	launch := cachedShardLaunch(
		func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
			pubReleased.Store(false)
			rel := func() { pubReleased.Store(true) }
			switch attempt.Add(1) {
			case 1:
				return wsholdergo.ExecutableIdentity{}, rel, boom
			case 2:
				return wsholdergo.ExecutableIdentity{Path: exePath}, rel, nil
			default:
				return wsholdergo.ExecutableIdentity{Path: exePath, Hash: "ok"}, rel, nil
			}
		},
		func(path string) (*os.File, error) { pinOpens.Add(1); return os.Open(path) },
	)
	if _, _, err := launch(ctx); !errors.Is(err, boom) || !pubReleased.Load() || pinOpens.Load() != 0 {
		t.Fatalf("prepare error: err=%v released=%v pin=%d", err, pubReleased.Load(), pinOpens.Load())
	}
	if _, _, err := launch(ctx); err == nil || !pubReleased.Load() || pinOpens.Load() != 0 {
		t.Fatalf("missing identity: err=%v released=%v pin=%d", err, pubReleased.Load(), pinOpens.Load())
	}
	id, rel, err := launch(ctx)
	mustShardTest(t, err)
	rel()
	if id.Hash != "ok" || pinOpens.Load() != 1 {
		t.Fatalf("recovery launch: id=%+v pin=%d", id, pinOpens.Load())
	}

	var cancelPrepares atomic.Int32
	entered := make(chan struct{})
	var enteredOnce sync.Once
	cancelLaunch := cachedShardLaunch(
		func(pctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
			if cancelPrepares.Add(1) == 1 {
				enteredOnce.Do(func() { close(entered) })
				<-pctx.Done()
				return wsholdergo.ExecutableIdentity{}, func() {}, pctx.Err()
			}
			return wsholdergo.ExecutableIdentity{Path: exePath, Hash: "after-cancel"}, func() {}, nil
		},
		os.Open,
	)
	preCtx, preCancel := context.WithCancel(context.Background())
	preCancel()
	if _, _, err := cancelLaunch(preCtx); !errors.Is(err, context.Canceled) || cancelPrepares.Load() != 0 {
		t.Fatalf("pre-canceled: err=%v prepares=%d", err, cancelPrepares.Load())
	}

	leaderCtx, leaderCancel := context.WithCancel(ctx)
	defer leaderCancel()
	var leaderErr, waiterErr error
	var waiterID wsholdergo.ExecutableIdentity
	leaderDone, waiterDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(leaderDone)
		_, r, err := cancelLaunch(leaderCtx)
		if r != nil {
			r()
		}
		leaderErr = err
	}()
	wstestutil.WaitSignal(t, "leader entered prepare", entered)
	waiterCtx := &shardDoneContext{Context: ctx, observed: make(chan struct{})}
	go func() {
		defer close(waiterDone)
		var r func()
		waiterID, r, waiterErr = cancelLaunch(waiterCtx)
		if r != nil {
			r()
		}
	}()
	wstestutil.WaitSignal(t, "waiter joined active refresh", waiterCtx.observed)
	leaderCancel()
	wstestutil.WaitSignal(t, "leader cancel return", leaderDone)
	wstestutil.WaitSignal(t, "waiter recovery return", waiterDone)
	if !errors.Is(leaderErr, context.Canceled) || waiterErr != nil || waiterID.Hash != "after-cancel" {
		t.Fatalf("cancel recovery: leaderErr=%v waiterID=%+v waiterErr=%v", leaderErr, waiterID, waiterErr)
	}
}

// shardDoneContext signals evaluation of a cancellation select.
type shardDoneContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (c *shardDoneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.observed) })
	return c.Context.Done()
}
