package wssqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
	_ "modernc.org/sqlite"
	sqlitevfs "modernc.org/sqlite/vfs"
)

const (
	walHeaderSize      = 32
	walFrameHeaderSize = 24
	walMagic           = 0x377f0682
	walFormatVersion   = 3007000
	sqliteMinPageSize  = 512
	sqliteMaxPageSize  = 65536
	snapshotReadChunk  = 32 * 1024
	snapshotVirtualDB  = "wsmeta-readonly"
)

// ErrSourceChanged reports that the database or WAL identity, size or
// modification time changed while a read-only snapshot was open.
var ErrSourceChanged = errors.New("wssqlite: read-only snapshot source changed while reading")

// ReadOnlySnapshot is an immutable SQLite connection over a database file and
// its committed WAL pages. Close verifies that the source files did not change.
type ReadOnlySnapshot struct {
	db       *sql.DB
	vfs      *sqlitevfs.FS
	dbSrc    *readonlySource
	walSrc   *readonlySource
	walPath  string
	walExist bool
	closed   bool
}

// DB returns the read-only SQLite connection.
func (s *ReadOnlySnapshot) DB() *sql.DB { return s.db }

// OpenReadOnlySnapshot opens dbPath without locking it, creating sidecars,
// loading the database into memory or copying credentials into temporary
// files. Committed WAL pages are overlaid on the database in a synthetic
// read-only file so an EXCLUSIVE WAL with no -shm can be read safely. A
// malformed, corrupt or incomplete WAL fails closed.
func OpenReadOnlySnapshot(ctx context.Context, dbPath string) (*ReadOnlySnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dbPath == "" {
		return nil, errors.New("wssqlite: empty read-only database path")
	}
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("wssqlite: resolve read-only database path: %w", err)
	}
	dbSrc, err := openReadonlySource(abs)
	if err != nil {
		return nil, fmt.Errorf("wssqlite: open read-only database: %w", err)
	}
	snap := &ReadOnlySnapshot{
		dbSrc:    dbSrc,
		walPath:  abs + "-wal",
		walExist: false,
	}
	cleanup := func() {
		if snap.vfs != nil {
			_ = snap.vfs.Close()
		}
		if snap.dbSrc != nil {
			_ = snap.dbSrc.close()
		}
		if snap.walSrc != nil {
			_ = snap.walSrc.close()
		}
	}
	walSrc, exists, err := openReadonlyOptionalSource(snap.walPath)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("wssqlite: open read-only WAL: %w", err)
	}
	snap.walSrc = walSrc
	snap.walExist = exists
	overlay, err := buildReadOnlyOverlay(ctx, dbSrc, walSrc)
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := snap.verifySources(); err != nil {
		cleanup()
		return nil, err
	}
	vfsName, vfsHandle, err := sqlitevfs.New(&readonlyOverlayFS{
		ctx:      ctx,
		name:     snapshotVirtualDB,
		db:       dbSrc.file,
		wal:      readonlyWALFile(walSrc),
		dbSize:   dbSrc.handle.Size,
		pageSize: overlay.pageSize,
		pages:    overlay.pages,
		size:     overlay.size,
		modTime:  dbSrc.handle.ModTime,
	})
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("wssqlite: register read-only VFS: %w", err)
	}
	snap.vfs = vfsHandle
	dsn := fmt.Sprintf("file:%s?mode=ro&immutable=1&vfs=%s", snapshotVirtualDB, vfsName)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("wssqlite: open read-only SQLite connection: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	snap.db = db
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		snap.db = nil
		cleanup()
		return nil, fmt.Errorf("wssqlite: open read-only SQLite snapshot: %w", err)
	}
	if err := snap.verifySources(); err != nil {
		_ = db.Close()
		snap.db = nil
		cleanup()
		return nil, err
	}
	return snap, nil
}

// Close releases the SQLite connection and VFS, then verifies that the source
// database and WAL are unchanged. It never checkpoints or truncates them.
func (s *ReadOnlySnapshot) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	var errs []error
	if s.db != nil {
		if err := s.db.Close(); err != nil {
			errs = append(errs, err)
		}
		s.db = nil
	}
	if s.vfs != nil {
		if err := s.vfs.Close(); err != nil {
			errs = append(errs, err)
		}
		s.vfs = nil
	}
	if err := s.verifySources(); err != nil {
		errs = append(errs, err)
	}
	if s.dbSrc != nil {
		if err := s.dbSrc.close(); err != nil {
			errs = append(errs, err)
		}
		s.dbSrc = nil
	}
	if s.walSrc != nil {
		if err := s.walSrc.close(); err != nil {
			errs = append(errs, err)
		}
		s.walSrc = nil
	}
	return errors.Join(errs...)
}

func readonlyWALFile(src *readonlySource) *os.File {
	if src == nil {
		return nil
	}
	return src.file
}

type readonlySource struct {
	path      string
	file      *os.File
	handle    wsstate.FileStamp
	pathStamp wsstate.FileStamp
}

