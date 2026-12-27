package execjob

import (
	"github.com/kang-sw/devenv/internal/textreader"
	"unicode/utf8"
)

type Slice struct {
	Stream                       Stream
	Data                         []byte
	Start, End, Written, Evicted int64
	Below                        bool
}
type Segment struct {
	Stream Stream
	Data   []byte
}
type SegmentRead struct {
	Segments                     []Segment
	Start, End, Written, Evicted int64
}

// A readPart captures its slice length under the lock. Appends may extend
// the backing array only beyond that length; published bytes never change.
type readPart struct {
	start  int64
	data   []byte
	stream Stream
	chunk  *outChunk
	lines  int64
}
type outputRun struct {
	start, end, lines int64
	parts             []readPart
}

func (v outputRun) copy(from, to int64) []byte {
	out := make([]byte, 0, max(0, to-from))
	for _, p := range v.parts {
		a, b := max(from, p.start), min(to, p.start+int64(len(p.data)))
		if a < b {
			out = append(out, p.data[a-p.start:b-p.start]...)
		}
	}
	return out
}

type readPlan struct {
	run            outputRun
	start, written int64
	below          bool
}

// runsLocked walks only metadata, in slot order. No payload is inspected.
// unavailable contains only failed window loads; resident reads exclude cold
// descriptors directly. Preview ranges are merged last, including overlaps.
func (j *JobOutput) runsLocked(s Stream, resident bool, unavailable map[*outChunk]bool) []outputRun {
	var runs []outputRun
	add := func(start, end, lines int64) {
		if start >= end {
			return
		}
		n := len(runs)
		if n > 0 && start <= runs[n-1].end {
			runs[n-1].end = max(runs[n-1].end, end)
		} else {
			runs = append(runs, outputRun{start: start, end: end, lines: lines})
		}
	}
	j.eachChunkLocked(func(c *outChunk) {
		if unavailable[c] || (resident && len(c.records) == 0) {
			return
		}
		cur, lines := c.meta.First[s], c.meta.LineStart[s]
		for _, jump := range c.meta.Jumps {
			if jump.From[s] < jump.To[s] {
				add(cur, min(jump.From[s], c.meta.End[s]), lines)
				cur = max(cur, jump.To[s])
				lines = jump.Lines[s]
			}
		}
		add(cur, c.meta.End[s], lines)
	})
	if b := j.preview[s]; len(b) > 0 {
		start, end := j.previewEnd[s]-int64(len(b)), j.previewEnd[s]
		// Insert the preview into the ordered ranges, then coalesce. Its
		// line base is intentionally zero when it supplies a run's start.
		i := 0
		for i < len(runs) && runs[i].start < start {
			i++
		}
		runs = append(runs, outputRun{})
		copy(runs[i+1:], runs[i:])
		runs[i] = outputRun{start: start, end: end}
		n := 0
		for _, v := range runs {
			if n > 0 && v.start <= runs[n-1].end {
				runs[n-1].end = max(runs[n-1].end, v.end)
			} else {
				runs[n] = v
				n++
			}
		}
		runs = runs[:n]
	}
	return runs
}
func selectRun(runs []outputRun, written, offset int64, tail bool) readPlan {
	out := readPlan{written: written, start: written, run: outputRun{start: written, end: written}}
	if tail {
		if n := len(runs); n > 0 && runs[n-1].end == written {
			out.run = runs[n-1]
			out.start = out.run.start
			out.below = n > 1
		}
		return out
	}
	if offset >= written {
		if len(runs) > 0 {
			out.run.start = runs[len(runs)-1].start
			out.below = len(runs) > 1
		}
		return out
	}
	for i, v := range runs {
		if offset < v.end {
			out.run = v
			out.start = max(offset, v.start)
			out.below = i > 0
			break
		}
	}
	return out
}

// Unbounded plans serve search readers and deliberately bypass cache promotion.
func (j *JobOutput) plan(s Stream, offset int64, tail bool) readPlan {
	return j.windowPlan(s, offset, tail, -1, 0, false, false)
}
func (j *JobOutput) planRange(s Stream, offset int64, tail bool, limit int64) readPlan {
	return j.windowPlan(s, offset, tail, limit, j.rings.liveMargin(), false, true)
}
func (j *JobOutput) Evicted(s Stream) int64 {
	if !s.valid() {
		return 0
	}
	r := j.rings
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	return selectRun(j.runsLocked(s, false, nil), j.written[s], 0, true).run.start
}
func (j *JobOutput) Tail(s Stream, maxBytes int) Slice { return j.tail(s, maxBytes, false, false) }
func (j *JobOutput) TailResident(s Stream, maxBytes int) Slice {
	return j.tail(s, maxBytes, true, false)
}

