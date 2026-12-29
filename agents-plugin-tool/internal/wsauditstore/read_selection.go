package wsauditstore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// EventOrigin labels cold provenance without putting archived recovery ledgers
// into the current RAW generation. It is parallel to EventPage.Events.
type EventOrigin struct {
	// Position is an opaque, revision-bound cursor location. IDs and event
	// sequences can repeat across archived session generations.
	Position   string `json:"-"`
	Archived   bool   `json:"archived"`
	Generation string `json:"generation,omitempty"`
}

// Unknown legacy generations are scoped to their physical archive segment;
// there is no evidence that another generation shares their call identities.
func originScope(o EventOrigin) string {
	if o.Generation != "" {
		return "g:" + o.Generation
	}
	if o.Archived {
		return o.Position[:max(0, strings.LastIndex(o.Position, ":"))]
	}
	return "r"
}

type recordRef struct {
	entry   eventIndex
	reader  *segmentReader
	archive *retainedSegment
	raw     *retainedSegment // cached cold metadata; opened only if selected
	indexed bool             // a validated event index from the immutable metadata cache
	origin  EventOrigin
	scan    []byte // the archived line under an inspectArchive visit, reused after it returns
	line    []byte // an owned copy of that line, kept for decoding
}

func recordPosition(seg retainedSegment, offset int64) string {
	if seg.raw {
		return fmt.Sprintf("r:%d:%d", seg.id.seq, offset)
	}
	return fmt.Sprintf("a:%d:%d:%d", seg.id.seal, seg.id.seq, offset)
}

// ArchivedPosition reports whether an EventOrigin.Position names an archive. An
// archive never changes, so such a position is stale only once it is deleted.
func ArchivedPosition(position string) bool { return strings.HasPrefix(position, "a:") }

func (r recordRef) retain() {
	if r.reader != nil {
		r.reader.retain()
	}
}
func (r recordRef) release() {
	if r.reader != nil {
		r.reader.release()
	}
}

type recordSelection struct {
	refs      []recordRef
	bytes     int64
	truncated bool
	limits    WindowReadLimits
	kept      int64 // bytes of the refs' lines, call included
	bare      int   // no ref before this index has a line

	// callBytes, when set, bounds a lookup of callID by dropping its oldest
	// matches. Unlike limits, it spares the first call event, which moves to
	// call, and does not end the scan: that event may be in an older segment.
	callID    string
	callBytes int64
	call      *recordRef // precedes refs
	cut       bool       // callBytes dropped a match
}

func (q *recordSelection) clear() {
	for _, r := range q.refs {
		r.release()
	}
	if q.call != nil {
		q.call.release()
	}
	q.refs, q.call = nil, nil
	q.bytes, q.kept, q.bare = 0, 0, 0
}

// list returns the selected refs, oldest first.
func (q *recordSelection) list() []recordRef {
	if q.call == nil {
		return q.refs
	}
	return append([]recordRef{*q.call}, q.refs...)
}

// shift removes the oldest of refs, which the caller then owns.
func (q *recordSelection) shift() recordRef {
	old := q.refs[0]
	q.refs[0] = recordRef{}
	q.refs = q.refs[1:]
	q.bare = max(0, q.bare-1)
	return old
}

func (q *recordSelection) drop(r recordRef) {
	q.bytes -= int64(r.entry.size)
	q.kept -= int64(len(r.line))
	r.release()
}

func (q *recordSelection) add(r recordRef) {
	r.retain()
	r.scan = nil
	q.refs = append(q.refs, r)
	q.bytes += int64(r.entry.size)
	q.kept += int64(len(r.line))
	for len(q.refs) > 0 && ((q.limits.MaxRecords > 0 && len(q.refs) > q.limits.MaxRecords) || (q.limits.MaxBytes > 0 && q.bytes > q.limits.MaxBytes)) {
		q.drop(q.shift())
		q.truncated = true
	}
	for q.callBytes > 0 && q.bytes > q.callBytes && len(q.refs) > 0 {
		old := q.shift()
		if e := old.entry; q.call == nil && e.CallID == q.callID && IsCallEvent(e.CallID, e.Kind, e.Subkind) {
			parked := old
			q.call = &parked
			continue
		}
		q.drop(old)
		q.cut = true
	}
}

