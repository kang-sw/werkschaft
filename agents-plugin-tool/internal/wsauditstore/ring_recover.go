package wsauditstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// newerRingOnDisk reports whether any segment of the ring at dir opens with a
// header of a newer format, reading only each segment's first line (at most
// HeaderBound bytes). Age-out and capacity eviction never delete such a ring
// (Decision 4, forward safety). A listing or read that fails is returned as
// an error: the caller keeps the ring rather than guess (fail closed).
func newerRingOnDisk(dir string) (bool, error) {
	segs, _, err := listSegments(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var firstErr error
	for _, seg := range segs {
		head, err := readHead(filepath.Join(dir, segmentName(seg.seq)), int(HeaderBound))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if headNewer(head) {
			return true, nil
		}
	}
	return false, firstErr
}

// headNewer reports whether a segment's head (its first HeaderBound bytes)
// opens with a header this binary must not delete or write: one naming a
// newer format, or a header whose version cannot be read. A complete first
// line is parsed whole; a torn one is scanned key by key, in any key order.
func headNewer(head []byte) bool {
	if nl := bytes.IndexByte(head, '\n'); nl >= 0 {
		_, newer := headerNewer(head[:nl])
		return newer
	}
	t, v, vKnown := scanHeaderKeys(head)
	switch {
	case t != "" && t != lineHeader:
		return false
	case vKnown:
		return v > RingSchemaVersion
	default:
		return t == lineHeader // a header whose version is unreadable
	}
}

// headerNewer classifies one complete first line, in any key order: whether
// it is a header, and whether that header names a newer format or a version
// this binary cannot read (both are never ours to write or delete). A line
// that is not a JSON object is no header.
func headerNewer(text []byte) (header, newer bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(text, &fields) != nil {
		return false, false
	}
	var t string
	if json.Unmarshal(fields["t"], &t) != nil || t != lineHeader {
		return false, false
	}
	var v int
	if raw, ok := fields["v"]; !ok || json.Unmarshal(raw, &v) != nil {
		return true, true
	}
	return true, v > RingSchemaVersion
}

// scanHeaderKeys reads the top-level "t" and "v" of a possibly torn JSON
// object token by token, in any key order, stopping once both are known or
// the input ends.
func scanHeaderKeys(head []byte) (t string, v int, vKnown bool) {
	dec := json.NewDecoder(bytes.NewReader(head))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", 0, false
	}
	for dec.More() && (t == "" || !vKnown) {
		key, err := dec.Token()
		if err != nil {
			return t, v, vKnown
		}
		switch key {
		case "t":
			if dec.Decode(&t) != nil {
				return "", v, vKnown
			}
		case "v":
			if dec.Decode(&v) != nil {
				return t, 0, false
			}
			vKnown = true
		default:
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return t, v, vKnown
			}
		}
	}
	return t, v, vKnown
}

// headerVersion is the "v" of a header line at the start of head, in any key
// order and even when the line is torn; 0 when head does not open with a
// header object carrying one.
func headerVersion(head []byte) int {
	t, v, vKnown := scanHeaderKeys(head)
	if t != lineHeader || !vKnown {
		return 0
	}
	return v
}

// listSegments returns the ring's segment sequence numbers and sizes in
// order, from one directory listing.
func listSegments(dir string) ([]segment, time.Time, error) {
	entries, err := readDir(dir)
	if err != nil {
		return nil, time.Time{}, err
	}
	var segs []segment
	var newest time.Time
	for _, e := range entries {
		m := segmentPattern.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() {
			continue
		}
		seq, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil || seq == 0 {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		segs = append(segs, segment{seq: seq, size: info.Size(), modified: info.ModTime()})
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].seq < segs[j].seq })
	return segs, newest, nil
}