// rawTail is Tail or TailResident without masking, for the job store only.
func (j *JobOutput) rawTail(s Stream, maxBytes int, resident bool) Slice {
	return j.tail(s, maxBytes, resident, true)
}
func (j *JobOutput) tail(s Stream, maxBytes int, resident, raw bool) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	if maxBytes <= 0 {
		maxBytes = InlineBudget
	}
	var margin int64
	if !raw {
		margin = j.rings.liveMargin()
	}
	p := j.windowPlan(s, 0, true, int64(maxBytes)+utf8.UTFMax-1, margin, resident, true)
	start := max(p.run.start, p.written-int64(maxBytes))
	pre := max(p.run.start, start-(utf8.UTFMax-1))
	var buf []byte
	if raw {
		buf = p.run.copy(pre, p.run.end)
	} else {
		buf = j.copyMasked(p, s, pre, p.run.end)
	}
	lead := int(start - pre)
	skip := runeAlign(buf, lead, start > 0)
	return Slice{Stream: s, Data: buf[lead+skip:], Start: start + int64(skip), End: p.written, Written: p.written, Evicted: p.run.start, Below: p.below}
}
func readLimit(limit int64) int64 { return readLimitWithin(limit, textreader.MaxReadLimit) }

// readLimitWithin defaults a non-positive limit and clamps it to ceiling
// (<= 0: textreader.MaxReadLimit).
func readLimitWithin(limit, ceiling int64) int64 {
	if limit <= 0 {
		return textreader.DefaultReadLimit
	}
	if ceiling <= 0 {
		ceiling = textreader.MaxReadLimit
	}
	return min(limit, ceiling)
}
func (j *JobOutput) Read(s Stream, offset, limit int64) Slice {
	return j.ReadWithin(s, offset, limit, textreader.MaxReadLimit)
}

// ReadWithin is Read with ceiling (<= 0: textreader.MaxReadLimit) as the
// upper clamp of limit instead of textreader.MaxReadLimit.
func (j *JobOutput) ReadWithin(s Stream, offset, limit, ceiling int64) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	limit = readLimitWithin(limit, ceiling)
	p := j.planRange(s, offset, false, limit)
	end := p.start + min(limit, p.run.end-p.start)
	return Slice{Stream: s, Data: j.copyMasked(p, s, p.start, end), Start: p.start, End: end, Written: p.written, Evicted: p.run.start, Below: p.below}
}
func (j *JobOutput) ReadSegments(offset, limit int64, holdPartial bool) SegmentRead {
	p := j.planRange(StreamCombined, offset, false, readLimit(limit))
	end := p.start + min(readLimit(limit), p.run.end-p.start)
	out := SegmentRead{Start: p.start, End: end, Written: p.written, Evicted: p.run.start}
	// The masks are found in the merged bytes, then cut along the segments.
	var masked []byte
	if j.rings.opts.LiveTokens.Enabled() {
		masked = j.copyMasked(p, StreamCombined, p.start, end)
	}
	for _, part := range p.run.parts {
		a, b := max(p.start, part.start), min(end, part.start+int64(len(part.data)))
		if a >= b {
			continue
		}
		data := part.data[a-part.start : b-part.start]
		if masked != nil {
			data, masked = masked[:len(data)], masked[len(data):]
		}
		if n := len(out.Segments); n > 0 && out.Segments[n-1].Stream == part.stream {
			out.Segments[n-1].Data = append(out.Segments[n-1].Data, data...)
		} else {
			out.Segments = append(out.Segments, Segment{Stream: part.stream, Data: append([]byte(nil), data...)})
		}
	}
	if end < p.run.end || (end == p.written && holdPartial) {
		// Examine the flat suffix: a UTF-8 sequence can span stream segments.
		data := p.run.copy(max(p.start, end-utf8.UTFMax), end)
		drop := 0
		for k := 1; k <= len(data); k++ {
			if utf8.RuneStart(data[len(data)-k]) {
				if !utf8.FullRune(data[len(data)-k:]) {
					drop = k
				}
				break
			}
		}
		out.End -= int64(drop)
		for drop > 0 && len(out.Segments) > 0 {
			n := len(out.Segments) - 1
			b := out.Segments[n].Data
			k := min(drop, len(b))
			drop -= k
			b = b[:len(b)-k]
			if len(b) == 0 {
				out.Segments = out.Segments[:n]
			} else {
				out.Segments[n].Data = b
			}
		}
	}
	return out
}
func (j *JobOutput) Retained(s Stream) Slice { return j.Tail(s, int(j.rings.opts.RetainedBytes)) }
