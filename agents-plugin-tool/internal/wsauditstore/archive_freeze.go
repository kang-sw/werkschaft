package wsauditstore

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const archiveWriteBufferBytes = 256 << 10

var (
	archiveRename = renameArchive
	archiveCopy   = func(dst io.Writer, src io.Reader) (int64, error) {
		return io.CopyBuffer(dst, src, make([]byte, 32<<10))
	}
	archiveUnique = func() (string, error) {
		var raw [16]byte
		_, err := rand.Read(raw[:])
		return hex.EncodeToString(raw[:]), err
	}
)

// Count streaming operations too; the inventory holds no permanent cold handle.
type archiveReader struct{ file *os.File }

func (r archiveReader) Read(p []byte) (int, error) {
	wsstate.CountFileIO("read")
	return r.file.Read(p)
}

type archiveWriter struct{ file *os.File }

func (w archiveWriter) Write(p []byte) (int, error) { return writeFile(w.file, p) }

func readableArchiveSource(path, dir string) (string, error) {
	head, err := readHead(path, int(HeaderBound)+1)
	if err != nil {
		return "", err
	}
	nl := bytes.IndexByte(head, '\n')
	if nl < 0 {
		return "", errors.New("segment header is incomplete")
	}
	var ln line
	if err := json.Unmarshal(head[:nl], &ln); err != nil {
		return "", err
	}
	if ln.T != lineHeader || ln.V != RingSchemaVersion || ln.State == nil || ln.Session == "" || sessionDirName(ln.Session) != dir {
		return "", errors.New("segment has an unreadable or unsupported header")
	}
	return ln.Session, nil
}

// freezeSegment is a writer operation, never called by append itself. Its
// caller must have finished inventory and registry startup first. It refuses
// the newest RAW segment; a closed session's final segment needs a recovery
// snapshot before it can join the sealed candidates.
func (s *Store) freezeSegment(id segmentIdentity) error {
	if !s.inventoryReady || !s.retentionStarted {
		return errors.New("archive retention is deferred")
	}
	s.segments.mu.RLock()
	seg, ok := s.segments.entries[id]
	s.segments.mu.RUnlock()
	if !ok || !seg.raw || !seg.sealed {
		return errors.New("segment is not sealed RAW")
	}
	s.mu.Lock()
	info := s.sessions[id.dir]
	s.mu.Unlock()
	if info == nil {
		return errors.New("segment session is unavailable")
	}
	if info.ring != nil && info.ring.forceRotate {
		return errors.New("RAW recovery tail is incomplete")
	}
	if info.evictFailed || info.newer {
		return errors.New("segment retention is deferred after a failure")
	}
	if protectedSegment(seg, info, s.alive(info)) {
		return errors.New("segment belongs to a protected window")
	}
	defer info.beginValidationPass()()
	path := filepath.Join(s.opts.Root, id.dir, segmentName(id.seq))
	hdr, err := s.validateRawHeader(info, seg)
	if err != nil {
		info.evictFailed = true
		return err
	}
	// A hashed directory's identity may only become known from its header.
	// Re-evaluate protection after resolving it, before any destructive work.
	if info.session == "" {
		info.session = hdr.session
	}
	if protectedSegment(seg, info, s.alive(info)) {
		return errors.New("segment belongs to a protected window")
	}
	if err := s.freezeRingReadable(info); err != nil {
		info.evictFailed = true
		return err
	}
	if seg.archiveName != "" {
		if err := s.verifyArchiveCached(info, seg, path); err != nil {
			info.evictFailed = true
			return err
		}
	}
	if seg.archiveName == "" {
		name, size, err := s.writeArchive(seg, path)
		if err != nil {
			info.evictFailed = true
			return err
		}
		seg.archiveName, seg.archiveSize = name, size
		s.segments.addArchive(seg) // writeArchive already accounted compressed bytes
	}
	return s.finishFreeze(info, seg)
}

