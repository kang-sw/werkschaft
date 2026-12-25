package wsdevassets

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// replaceWatcher installs a fixture watcher. Its changed callback delivers a
// clean publishing verdict for the mount, like a real watcher's edit.
func replaceWatcher(t *testing.T, watcher func(*Root, func()) (watcherStop, error)) {
	t.Helper()
	replaceMountWatcher(t, func(m *watchMount) (watcherStop, error) {
		return watcher(m.root, func() { m.deliver(verdict{seq: m.live.seq.Load(), publish: true}) })
	})
}

func replaceMountWatcher(t *testing.T, watcher func(*watchMount) (watcherStop, error)) {
	t.Helper()
	Revert()
	previous := newRootWatcher
	newRootWatcher = watcher
	t.Cleanup(func() { Revert(); newRootWatcher = previous })
}

// watchRootWith runs the real watcher loop for root outside any publication;
// changed runs for every publishing verdict.
func watchRootWith(root *Root, changed func(), native func(*Root, func()) (watcherStop, error)) (watcherStop, error) {
	m := &watchMount{root: root, live: &liveState{}}
	m.apply = func(v verdict) {
		if v.publish {
			changed()
		}
	}
	return watchMountWith(m, native)
}

// closedStop is an already-complete watcher stop for fixtures.
func closedStop() watcherStop {
	done := make(chan struct{})
	close(done)
	return func() <-chan struct{} { return done }
}

