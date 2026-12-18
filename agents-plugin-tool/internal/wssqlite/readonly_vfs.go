package wssqlite

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"
)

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