// keepLine copies the archived line of the ref added last if it fits in room.
// It makes room by dropping the oldest lines, whose refs a page limit evicts
// first.
func (q *recordSelection) keepLine(scan []byte, room int64) {
	n := int64(len(scan))
	if n == 0 || n > room || len(q.refs) == 0 {
		return
	}
	for q.kept+n > room {
		r := q.call
		if q.bare < len(q.refs)-1 {
			r = &q.refs[q.bare]
			q.bare++
		}
		q.kept -= int64(len(r.line))
		r.line = nil
	}
	q.refs[len(q.refs)-1].line = bytes.Clone(scan)
	q.kept += n
}

func rawSegments(entries []retainedSegment) []retainedSegment {
	raw := make([]retainedSegment, 0)
	for _, seg := range entries {
		if seg.raw {
			raw = append(raw, seg)
		}
	}
	sort.Slice(raw, func(i, j int) bool { return raw[i].id.seq < raw[j].id.seq })
	return raw
}
func (s *Store) readLineBound() int64 { return max(HeaderBound, s.limits.MaxRecordBytes()) }

func (s *Store) viewHistory(session string, v View) View {
	h := s.historyState(session)
	v.ArchivedOmitted = h.ArchiveSegments
	v.InventoryRevision = h.Revision
	v.HistoryUnknown = v.HistoryUnknown || h.CoverageUnknown
	if v.HistoryUnknown {
		v.Cut = false
	}
	return v
}

// InventoryRevision is representation identity, not an append/event cursor.
// It is RAM-only and changes on freeze, deletion, scan and sequence reuse.
func (s *Store) InventoryRevision() uint64 {
	s.segments.mu.RLock()
	defer s.segments.mu.RUnlock()
	return s.segments.revision
}

func metadataEntry(m readMetadata, seq uint64, offset int64, size int) eventIndex {
	e := eventIndex{segment: seq, offset: offset, size: size}
	if m.Event != nil {
		e.Seq = m.Event.Seq
		e.Subkind = m.Event.Subkind
		var request requestProjection
		if json.Unmarshal(m.Event.Meta.Request, &request) == nil {
			e.RequestID = request.ID
			e.RequestPrev = request.Prev
			var ctx int64
			if json.Unmarshal(request.Ctx, &ctx) == nil {
				e.RequestCtx = &ctx
			}
		}
		e.ID = m.Event.ID
		e.CallID = m.Event.CallID
		e.ParentID = m.Event.ParentID
		e.Kind = m.Event.Kind
		e.At = m.Event.At
		e.manualCut = e.Kind == wsaudit.KindCompaction && m.Event.Meta.InferredBy == "command_end"
	}
	return e
}

// inspectRaw owns one share-delete handle at a time. Selected references
// borrow it; unselected handles close before inspecting the next segment.
func (s *Store) inspectRaw(ctx context.Context, dir string, seg retainedSegment, visit func(readMetadata, recordRef) (bool, error)) error {
	f, err := openSegmentReader(filepath.Join(s.opts.Root, dir, segmentName(seg.id.seq)))
	if err != nil {
		return err
	}
	rd := &segmentReader{file: f, refs: 1}
	defer rd.release()
	return scanLines(ctx, io.LimitReader(pageInspectReader{f}, seg.rawSize), s.readLineBound(), func(raw []byte, off int64) (bool, error) {
		m, err := metadata(raw)
		if err != nil {
			return false, err
		}
		return visit(m, recordRef{entry: metadataEntry(m, seg.id.seq, off, len(raw)), reader: rd})
	})
}

// inspectArchive makes no files and retains no decoded envelopes. The visit may
// copy the line it selects; decodeRefs opens a second stream for the others.
func (s *Store) inspectArchive(ctx context.Context, seg retainedSegment, stats *ReadStats, visit func(readMetadata, recordRef) (bool, error)) error {
	f, err := openSegmentReader(filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName))
	if err != nil {
		return err
	}
	defer closeFile(f)
	stats.archiveOpened()
	gz, err := openGzip(bufio.NewReaderSize(contextReader{ctx, pageInspectReader{f}}, archiveVerifyBufferBytes))
	if err != nil {
		return err
	}
	defer gz.Close()
	generation := ""
	first := true
	err = scanLines(ctx, stats.inflated(gz), s.readLineBound(), func(raw []byte, off int64) (bool, error) {
		m, err := metadata(raw)
		if err != nil {
			return false, err
		}
		if first {
			first = false
			if m.T != lineHeader || m.State == nil || sessionDirName(m.Session) != seg.id.dir {
				return false, ErrUnavailable
			}
			if m.State.History != nil {
				generation = m.State.History.Generation
			}
		}
		return visit(m, recordRef{entry: metadataEntry(m, seg.id.seq, off, len(raw)), archive: &seg, origin: EventOrigin{Archived: true, Generation: generation}, scan: raw})
	})
	if err == nil && first {
		return ErrUnavailable
	}
	return err
}