// recover reads every retained segment once into the in-memory index, trims
// a torn last line of the newest segment, and opens it for appends.
func (r *ring) recover() error {
	segs, newest, err := listSegments(r.dir)
	r.inventoryNewest = newest
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for i := range segs {
		newest := i == len(segs)-1
		raw, err := readFile(filepath.Join(r.dir, segmentName(segs[i].seq)))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			r.retire()
			return err
		}
		good, newer, header := r.replaySegment(&segs[i], raw)
		if newer {
			r.readOnly = ErrNewerFormat
		}
		if newest && good < len(raw) && !newer {
			if err := truncateFile(filepath.Join(r.dir, segmentName(segs[i].seq)), int64(good)); err != nil {
				r.forceRotate = true
			} else {
				segs[i].size = int64(good)
			}
		}
		if newest && !header {
			// A torn or missing header: appending here would leave a live
			// segment no reader can version or seed from, so the next write
			// opens a new segment with a valid header.
			r.forceRotate = true
		}
		if segs[i].events > 0 {
			f, err := openSegmentReader(filepath.Join(r.dir, segmentName(segs[i].seq)))
			if err != nil {
				r.retire()
				return err
			}
			r.readers[segs[i].seq] = &segmentReader{file: f, refs: 1}
		}
		r.segs = append(r.segs, segs[i])
		r.bytes += segs[i].size
		if newer {
			// Later segments of a newer ring are not ours to parse.
			for _, rest := range segs[i+1:] {
				r.segs = append(r.segs, rest)
				r.bytes += rest.size
			}
			break
		}
	}
	r.restoreHistory(r.segs, nil)
	r.led.mu.Lock()
	r.led.forgot += r.led.fold() // headers' unions can run over the budget
	r.led.mu.Unlock()
	if r.readOnly == nil && len(r.segs) > 0 && !r.forceRotate {
		f, err := openAppend(filepath.Join(r.dir, segmentName(r.segs[len(r.segs)-1].seq)))
		if err != nil {
			r.forceRotate = true
		} else {
			r.file = f
		}
	}
	return nil
}

// recoverTail recovers a ring's identity state from its newest segments
// alone — back to the newest one opening with a complete, well-formed header,
// whose snapshot holds everything before it (a torn header from a crash
// right after rotation does not count) — for an unloaded ring about to be
// evicted. Every listed segment is accounted in segs and bytes. It returns
// nil when the ring cannot be listed or has no segment, and fails closed
// (nil) when a segment of that tail cannot be read: it may alone carry a
// boundary, and a snapshot taken without it would let a deletion lose it.
func recoverTail(session, dir string, evidence ...*historyEvidence) *ring {
	segs, _, err := listSegments(dir)
	if err != nil || len(segs) == 0 {
		return nil
	}
	return recoverTailFromSegments(session, dir, segs, evidence...)
}