func (s *Store) writeArchive(seg retainedSegment, source string) (name string, size int64, err error) {
	unique, err := archiveUnique()
	if err != nil {
		return "", 0, err
	}
	dir := filepath.Join(s.opts.ArchiveRoot, seg.id.dir)
	if err := mkdirPrivate(dir); err != nil {
		return "", 0, err
	}
	name = archiveName(seg.id, unique)
	tmp := filepath.Join(dir, archiveTempPrefix+unique+".tmp")
	f, err := createSegment(tmp)
	if err != nil {
		return "", 0, err
	}
	committed := false
	w := &archiveByteWriter{dst: archiveWriter{f}, store: s}
	buf := bufio.NewWriterSize(w, archiveWriteBufferBytes)
	defer func() {
		if f != nil {
			err = errors.Join(err, closeFile(f))
		}
		if !committed {
			if rmErr := removeFile(tmp); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				s.archiveTemps[tmp] = w.n
			} else {
				s.mu.Lock()
				s.total -= w.n
				s.mu.Unlock()
			}
		}
	}()
	src, err := openSegmentReader(source)
	if err != nil {
		return "", 0, err
	}
	defer func() {
		if src != nil {
			err = errors.Join(err, closeFile(src))
		}
	}()
	// Bind the archive identity to the source generation. A stale scan must
	// not archive a recreated seq under its predecessor's identity.
	wsstate.CountFileIO("stat")
	st, err := src.Stat()
	if err != nil {
		return "", 0, err
	}
	if st.Size() != seg.rawSize || st.ModTime().UnixNano() != seg.id.seal {
		return "", 0, errors.New("RAW segment changed since inventory")
	}
	gz := gzip.NewWriter(buf)
	copied, err := archiveCopy(gz, archiveReader{src})
	if err == nil && copied != seg.rawSize {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		_ = gz.Close()
		_ = buf.Flush()
		return "", 0, err
	}
	if err := gz.Close(); err != nil {
		return "", 0, err
	}
	if err := buf.Flush(); err != nil {
		return "", 0, err
	}
	if err := closeFile(f); err != nil {
		f = nil
		return "", 0, err
	}
	f = nil
	if err := closeFile(src); err != nil {
		src = nil
		return "", 0, err
	}
	src = nil
	// Platform rename refuses an existing final path atomically. Randomness
	// avoids ordinary collisions; refusal protects even an injected collision.
	if err := archiveRename(tmp, filepath.Join(dir, name)); err != nil {
		return "", 0, err
	}
	committed = true
	return name, w.n, nil
}

type archiveByteWriter struct {
	store *Store
	dst   io.Writer
	n     int64
}

func (w *archiveByteWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	w.n += int64(n)
	w.store.mu.Lock()
	w.store.total += int64(n)
	w.store.mu.Unlock()
	return n, err
}

// freezeRingReadable fails closed for any unreadable/newer RAW header, even
// when ordinary loaded recovery was able to skip damaged older records.
func (s *Store) freezeRingReadable(info *sessionInfo) error {
	defer info.beginValidationPass()()
	if info.newer {
		return ErrNewerFormat
	}
	if info.ring != nil && errors.Is(info.ring.readOnly, ErrNewerFormat) {
		info.newer = true
		return ErrNewerFormat
	}
	if !info.scanned {
		if s.foreign(info) {
			return ErrNewerFormat
		}
	}
	entries, _ := s.segments.snapshot(info.dir)
	info.pruneRawHeaders(entries)
	for _, seg := range entries {
		if !seg.raw {
			continue
		}
		if _, err := s.validateRawHeader(info, seg); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) finishFreeze(info *sessionInfo, seg retainedSegment) error {
	info.mu.Lock()
	defer info.mu.Unlock()
	defer info.changing()()
	defer s.dropSegmentReads(seg.id, true)
	r := info.ring
	if r == nil {
		entries, _ := s.segments.snapshot(info.dir)
		var newest uint64
		for _, entry := range entries {
			if entry.raw {
				newest = max(newest, entry.id.seq)
			}
		}
		if newest <= seg.id.seq {
			return errors.New("newest RAW recovery segment cannot be unlinked")
		}
	}
	if r != nil && (len(r.segs) < 2 || r.segs[len(r.segs)-1].seq == seg.id.seq) {
		return errors.New("newest RAW recovery segment cannot be unlinked")
	}
	if err := s.checkpointFreeze(info, seg); err != nil {
		return err
	}
	if err := removeFile(filepath.Join(s.opts.Root, seg.id.dir, segmentName(seg.id.seq))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		info.evictFailed = true
		return fmt.Errorf("archive committed; RAW unlink deferred: %w", err)
	}
	if r != nil {
		r.detachSegment(seg.id.seq, true)
		s.account(info)
	} else {
		s.mu.Lock()
		s.total -= seg.rawSize
		info.bytes -= seg.rawSize
		s.mu.Unlock()
		s.segments.forgetRaw(seg.id)
	}
	info.forgetRawHeader(seg.id.seq)
	return nil
}

func (i *segmentInventory) forgetRaw(id segmentIdentity) {
	i.mu.Lock()
	defer i.mu.Unlock()
	entry, ok := i.entries[id]
	if !ok || !entry.raw {
		return
	}
	entry.raw = false
	i.rawBytes -= entry.rawSize
	if entry.archiveName == "" {
		delete(i.entries, id)
	} else {
		i.entries[id] = entry
	}
	if i.raw[id.dir][id.seq] == id {
		delete(i.raw[id.dir], id.seq)
	}
	i.changed(id.dir)
	i.recountCandidates(id.dir)
}
