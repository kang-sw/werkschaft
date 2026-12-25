// Package wsdevassets serves dashboard and whiteboard page assets from an
// agents-plugin-tool source tree instead of the embedded copies. Native
// watchers and a one-second metadata fallback publish debounced revisions;
// compiled assets are cached per revision and retain the last good build.
// It is a development aid: the daemon turns it on only when asked.
//
// The process-wide switch is one atomic Snapshot (Current). A request or
// render loads it once and threads it through every asset read of that
// response, so no response mixes two generations of the live source.
package wsdevassets

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Snapshot is one published generation of the live asset source. Root nil
// means inactive: the embedded assets, with no file I/O. Gen increases on
// every published change (swap, content edit, or revert from an active root).
// Snapshots are immutable once published; compare them by pointer.
type Snapshot struct {
	Root *Root
	Gen  uint64
	// Revision increases for in-place edits; Gen advances on every publication.
	Revision uint64
	problem  atomic.Pointer[error]
	// live is the mount's guard state (nil while inactive); see guard.go.
	live *liveState
	// changed is closed when a newer snapshot replaces this one. The pinned
	// Embedded snapshot has none, so its Changed channel never fires.
	changed chan struct{}
	// memo holds completed and in-flight builds of registered caches keyed
	// by cache identity, so a caller-held snapshot keeps serving its own
	// prior results after the caches are cleared or superseded. Ordinary
	// zero-value caches never touch it, so a long-lived snapshot cannot
	// accumulate reverse references to every cache ever loaded against it.
	memoMu sync.Mutex
	memo   map[any]any
}

// Active reports whether s serves a live source root.
func (s *Snapshot) Active() bool { return s != nil && s.Root != nil }

// Changed returns a channel that is closed once a newer snapshot replaces s
// as Current, so a long-lived loop can select on it and reload Current. The
// Embedded snapshot's channel is nil and never fires.
func (s *Snapshot) Changed() <-chan struct{} { return s.changed }

var (
	current atomic.Pointer[Snapshot]
	// embedded is the pinned inactive snapshot {nil, 0} for consumers that
	// must stay on the embedded assets whatever Current is.
	embedded = &Snapshot{}
	// revertClears are the bounded, init-only registrations invoked by
	// publishLocked on an active-to-nil transition, with the revert
	// snapshot's generation as their fence. Guarded by publication.
	revertClears []func(fenceGen uint64)
)

func init() { current.Store(&Snapshot{changed: make(chan struct{})}) }

// Current returns the published snapshot. It never returns nil: until the
// first Swap it is {nil, 0}.
func Current() *Snapshot { return current.Load() }

// Embedded returns the pinned inactive snapshot {nil, 0}. It is never
// published and never changes.
func Embedded() *Snapshot { return embedded }

// Swap publishes {root, prev.Gen+1} and returns it. Swapping to the root
// already active still publishes a new generation (a forced refresh). A nil
// root is Revert.
func Swap(root *Root) *Snapshot {
	return SwapWithStatus(root).Snapshot
}

// PublicationStatus describes one instant of the live-source publication.
// Epoch fences watcher callbacks across mounts and reverts. Gen also advances on edits.
// Held and HoldReason mirror the current mount's guard state (guard.go).
type PublicationStatus struct {
	Snapshot   *Snapshot
	Epoch      uint64
	Retiring   int
	Held       bool
	HoldReason string
}

// CurrentStatus pairs the active or embedded generation with watcher state.
func CurrentStatus() PublicationStatus {
	publication.Lock()
	defer publication.Unlock()
	return statusLocked()
}

// SwapWithStatus captures the result of Swap before a subsequent publication
// can change the generation or its watcher diagnostics. A non-nil root is
// probed (Probe) before the publication lock is taken, so a dirty root mounts
// already held; see SwapProbed.
func SwapWithStatus(root *Root) PublicationStatus {
	if root != nil {
		return SwapProbed(Probe(root))
	}
	publication.Lock()
	defer publication.Unlock()
	publishLocked(nil, nil)
	return statusLocked()
}