func openReadonlySource(path string) (*readonlySource, error) {
	f, err := wsstate.OpenReadShared(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("not a regular file")}
	}
	handle, err := wsstate.StatHandle(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	pathStamp, err := wsstate.StatPath(path)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !validReadonlyStamp(handle) || !validReadonlyStamp(pathStamp) ||
		handle.ID != pathStamp.ID || handle.Size != pathStamp.Size || !handle.ModTime.Equal(pathStamp.ModTime) {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %s", ErrSourceChanged, path)
	}
	return &readonlySource{path: path, file: f, handle: handle, pathStamp: pathStamp}, nil
}

func openReadonlyOptionalSource(path string) (*readonlySource, bool, error) {
	src, err := openReadonlySource(path)
	if err == nil {
		return src, true, nil
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return nil, false, err
}

func (s *readonlySource) close() error {
	if s == nil || s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

func (s *ReadOnlySnapshot) verifySources() error {
	if s.dbSrc != nil {
		if err := s.dbSrc.verify(); err != nil {
			return err
		}
	}
	if s.walExist {
		if s.walSrc == nil {
			return fmt.Errorf("%w: %s disappeared", ErrSourceChanged, s.walPath)
		}
		if err := s.walSrc.verify(); err != nil {
			return err
		}
		return nil
	}
	if s.walPath == "" {
		return nil
	}
	_, err := wsstate.StatPath(s.walPath)
	if err == nil {
		return fmt.Errorf("%w: %s appeared", ErrSourceChanged, s.walPath)
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *readonlySource) verify() error {
	if s == nil || s.file == nil {
		return fmt.Errorf("%w: source closed", ErrSourceChanged)
	}
	handle, err := wsstate.StatHandle(s.file)
	if err != nil {
		return fmt.Errorf("wssqlite: stat read-only source %s: %w", s.path, err)
	}
	pathStamp, err := wsstate.StatPath(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s disappeared", ErrSourceChanged, s.path)
		}
		return fmt.Errorf("wssqlite: stat read-only source %s: %w", s.path, err)
	}
	if !sameReadonlyStamp(s.handle, handle) || !sameReadonlyStamp(s.pathStamp, pathStamp) ||
		handle.ID != pathStamp.ID || handle.Size != pathStamp.Size || !handle.ModTime.Equal(pathStamp.ModTime) {
		return fmt.Errorf("%w: %s", ErrSourceChanged, s.path)
	}
	return nil
}

func validReadonlyStamp(s wsstate.FileStamp) bool {
	return s.ID != (wsstate.FileID{}) && s.Size >= 0
}

func sameReadonlyStamp(a, b wsstate.FileStamp) bool {
	if !validReadonlyStamp(a) || !validReadonlyStamp(b) {
		return false
	}
	return a.ID == b.ID && a.Size == b.Size && a.ModTime.Equal(b.ModTime)
}

type readonlyOverlay struct {
	pageSize int64
	pages    map[uint32]int64
	size     int64
}

func buildReadOnlyOverlay(ctx context.Context, dbSrc, walSrc *readonlySource) (*readonlyOverlay, error) {
	overlay := &readonlyOverlay{
		pages: map[uint32]int64{},
		size:  dbSrc.handle.Size,
	}
	if walSrc == nil || walSrc.handle.Size == 0 {
		return overlay, nil
	}
	walSize := walSrc.handle.Size
	if walSize < walHeaderSize {
		return nil, fmt.Errorf("wssqlite: WAL is malformed: header truncated")
	}
	var header [walHeaderSize]byte
	if err := readReadonlyAt(ctx, walSrc.file, 0, header[:]); err != nil {
		return nil, fmt.Errorf("wssqlite: read WAL header: %w", err)
	}
	magic := binary.BigEndian.Uint32(header[0:4])
	if magic != walMagic && magic != walMagic|1 {
		return nil, fmt.Errorf("wssqlite: WAL is malformed: invalid magic 0x%08x", magic)
	}
	if version := binary.BigEndian.Uint32(header[4:8]); version != walFormatVersion {
		return nil, fmt.Errorf("wssqlite: WAL is malformed: unsupported format version %d", version)
	}
	pageSize := binary.BigEndian.Uint32(header[8:12])
	if pageSize < sqliteMinPageSize || pageSize > sqliteMaxPageSize || pageSize&(pageSize-1) != 0 {
		return nil, fmt.Errorf("wssqlite: WAL is malformed: invalid page size %d", pageSize)
	}
	salt1 := binary.BigEndian.Uint32(header[16:20])
	salt2 := binary.BigEndian.Uint32(header[20:24])
	bigEndianChecksum := magic&1 == 1
	s0, s1 := walChecksum(header[:24], bigEndianChecksum, 0, 0)
	if s0 != binary.BigEndian.Uint32(header[24:28]) || s1 != binary.BigEndian.Uint32(header[28:32]) {
		return nil, fmt.Errorf("wssqlite: WAL is malformed: header checksum mismatch")
	}
	if err := validateReadonlyDBPageSize(ctx, dbSrc, pageSize); err != nil {
		return nil, err
	}
	frameSize := int64(walFrameHeaderSize) + int64(pageSize)
	remaining := walSize - walHeaderSize
	if remaining%frameSize != 0 {
		return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing bytes do not form a frame", remaining%frameSize)
	}
	frameCount := remaining / frameSize
	type pendingFrame struct {
		pageNo     uint32
		dataOffset int64
	}
	var pending []pendingFrame
	var lastCommitPages uint32
	frameHeader := make([]byte, walFrameHeaderSize)
	pageBuf := make([]byte, pageSize)
	for frame := int64(0); frame < frameCount; frame++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		offset := walHeaderSize + frame*frameSize
		if err := readReadonlyAt(ctx, walSrc.file, offset, frameHeader); err != nil {
			return nil, fmt.Errorf("wssqlite: read WAL frame header: %w", err)
		}
		pageNo := binary.BigEndian.Uint32(frameHeader[0:4])
		dbPages := binary.BigEndian.Uint32(frameHeader[4:8])
		frameSalt1 := binary.BigEndian.Uint32(frameHeader[8:12])
		frameSalt2 := binary.BigEndian.Uint32(frameHeader[12:16])
		if frameSalt1 != salt1 || frameSalt2 != salt2 {
			return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d salt mismatch", frame+1)
		}
		if pageNo == 0 {
			return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d has zero page number", frame+1)
		}
		if err := readReadonlyAt(ctx, walSrc.file, offset+walFrameHeaderSize, pageBuf); err != nil {
			return nil, fmt.Errorf("wssqlite: read WAL frame page: %w", err)
		}
		s0, s1 = walChecksum(frameHeader[:8], bigEndianChecksum, s0, s1)
		s0, s1 = walChecksum(pageBuf, bigEndianChecksum, s0, s1)
		if s0 != binary.BigEndian.Uint32(frameHeader[16:20]) || s1 != binary.BigEndian.Uint32(frameHeader[20:24]) {
			return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d checksum mismatch", frame+1)
		}
		pending = append(pending, pendingFrame{pageNo: pageNo, dataOffset: offset + walFrameHeaderSize})
		if dbPages == 0 {
			continue
		}
		if uint64(dbPages)*uint64(pageSize) > uint64(^uint64(0)>>1) {
			return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d has invalid database page count %d", frame+1, dbPages)
		}
		for _, f := range pending {
			if f.pageNo > dbPages {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: frame page %d exceeds committed page count %d", f.pageNo, dbPages)
			}
		}
		for _, f := range pending {
			overlay.pages[f.pageNo] = f.dataOffset
		}
		pending = pending[:0]
		lastCommitPages = dbPages
	}
	if len(pending) != 0 {
		return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing frames have no commit record", len(pending))
	}
	overlay.pageSize = int64(pageSize)
	if frameCount > 0 {
		overlay.size = int64(lastCommitPages) * int64(pageSize)
	}
	return overlay, nil
}

func validateReadonlyDBPageSize(ctx context.Context, dbSrc *readonlySource, walPageSize uint32) error {
	size := dbSrc.handle.Size
	if size == 0 {
		return nil
	}
	if size < 100 {
		return fmt.Errorf("wssqlite: database header is incomplete")
	}
	var header [100]byte
	if err := readReadonlyAt(ctx, dbSrc.file, 0, header[:]); err != nil {
		return fmt.Errorf("wssqlite: read database header: %w", err)
	}
	if !bytes.Equal(header[:16], []byte("SQLite format 3\x00")) {
		return fmt.Errorf("wssqlite: database header is malformed")
	}
	dbPageSize := uint32(binary.BigEndian.Uint16(header[16:18]))
	if dbPageSize == 1 {
		dbPageSize = 65536
	}
	if dbPageSize != walPageSize {
		return fmt.Errorf("wssqlite: database page size %d does not match WAL page size %d", dbPageSize, walPageSize)
	}
	return nil
}

func readReadonlyAt(ctx context.Context, f *os.File, off int64, buf []byte) error {
	if off < 0 {
		return errors.New("wssqlite: negative read offset")
	}
	total := 0
	for total < len(buf) {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := len(buf) - total
		if chunk > snapshotReadChunk {
			chunk = snapshotReadChunk
		}
		n, err := f.ReadAt(buf[total:total+chunk], off+int64(total))
		total += n
		if err != nil {
			if errors.Is(err, io.EOF) && total == len(buf) {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}

func walChecksum(data []byte, bigEndian bool, s0, s1 uint32) (uint32, uint32) {
	for len(data) >= 8 {
		var x0, x1 uint32
		if bigEndian {
			x0 = binary.BigEndian.Uint32(data[0:4])
			x1 = binary.BigEndian.Uint32(data[4:8])
		} else {
			x0 = binary.LittleEndian.Uint32(data[0:4])
			x1 = binary.LittleEndian.Uint32(data[4:8])
		}
		s0 += x0 + s1
		s1 += x1 + s0
		data = data[8:]
	}
	return s0, s1
}
