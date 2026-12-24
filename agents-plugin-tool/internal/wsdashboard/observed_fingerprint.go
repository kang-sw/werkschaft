package wsdashboard

import (
	"container/list"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const observedFingerprintLimit = 4096

// Each cache owns a bounded FIFO of completed, immutable evidence prints.
// Pending entries also occupy a slot; identity fences fills across resets and
// eviction without retaining tombstones for forgotten session directories.
type observedFingerprintCache struct {
	mu      sync.Mutex
	entries map[string]*observedFingerprintEntry
	order   list.List
}

type observedFingerprintEntry struct {
	element    *list.Element
	generation uint64
	checkedAt  time.Time
	print      string
	complete   bool
}

func observedFingerprintNames(sessionDir string) ([]string, error) {
	var names []string
	for _, name := range []string{wslive.ObservedLogName, wslive.ObservedLogPreviousName, wslive.ObservedDirName} {
		info, err := wsstate.Stat(filepath.Join(sessionDir, name))
		if os.IsNotExist(err) {
			names = append(names, name+" absent")
			continue
		}
		if err != nil {
			return nil, err
		}
		names = append(names, fmt.Sprintf("%s size=%d mtime=%d", name, info.Size(), info.ModTime().UnixNano()))
	}
	return names, nil
}

func (c *SnapshotCache) observedFingerprint(sessionDir string, now time.Time, names func() ([]string, error)) string {
	if c == nil {
		return liveStorePrint("model-evidence", names)
	}
	// Sample BEFORE the stats: a concurrent Append must expire this result on
	// the next read, even if it finishes before the completed print is stored.
	generation := wslive.ObservedGeneration(sessionDir)
	cache := &c.observedPrint
	cache.mu.Lock()
	if entry := cache.entries[sessionDir]; entry != nil {
		elapsed := now.Sub(entry.checkedAt)
		if entry.complete && entry.generation == generation && elapsed >= 0 && elapsed < fileCacheValidationInterval {
			print := entry.print
			cache.mu.Unlock()
			return print
		}
		cache.order.Remove(entry.element)
	}
	if cache.entries == nil {
		cache.entries = make(map[string]*observedFingerprintEntry)
	}
	if len(cache.entries) >= observedFingerprintLimit && cache.entries[sessionDir] == nil {
		oldest := cache.order.Front()
		delete(cache.entries, oldest.Value.(string))
		cache.order.Remove(oldest)
	}
	entry := &observedFingerprintEntry{generation: generation, checkedAt: now}
	entry.element = cache.order.PushBack(sessionDir)
	cache.entries[sessionDir] = entry
	cache.mu.Unlock()

	print := liveStorePrint("model-evidence", names)
	cache.mu.Lock()
	if cache.entries[sessionDir] == entry {
		if print == "" { // Retry transient stat errors on the next read.
			delete(cache.entries, sessionDir)
			cache.order.Remove(entry.element)
		} else {
			entry.print, entry.complete = print, true
		}
	}
	cache.mu.Unlock()
	return print
}

// invalidateObserved is a hard reset of evidence metadata, separate from the
// routine snapshot/overlay invalidation used by sweeps and non-evidence wakes.
// No directories means reset all; deleting an entry also fences in-flight IO.
func (c *SnapshotCache) invalidateObserved(sessionDirs ...string) {
	if c == nil {
		return
	}
	cache := &c.observedPrint
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if len(sessionDirs) == 0 {
		cache.entries = nil
		cache.order.Init()
		return
	}
	for _, dir := range sessionDirs {
		if entry := cache.entries[dir]; entry != nil {
			delete(cache.entries, dir)
			cache.order.Remove(entry.element)
		}
	}
}