func recoverTailFromSegments(session, dir string, segs []segment, evidence ...*historyEvidence) *ring {
	if len(segs) == 0 {
		return nil
	}
	raws := make([][]byte, len(segs))
	start := len(segs) - 1
	for ; start >= 0; start-- {
		raw, err := readFile(filepath.Join(dir, segmentName(segs[start].seq)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted since the listing
		}
		if err != nil {
			return nil
		}
		raws[start] = raw
		if completeHeader(raw) {
			break
		}
	}
	start = max(start, 0)
	r := newRing(session, dir)
	for i := range segs {
		if i >= start && raws[i] != nil {
			r.replaySegment(&segs[i], raws[i])
		}
		r.bytes += segs[i].size
	}
	r.segs = segs
	var h *historyEvidence
	if len(evidence) > 0 {
		h = evidence[0]
	}
	r.restoreHistory(segs, h)
	return r
}

// tailMetaReaderPool reuses the fixed 32 KiB bufio scratch buffer across
// streaming metadata-only tail recoveries. Reset(nil) runs before Put so no
// file handle reference is ever retained in the pool.
var tailMetaReaderPool = sync.Pool{
	New: func() any { return bufio.NewReaderSize(nil, 32<<10) },
}

// recoverTailMetadata recovers a ring's identity, ledger, window, and history
// state without decoding full Envelope bodies or rebuilding event/ID arrays.
// It fails closed (nil) on I/O errors or newer-format headers.
func recoverTailMetadata(session, dir string, evidence ...*historyEvidence) *ring {
	segs, _, err := listSegments(dir)
	if err != nil || len(segs) == 0 {
		return nil
	}
	r, _ := recoverTailMetadataFromSegments(session, dir, segs, false, evidence...)
	return r
}

// recoverTailMetadataFromSegments streams tail metadata from pre-listed
// segments. When statTail is true (cached inventory), the newest segment's
// open handle is statted for live mtime/size age evidence and a missing file
// returns notExist=true so the caller can fall back to listSegments once.
func recoverTailMetadataFromSegments(session, dir string, segs []segment, statTail bool, evidence ...*historyEvidence) (*ring, bool) {
	if len(segs) == 0 {
		return nil, false
	}
	var h *historyEvidence
	if len(evidence) > 0 {
		h = evidence[0]
	}
	replayFile := func(r *ring, seg *segment, updateStat bool) (completeHdr, notExist, failed bool) {
		f, err := openTailReader(filepath.Join(dir, segmentName(seg.seq)))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return false, true, false
			}
			return false, false, true
		}
		defer closeFile(f)
		if updateStat {
			wsstate.CountFileIO("stat")
			st, err := f.Stat()
			if err != nil {
				return false, false, true
			}
			seg.modified = st.ModTime()
			seg.size = st.Size()
		}
		rd := tailMetaReaderPool.Get().(*bufio.Reader)
		rd.Reset(recoveryReader{f})
		_, newer, complete, rerr := r.replaySegmentMetadataReader(seg, rd)
		rd.Reset(nil)
		tailMetaReaderPool.Put(rd)
		if newer || rerr != nil {
			return false, false, true
		}
		return complete, false, false
	}
	finish := func(r *ring) *ring {
		for i := range segs {
			r.bytes += segs[i].size
		}
		r.segs = segs
		r.restoreHistory(segs, h)
		return r
	}

	last := len(segs) - 1
	r := newRing(session, dir)
	completeHdr, missing, failed := replayFile(r, &segs[last], statTail)
	if failed {
		return nil, false
	}
	if missing && statTail {
		return nil, true
	}
	if !missing && (completeHdr || last == 0) {
		return finish(r), false
	}
	if missing && last == 0 {
		return finish(r), false
	}

	// Crash fallback: newest segment lacked a complete header (or vanished
	// after a live listing). Walk backward probing headers to find the newest
	// complete recovery snapshot, then replay start..last in chronological order.
	start := last - 1
	for ; start >= 0; start-- {
		head, err := readHead(filepath.Join(dir, segmentName(segs[start].seq)), int(HeaderBound)+1)
		if errors.Is(err, fs.ErrNotExist) {
			if statTail {
				return nil, true
			}
			continue
		}
		if err != nil || headNewer(head) {
			return nil, false
		}
		if completeHeader(head) {
			break
		}
	}
	start = max(start, 0)
	segs[last].events = 0
	segs[last].content = false
	r = newRing(session, dir)
	for i := start; i <= last; i++ {
		_, segMissing, segFailed := replayFile(r, &segs[i], statTail && i == last)
		if segFailed {
			return nil, false
		}
		if segMissing && statTail {
			return nil, true
		}
	}
	return finish(r), false
}

// replaySegmentMetadataReader streams one segment using readMetadata, mirroring
// replaySegment on torn final lines, invalid JSON at EOF, damaged mid-file
// lines, and newer-format refusal without decoding full Envelope payloads.
func (r *ring) replaySegmentMetadataReader(seg *segment, rd *bufio.Reader) (good int, newer, completeHdr bool, err error) {
	pos := 0
	first := true
	var pending []byte
	for {
		part, rerr := rd.ReadSlice('\n')
		var raw []byte
		if len(pending) > 0 {
			pending = append(pending, part...)
			raw = pending
		} else {
			raw = part
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			if len(pending) == 0 {
				pending = append(pending[:0], part...)
			}
			continue
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				if first && len(raw) > 0 && headNewer(raw) {
					return pos, true, false, nil
				}
				return pos, false, completeHdr, nil
			}
			return pos, false, completeHdr, rerr
		}
		text := raw[:len(raw)-1]
		next := pos + len(raw)
		if first {
			// The version is read on its own first, so a newer header whose
			// shape this binary cannot decode still refuses writes.
			if h, isNewer := headerNewer(text); h && isNewer {
				return pos, true, true, nil
			}
		}
		var m readMetadata
		if uerr := json.Unmarshal(text, &m); uerr != nil {
			_, perr := rd.Peek(1)
			if errors.Is(perr, io.EOF) {
				return pos, false, completeHdr, nil
			}
			if perr != nil {
				return pos, false, completeHdr, perr
			}
			first = false // a damaged first line is no header
			pos = next    // a damaged line mid-ring is skipped
			pending = pending[:0]
			continue
		}
		if first {
			first = false
			if m.T == lineHeader {
				if r.session == "" {
					r.session = m.Session
				}
				if m.State != nil {
					completeHdr = true
					r.seed(m.State)
				}
				pos = next
				pending = pending[:0]
				continue
			}
		}
		r.applyMetadata(m, seg)
		seg.content = true
		pos = next
		pending = pending[:0]
	}
}

