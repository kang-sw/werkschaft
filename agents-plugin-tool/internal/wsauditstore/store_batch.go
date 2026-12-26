package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsaudit"
)

// appendReady batches a same-session FIFO prefix. A segment-sized bound limits
// scratch memory; barriers/checkpoints/losses are hard batch boundaries. A
// trailing run of one source's finalizations rides the same write.
// Admission and sequence assignment use a local shadow until the write lands,
// so recovery headers never claim records that are still only in RAM.
func (s *Store) appendReady(jobs []job) int {
	fallback := func() int { s.handle(jobs[0]); return 1 }
	first, err := prepare(jobs[0].ev, s.limits, s.opts.LiveTokens)
	if err != nil || first.Kind == wsaudit.KindCompaction {
		return fallback()
	}
	info, err := s.info(first.Session, true)
	if err != nil {
		return fallback()
	}
	info.mu.Lock()
	r := info.ring
	if r.readOnly != nil {
		info.mu.Unlock()
		return fallback()
	}
	// writeBounded uses segBytes-len(actual header), and every header is at
	// most HeaderBound. This stricter bound guarantees exactly ONE write()
	// call: writeSeq/writeOffset/writeN then describe the entire payload.
	limit := s.limits.SegmentBytes() - HeaderBound
	payload := r.pendingLines()
	prefix := len(payload)
	seq := r.led.maxSeq
	type record struct {
		ev         wsaudit.Envelope
		id         *wsaudit.SourceID
		start, end int
	}
	var records []record
	seen := map[wsaudit.SourceID]bool{}
	for i, j := range jobs {
		if j.kind != jobAppend || j.session != jobs[0].session {
			break
		}
		ev := first
		if i > 0 {
			ev, err = prepare(j.ev, s.limits, s.opts.LiveTokens)
		}
		if err != nil || ev.Kind == wsaudit.KindCompaction || r.admit(j.id, j.rec) != admitAppend || (j.id != nil && seen[*j.id]) {
			break
		}
		if ev.Seq <= seq {
			ev.Seq = seq + 1
		}
		raw, err := encodeLine(line{T: lineEvent, Event: &ev, ID: j.id})
		if err != nil || int64(len(raw)) > s.limits.MaxRecordBytes() || int64(len(payload)+len(raw)) > limit {
			break
		}
		start := len(payload)
		payload = append(payload, raw...)
		records = append(records, record{ev: ev, id: j.id, start: start, end: len(payload)})
		seq = ev.Seq
		if j.id != nil {
			seen[*j.id] = true
		}
	}
	if len(records) == 0 {
		info.mu.Unlock()
		return fallback()
	}
	// The common capture idle boundary follows its append burst. Fold a ready
	// run for that source to its newest value and persist it in this write,
	// rather than issuing a separate fin write on the following tiny idle.
	finals := 0
	var source string
	var boundary uint64
	for _, j := range jobs[len(records):] {
		if j.kind != jobFinalize || j.session != jobs[0].session {
			break
		}
		src := wsaudit.NormalizeID(j.source)
		if finals > 0 && src != source {
			break
		}
		source = src
		boundary = max(boundary, j.seq)
		finals++
	}
	if finals > 0 && boundary > r.led.bounds[source] {
		fin, encodeErr := encodeLine(line{T: lineFin, Source: source, Seq: boundary})
		if encodeErr != nil || int64(len(payload)+len(fin)) > limit {
			finals = 0
		} else {
			payload = append(payload, fin...)
		}
	}
	if len(records) < 2 && finals == 0 {
		info.mu.Unlock()
		return fallback()
	}
	r.writeN = 0
	err = s.writeLocked(info, payload, nil)
	written := r.writeN
	if err == nil {
		written = len(payload)
	}
	// A short write may have committed a whole-line prefix. Publish precisely
	// that prefix before retrying the rest individually. Zero-byte failures are
	// retried individually too, so one bad record cannot lose its healthy peers.
	committed := 0
	for _, rec := range records {
		if rec.end > written {
			break
		}
		r.segs[len(r.segs)-1].events++
		r.index(rec.ev, rec.id, eventIndex{segment: r.writeSeq, offset: r.writeOffset + int64(rec.start), size: rec.end - rec.start})
		committed++
	}
	if written >= prefix {
		r.clearPending()
		delete(s.dirty, info)
	}
	if err == nil && finals > 0 && r.finalize(source, boundary) {
		s.noteLedgerTrims(info)
	}
	if committed > 0 {
		info.lastSeen = maxTime(info.lastSeen, s.opts.Now())
	}
	info.mu.Unlock()
	if err != nil {
		for _, j := range jobs[committed : len(records)+finals] {
			s.handle(j)
		}
	}
	return len(records) + finals
}
