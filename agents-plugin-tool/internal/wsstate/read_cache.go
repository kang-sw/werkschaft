package wsstate

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// readCacheRacyWindow is how recently a file may have been modified and still
// be read again on every call: wider than any supported filesystem's timestamp
// granule (FAT's 2 s is the coarsest), so a same-size rewrite inside one
// granule cannot hide behind an unchanged stamp.
const readCacheRacyWindow = 2 * time.Second

type readCacheEntry struct {
	info      os.FileInfo
	data      []byte
	err       error
	checkedAt time.Time
	stable    bool
}

var readCache struct {
	mu      sync.Mutex
	entries map[string]readCacheEntry
	epoch   uint64
}

// ReadFileCached returns path's bytes, revalidated by one stat per call
// instead of a read. A cached copy is served only while the file stats as it
// did before the read that produced it (mode, size, mtime, and file identity)
// and that read happened at least readCacheRacyWindow after its mtime;
// otherwise the file is read again, with one attempt. A write landing between
// the stat and read is cached under the older stamp and read again next time.
// A failed stat or read is returned uncached (a missing file stays fs.ErrNotExist).
//
// It is for small files that every writer replaces whole (atomic temp and
// rename) or edits by hand: an in-place edit that keeps size and mtime is not
// seen. The returned slice is shared: callers must not modify it.
func ReadFileCached(path string) ([]byte, error) {
	return readFileCached(path, 0)
}

// ReadFileCachedWithLease avoids file operations for lease after validation.
// It is only for non-security state whose readers tolerate external changes
// taking up to lease to arrive. Local writers must invalidate after publication.
// Missing files share the lease, so absent optional config layers stay I/O-free.
// It never lets stat-always ReadFileCached trust a read from the racy window.
func ReadFileCachedWithLease(path string, lease time.Duration) ([]byte, error) {
	return readFileCached(path, lease)
}

// InvalidateReadCache makes the next read validate path, including when an
// older in-flight read completes after this call.
func InvalidateReadCache(path string) {
	path = filepath.Clean(path)
	readCache.mu.Lock()
	delete(readCache.entries, path)
	readCache.epoch++
	readCache.mu.Unlock()
}

// InvalidateReadCachePrefix invalidates dir and its descendants, not siblings
// that merely share a name prefix.
func InvalidateReadCachePrefix(dir string) {
	dir = filepath.Clean(dir)
	prefix := dir
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	readCache.mu.Lock()
	for path := range readCache.entries {
		if path == dir || strings.HasPrefix(path, prefix) {
			delete(readCache.entries, path)
		}
	}
	readCache.epoch++
	readCache.mu.Unlock()
}

func readFileCached(path string, lease time.Duration) ([]byte, error) {
	path = filepath.Clean(path)
	now := time.Now()
	readCache.mu.Lock()
	cached, ok := readCache.entries[path]
	epoch := readCache.epoch
	readCache.mu.Unlock()
	if ok && lease > 0 && now.Sub(cached.checkedAt) < lease {
		return cached.data, cached.err
	}
	info, err := Stat(path)
	if err != nil {
		if lease > 0 && os.IsNotExist(err) {
			publishReadCache(path, readCacheEntry{err: err, checkedAt: now}, epoch)
		} else {
			InvalidateReadCache(path)
		}
		return nil, err
	}
	if ok && cached.stable && cached.err == nil && SameFileMetadata(cached.info, info) {
		cached.checkedAt = now
		publishReadCache(path, cached, epoch)
		return cached.data, nil
	}
	data, err := ReadFileOnce(path)
	if err != nil {
		InvalidateReadCache(path)
		return nil, err
	}
	stable := time.Since(info.ModTime()) >= readCacheRacyWindow
	if stable || lease > 0 {
		publishReadCache(path, readCacheEntry{info: info, data: data, checkedAt: now, stable: stable}, epoch)
	} else {
		InvalidateReadCache(path)
	}
	return data, nil
}

func publishReadCache(path string, entry readCacheEntry, epoch uint64) {
	readCache.mu.Lock()
	defer readCache.mu.Unlock()
	if readCache.epoch != epoch {
		return
	}
	if readCache.entries == nil {
		readCache.entries = map[string]readCacheEntry{}
	}
	readCache.entries[path] = entry
}
