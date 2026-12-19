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
)

const (
	walHeaderSize      = 32
	walFrameHeaderSize = 24
	walMagic           = 0x377f0682
	walFormatVersion   = 3007000
	sqliteMinPageSize  = 512
	sqliteMaxPageSize  = 65536
	snapshotReadChunk  = 32 * 1024

	walIndexVersion      = 3007000
	walIndexHdrSize      = 48
	walIndexShmHeaderLen = 2 * walIndexHdrSize

	// readonlyWALIndexBudgetBytes bounds the resident page and pending
	// transaction indexes while scanning an untrusted WAL. Each map entry is
	// budgeted at 64 bytes; exceeding the explicit entry cap fails closed
	// instead of growing with attacker-controlled duplicate or distinct pages.
	readonlyWALIndexBudgetBytes = 16 << 20
	readonlyWALIndexEntryBytes  = 64
	readonlyWALMaxIndexEntries  = readonlyWALIndexBudgetBytes / readonlyWALIndexEntryBytes
)

// ErrSourceChanged reports that the database or WAL identity, size or
// modification time changed while a read-only snapshot was open.
var ErrSourceChanged = errors.New("wssqlite: read-only snapshot source changed while reading")

// ReadOnlySnapshot is an immutable SQLite connection over a database file and
// its committed WAL pages. Close verifies that the source files did not change.
type ReadOnlySnapshot struct {
	db          *sql.DB
	registry    *readonlyVFSRegistry
	virtualName string
	dbSrc       *readonlySource
	walSrc      *readonlySource
	walPath     string
	walExist    bool
	shmSrc      *readonlySource
	shmPath     string
	shmExist    bool
	shmHeader   []byte
	closed      bool
}

// DB returns the read-only SQLite connection.
func (s *ReadOnlySnapshot) DB() *sql.DB { return s.db }

// SnapshotOptions configures a read-only snapshot. The zero value is strict.
type SnapshotOptions struct {
	// ExclusiveWALRetainedBytes opts into checking for recycled frames in
	// an EXCLUSIVE WAL without a shared index. Set it to the writer's positive
	// journal_size_limit in bytes. A verified older-generation suffix after
	// the committed current prefix is then ignored (never applied), and only
	// a WAL of exactly that size may end in a partial frame from an older
	// generation. Zero (or any SHM-paired WAL) keeps the strict behaviour:
	// every unindexed frame must belong to the current generation.
	ExclusiveWALRetainedBytes int64
}

