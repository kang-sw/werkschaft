package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func gitOverlay(t *testing.T, f *pageFixture, v viewer, query string) fsGitMarksAnswer {
	t.Helper()
	w := serve(f.d, v, http.MethodGet, "/s/livesession/fs/git-marks?"+query, "")
	var a fsGitMarksAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		t.Fatalf("overlay: %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	return a
}

func sentinelGit(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Git sentinel requires shell")
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "executed")
	script := filepath.Join(bin, "git")
	writeFile(t, script, "#!/bin/sh\nprintf executed >> '"+strings.ReplaceAll(marker, "'", "'\\''")+"'\nexit 1\n")
	if err := os.Chmod(script, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}
func TestFSGitMarksPendingNoGit(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	writeFile(t, filepath.Join(f.project, ".git", "config"), "")
	marker := sentinelGit(t)
	for _, v := range []viewer{local, lan} {
		a := boundaryList(t, f, v, "livesession", "marks=0")
		if !a.MarksPending {
			t.Fatal("pending absent")
		}
		assertNoListingGit(t, a)
		found := false
		for _, e := range a.Entries {
			if e.Name == ".git" {
				found = e.Ignored
			}
		}
		if !found {
			t.Fatal(".git not ignored")
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("git launched: %v", err)
	}
}

func setupOverlayRepo(t *testing.T, root string) {
	t.Helper()
	gitRun(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, ".gitignore"), "*.log\n")
	for _, name := range []string{"modified", "deleted", "nested/tracked", "clean"} {
		writeFile(t, filepath.Join(root, name), "base\n")
	}
	gitRun(t, root, "add", ".")
	gitRun(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
	writeFile(t, filepath.Join(root, "modified"), "changed\n")
	writeFile(t, filepath.Join(root, "added"), "added\n")
	gitRun(t, root, "add", "added")
	writeFile(t, filepath.Join(root, "untracked"), "new\n")
	writeFile(t, filepath.Join(root, "ignored.log"), "ignored\n")
	writeFile(t, filepath.Join(root, "nested/tracked"), "modified\n")
	if err := os.Remove(filepath.Join(root, "deleted")); err != nil {
		t.Fatal(err)
	}
}
func mergeOverlay(a fsListAnswer, b fsGitMarksAnswer) ([]fsEntry, bool) {
	entries := append([]fsEntry(nil), a.Entries...)
	for i := range entries {
		m := b.Marks[entries[i].Name]
		entries[i].Status = m.Status
		entries[i].Ignored = m.Ignored
	}
	entries = append(entries, b.Deleted...)
	sortEntries(entries)
	more := a.More || b.More || len(entries) > b.Limit
	if len(entries) > b.Limit {
		entries = entries[:b.Limit]
	}
	return entries, more
}
func TestFSGitMarksParity(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	setupOverlayRepo(t, f.project)
	for _, v := range []viewer{local, lan} {
		for _, query := range []string{"", "dir=nested"} {
			full := boundaryList(t, f, v, "livesession", query)
			pending := boundaryList(t, f, v, "livesession", query+"&marks=0")
			overlay := gitOverlay(t, f, v, query)
			entries, more := mergeOverlay(pending, overlay)
			if !overlay.GitAllowed || overlay.Repo != full.Repo || more != full.More || !reflect.DeepEqual(entries, full.Entries) {
				t.Fatalf("parity %s:\n%+v\n%+v\n%+v", query, full, entries, overlay)
			}
		}
	}
	// Nonzero values must preserve legacy JSON byte for byte.
	for _, q := range []string{"marks=1", "marks=false", "marks="} {
		old := serve(f.d, local, "GET", "/s/livesession/fs/list", "")
		other := serve(f.d, local, "GET", "/s/livesession/fs/list?"+q, "")
		if old.Body.String() != other.Body.String() {
			t.Fatalf("legacy bytes changed for %s", q)
		}
	}
	// The same absolute path with another root gets request-relative Dir.
	a := gitOverlay(t, f, local, "root="+url.QueryEscape(filepath.Join(f.project, "nested")))
	if a.Dir != "" {
		t.Fatalf("cached relative dir leaked: %q", a.Dir)
	}
}

func TestFSGitMarksAuthorizationBeforeCache(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, lan := fsViewers(t, f)
	outside := wstestutil.CanonicalTempDir(t)
	// Every lookup samples the cache clock, even on a hit. Age the poisoned
	// value into the refresh window so a lookup could also start Git.
	var lookups atomic.Int32
	var age atomic.Int64
	f.d.fsGitMarks.now = func() time.Time {
		lookups.Add(1)
		return time.Unix(100, age.Load())
	}
	key := fsGitMarksKey{filepath.Clean(outside), true, false}
	poison := []byte(`{"dir":"","gitAllowed":true,"repo":true,"marks":{"secret":{"st":"M"}},"deleted":[],"limit":2000}`)
	if _, err := f.d.fsGitMarks.get(context.Background(), key, func() ([]byte, bool, error) { return poison, true, nil }); err != nil {
		t.Fatal(err)
	}
	age.Store(int64(time.Second))
	lookups.Store(0)
	var marker string
	if runtime.GOOS != "windows" {
		marker = sentinelGit(t)
	}
	a := gitOverlay(t, f, local, "root="+url.QueryEscape(outside))
	if a.GitAllowed || a.Repo || len(a.Marks) != 0 || a.Marks == nil || a.Deleted == nil {
		t.Fatalf("authorization leaked cache: %+v", a)
	}
	w := serve(f.d, lan, "GET", "/s/livesession/fs/git-marks?root="+url.QueryEscape(outside), "")
	if w.Code != 404 {
		t.Fatalf("LAN foreign root: %d", w.Code)
	}
	for _, path := range []string{"/s/unknownsession/fs/git-marks", "/s/livesession/fs/git-marks?dir=.."} {
		if w := serve(f.d, lan, "GET", path, ""); w.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d", path, w.Code)
		}
	}
	if lookups.Load() != 0 {
		t.Fatalf("unauthorized requests touched cache clock %d times", lookups.Load())
	}
	if marker != "" {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("unauthorized git: %v", err)
		}
	}
}

