package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Synthetic loaders have no directory to open and no Git processes to cancel.
func (c *fsGitMarksCache) get(ctx context.Context, key fsGitMarksKey, load func() ([]byte, bool, error)) ([]byte, error) {
	return c.getWithDiscard(ctx, key, load, func() {})
}

func (c *fsGitMarksCache) getWithDiscard(ctx context.Context, key fsGitMarksKey, load func() ([]byte, bool, error), discard func()) ([]byte, error) {
	return c.getChecked(ctx, key, c.currentGeneration(), func(context.Context) ([]byte, bool, error) { return load() }, discard)
}

func TestFSGitMarksCacheInvalidatedFlight(t *testing.T) {
	var c fsGitMarksCache
	key := fsGitMarksKey{full: "same"}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "old flight joined", done) })
	go func() {
		defer close(done)
		_, _ = c.get(context.Background(), key, func() ([]byte, bool, error) {
			close(entered)
			<-release
			return []byte("old"), true, nil
		})
	}()
	wstestutil.WaitSignal(t, "old flight started", entered)
	c.invalidateAll()
	// A new-generation flight must not join the old work.
	raw, err := c.get(context.Background(), key, func() ([]byte, bool, error) { return []byte("new"), true, nil })
	if err != nil || string(raw) != "new" {
		t.Fatalf("new generation: %q %v", raw, err)
	}
	unblock()
	wstestutil.WaitSignal(t, "old flight finished", done)
	raw, err = c.get(context.Background(), key, func() ([]byte, bool, error) { return nil, false, fmt.Errorf("new result was lost") })
	if err != nil || string(raw) != "new" {
		t.Fatalf("stale flight replaced new cache: %q %v", raw, err)
	}
}

// Park repeated loads of one key across invalidations, then fill the remaining
// slots with distinct live keys. The original readers must still finish.
func saturateFSGitMarks(t *testing.T, ctx context.Context, c *fsGitMarksCache, stale fsGitMarksKey) func() {
	t.Helper()
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	for i := range fsGitMarksMaxWorkers {
		key := fsGitMarksKey{full: "same"}
		if i < 2 {
			c.invalidateAll()
		} else {
			key.full = fmt.Sprint(i)
		}
		if i == fsGitMarksMaxWorkers-1 {
			if _, err := c.get(ctx, stale, func() ([]byte, bool, error) { return []byte("stale"), true, nil }); err != nil {
				t.Fatal(err)
			}
		}
		entered, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			raw, err := c.get(ctx, key, func() ([]byte, bool, error) {
				close(entered)
				<-release
				return []byte(key.full), true, nil
			})
			if err != nil || string(raw) != key.full {
				t.Errorf("original reader %q: %q %v", key.full, raw, err)
			}
		}()
		t.Cleanup(func() {
			unblock()
			wstestutil.WaitSignal(t, "original reader completed", done)
		})
		wstestutil.WaitSignal(t, "Git marks worker admitted", entered)
	}
	return unblock
}

type fsGitMarksWaitContext struct {
	context.Context
	waiting func()
}

func (c fsGitMarksWaitContext) Done() <-chan struct{} {
	c.waiting()
	return c.Context.Done()
}