func statusLocked() PublicationStatus {
	snap := current.Load()
	reason, held := snap.HoldReason()
	return PublicationStatus{Snapshot: snap, Epoch: publication.epoch, Retiring: publication.retiring, Held: held, HoldReason: reason}
}

// Revert publishes {nil, prev.Gen+1} when a root is active and returns it.
// While inactive it publishes nothing and returns the current snapshot
// unchanged, so a needless generation never wakes a stream.
func Revert() *Snapshot {
	return Swap(nil)
}

// RecordError retains a live build or watcher error for recovery/status readers.
// A hold (ErrHeld) is not a build failure and is never retained: it clears by
// itself once the tree is clean and is reported through HoldReason instead.
func (s *Snapshot) RecordError(err error) {
	if err != nil && !errors.Is(err, ErrHeld) {
		s.problem.Store(&err)
	}
}

// BuildError returns the last error observed while compiling this revision.
func (s *Snapshot) BuildError() error {
	if err := s.problem.Load(); err != nil {
		return *err
	}
	return nil
}

// publishLocked publishes root (nil reverts). pre is root's preflight
// verdict, computed outside the lock: a new mount starts held when it is
// dirty, before the snapshot is stored. A same-root forced refresh that keeps
// its live watcher keeps that mount's guard state and ignores pre.
func publishLocked(root *Root, pre *Preflight) {
	prev := current.Load()
	if root == nil && prev.Root == nil {
		return
	}
	snap := &Snapshot{Root: root, Gen: prev.Gen + 1, changed: make(chan struct{})}
	if root == prev.Root {
		snap.Revision = prev.Revision
	}
	// A capped or failed mount has no watcher. Same-root forced refreshes
	// must retry installation and keep reporting failures until it succeeds.
	if root != prev.Root || publication.stop == nil {
		publication.epoch++
		if publication.stop != nil {
			retireWatcherLocked(publication.stop)
			publication.stop = nil
		}
		if root != nil {
			live := &liveState{}
			var seed scanMemo
			if pre != nil && pre.root == root {
				live.gitDir = pre.gitDir
				live.setHold(pre.reason)
				seed, pre.scan = pre.scan, nil
			}
			snap.live = live
			if publication.retiring < maxRetiringWatchers {
				epoch := publication.epoch
				m := &watchMount{root: root, live: live, memo: seed}
				m.apply = func(v verdict) { applyVerdict(root, epoch, live, v) }
				stop, err := newRootWatcher(m)
				snap.RecordError(err)
				publication.stop = stop
			} else {
				snap.RecordError(errors.New("dev assets: watcher retirement backlog; remount after cleanup completes"))
			}
		}
	} else if root != nil {
		snap.live = prev.live
	}
	if prev.Root != nil && root == nil {
		// Revert-to-nil (Swap(nil) while active, Revert, owner Close via
		// publishLocked): drop live builds centrally. Clear is a
		// nonblocking leaf under publication.mu -> Cache.mu ordering;
		// snapshots at or before the revert generation stay fenced in
		// registered caches, newer generations (remounts, edits) do not.
		for _, clear := range revertClears {
			clear(snap.Gen)
		}
	}
	current.Store(snap)
	close(prev.changed)
}

// WatchOwner owns the process-wide live mount until a newer owner takes over.
// Its zero value owns nothing. Copies share the same idempotent Close.
type WatchOwner struct{ id uint64 }

// OwnWatcher transfers live-mount teardown to a daemon (or its starter).
// A predecessor's Close cannot unmount a successor's source.
func OwnWatcher() WatchOwner {
	publication.Lock()
	defer publication.Unlock()
	publication.owner++
	return WatchOwner{id: publication.owner}
}

// Close unmounts the source and drains retired watchers for up to two seconds.
// A stuck filesystem driver must not prevent daemon exit. Cleanup stays tracked
// after the budget expires and releases its resources if the driver recovers.
// Call it after draining requests, which may themselves swap the source.
func (o WatchOwner) Close() {
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	o.closeUntil(timer.C)
}

