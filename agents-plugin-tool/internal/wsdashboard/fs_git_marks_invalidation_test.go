package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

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