func TestFSGitMarksCap(t *testing.T) {
	f := startPageFixture(t, lanMode)
	local, _ := fsViewers(t, f)
	gitRun(t, f.project, "init", "-q")
	// Tracked deleted entries sort before enough live entries to cross the cap.
	for i := 0; i < fsListMax+10; i++ {
		writeFile(t, filepath.Join(f.project, fmt.Sprintf("a%04d", i)), "a")
	}
	gitRun(t, f.project, "add", ".")
	gitRun(t, f.project, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "base")
	for i := 0; i < fsListMax+10; i++ {
		if err := os.Remove(filepath.Join(f.project, fmt.Sprintf("a%04d", i))); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < fsListMax+10; i++ {
		writeFile(t, filepath.Join(f.project, fmt.Sprintf("z%04d", i)), "z")
	}
	full := boundaryList(t, f, local, "livesession", "")
	pending := boundaryList(t, f, local, "livesession", "marks=0")
	overlay := gitOverlay(t, f, local, "")
	entries, more := mergeOverlay(pending, overlay)
	if !more || !overlay.More || len(overlay.Deleted) > fsListMax || !reflect.DeepEqual(entries, full.Entries) || more != full.More {
		t.Fatalf("cap merge: entries=%d full=%d deleted=%d more=%v/%v", len(entries), len(full.Entries), len(overlay.Deleted), more, full.More)
	}
}

func TestFSGitMarksCacheExpiryAndBounds(t *testing.T) {
	if fsGitMarksMaxEntries != 64 || fsGitMarksMaxBytes != 4<<20 {
		t.Fatalf("cache bounds: %d entries, %d bytes", fsGitMarksMaxEntries, fsGitMarksMaxBytes)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var age atomic.Int64
	c := fsGitMarksCache{now: func() time.Time { return time.Unix(100, age.Load()) }}
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	load := func() ([]byte, bool, error) {
		n := calls.Add(1)
		if n == 2 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		return []byte(fmt.Sprint(n)), true, nil
	}
	key := fsGitMarksKey{full: "repo"}
	getRepo := func(want string) {
		t.Helper()
		raw, err := c.get(ctx, key, load)
		if err != nil || string(raw) != want {
			t.Fatalf("age %s: got %q, %v, want %q", time.Duration(age.Load()), raw, err, want)
		}
	}
	getRepo("1")
	age.Store(int64(time.Second - 1))
	getRepo("1")
	c.mu.Lock()
	early := c.flights[key] != nil
	c.mu.Unlock()
	if early || calls.Load() != 1 {
		t.Fatal("refresh before one second")
	}

	age.Store(int64(time.Second))
	getRepo("1")
	wstestutil.WaitSignal(t, "background refresh entered", entered)
	c.mu.Lock()
	refresh := c.flights[key]
	c.mu.Unlock()
	defer func() {
		cancel()
		wstestutil.WaitSignal(t, "background refresh joined", refresh.done)
	}()
	age.Store(int64(3*time.Second - 1))
	getRepo("1")

	// At exactly three seconds the same flight must supply the answer.
	age.Store(int64(3 * time.Second))
	// The losing request discards its directory after joining the flight.
	// Cancel there while the stale refresh still owns its own directory.
	waiter, stop := context.WithCancel(ctx)
	defer stop()
	if raw, err := c.getWithDiscard(waiter, key, load, stop); err != context.Canceled || raw != nil {
		t.Fatalf("cancelled hard read: %q %v", raw, err)
	}
	done := make(chan struct{})
	var hard []byte
	var hardErr error
	go func() {
		defer close(done)
		hard, hardErr = c.get(ctx, key, load)
	}()
	defer func() {
		cancel()
		wstestutil.WaitSignal(t, "hard read finished", done)
	}()
	wstestutil.Wait(t, "hard read joined refresh", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		f := c.flights[key]
		return f == refresh && f.waiters == 2, fmt.Sprintf("calls=%d", calls.Load())
	})
	close(release)
	wstestutil.WaitSignal(t, "hard read received refresh", done)
	if hardErr != nil || string(hard) != "2" || calls.Load() != 2 {
		t.Fatalf("hard read: %q %v, calls=%d", hard, hardErr, calls.Load())
	}
	getRepo("2")
	if c.bytes != len("2") || c.lru.Len() != 1 || len(c.entries) != 1 {
		t.Fatal("refresh double-counted the original entry")
	}
	c.invalidateAll()
	getRepo("3")

	get := func(name string, repo bool) string {
		t.Helper()
		raw, err := c.get(ctx, fsGitMarksKey{full: name}, func() ([]byte, bool, error) {
			return []byte(fmt.Sprint(calls.Add(1))), repo, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if get("negative", false) != "4" {
		t.Fatal("negative cold read")
	}
	age.Store(int64(4*time.Second - 1))
	if get("negative", false) != "4" {
		t.Fatal("negative expired early")
	}
	age.Store(int64(4 * time.Second))
	if get("negative", false) != "5" {
		t.Fatal("negative did not expire at one second")
	}
	for i := 0; i < fsGitMarksMaxEntries+1; i++ {
		get(fmt.Sprint(i), true)
	}
	if len(c.entries) != fsGitMarksMaxEntries || c.bytes > fsGitMarksMaxBytes {
		t.Fatal("entry bound")
	}
	// Touch oldest, then insert: the next oldest must be evicted.
	get("1", true)
	get("new", true)
	if c.entries[fsGitMarksKey{full: "1"}] == nil || c.entries[fsGitMarksKey{full: "2"}] != nil {
		t.Fatal("LRU order")
	}
	c.invalidateAll()
	for i := 0; i < 5; i++ {
		key := fsGitMarksKey{full: fmt.Sprint(i)}
		_, err := c.get(ctx, key, func() ([]byte, bool, error) { return make([]byte, 1<<20), true, nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	if c.bytes != fsGitMarksMaxBytes || len(c.entries) != 4 {
		t.Fatalf("byte bound %d %d", c.bytes, len(c.entries))
	}
	c.invalidateAll()
	_, err := c.get(ctx, fsGitMarksKey{}, func() ([]byte, bool, error) { return make([]byte, fsGitMarksMaxBytes+1), true, nil })
	if err != nil || c.bytes != 0 || len(c.entries) != 0 {
		t.Fatal("oversized cached")
	}
}

func TestFSGitMarksCacheSingleflight(t *testing.T) {
	var c fsGitMarksCache
	var calls, discarded atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	owner, stop := context.WithCancel(ctx)
	defer stop()
	load := func() ([]byte, bool, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return []byte("ok"), true, nil
	}
	key := fsGitMarksKey{full: "one"}
	read := func(ctx context.Context, want string, wantErr error) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			raw, err := c.getWithDiscard(ctx, key, load, func() { discarded.Add(1) })
			if string(raw) != want || err != wantErr {
				t.Errorf("got %q %v, want %q %v", raw, err, want, wantErr)
			}
		}()
		t.Cleanup(func() {
			unblock()
			wstestutil.WaitSignal(t, "cold reader joined", done)
		})
		return done
	}
	first := read(owner, "", context.Canceled)
	wstestutil.WaitSignal(t, "loader entered", entered)
	c.mu.Lock()
	flight := c.flights[key]
	c.mu.Unlock()
	defer func() {
		unblock()
		wstestutil.WaitSignal(t, "cold loader joined", flight.done)
	}()
	var followers []<-chan struct{}
	for range 8 {
		followers = append(followers, read(ctx, "ok", nil))
	}
	wstestutil.Wait(t, "followers discarded duplicate handles", func() (bool, string) {
		n := discarded.Load()
		return n == 8, fmt.Sprint(n)
	})
	stop()
	wstestutil.WaitSignal(t, "initiating waiter cancelled before loader release", first)
	unblock()
	for _, done := range followers {
		wstestutil.WaitSignal(t, "follower received shared answer", done)
	}
	if calls.Load() != 1 || discarded.Load() != 8 {
		t.Fatalf("loads=%d discarded=%d", calls.Load(), discarded.Load())
	}
}

func TestFSGitMarksWriteInvalidation(t *testing.T) {
	w := newWriteRig(t)
	writeFile(t, w.path("source"), "base")
	key := fsGitMarksKey{full: w.f.project}
	prime := func() {
		t.Helper()
		_, err := w.f.d.fsGitMarks.get(context.Background(), key, func() ([]byte, bool, error) { return []byte("old"), true, nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	prime()
	w.ok("copy", writeBody("", "", "source"))
	w.f.d.fsGitMarks.mu.Lock()
	n := len(w.f.d.fsGitMarks.entries)
	w.f.d.fsGitMarks.mu.Unlock()
	if n != 0 {
		t.Fatal("write retained stale overlay")
	}
}