func cachedSource(t *testing.T, cache *Cache[string], rel string) string {
	t.Helper()
	snap := Current()
	got, err := cache.Load(snap, func() (string, error) {
		raw, err := snap.Root.ReadFile(rel)
		return string(raw), err
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func putSource(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func linkSource(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation is unavailable on this Windows host: %v", err)
		}
		t.Fatal(err)
	}
}

func TestLiveAssetWatcherNativeFailureFallsBack(t *testing.T) {
	fault := errors.New("injected native watcher exhaustion")
	replaceMountWatcher(t, func(m *watchMount) (watcherStop, error) {
		return watchMountWith(m, func(*Root, func()) (watcherStop, error) { return nil, fault })
	})
	root := openTree(t)
	rel := filepath.Join(AssetDirs[0], "page.css")
	path := filepath.Join(root.Dir(), rel)
	putSource(t, path, "first")
	snap := Swap(root)
	if !errors.Is(snap.BuildError(), fault) {
		t.Fatalf("watcher diagnostic = %v", snap.BuildError())
	}
	var cache Cache[string]
	if got := cachedSource(t, &cache, rel); got != "first" {
		t.Fatal(got)
	}
	var reads atomic.Int32
	restore := ObserveReads(func(string) { reads.Add(1) })
	defer restore()
	for i := 0; i < 12; i++ {
		if cachedSource(t, &cache, rel) != "first" {
			t.Fatal("warm cache changed")
		}
	}
	if reads.Load() != 0 {
		t.Fatal("warm fallback mount reread source files")
	}
	putSource(t, path, "edited through the fallback")
	wstestutil.WaitSignal(t, "fallback publishes edited source", snap.Changed())
	if got := cachedSource(t, &cache, rel); got != "edited through the fallback" {
		t.Fatalf("cached edit = %q", got)
	}
}

func TestLiveAssetWatcherSymlinkTargets(t *testing.T) {
	for _, kind := range []string{"file", "directory", "new-link", "broken-link"} {
		t.Run(kind, func(t *testing.T) {
			defer Revert()
			root := openTree(t)
			shared := filepath.Join(root.Dir(), "shared")
			if err := os.MkdirAll(shared, 0o755); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(shared, "page.css")
			if kind != "broken-link" {
				putSource(t, target, "first")
			}
			rel := filepath.Join(AssetDirs[0], "linked.css")
			link, destination := filepath.Join(root.Dir(), rel), target
			if kind == "directory" {
				link = filepath.Join(root.Dir(), AssetDirs[0], "linked")
				destination = shared
				rel = filepath.Join(AssetDirs[0], "linked", "page.css")
			}
			createLink := func() {
				linkSource(t, destination, link)
			}
			if kind != "new-link" {
				createLink()
			}
			snap := Swap(root)
			if kind == "new-link" {
				createLink()
				wstestutil.WaitSignal(t, "new symlink published", snap.Changed())
				snap = Current()
			}
			if kind == "broken-link" {
				putSource(t, target, "first")
				wstestutil.WaitSignal(t, "broken symlink repaired", snap.Changed())
				snap = Current()
			}
			var cache Cache[string]
			if got := cachedSource(t, &cache, rel); got != "first" {
				t.Fatalf("linked source = %q", got)
			}
			putSource(t, target, "changed outside the native asset watch trees")
			wstestutil.WaitSignal(t, "confined symlink target edit published", snap.Changed())
			if got := cachedSource(t, &cache, rel); got != "changed outside the native asset watch trees" {
				t.Fatalf("linked cached edit = %q", got)
			}
		})
	}
}

func TestLiveAssetWatcherOwnerClosesResources(t *testing.T) {
	var callback func()
	stops := 0
	replaceWatcher(t, func(_ *Root, changed func()) (watcherStop, error) {
		callback = changed
		return func() <-chan struct{} { stops++; done := make(chan struct{}); close(done); return done }, nil
	})
	root := openTree(t)
	Swap(root)
	predecessor := OwnWatcher()
	successor := OwnWatcher()
	predecessor.Close()
	if stops != 0 || !Current().Active() {
		t.Fatal("predecessor closed successor's mount")
	}
	callback()
	active := Current()
	successor.Close()
	if stops != 1 || Current().Active() {
		t.Fatalf("watcher stops=%d active=%v", stops, Current().Active())
	}
	wstestutil.WaitSignal(t, "owner unmounted live source", active.Changed())
	inactive := Current()
	// Exercise a callback already queued before Close; no observation sleep
	// is needed because the epoch check runs synchronously in this fixture.
	callback()
	successor.Close()
	if stops != 1 || Current() != inactive {
		t.Fatal("late callback or repeated Close republished the source")
	}
	Swap(root)
	if !Current().Active() {
		t.Fatal("same root could not be mounted again after Close")
	}
}

func TestLiveAssetWatcherStateConfinesSymlinks(t *testing.T) {
	root := openTree(t)
	outside := t.TempDir()
	putSource(t, filepath.Join(outside, "secret.css"), "outside")
	link := filepath.Join(root.Dir(), AssetDirs[0], "outside")
	linkSource(t, outside, link)
	before, links := sourceState(root, assetPaths(root))
	if len(links) != 1 {
		t.Fatalf("tracked links = %q", links)
	}
	putSource(t, filepath.Join(outside, "secret.css"), "changed outside")
	after, _ := sourceState(root, assetPaths(root))
	if before != after {
		t.Fatal("detector followed an out-of-root target")
	}
	// A confined directory link back to an ancestor must terminate too.
	linkSource(t, root.Dir(), filepath.Join(root.Dir(), AssetDirs[1], "cycle"))
	sourceState(root, assetPaths(root))
}

func TestLiveAssetStateIgnoresDirectoryTimestamps(t *testing.T) {
	root := openTree(t)
	dir := filepath.Join(root.Dir(), AssetDirs[0])
	path := filepath.Join(dir, "page.css")
	putSource(t, path, "first")
	before, _ := sourceState(root, assetPaths(root))
	stamp := time.Unix(1234567890, 0)
	if err := os.Chtimes(dir, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	after, _ := sourceState(root, assetPaths(root))
	if after != before {
		t.Fatal("directory timestamp changed the source revision")
	}
	putSource(t, path, "real source edit")
	edited, _ := sourceState(root, assetPaths(root))
	if edited == after {
		t.Fatal("file edit did not change the source revision")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	removed, _ := sourceState(root, assetPaths(root))
	if removed == edited {
		t.Fatal("file deletion did not change the source revision")
	}
}

func TestLiveAssetWatcherPreservedMetadataReplacementRefreshesWarmCache(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("preserved-metadata edits require native file notifications")
	}
	root := openTree(t)
	rel := filepath.Join(AssetDirs[0], "page.css")
	path := filepath.Join(root.Dir(), rel)
	putSource(t, path, "first")
	snap := Swap(root)
	t.Cleanup(func() { Revert() })
	var cache Cache[string]
	if got := cachedSource(t, &cache, rel); got != "first" {
		t.Fatal(got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := sourceState(root, assetPaths(root))
	// Stage outside the watched asset trees so the replacement is the native
	// file event. Preserve every field used by the polling fingerprint.
	replacement := filepath.Join(root.Dir(), "replacement.css")
	putSource(t, replacement, "other")
	if err := os.Chmod(replacement, info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	after, _ := sourceState(root, assetPaths(root))
	if after != before {
		t.Fatal("replacement did not preserve the metadata fingerprint")
	}
	wstestutil.WaitSignal(t, "native preserved-metadata replacement published", snap.Changed())
	if got := cachedSource(t, &cache, rel); got != "other" {
		t.Fatalf("warm cache retained replaced source: %q", got)
	}
}
