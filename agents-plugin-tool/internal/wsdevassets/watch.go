package wsdevassets

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Watch resources belong to the active mount, not to Root: captured snapshots
// may keep reading a retired root, while its watcher must stop immediately.
var publication struct {
	sync.Mutex
	stop     watcherStop
	epoch    uint64
	owner    uint64
	retiring int
	drained  chan struct{}
}

// watcherStop initiates watcher teardown without waiting for it. It is
// idempotent and always returns promptly (even when an OS cancellation call
// is slow); every call returns the same channel, closed only when terminal
// cleanup has completed: workers exited and handles/overlapped state closed,
// and, for the combined watcher, the debounce loop exited.
type watcherStop func() <-chan struct{}

// Bound retained handles/goroutines even when an OS stop never completes.
const maxRetiringWatchers = 8

// retireWatcherLocked detaches teardown from publication. The worker crosses
// the publication barrier before initiating stop, so initiation never runs
// under the publication mutex. The retirement slot and drained barrier are
// released only after the returned terminal channel closes, so a bounded
// caller timeout neither closes live handles nor frees the slot early.
func retireWatcherLocked(stop watcherStop) {
	if stop == nil {
		return
	}
	if publication.retiring == 0 {
		publication.drained = make(chan struct{})
	}
	publication.retiring++
	go func() {
		publication.Lock()
		publication.Unlock()
		cleanup := stop()
		if cleanup != nil {
			<-cleanup
		}
		publication.Lock()
		defer publication.Unlock()
		publication.retiring--
		if publication.retiring == 0 {
			close(publication.drained)
		}
	}()
}

// newRootWatcher is replaced only by same-package setup-failure tests.
var newRootWatcher = watchRoot

// watchDirectories walks only admitted asset trees. Symlinks are never followed
// by the directory walk; file reads retain their independent confinement check.
func watchDirectories(root *Root, add func(string) error) error {
	for _, dir := range AssetDirs {
		wsstate.CountFileIO("walk_dir")
		if err := filepath.WalkDir(filepath.Join(root.real, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return add(path)
			}
			return nil
		}); err != nil {
			return fmt.Errorf("dev assets watch: %w", err)
		}
	}
	return nil
}

// Debounce save/rename bursts off the request path. Stopping cancels pending
// invalidation and joins both the OS watcher and its timer loop.
func watchRoot(m *watchMount) (watcherStop, error) {
	return watchMountWith(m, platformWatchRoot)
}

// watchMountWith runs the mount's watcher. Every raw native event and every
// poll-detected change bumps the mount's change sequence before the 40 ms
// debounce; each debounced evaluation walks the tree once, stats the gitdir
// operation markers, runs the memoized conflict scan over the walked files,
// and delivers one verdict. Dirty verdicts hold the mount and withhold the
// publication until a clean evaluation releases it. The 1 s poll also stats
// the gitdir markers so a Git operation starting or ending without an asset
// change is noticed.
//
// The mount starts unsettled (seq 1, settled 0) until the arming verdict
// settles it, so a build on the just-published snapshot that may predate a
// post-preflight write is never memoized or promoted; live.armed closes
// once that verdict is delivered or the watcher exits. Both are set here,
// before publishLocked stores the snapshot, and only for a real watcher: a
// fixture or a retirement-backlog mount never stays unsettled.
func watchMountWith(m *watchMount, native func(*Root, func()) (watcherStop, error)) (watcherStop, error) {
	root, live := m.root, m.live
	live.seq.Add(1)
	armed := make(chan struct{})
	live.armed = armed
	// seeded: the memo came from the preflight, so any file the arming
	// scan must read changed between the preflight and arming.
	memo, seeded := m.memo, m.memo != nil
	m.memo = nil
	events := make(chan struct{}, 1)
	stopNative, err := native(root, func() {
		live.seq.Add(1)
		select {
		case events <- struct{}{}:
		default:
		}
	})
	// Failed/unsupported native setup uses the same background detector as
	// confined symlink targets. No request performs this metadata scan. A
	// partial setup failure may still return a stop owning async cleanup
	// for already-armed directories; that cleanup is retained below.
	fullScan := stopNative == nil || err != nil
	roots := assetPaths(root)
	stop, done := make(chan struct{}), make(chan struct{})
	published, links := sourceStateUntil(root, roots, stop)
	polled := links
	if fullScan {
		polled = roots
	}
	previous, _ := sourceStateUntil(root, polled, stop)
	go func() {
		defer close(done)
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		defer timer.Stop()
		var tick <-chan time.Time
		nativeEvent := false
		// pending: a content change was withheld while dirty, so the next
		// clean evaluation must publish even without a further change.
		pending := false
		gitState := ""
		poll := time.NewTicker(time.Second)
		defer poll.Stop()
		reset := func() {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(40 * time.Millisecond)
			tick = timer.C
		}
		// evaluate reports false when the watcher stopped mid-walk. drift
		// treats any file read by the scan as a content change.
		evaluate := func(drift bool) bool {
			seqStart := live.seq.Load()
			var files []fileMeta
			// Native file notifications remain authoritative: replacements
			// and in-place writes can preserve mtime, size and mode. Only
			// polling changes are gated by the metadata fingerprint.
			next, links := sourceStateCollect(root, roots, stop, filepath.WalkDir, &files)
			polled = links
			if fullScan {
				polled = roots
			}
			// Keep the polling baseline until the next poll. Re-reading
			// it here could absorb a target edit after the tree scan.
			if stopped(stop) {
				return false
			}
			gitState = gitOpReason(live.gitDir)
			var conflicts []string
			reads := 0
			memo, conflicts = memo.update(root, files, func(path string) ([]byte, error) {
				reads++
				return readScanFile(path)
			})
			reason := holdReason(gitState, conflicts)
			changed := nativeEvent || next != published || (drift && reads > 0)
			nativeEvent = false
			published = next
			publish := false
			if reason != "" {
				pending = pending || changed
			} else {
				publish = changed || pending
				pending = false
			}
			m.deliver(verdict{seq: seqStart, reason: reason, publish: publish})
			return true
		}
		// Arming evaluation: native watches (if any) are in place, so scan
		// against the seeded preflight memo, reading only files changed
		// since the preflight. Such a write raised no event and predates the
		// arming fingerprint; it holds the mount when dirty and otherwise
		// publishes a fresh revision.
		ok := evaluate(seeded)
		close(armed)
		if !ok {
			return
		}
		for {
			select {
			case <-stop:
				return
			case <-events:
				nativeEvent = true
				reset()
			case <-poll.C:
				if len(polled) != 0 {
					if next, _ := sourceStateUntil(root, polled, stop); next != previous {
						previous = next
						live.seq.Add(1)
						reset()
					}
				}
				if live.gitDir != "" {
					if git := gitOpReason(live.gitDir); git != gitState {
						gitState = git
						// A Git-op transition is a change too: a build
						// spanning a hold and its release must not
						// memoize an error wrapping the stale hold.
						live.seq.Add(1)
						reset()
					}
				}
			case <-tick:
				tick = nil
				if !evaluate(false) {
					return
				}
			}
		}
	}()
	var once sync.Once
	terminal := make(chan struct{})
	stopWatcher := watcherStop(func() <-chan struct{} {
		once.Do(func() {
			close(stop)
			var nativeDone <-chan struct{}
			if stopNative != nil {
				nativeDone = stopNative()
			}
			go func() {
				<-done
				if nativeDone != nil {
					<-nativeDone
				}
				close(terminal)
			}()
		})
		return terminal
	})
	return stopWatcher, err
}