func (o WatchOwner) closeUntil(deadline <-chan time.Time) {
	publication.Lock()
	if o.id == 0 || o.id != publication.owner {
		publication.Unlock()
		return
	}
	publication.owner++
	publishLocked(nil, nil)
	drained := publication.drained
	publication.Unlock()
	if drained != nil {
		select {
		case <-drained:
		case <-deadline:
		}
	}
}

// readObserver, when set, sees the relative path of every ReadFile on any
// Root (ObserveReads).
var readObserver atomic.Pointer[func(rel string)]

// ObserveReads installs fn to be called with rel at the start of every
// ReadFile on any Root, for tests that count live file reads, and returns a
// func that restores the previous observer.
func ObserveReads(fn func(rel string)) (restore func()) {
	var p *func(string)
	if fn != nil {
		p = &fn
	}
	prev := readObserver.Swap(p)
	return func() { readObserver.Store(prev) }
}

// readHook, when set by this package's tests, runs at the named ReadFile
// stage: "resolved" after lexical validation, before the open; "opened"
// after the open, before resolution and confinement.
var readHook func(stage, rel string)

// AssetDirs are the asset directories, relative to the source root, a dev
// root must hold.
var AssetDirs = []string{
	filepath.Join("internal", "wsdashboard", "assets"),
	filepath.Join("internal", "wswhiteboard", "assets"),
}

// Root is a source root whose asset files may be read. It serves nothing
// outside its own real path: a file that resolves elsewhere, through a symlink
// in the assets directory or in the path, is refused.
type Root struct {
	real string
}

// Open resolves dir, the agents-plugin-tool source root, and checks that it
// holds the asset directories.
func Open(dir string) (*Root, error) {
	if dir == "" {
		return nil, errors.New("dev assets: empty source root")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("dev assets: source root: %w", err)
	}
	if real, err = filepath.Abs(real); err != nil {
		return nil, fmt.Errorf("dev assets: source root: %w", err)
	}
	r := &Root{real: real}
	for _, sub := range AssetDirs {
		if _, err := r.resolve(sub); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Dir is the resolved source root.
func (r *Root) Dir() string { return r.real }

// ReadFile reads rel, a path relative to the source
// root. It refuses an absolute or ".."-escaping rel, and a file whose real
// path is outside the root.
//
// Open first, then resolve and confine once before reading any bytes. Matching
// the handle to the resolved path rejects replacement both before and after
// open, including a parent-directory symlink substitution.
func (r *Root) ReadFile(rel string) ([]byte, error) {
	if fn := readObserver.Load(); fn != nil {
		(*fn)(rel)
	}
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("dev assets: %q is not a path under the source root", rel)
	}
	if readHook != nil {
		readHook("resolved", rel)
	}
	f, err := wsstate.Open(filepath.Join(r.real, rel))
	if err != nil {
		return nil, fmt.Errorf("dev assets: %w", err)
	}
	defer f.Close()
	if readHook != nil {
		readHook("opened", rel)
	}
	again, err := r.resolve(rel)
	if err != nil {
		return nil, err
	}
	wsstate.CountFileIO("stat")
	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("dev assets: %w", err)
	}
	now, err := wsstate.Stat(again)
	if err != nil {
		return nil, fmt.Errorf("dev assets: %w", err)
	}
	if !os.SameFile(opened, now) {
		return nil, fmt.Errorf("dev assets: %q changed while it was read", rel)
	}
	wsstate.CountFileIO("read_file")
	var buf bytes.Buffer
	if size := opened.Size(); size > 0 && int64(int(size)) == size {
		buf.Grow(int(size) + bytes.MinRead)
	}
	if _, err := buf.ReadFrom(f); err != nil {
		return nil, fmt.Errorf("dev assets: %w", err)
	}
	return buf.Bytes(), nil
}

func (r *Root) resolve(rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("dev assets: %q is not a path under the source root", rel)
	}
	wsstate.CountFileIO("eval_symlinks")
	real, err := filepath.EvalSymlinks(filepath.Join(r.real, rel))
	if err != nil {
		return "", fmt.Errorf("dev assets: %w", err)
	}
	if !within(r.real, real) {
		return "", fmt.Errorf("dev assets: %q resolves outside the source root", rel)
	}
	return real, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}