// OpenReadOnlySnapshot opens dbPath without locking it, creating sidecars,
// loading the database into memory or copying credentials into temporary
// files. Committed WAL pages are overlaid on the database in a synthetic
// read-only file so an EXCLUSIVE WAL with no -shm can be read safely. A
// malformed, corrupt or incomplete WAL fails closed. Supply at most one
// options value. Without one, unindexed WALs must be entirely current.
func OpenReadOnlySnapshot(ctx context.Context, dbPath string, options ...SnapshotOptions) (*ReadOnlySnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dbPath == "" {
		return nil, errors.New("wssqlite: empty read-only database path")
	}
	var opts SnapshotOptions
	if len(options) > 1 {
		return nil, errors.New("wssqlite: multiple snapshot options")
	}
	if len(options) == 1 {
		opts = options[0]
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
		shmPath:  abs + "-shm",
		shmExist: false,
	}
	cleanup := func() {
		if snap.db != nil {
			_ = snap.db.Close()
			snap.db = nil
		}
		snap.releaseVFS()
		if snap.dbSrc != nil {
			_ = snap.dbSrc.close()
			snap.dbSrc = nil
		}
		if snap.walSrc != nil {
			_ = snap.walSrc.close()
			snap.walSrc = nil
		}
		if snap.shmSrc != nil {
			_ = snap.shmSrc.close()
			snap.shmSrc = nil
		}
	}
	walSrc, exists, err := openReadonlyOptionalSource(snap.walPath)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("wssqlite: open read-only WAL: %w", err)
	}
	snap.walSrc = walSrc
	snap.walExist = exists
	shmSrc, shmExists, err := openReadonlyOptionalSource(snap.shmPath)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("wssqlite: open read-only WAL index: %w", err)
	}
	snap.shmSrc = shmSrc
	snap.shmExist = shmExists
	var shmIndex *readonlyWALIndex
	if walSrc != nil && walSrc.handle.Size > 0 && shmSrc != nil {
		index, header, err := readReadonlyWALIndex(ctx, shmSrc)
		if err != nil {
			cleanup()
			return nil, err
		}
		shmIndex = index
		snap.shmHeader = header
	}
	overlay, err := buildReadOnlyOverlay(ctx, dbSrc, walSrc, shmIndex, opts)
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := snap.verifySources(); err != nil {
		cleanup()
		return nil, err
	}
	vfsName, registry, err := readonlyVFS()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("wssqlite: register read-only VFS: %w", err)
	}
	snap.registry = registry
	snap.virtualName = registry.register(&readonlyOverlayFS{
		ctx:      ctx,
		db:       dbSrc.file,
		wal:      readonlyWALFile(walSrc),
		dbSize:   dbSrc.handle.Size,
		pageSize: overlay.pageSize,
		pages:    overlay.pages,
		size:     overlay.size,
		modTime:  dbSrc.handle.ModTime,
	})
	dsn := fmt.Sprintf("file:%s?mode=ro&immutable=1&vfs=%s", snap.virtualName, vfsName)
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
		cleanup()
		return nil, fmt.Errorf("wssqlite: open read-only SQLite snapshot: %w", err)
	}
	if err := snap.verifySources(); err != nil {
		cleanup()
		return nil, err
	}
	return snap, nil
}

// releaseVFS removes this snapshot's virtual file from the process-lifetime
// read-only VFS registry. It must run only after the snapshot database has
// been closed so SQLite can no longer open the virtual file.
func (s *ReadOnlySnapshot) releaseVFS() {
	if s.registry != nil && s.virtualName != "" {
		s.registry.remove(s.virtualName)
		s.virtualName = ""
	}
}

// Close releases the SQLite connection and virtual file registration, then
// verifies that the source database and WAL are unchanged. It never
// checkpoints or truncates them.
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
	s.releaseVFS()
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
	if s.shmSrc != nil {
		if err := s.shmSrc.close(); err != nil {
			errs = append(errs, err)
		}
		s.shmSrc = nil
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
	} else if s.walPath != "" {
		if err := requireReadonlyAbsent(s.walPath); err != nil {
			return err
		}
	}
	if s.shmExist {
		if s.shmSrc == nil {
			return fmt.Errorf("%w: %s disappeared", ErrSourceChanged, s.shmPath)
		}
		if err := s.shmSrc.verify(); err != nil {
			return err
		}
		if len(s.shmHeader) > 0 {
			current := make([]byte, len(s.shmHeader))
			if err := readReadonlyAt(context.Background(), s.shmSrc.file, 0, current); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrSourceChanged, s.shmPath, err)
			}
			if !bytes.Equal(current, s.shmHeader) {
				return fmt.Errorf("%w: %s header changed", ErrSourceChanged, s.shmPath)
			}
		}
	} else if s.shmPath != "" {
		if err := requireReadonlyAbsent(s.shmPath); err != nil {
			return err
		}
	}
	return nil
}