func TestFSGitMarksCacheCapacity(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	t.Cleanup(cancel)
	now := time.Unix(100, 0)
	c := fsGitMarksCache{now: func() time.Time { return now }}
	stale := fsGitMarksKey{full: "stale"}
	unblock := saturateFSGitMarks(t, ctx, &c, stale)
	now = now.Add(fsGitMarksRefreshAfter)
	var loads, discards atomic.Int32
	load := func() ([]byte, bool, error) {
		loads.Add(1)
		return []byte("new"), true, nil
	}
	discard := func() { discards.Add(1) }
	raw, err := c.getWithDiscard(ctx, stale, load, discard)
	if err != nil || string(raw) != "stale" || discards.Load() != 1 {
		t.Fatalf("saturated stale hit: %q %v discards=%d", raw, err, discards.Load())
	}

	key := fsGitMarksKey{full: "cold"}
	var readers []chan struct{}
	for range 2 {
		waiting, done := make(chan struct{}), make(chan struct{})
		reader := fsGitMarksWaitContext{ctx, sync.OnceFunc(func() { close(waiting) })}
		go func() {
			defer close(done)
			raw, err := c.getWithDiscard(reader, key, load, discard)
			if err != nil || string(raw) != "new" {
				t.Errorf("cold read: %q %v", raw, err)
			}
		}()
		t.Cleanup(func() {
			unblock()
			wstestutil.WaitSignal(t, "cold reader joined", done)
		})
		wstestutil.WaitSignal(t, "cold handler waiting", waiting)
		readers = append(readers, done)
	}
	c.mu.Lock()
	saturated := c.active == fsGitMarksMaxWorkers && c.capacity != nil && c.flights[key] == nil && c.flights[stale] == nil
	c.mu.Unlock()
	if !saturated || loads.Load() != 0 {
		t.Fatal("saturation admitted a worker or queued a flight")
	}
	unblock()
	for _, done := range readers {
		wstestutil.WaitSignal(t, "cold read after capacity release", done)
	}
	if loads.Load() != 1 || discards.Load() != 2 {
		t.Fatalf("after release: loads=%d discards=%d", loads.Load(), discards.Load())
	}
}

func TestFSGitMarksCacheColdCancellation(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	t.Cleanup(cancel)
	var c fsGitMarksCache
	saturateFSGitMarks(t, ctx, &c, fsGitMarksKey{full: "primed"})
	for _, want := range []error{context.Canceled, errFSGitMarksInvalidated} {
		request, stop := context.WithCancel(ctx)
		waiting, done := make(chan struct{}), make(chan struct{})
		var loads, discards atomic.Int32
		go func() {
			defer close(done)
			reader := fsGitMarksWaitContext{request, sync.OnceFunc(func() { close(waiting) })}
			raw, err := c.getWithDiscard(reader, fsGitMarksKey{full: "cold"}, func() ([]byte, bool, error) {
				loads.Add(1)
				return []byte("obsolete"), true, nil
			}, func() { discards.Add(1) })
			if err != want || raw != nil {
				t.Errorf("waiting reader: %q %v, want %v", raw, err, want)
			}
		}()
		t.Cleanup(func() {
			stop()
			wstestutil.WaitSignal(t, "cold handler joined", done)
		})
		wstestutil.WaitSignal(t, "handler reached capacity wait", waiting)
		if want == context.Canceled {
			stop()
		} else {
			c.invalidateAll()
		}
		wstestutil.WaitSignal(t, "cold wait ended before slot release", done)
		if loads.Load() != 0 || discards.Load() != 1 {
			t.Fatalf("loads=%d discards=%d", loads.Load(), discards.Load())
		}
	}
}

func TestFSGitMarksCacheShutdown(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	c := &d.fsGitMarks
	key := fsGitMarksKey{full: "detached"}
	ctx, cancel := wstestutil.WaitContext(t)
	reader, stop := context.WithCancel(ctx)
	entered, done := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var worker context.Context
	go func() {
		defer close(done)
		_, err := c.getChecked(reader, key, c.currentGeneration(), func(lifetime context.Context) ([]byte, bool, error) {
			worker = lifetime
			close(entered)
			<-release
			return []byte("old"), true, nil
		}, func() { t.Error("winning directory discarded") })
		if err != context.Canceled {
			t.Errorf("viewer cancellation: %v", err)
		}
	}()
	t.Cleanup(func() {
		stop()
		unblock()
		cancel()
		wstestutil.WaitSignal(t, "viewer joined", done)
		wstestutil.WaitSignal(t, "workers joined", c.beginClose())
	})
	wstestutil.WaitSignal(t, "worker entered", entered)
	stop()
	wstestutil.WaitSignal(t, "viewer returned", done)
	c.invalidateAll()
	if worker.Err() != nil {
		t.Fatal("viewer cancellation or invalidation cancelled shared Git work")
	}
	go d.Close()
	wstestutil.WaitSignal(t, "daemon cancelled detached worker", worker.Done())
	drained := c.beginClose()
	select {
	case <-drained:
		t.Fatal("drain finished before detached worker")
	default:
	}
	discards := 0
	_, err := c.getWithDiscard(ctx, key, func() ([]byte, bool, error) {
		t.Error("worker admitted during shutdown")
		return nil, false, nil
	}, func() { discards++ })
	if err != context.Canceled || discards != 1 {
		t.Fatalf("closed cache: %v discards=%d", err, discards)
	}
	unblock()
	wstestutil.WaitSignal(t, "detached worker drained", drained)
	wstestutil.WaitSignal(t, "daemon shutdown", d.Done())
}

