package wsauditstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
)

func (s *Store) resolveRetentionSession(info *sessionInfo) error {
	entries, _ := s.segments.snapshot(info.dir)
	for _, seg := range entries {
		if seg.raw {
			session, err := readableArchiveSource(filepath.Join(s.opts.Root, info.dir, segmentName(seg.id.seq)), info.dir)
			if err != nil {
				return err
			}
			info.session = session
			return nil
		}
	}
	return errors.New("session identity is unavailable")
}

func (s *Store) retentionRecoveryPoint(info *sessionInfo, alive bool) (retentionSession, error) {
	return s.retentionRecoveryPointWithTail(info, alive, sealedTailState{})
}

func (s *Store) retentionRecoveryPointWithTail(info *sessionInfo, alive bool, sealed sealedTailState) (retentionSession, error) {
	state := retentionSession{info: info, alive: alive}
	entries, _ := s.segments.snapshot(info.dir)
	if len(entries) == 0 {
		return state, nil
	}
	// Prefer the newest complete RAW recovery header; an interrupted rotation
	// may leave additional empty/torn segments after it, which must also stay.
	for _, seg := range entries {
		if seg.raw {
			state.keepRAW = max(state.keepRAW, seg.id.seq)
		}
	}
	if state.keepRAW == 0 {
		newest := entries[len(entries)-1]
		if err := s.readableColdHeader(newest, newest.archiveName); err != nil {
			return state, err
		}
		state.keepZip = newest.id
		return state, nil
	}
	if r := info.ring; r != nil && !r.forceRotate && r.readOnly == nil {
		state.rawData = len(r.segs) > 1 || (len(r.segs) == 1 && r.segs[0].content)
		return state, nil
	}
	if sealed.recovered {
		// sealClosedTailState just recovered and validated the tail on this
		// writer pass; reuse its rawData instead of re-reading the directory.
		state.rawData = sealed.rawData
	} else {
		if s.foreign(info) {
			return state, ErrNewerFormat
		}
		// Header probes alone cannot prove the latest boundary is readable. Do
		// not trim an older recovery point when the tail's full read fails.
		tail := s.recoverHistoryTailMetadata(info, filepath.Join(s.opts.Root, info.dir))
		if tail == nil {
			return state, errors.New("cannot read the recovery tail; nothing removed")
		}
		state.rawData = len(tail.segs) > 1 || (len(tail.segs) == 1 && tail.segs[0].content)
		tail.retire()
	}
	var rawSegs []retainedSegment
	for _, seg := range entries {
		if seg.raw {
			rawSegs = append(rawSegs, seg)
		}
	}
	sort.Slice(rawSegs, func(i, j int) bool { return rawSegs[i].id.seq > rawSegs[j].id.seq })
	// Older headers are not probed here: freezeSegment revalidates each victim
	// with validateRawHeader; evictRetainedSegment uses readableArchiveSource.
	var keep uint64
	for _, seg := range rawSegs {
		if sealed.keepRAW != 0 && seg.id.seq == sealed.keepRAW {
			keep = seg.id.seq
			break
		}
		if _, ok := info.cachedRawHeader(seg); ok {
			keep = seg.id.seq
			break
		}
		head, err := readHead(filepath.Join(s.opts.Root, info.dir, segmentName(seg.id.seq)), int(HeaderBound)+1)
		if err != nil {
			return state, err
		}
		if completeHeader(head) {
			keep = seg.id.seq
			break
		}
	}
	if keep == 0 {
		return state, errors.New("no readable complete recovery header; nothing removed")
	}
	state.keepRAW = keep
	return state, nil
}

// readableColdHeader bounds work independently of the archived body size.
// A retention deletion never discards a segment naming an unsupported schema.
func (s *Store) readableColdHeader(seg retainedSegment, name string) error {
	f, err := openSegmentReader(filepath.Join(s.opts.ArchiveRoot, seg.id.dir, name))
	if err != nil {
		return err
	}
	defer closeFile(f)
	gz, err := openGzip(bufio.NewReaderSize(retentionReader{f}, 16<<10))
	if err != nil {
		return err
	}
	defer gz.Close()
	head, err := io.ReadAll(io.LimitReader(gz, HeaderBound+1))
	if err != nil {
		return err
	}
	nl := bytes.IndexByte(head, '\n')
	if nl < 0 {
		return errors.New("archive header is incomplete")
	}
	var ln line
	if json.Unmarshal(head[:nl], &ln) != nil || ln.T != lineHeader || ln.V != RingSchemaVersion ||
		ln.State == nil || ln.Session == "" || sessionDirName(ln.Session) != seg.id.dir {
		return errors.New("archive has an unreadable or unsupported header")
	}
	return nil
}

// evictRetainedSegment removes physical representations with deltas after
// each successful unlink. A failed unlink leaves that representation counted.
// Callers already chose a strictly newer recoverable segment to keep.
func (s *Store) evictRetainedSegment(info *sessionInfo, seg retainedSegment) error {
	if seg.raw {
		if _, err := readableArchiveSource(filepath.Join(s.opts.Root, info.dir, segmentName(seg.id.seq)), info.dir); err != nil {
			return err
		}
	}
	for _, copy := range seg.archiveCopies {
		if err := s.readableColdHeader(seg, copy.name); err != nil {
			return err
		}
	}
	info.mu.Lock()
	defer info.mu.Unlock()
	defer info.changing()()
	defer s.dropSegmentReads(seg.id, false)
	loss, err := s.checkpointHistoryDrop(info, seg)
	if err != nil {
		return err
	}
	if seg.raw {
		if err := removeFile(filepath.Join(s.opts.Root, info.dir, segmentName(seg.id.seq))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete segment %d: %w", seg.id.seq, err)
		}
		if r := info.ring; r != nil {
			r.detachSegment(seg.id.seq, seg.archiveName != "")
			s.account(info)
		} else {
			s.segments.forgetRaw(seg.id)
			s.mu.Lock()
			s.total -= seg.rawSize
			info.bytes -= seg.rawSize
			s.mu.Unlock()
		}
	}
	for _, copy := range seg.archiveCopies {
		if err := removeFile(filepath.Join(s.opts.ArchiveRoot, info.dir, copy.name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete archived segment %d: %w", seg.id.seq, err)
		}
		removed := s.segments.forgetArchive(seg.id, copy.name)
		s.mu.Lock()
		s.total -= removed
		s.mu.Unlock()
	}
	s.logf("retention: delete segment %d of session %s", seg.id.seq, info.dir)
	if loss {
		s.finishHistoryDrop(info)
	}
	return nil
}

func (i *segmentInventory) forgetArchive(id segmentIdentity, name string) int64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	seg, ok := i.entries[id]
	if !ok {
		return 0
	}
	var size int64
	name = compactInventoryName(id, name)
	if len(seg.archiveCopies) == 0 {
		if compactInventoryName(id, seg.archiveName) == name {
			size = seg.archiveSize
			seg.archiveName = ""
		}
	} else {
		for n, archived := range seg.archiveCopies {
			if archived.name == name {
				size = archived.size
				copies := make([]archiveCopyInfo, len(seg.archiveCopies)-1)
				copy(copies, seg.archiveCopies[:n])
				copy(copies[n:], seg.archiveCopies[n+1:])
				seg.archiveCopies = copies
				seg.archiveName = copies[0].name
				break
			}
		}
	}
	seg.archiveSize -= size
	if !seg.raw && seg.archiveName == "" {
		i.deleteEntry(id)
	} else {
		i.putEntry(seg)
	}
	i.changed(id.dir)
	return size
}