func (r *ring) applyMetadata(m readMetadata, seg *segment) {
	switch m.T {
	case lineEvent:
		if m.Event == nil {
			return
		}
		if m.Event.Kind == wsaudit.KindCompaction {
			r.view.Lock()
			r.windowSeq = seg.seq
			r.windowLost = false
			if m.Event.Meta.InferredBy == "command_end" {
				r.indexBaseline(eventIndex{manualCut: true}, m.ID)
			}
			r.view.Unlock()
		}
		if m.Event.At.After(r.lastSeen) {
			r.lastSeen = m.Event.At
		}
		l := r.led
		l.mu.Lock()
		l.maxSeq = max(l.maxSeq, m.Event.Seq)
		if m.ID != nil {
			l.retained[*m.ID] = struct{}{}
			l.dropLost(*m.ID)
		}
		l.mu.Unlock()
		if seg != nil {
			seg.events++
		}
	case lineLoss:
		if m.ID != nil {
			r.replayLost(*m.ID, m.N)
		}
	case lineFin:
		r.finalize(m.Source, m.Seq)
	}
	if m.At != "" {
		if t, err := time.Parse(time.RFC3339Nano, m.At); err == nil && t.After(r.lastSeen) {
			r.lastSeen = t
		}
	}
}

// completeHeader reports whether raw opens with a newline-terminated line
// that decodes whole as a header.
func completeHeader(raw []byte) bool {
	nl := bytes.IndexByte(raw, '\n')
	if nl < 0 {
		return false
	}
	var ln line
	return json.Unmarshal(raw[:nl], &ln) == nil && ln.T == lineHeader && ln.State != nil
}

// hasState reports whether the ring's ledger holds recovery state worth
// persisting after its data is evicted.
func (r *ring) hasState() bool {
	l := r.led
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.maxSeq > 0 || l.loss > 0 || len(l.bounds) > 0 || len(l.lost) > 0 || len(l.floor) > 0
}

// replaySegment applies one segment's lines. It returns the byte length of
// the well-formed prefix, whether the header names a newer format, and
// whether the segment opens with a well-formed header line.
func (r *ring) replaySegment(seg *segment, raw []byte) (good int, newer, header bool) {
	pos := 0
	first := true
	for pos < len(raw) {
		nl := bytes.IndexByte(raw[pos:], '\n')
		if nl < 0 {
			return pos, false, header // torn last line
		}
		text := raw[pos : pos+nl]
		next := pos + nl + 1
		if first {
			// The version is read on its own first, so a newer header whose
			// shape this binary cannot decode still refuses writes.
			if h, newer := headerNewer(text); h && newer {
				return pos, true, true
			}
		}
		var ln line
		if err := json.Unmarshal(text, &ln); err != nil {
			if next == len(raw) {
				return pos, false, header
			}
			first = false // a damaged first line is no header
			pos = next    // a damaged line mid-ring is skipped
			continue
		}
		if first {
			first = false
			if ln.T == lineHeader {
				header = true
				if r.session == "" {
					r.session = ln.Session
				}
				// Every header seeds: each is a snapshot of the state so far,
				// and seeding takes maxima and unions, so a header whose
				// predecessors are gone or headerless still carries it.
				if ln.State != nil {
					r.seed(ln.State)
				}
				pos = next
				continue
			}
		}
		r.apply(ln, seg, int64(pos), next-pos)
		seg.content = true
		pos = next
	}
	return pos, false, header
}