func TestFSGitMarksPreviouslyAllowedCache(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	setupOverlayRepo(t, f.project)
	path := "/s/" + LocalBrowseAnchor + "/fs/git-marks?root=" + url.QueryEscape(f.project)
	w := serve(f.d, local, "GET", path, "")
	var a fsGitMarksAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil || !a.GitAllowed || len(a.Marks) == 0 {
		t.Fatalf("allowed prime: %d %s", w.Code, w.Body)
	}
	key := fsGitMarksKey{full: f.project, local: true, session: false}
	f.d.fsGitMarks.mu.Lock()
	cached := f.d.fsGitMarks.entries[key] != nil
	f.d.fsGitMarks.mu.Unlock()
	if !cached {
		t.Fatal("allowed request did not populate cache")
	}
	// Remove the registration through the index's synchronous publication path.
	// Browsing remains admitted via the local-only anchor, but Git trust is gone.
	for _, session := range f.d.index.Sessions() {
		if session.Project == f.project {
			f.d.index.apply(session.ReplyID, nil)
		}
	}
	if f.d.listingGitAllowed(f.project) {
		t.Fatal("fixture retained Git trust")
	}
	marker := sentinelGit(t)
	w = serve(f.d, local, "GET", path, "")
	a = fsGitMarksAnswer{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.GitAllowed || a.Repo || len(a.Marks) != 0 || len(a.Deleted) != 0 {
		t.Fatalf("untrusted cached answer: %d %s", w.Code, w.Body)
	}
	// The cached local answer cannot admit a LAN viewer to a foreign root.
	w = serve(f.d, lan, "GET", path, "")
	if w.Code != 404 {
		t.Fatalf("LAN root admission: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("disallowed request ran Git: %v", err)
	}
}

func TestFSGitMarksGitActionFencesStaleRefresh(t *testing.T) {
	for _, boundary := range []string{"entry", "release"} {
		t.Run(boundary, func(t *testing.T) {
			var d Daemon
			c := &d.fsGitMarks
			key := fsGitMarksKey{full: "repo"}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			begin := func() func() {
				t.Helper()
				release, ok := d.beginGitAction(key.full)
				if !ok {
					t.Fatal("Git action refused")
				}
				return release
			}
			var finish func()
			if boundary == "release" {
				finish = begin()
			}
			now := time.Unix(100, 0)
			c.now = func() time.Time { return now }
			if _, err := c.get(ctx, key, func() ([]byte, bool, error) { return []byte("before"), true, nil }); err != nil {
				t.Fatal(err)
			}
			now = now.Add(time.Second)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			raw, err := c.get(ctx, key, func() ([]byte, bool, error) {
				close(entered)
				<-release
				return []byte("obsolete"), true, nil
			})
			wstestutil.WaitSignal(t, "stale refresh running", entered)
			c.mu.Lock()
			old := c.flights[key]
			c.mu.Unlock()
			defer func() {
				unblock()
				wstestutil.WaitSignal(t, "old refresh joined", old.done)
			}()
			if err != nil || string(raw) != "before" {
				t.Fatalf("stale answer: %q %v", raw, err)
			}
			if boundary == "entry" {
				finish = begin()
				defer finish()
			} else {
				finish()
			}
			c.mu.Lock()
			fenced := c.generation != old.generation && c.entries[key] == nil && c.flights[key] == nil && c.bytes == 0
			c.mu.Unlock()
			if !fenced {
				t.Fatal("Git action retained old entry or flight")
			}
			unblock()
			wstestutil.WaitSignal(t, "obsolete refresh finished", old.done)
			raw, err = c.get(ctx, key, func() ([]byte, bool, error) { return []byte("after"), true, nil })
			if err != nil || string(raw) != "after" {
				t.Fatalf("obsolete refresh repopulated cache: %q %v", raw, err)
			}
		})
	}
}
