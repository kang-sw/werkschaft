package wsauditstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
)

func (s *Store) archiveHistory(dir, name string) (*historyEvidence, error) {
	f, err := openSegmentReader(filepath.Join(s.opts.ArchiveRoot, dir, name))
	if err != nil {
		return nil, err
	}
	defer closeFile(f)
	gz, err := openGzip(bufio.NewReaderSize(recoveryReader{f}, archiveVerifyBufferBytes))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	head, err := io.ReadAll(io.LimitReader(gz, HeaderBound+1))
	if err != nil {
		return nil, err
	}
	nl := bytes.IndexByte(head, '\n')
	if nl < 0 {
		return nil, errors.New("archive header is incomplete")
	}
	var ln line
	if json.Unmarshal(head[:nl], &ln) != nil || ln.T != lineHeader || ln.V != RingSchemaVersion || ln.State == nil || sessionDirName(ln.Session) != dir {
		return nil, errors.New("archive header is unsupported")
	}
	return cloneHistory(ln.State.History), nil
}

// An old writer may rotate the lifecycle index with its fixed-shape struct.
// When that loses coverage metadata, explicit RAW recovery can rebuild just
// coverage from bounded archive headers of the same generation. A committed
// coverage checkpoint is authoritative: an uncovered gap is real loss and
// needs no archive opens. Never seed
// source watermarks, loss counters, or event indexes from those headers.
func (s *Store) restoreArchiveCoverage(r *ring, dir string, segs []segment) {
	h := r.historySnapshot()
	if h == nil || !r.cut || h.Revision != 0 {
		return
	}
	// historySnapshot includes inferred Cut; inspect persisted Cut separately.
	if r.history.Cut {
		return
	}
	entries, err := readDir(filepath.Join(s.opts.ArchiveRoot, dir))
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return
	}
	for _, entry := range entries {
		seg, ok := parseArchive(dir, entry.Name(), 0)
		if !ok || entry.IsDir() {
			continue
		}
		archived, err := s.archiveHistory(dir, entry.Name())
		if err != nil || archived == nil || archived.Generation != h.Generation {
			continue
		}
		if err := h.freeze(seg.id.seq); err != nil {
			return
		}
	}
	h.Cut = r.history.Cut
	r.restoreHistory(segs, h)
}
