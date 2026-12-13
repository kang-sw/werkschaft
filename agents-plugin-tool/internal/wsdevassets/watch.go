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
	stop     func()
	epoch    uint64
	owner    uint64
	retiring int
	drained  chan struct{}
}

// Bound retained handles/goroutines even when an OS stop never completes.
const maxRetiringWatchers = 8

// retireWatcherLocked detaches teardown from publication. The worker crosses
// the publication barrier before calling stop, so cancellation/join never runs
// under the publication mutex. Completion closes a shared drain barrier.
func retireWatcherLocked(stop func()) {
	if publication.retiring == 0 {
		publication.drained = make(chan struct{})
	}
	publication.retiring++
	go func() {
		publication.Lock()
		publication.Unlock()
		stop()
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

func contentChanged(root *Root, epoch uint64) {
	publication.Lock()
	defer publication.Unlock()
	prev := current.Load()
	if prev.Root != root || publication.epoch != epoch {
		return
	}
	// Advancing Gen also invalidates existing entry caches and wakes every
	// stream. Revision distinguishes edits from explicit source publications.
	next := &Snapshot{Root: root, Gen: prev.Gen + 1, Revision: prev.Revision + 1, changed: make(chan struct{})}
	current.Store(next)
	close(prev.changed)
}

// Debounce save/rename bursts off the request path. Stopping cancels pending
// invalidation and joins both the OS watcher and its timer loop.
func watchRoot(root *Root, changed func()) (func(), error) {
	return watchRootWith(root, changed, platformWatchRoot)
}

func watchRootWith(root *Root, changed func(), native func(*Root, func()) (func(), error)) (func(), error) {
	events := make(chan struct{}, 1)
	stopNative, err := native(root, func() {
		select {
		case events <- struct{}{}:
		default:
		}
	})
	// Failed/unsupported native setup uses the same background detector as
	// confined symlink targets. No request performs this metadata scan.
	fullScan := stopNative == nil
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
						reset()
					}
				}
			case <-tick:
				tick = nil
				// Native file notifications remain authoritative: replacements
				// and in-place writes can preserve mtime, size and mode. Only
				// polling changes are gated by the metadata fingerprint.
				next, links := sourceStateUntil(root, roots, stop)
				polled = links
				if fullScan {
					polled = roots
				}
				// Keep the polling baseline until the next poll. Re-reading
				// it here could absorb a target edit after the tree scan.
				if stopped(stop) {
					return
				}
				if nativeEvent || next != published {
					nativeEvent = false
					published = next
					go changed()
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			if stopNative != nil {
				stopNative()
			}
			<-done
		})
	}, err
}
