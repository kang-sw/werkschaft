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
	stop  func()
	epoch uint64
}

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
	events := make(chan struct{}, 1)
	stopNative, err := platformWatchRoot(root, func() {
		select {
		case events <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return nil, err
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		defer timer.Stop()
		var tick <-chan time.Time
		for {
			select {
			case <-stop:
				return
			case <-events:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(40 * time.Millisecond)
				tick = timer.C
			case <-tick:
				tick = nil
				go changed()
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stop); stopNative(); <-done }) }, nil
}