// seed merges a segment header's recovery state into the ring's.
func (r *ring) seed(st *headerState) {
	r.seedHistory(st.History)
	r.seedBaselines(st.Baselines)
	r.view.Lock()
	r.windowLost = st.WindowLost
	r.view.Unlock()
	l := r.led
	l.mu.Lock()
	l.maxSeq = max(l.maxSeq, st.MaxSeq)
	l.loss = max(l.loss, st.Loss)
	for src, b := range st.Boundaries {
		l.bounds[src] = max(l.bounds[src], b)
	}
	for src, f := range st.LostFloor {
		l.floor[src] = max(l.floor[src], f)
	}
	for _, id := range st.Lost {
		l.addLost(id)
	}
	l.boundSources()
	l.mu.Unlock()
	if t, err := time.Parse(time.RFC3339Nano, st.LastSeen); err == nil && t.After(r.lastSeen) {
		r.lastSeen = t
	}
}

func (r *ring) apply(ln line, seg *segment, offset int64, size int) {
	switch ln.T {
	case lineEvent:
		if ln.Event == nil {
			return
		}
		r.index(*ln.Event, ln.ID, eventIndex{segment: seg.seq, offset: offset, size: size})
		if r.replayEvents != nil {
			*r.replayEvents = append(*r.replayEvents, *ln.Event)
		}
		if seg != nil {
			seg.events++
		}
	case lineLoss:
		if ln.ID != nil {
			r.replayLost(*ln.ID, ln.N)
		}
	case lineFin:
		r.finalize(ln.Source, ln.Seq)
	}
	if t, err := time.Parse(time.RFC3339Nano, ln.At); err == nil && t.After(r.lastSeen) {
		r.lastSeen = t
	}
}

// index adds a retained event, under its source identity when it has one,
// to the in-memory index.
func (r *ring) index(ev wsaudit.Envelope, id *wsaudit.SourceID, entry eventIndex) {
	r.view.Lock()
	r.invalidateView()
	if ev.Kind == wsaudit.KindCompaction {
		r.windowSeq = entry.segment
		r.windowLost = false
	}
	entry.ID, entry.CallID, entry.Kind = ev.ID, ev.CallID, ev.Kind
	entry.ParentID, entry.At = ev.ParentID, ev.At
	entry.Seq = ev.Seq
	entry.Subkind = ev.Subkind
	entry.RequestID, entry.RequestPrev, entry.RequestCtx = requestContext(ev)
	entry.manualCut = ev.Kind == wsaudit.KindCompaction && ev.Meta["inferred_by"] == "command_end"
	r.indexBaseline(entry, id)
	r.events = append(r.events, entry)
	r.ids = append(r.ids, id)
	r.view.Unlock()
	if ev.At.After(r.lastSeen) {
		r.lastSeen = ev.At
	}
	l := r.led
	l.mu.Lock()
	l.maxSeq = max(l.maxSeq, ev.Seq)
	if id != nil {
		l.retained[*id] = struct{}{}
		l.dropLost(*id)
	}
	l.mu.Unlock()
}

// markLost records a source identity finalized without being retained. It
// reports whether the identity was new.
func (r *ring) markLost(id wsaudit.SourceID) bool {
	l := r.led
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.lost[id]; ok {
		return false
	}
	if _, ok := l.retained[id]; ok {
		return false
	}
	if l.settled(id) {
		return false
	}
	l.addLost(id)
	l.loss++
	r.view.Lock()
	r.windowLost = true
	r.view.Unlock()
	l.forgot += l.fold()
	return true
}

// replayLost applies a persisted loss line: the identity joins the lost set
// unless already accounted for, and the loss count rises to the line's
// cumulative count n (a line without one counts a new identity once).
func (r *ring) replayLost(id wsaudit.SourceID, n uint64) {
	l := r.led
	l.mu.Lock()
	defer l.mu.Unlock()
	_, lost := l.lost[id]
	_, kept := l.retained[id]
	fresh := !lost && !kept && !l.settled(id)
	if fresh || n > l.loss {
		r.view.Lock()
		r.windowLost = true
		r.view.Unlock()
	}
	if fresh {
		l.addLost(id)
	}
	switch {
	case n > 0:
		l.loss = max(l.loss, n)
	case fresh:
		l.loss++
	}
	if fresh {
		l.forgot += l.fold()
	}
}