func requireReadonlyAbsent(path string) error {
	_, err := wsstate.StatPath(path)
	if err == nil {
		return fmt.Errorf("%w: %s appeared", ErrSourceChanged, path)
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

type readonlyWALIndex struct {
	mxFrame     uint32
	nPage       uint32
	pageSize    uint32
	bigEndCksum bool
	salt        [8]byte
}

func readReadonlyWALIndex(ctx context.Context, shmSrc *readonlySource) (*readonlyWALIndex, []byte, error) {
	if shmSrc == nil {
		return nil, nil, errors.New("wssqlite: WAL index source is missing")
	}
	if shmSrc.handle.Size < walIndexShmHeaderLen {
		return nil, nil, fmt.Errorf("wssqlite: WAL index is malformed: header truncated")
	}
	raw := make([]byte, walIndexShmHeaderLen)
	if err := readReadonlyAt(ctx, shmSrc.file, 0, raw); err != nil {
		return nil, nil, fmt.Errorf("wssqlite: read WAL index header: %w", err)
	}
	if !bytes.Equal(raw[:walIndexHdrSize], raw[walIndexHdrSize:]) {
		return nil, nil, fmt.Errorf("wssqlite: WAL index is malformed: header copies disagree")
	}
	hdr := raw[:walIndexHdrSize]
	if version := binary.NativeEndian.Uint32(hdr[0:4]); version != walIndexVersion {
		return nil, nil, fmt.Errorf("wssqlite: WAL index is malformed: unsupported version %d", version)
	}
	if hdr[12] != 1 {
		return nil, nil, fmt.Errorf("wssqlite: WAL index is malformed: uninitialized header")
	}
	if hdr[13] > 1 {
		return nil, nil, fmt.Errorf("wssqlite: WAL index is malformed: invalid checksum byte order flag %d", hdr[13])
	}
	s0, s1 := walChecksumNative(hdr[:40], 0, 0)
	if s0 != binary.NativeEndian.Uint32(hdr[40:44]) || s1 != binary.NativeEndian.Uint32(hdr[44:48]) {
		return nil, nil, fmt.Errorf("wssqlite: WAL index is malformed: header checksum mismatch")
	}
	encodedPageSize := binary.NativeEndian.Uint16(hdr[14:16])
	pageSize := uint32(encodedPageSize & 0xfe00)
	if encodedPageSize&1 != 0 {
		pageSize |= 1 << 16
	}
	idx := &readonlyWALIndex{
		mxFrame:     binary.NativeEndian.Uint32(hdr[16:20]),
		nPage:       binary.NativeEndian.Uint32(hdr[20:24]),
		pageSize:    pageSize,
		bigEndCksum: hdr[13] != 0,
	}
	copy(idx.salt[:], hdr[32:40])
	return idx, raw, nil
}

type readonlyOverlay struct {
	pageSize int64
	pages    map[uint32]int64
	size     int64
}

func buildReadOnlyOverlay(ctx context.Context, dbSrc, walSrc *readonlySource, shmIndex *readonlyWALIndex, opts SnapshotOptions) (*readonlyOverlay, error) {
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
	checkpointSeq := binary.BigEndian.Uint32(header[12:16])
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
	trailingBytes := remaining % frameSize
	// Recycled-tail acceptance is caller-scoped opt-in and never applies
	// when a validated SHM index exists: SHM-paired WALs keep the strict
	// scan below, and an invalid SHM fails earlier instead of falling back.
	recycledTail := opts.ExclusiveWALRetainedBytes > 0 && shmIndex == nil
	partialTail := false
	if trailingBytes != 0 {
		// A partial final frame is admissible only at exactly the caller's
		// retained-size bound, with a readable 24-byte frame header. Its
		// older-generation witness is checked after the full frames below;
		// every other unaligned size stays an unconditional error.
		if recycledTail && walSize == opts.ExclusiveWALRetainedBytes && trailingBytes >= walFrameHeaderSize {
			partialTail = true
		} else {
			return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing bytes do not form a frame", trailingBytes)
		}
	}
	frameCount := remaining / frameSize
	if shmIndex != nil {
		if !bytes.Equal(shmIndex.salt[:], header[16:24]) {
			return nil, fmt.Errorf("wssqlite: WAL index is malformed: salt does not match WAL header")
		}
		if shmIndex.pageSize != pageSize {
			return nil, fmt.Errorf("wssqlite: WAL index is malformed: page size %d does not match WAL page size %d", shmIndex.pageSize, pageSize)
		}
		if shmIndex.bigEndCksum != bigEndianChecksum {
			return nil, fmt.Errorf("wssqlite: WAL index is malformed: checksum byte order flag does not match WAL header")
		}
		if int64(shmIndex.mxFrame) > frameCount {
			return nil, fmt.Errorf("wssqlite: WAL index is malformed: committed frame %d exceeds WAL frame count %d", shmIndex.mxFrame, frameCount)
		}
	}
	// Without a validated WAL index every frame must belong to the current
	// generation, unless the caller opted into the recycled-tail witness
	// below. With an index, only the committed prefix is parsed strictly;
	// bytes past mxFrame are an older WAL generation left in place by SQLite
	// PASSIVE checkpoint recycling. A current-generation frame in that tail is
	// an uncommitted or corrupt frame and fails closed instead of being ignored.
	//
	// Recycled-tail witness (unindexed EXCLUSIVE WALs only): SQLite restarts
	// the WAL after a checkpoint by incrementing checkpointSeq and salt1
	// together and randomizing salt2, so frames left behind by an older
	// generation carry salt1 = headerSalt1-age for some age in
	// [1, checkpointSeq], ages never decrease along the file, and salt2 is
	// constant within a generation. Non-decreasing age makes same-age frames
	// contiguous, so remembering only the last (age, salt2) pair enforces
	// the per-age salt2 rule in O(1) state. Residual ambiguity: without an
	// -shm index no reader can cryptographically prove provenance against
	// arbitrary coordinated multi-field corruption; these age/salt2 rules
	// plus the first-mismatch checksum guard are conservative fail-closed
	// witnesses grounded in that writer behaviour, not a proof.
	limit := frameCount
	if shmIndex != nil {
		limit = int64(shmIndex.mxFrame)
	}
	pending := make(map[uint32]int64)
	var pendingFrames int64
	var lastCommitPages uint32
	committedCurrent := false
	staleTail := false
	var staleAge, staleSalt2 uint32
	checkStaleSalt := func(frameNo int64, frameSalt1, frameSalt2 uint32) error {
		if frameSalt1 == salt1 && frameSalt2 == salt2 {
			return fmt.Errorf("frame %d salt mismatch: current salt reappears in stale tail", frameNo)
		}
		age := salt1 - frameSalt1 // uint32 wrap is intended: older generations sit below the header salt
		if checkpointSeq == 0 || age == 0 || age > checkpointSeq {
			return fmt.Errorf("frame %d salt mismatch: stale salt age %d outside [1, %d]", frameNo, age, checkpointSeq)
		}
		if staleTail && age < staleAge {
			return fmt.Errorf("frame %d salt mismatch: stale salt age %d decreases after %d", frameNo, age, staleAge)
		}
		if staleTail && age == staleAge && frameSalt2 != staleSalt2 {
			return fmt.Errorf("frame %d salt mismatch: inconsistent salt2 for stale salt age %d", frameNo, age)
		}
		staleAge = age
		staleSalt2 = frameSalt2
		staleTail = true
		return nil
	}
	frameHeader := make([]byte, walFrameHeaderSize)
	pageBuf := make([]byte, pageSize)
	for frame := int64(0); frame < limit; frame++ {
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
		if staleTail {
			// Header-only scan: suffix pages and commit sizes are never
			// applied to the snapshot.
			if err := checkStaleSalt(frame+1, frameSalt1, frameSalt2); err != nil {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: %w", err)
			}
			continue
		}
		if frameSalt1 != salt1 || frameSalt2 != salt2 {
			if !recycledTail || !committedCurrent || pendingFrames != 0 {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d salt mismatch", frame+1)
			}
			// First mismatched full frame: WAL checksums cover only the
			// first 8 frame-header bytes plus the payload and exclude the
			// salts, so a still-matching rolling checksum means salt-only
			// corruption of a current frame, not a recycled older frame.
			// Read this one payload (once) as a continuation of the current
			// chain; later suffix frames stay header-only.
			if err := readReadonlyAt(ctx, walSrc.file, offset+walFrameHeaderSize, pageBuf); err != nil {
				return nil, fmt.Errorf("wssqlite: read WAL frame page: %w", err)
			}
			guardS0, guardS1 := walChecksum(frameHeader[:8], bigEndianChecksum, s0, s1)
			guardS0, guardS1 = walChecksum(pageBuf, bigEndianChecksum, guardS0, guardS1)
			if guardS0 == binary.BigEndian.Uint32(frameHeader[16:20]) && guardS1 == binary.BigEndian.Uint32(frameHeader[20:24]) {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d salt mismatch with matching checksum (suspected salt-only corruption)", frame+1)
			}
			if err := checkStaleSalt(frame+1, frameSalt1, frameSalt2); err != nil {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: %w", err)
			}
			continue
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
		if _, exists := pending[pageNo]; !exists {
			if len(overlay.pages)+len(pending) >= readonlyWALMaxIndexEntries {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: page index exceeds %d-entry bound", readonlyWALMaxIndexEntries)
			}
		}
		pending[pageNo] = offset + walFrameHeaderSize
		pendingFrames++
		if dbPages == 0 {
			continue
		}
		if uint64(dbPages)*uint64(pageSize) > uint64(^uint64(0)>>1) {
			return nil, fmt.Errorf("wssqlite: WAL is malformed: frame %d has invalid database page count %d", frame+1, dbPages)
		}
		for page := range pending {
			if page > dbPages {
				return nil, fmt.Errorf("wssqlite: WAL is malformed: frame page %d exceeds committed page count %d", page, dbPages)
			}
		}
		for page, dataOffset := range pending {
			overlay.pages[page] = dataOffset
		}
		clear(pending)
		pendingFrames = 0
		lastCommitPages = dbPages
		committedCurrent = true
	}
	if len(pending) != 0 {
		return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing frames have no commit record", pendingFrames)
	}
	if partialTail {
		// The retained-size fragment carries a full 24-byte header but no
		// complete payload, so only the same older-generation age/salt2
		// witness can admit it, and only after a committed current prefix
		// with zero pending frames.
		if !committedCurrent || pendingFrames != 0 {
			return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing bytes do not form a frame", trailingBytes)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		partialOffset := walHeaderSize + frameCount*frameSize
		if err := readReadonlyAt(ctx, walSrc.file, partialOffset, frameHeader); err != nil {
			return nil, fmt.Errorf("wssqlite: read WAL frame header: %w", err)
		}
		partialSalt1 := binary.BigEndian.Uint32(frameHeader[8:12])
		partialSalt2 := binary.BigEndian.Uint32(frameHeader[12:16])
		if err := checkStaleSalt(frameCount+1, partialSalt1, partialSalt2); err != nil {
			return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing bytes do not form a frame: %w", trailingBytes, err)
		}
	}
	if shmIndex != nil {
		if limit > 0 && lastCommitPages != shmIndex.nPage {
			return nil, fmt.Errorf("wssqlite: WAL index is malformed: page count %d does not match WAL commit %d", shmIndex.nPage, lastCommitPages)
		}
		for frame := limit; frame < frameCount; frame++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			offset := walHeaderSize + frame*frameSize
			if err := readReadonlyAt(ctx, walSrc.file, offset, frameHeader); err != nil {
				return nil, fmt.Errorf("wssqlite: read WAL frame header: %w", err)
			}
			frameSalt1 := binary.BigEndian.Uint32(frameHeader[8:12])
			frameSalt2 := binary.BigEndian.Uint32(frameHeader[12:16])
			if frameSalt1 == salt1 && frameSalt2 == salt2 {
				return nil, fmt.Errorf("wssqlite: WAL is incomplete: %d trailing frames have no commit record", frameCount-limit)
			}
		}
	}
	overlay.pageSize = int64(pageSize)
	if limit > 0 {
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

func walChecksumNative(data []byte, s0, s1 uint32) (uint32, uint32) {
	for len(data) >= 8 {
		s0 += binary.NativeEndian.Uint32(data[0:4]) + s1
		s1 += binary.NativeEndian.Uint32(data[4:8]) + s0
		data = data[8:]
	}
	return s0, s1
}
