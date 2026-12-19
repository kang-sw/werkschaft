package wssqlite

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlitevfs "modernc.org/sqlite/vfs"
)

// The read-only VFS is registered exactly once per process and never closed.
//
// Pinned upstream trap in modernc.org/sqlite@v1.30.2: vfs.New calls
// Xsqlite3_fsFS (vfs/vfs_darwin_arm64.go:1294), which allocates the VFS
// through sqlite3.Xsqlite3_malloc. On Darwin arm64 that allocator stores an
// 8-byte size header and returns malloc+8 (lib/sqlite_darwin_arm64.go:17885-93),
// and its free path subtracts 8 before calling libc free
// (lib/sqlite_darwin_arm64.go:17910-15). vfs.FS.Close, however, calls
// libc.Xfree(f.cvfs) directly on the interior pointer
// (vfs/patches.go:209-220), corrupting the process allocator when a snapshot
// is closed. Calling sqlitevfs.New once and deliberately retaining its FS
// handle for the process lifetime avoids that upstream Close entirely while
// still letting each snapshot register its own unique virtual file name in
// readonlyVFSRegistry.
var (
	readonlyVFSOnce     sync.Once
	readonlyVFSName     string
	readonlyVFSInstance *readonlyVFSRegistry
	readonlyVFSErr      error
)

func readonlyVFS() (string, *readonlyVFSRegistry, error) {
	readonlyVFSOnce.Do(func() {
		registry := &readonlyVFSRegistry{files: make(map[string]*readonlyOverlayFS)}
		name, handle, err := sqlitevfs.New(registry)
		if err != nil {
			readonlyVFSErr = err
			return
		}
		registry.handle = handle
		readonlyVFSName = name
		readonlyVFSInstance = registry
	})
	return readonlyVFSName, readonlyVFSInstance, readonlyVFSErr
}

// readonlyVFSRegistry maps opaque per-snapshot virtual database names to their
// overlay files. SQLite resolves the virtual file name through Open while the
// snapshot is alive; entries are removed once the snapshot database is closed.
// Virtual names carry no source paths and are never reused.
type readonlyVFSRegistry struct {
	handle *sqlitevfs.FS // Own the registration and its TLS for the process lifetime.
	mu     sync.RWMutex
	files  map[string]*readonlyOverlayFS
	seq    atomic.Uint64
}

const readonlyVirtualNamePrefix = "wsmeta-readonly-"

func (r *readonlyVFSRegistry) register(overlay *readonlyOverlayFS) string {
	name := fmt.Sprintf("%s%d", readonlyVirtualNamePrefix, r.seq.Add(1))
	overlay.name = name
	r.mu.Lock()
	r.files[name] = overlay
	r.mu.Unlock()
	return name
}

func (r *readonlyVFSRegistry) remove(name string) {
	if name == "" {
		return
	}
	r.mu.Lock()
	delete(r.files, name)
	r.mu.Unlock()
}

func (r *readonlyVFSRegistry) count() int {
	r.mu.RLock()
	n := len(r.files)
	r.mu.RUnlock()
	return n
}

func (r *readonlyVFSRegistry) Open(name string) (fs.File, error) {
	key := name
	if strings.HasPrefix(key, "/") {
		key = key[1:]
	}
	r.mu.RLock()
	overlay := r.files[key]
	r.mu.RUnlock()
	if overlay == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return overlay.Open(key)
}

// readonlyOverlayFS exposes one synthetic database file whose bytes are read
// directly from the source database and committed WAL pages. It never
// materializes the whole database or WAL in memory and never writes sidecars.
type readonlyOverlayFS struct {
	ctx      context.Context
	name     string
	db       *os.File
	wal      *os.File
	dbSize   int64
	pageSize int64
	pages    map[uint32]int64
	size     int64
	modTime  time.Time
}

func (o *readonlyOverlayFS) Open(name string) (fs.File, error) {
	if !o.matches(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &readonlyOverlayFile{fs: o}, nil
}

func (o *readonlyOverlayFS) matches(name string) bool {
	return name == o.name || name == "/"+o.name
}

type readonlyOverlayFile struct {
	fs  *readonlyOverlayFS
	off int64
}

func (f *readonlyOverlayFile) Close() error { return nil }

func (f *readonlyOverlayFile) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = f.off + offset
	case io.SeekEnd:
		next = f.fs.size + offset
	default:
		return 0, errors.New("wssqlite: invalid seek mode")
	}
	if next < 0 {
		return 0, errors.New("wssqlite: negative seek offset")
	}
	f.off = next
	return next, nil
}

func (f *readonlyOverlayFile) Stat() (fs.FileInfo, error) {
	return readonlyOverlayInfo{name: f.fs.name, size: f.fs.size, modTime: f.fs.modTime}, nil
}

func (f *readonlyOverlayFile) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := f.fs.ctx.Err(); err != nil {
		return 0, err
	}
	total := 0
	for total < len(p) && f.off < f.fs.size {
		if err := f.fs.ctx.Err(); err != nil {
			if total > 0 {
				return total, err
			}
			return 0, err
		}
		want := len(p) - total
		if want > snapshotReadChunk {
			want = snapshotReadChunk
		}
		if remaining := f.fs.size - f.off; int64(want) > remaining {
			want = int(remaining)
		}
		src := f.fs.db
		srcOff := f.off
		if f.fs.pageSize > 0 {
			pageNo := uint32(f.off/f.fs.pageSize) + 1
			pageOff := f.off % f.fs.pageSize
			if int64(want) > f.fs.pageSize-pageOff {
				want = int(f.fs.pageSize - pageOff)
			}
			if walOff, ok := f.fs.pages[pageNo]; ok && f.fs.wal != nil {
				src = f.fs.wal
				srcOff = walOff + pageOff
			}
		}
		if want <= 0 {
			break
		}
		n, err := src.ReadAt(p[total:total+want], srcOff)
		if n > 0 {
			total += n
			f.off += int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if n == want {
					continue
				}
				if total > 0 {
					return total, nil
				}
				return 0, nil
			}
			if total > 0 {
				return total, err
			}
			return 0, err
		}
		if n != want {
			if total > 0 {
				return total, nil
			}
			return 0, io.ErrUnexpectedEOF
		}
	}
	return total, nil
}

type readonlyOverlayInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (i readonlyOverlayInfo) Name() string       { return i.name }
func (i readonlyOverlayInfo) Size() int64        { return i.size }
func (i readonlyOverlayInfo) Mode() fs.FileMode  { return 0o444 }
func (i readonlyOverlayInfo) ModTime() time.Time { return i.modTime }
func (i readonlyOverlayInfo) IsDir() bool        { return false }
func (i readonlyOverlayInfo) Sys() any           { return nil }