// decodeRefs decodes the selected records. Archived lines the metadata pass kept
// need no file; the rest cost one more open of their archive. That is the only
// open when the metadata was cached, and the second one when the matches
// outgrew the lines a page attempt may keep. A decoded line is dropped at once,
// or refs would hold every body twice for the rest of the attempt.
func (s *Store) decodeRefs(ctx context.Context, refs []recordRef, slot *archiveSlot, stats *ReadStats) ([]wsaudit.Envelope, error) {
	out := make([]wsaudit.Envelope, len(refs))
	archives := map[segmentIdentity][]int{}
	rawGroups := map[*segmentReader][]int{}
	coldGroups := map[segmentIdentity][]int{}
	for i, r := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.line != nil {
			ev, err := decodeRecord(r.line)
			if err != nil {
				return nil, err
			}
			out[i] = ev
			refs[i].line = nil
			continue
		}
		if r.archive != nil {
			archives[r.archive.id] = append(archives[r.archive.id], i)
			continue
		}
		if r.reader == nil {
			if r.raw == nil {
				return nil, ErrUnavailable
			}
			coldGroups[r.raw.id] = append(coldGroups[r.raw.id], i)
			continue
		}
		rawGroups[r.reader] = append(rawGroups[r.reader], i)
	}
	// Ensure every selected resident reader before any decode can stall on ReadAt.
	for rd := range rawGroups {
		if err := rd.ensure(ctx); err != nil {
			return nil, err
		}
	}
	for rd, idx := range rawGroups {
		if err := decodeRawSpans(ctx, refs, idx, rd, out); err != nil {
			return nil, err
		}
	}
	for _, idx := range coldGroups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		seg := refs[idx[0]].raw
		f, err := openSegmentReader(filepath.Join(s.opts.Root, seg.id.dir, segmentName(seg.id.seq)))
		if err != nil {
			return nil, err
		}
		rd := &segmentReader{file: f, refs: 1}
		err = decodeRawSpans(ctx, refs, idx, rd, out)
		rd.release()
		if err != nil {
			return nil, err
		}
	}
	for _, idx := range archives {
		seg := *refs[idx[0]].archive
		wanted := make(map[int64]int, len(idx))
		for _, i := range idx {
			wanted[refs[i].entry.offset] = i
		}
		if err := slot.acquire(ctx); err != nil {
			return nil, err
		}
		// Do not use inspectArchive here: decoding is measured separately from
		// metadata inspection, and a selected line need not be parsed twice.
		f, err := openSegmentReader(filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName))
		if err != nil {
			return nil, err
		}
		stats.archiveOpened()
		gz, e := openGzip(bufio.NewReaderSize(contextReader{ctx, pageDecodeReader{f}}, archiveVerifyBufferBytes))
		if e == nil {
			e = scanLines(ctx, stats.inflated(gz), s.readLineBound(), func(raw []byte, off int64) (bool, error) {
				i, ok := wanted[off]
				if !ok {
					return true, nil
				}
				ev, err := decodeRecord(raw)
				if err != nil {
					return false, err
				}
				out[i] = ev
				delete(wanted, off)
				return len(wanted) > 0, nil
			})
			_ = gz.Close()
		}
		_ = closeFile(f)
		if e != nil {
			return nil, e
		}
		if len(wanted) > 0 {
			return nil, io.ErrUnexpectedEOF
		}
	}
	return out, nil
}

func unavailable(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrClosed) {
		return err
	}
	return errors.Join(ErrUnavailable, err)
}

// A pending last-copy deletion has durable intent but may have crashed on
// either side of unlink. Resolve that one name without opening any gzip.
func (s *Store) restoreReadHistory(info *sessionInfo, r *ring, segs []segment) {
	r.restoreHistory(segs, info.history.Load())
	h := r.historySnapshot()
	if h == nil || h.Pending == nil || !validHistoryDrop(info.dir, h.Pending) {
		return
	}
	wsstate.CountFileIO("stat")
	_, err := os.Stat(filepath.Join(s.opts.ArchiveRoot, info.dir, h.Pending.Archive))
	if errors.Is(err, fs.ErrNotExist) {
		h.Cut = true
		r.restoreHistory(segs, h)
	}
}
