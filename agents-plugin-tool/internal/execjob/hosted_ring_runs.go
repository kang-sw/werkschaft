package execjob

import (
	"bytes"
	"fmt"
	"github.com/kang-sw/devenv/internal/textreader"
	"sort"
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

// runsLocked builds descriptors only. Payload assembly and scans happen
// after unlocking; B2 can resolve nonresident chunk parts there as well.
func (j *JobOutput) runsLocked(s Stream) []outputRun { return j.runsWithRecordsLocked(s, nil) }
func (j *JobOutput) runsWithRecordsLocked(s Stream, records map[*outChunk][]ChunkRecord) []outputRun {
	var parts []readPart
	if b := j.preview[s]; len(b) > 0 {
		parts = append(parts, readPart{start: j.previewEnd[s] - int64(len(b)), data: b, stream: StreamCombined, chunk: j.previewChunk})
	}
	add := func(c *outChunk) {
		if c == nil {
			return
		}
		lines := c.meta.LineStart[s]
		recs := c.records
		if records != nil {
			recs = records[c]
		}
		for _, rec := range recs {
			if s != StreamCombined && rec.Stream != s {
				continue
			}
			start := rec.SStart
			if s == StreamCombined {
				start = rec.CStart
			}
			parts = append(parts, readPart{start: start, data: rec.Data, stream: rec.Stream, chunk: c, lines: lines})
			lines += int64(bytes.Count(rec.Data, newline))
		}
	}
	for _, c := range j.head {
		add(c)
	}
	for i := 0; i < j.rollCount; i++ {
		add(j.roll[(j.rollHead+i)%len(j.roll)])
	}
	sort.SliceStable(parts, func(a, b int) bool { return parts[a].start < parts[b].start })
	var runs []outputRun
	for _, p := range parts {
		end := p.start + int64(len(p.data))
		n := len(runs)
		if n == 0 || p.start > runs[n-1].end {
			runs = append(runs, outputRun{start: p.start, end: end, lines: p.lines, parts: []readPart{p}})
			continue
		}
		v := &runs[n-1]
		if end <= v.end {
			continue
		}
		if p.start < v.end {
			cut := v.end - p.start
			p.lines += int64(bytes.Count(p.data[:cut], newline))
			p.data = p.data[cut:]
			p.start = v.end
		}
		v.parts = append(v.parts, p)
		v.end = end
	}
	return runs
}
func (j *JobOutput) touchRunLocked(v outputRun, from, to int64) {
	// Visit arrival order: the newest touched chunk ends at the LRU front.
	var last *outChunk
	for _, p := range v.parts {
		if p.chunk != nil && p.chunk != last && p.start < to && p.start+int64(len(p.data)) > from {
			j.rings.touch(p.chunk)
			last = p.chunk
		}
	}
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
func (j *JobOutput) plan(s Stream, offset int64, tail bool) readPlan {
	return j.planRange(s, offset, tail, -1)
}

func (j *JobOutput) planRange(s Stream, offset int64, tail bool, limit int64) readPlan {
	if j.rings.opts.Cold != nil || j.rings.opts.Hydrate != nil {
		return j.coldPlan(s, offset, tail, limit)
	}
	return j.residentPlanRange(s, offset, tail, limit)
}
func (j *JobOutput) residentPlanRange(s Stream, offset int64, tail bool, limit int64) readPlan {
	r := j.rings
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	p := selectRun(j.runsLocked(s), j.written[s], offset, tail)
	from, to := p.run.start, p.run.end
	if limit >= 0 {
		from = p.start
		to = from + min(limit, p.run.end-from)
		if tail {
			from, to = max(p.run.start, p.written-limit), p.written
		}
	}
	j.touchRunLocked(p.run, from, to)
	r.touchJobLocked(j)
	return p
}
func (j *JobOutput) Evicted(s Stream) int64 {
	if !s.valid() {
		return 0
	}
	return j.planRange(s, 0, true, 0).run.start
}
func (j *JobOutput) Tail(s Stream, maxBytes int) Slice         { return j.tail(s, maxBytes, false) }
func (j *JobOutput) TailResident(s Stream, maxBytes int) Slice { return j.tail(s, maxBytes, true) }
func (j *JobOutput) tail(s Stream, maxBytes int, resident bool) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	if maxBytes <= 0 {
		maxBytes = InlineBudget
	}
	var p readPlan
	if resident {
		p = j.residentPlanRange(s, 0, true, int64(maxBytes)+utf8.UTFMax-1)
	} else {
		p = j.planRange(s, 0, true, int64(maxBytes)+utf8.UTFMax-1)
	}
	start := max(p.run.start, p.written-int64(maxBytes))
	pre := max(p.run.start, start-(utf8.UTFMax-1))
	buf := p.run.copy(pre, p.run.end)
	lead := int(start - pre)
	skip := runeAlign(buf, lead, start > 0)
	return Slice{Stream: s, Data: buf[lead+skip:], Start: start + int64(skip), End: p.written, Written: p.written, Evicted: p.run.start, Below: p.below}
}
func readLimit(limit int64) int64 {
	if limit <= 0 {
		return textreader.DefaultReadLimit
	}
	return min(limit, textreader.MaxReadLimit)
}
func (j *JobOutput) Read(s Stream, offset, limit int64) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	p := j.planRange(s, offset, false, readLimit(limit))
	end := p.start + min(readLimit(limit), p.run.end-p.start)
	return Slice{Stream: s, Data: p.run.copy(p.start, end), Start: p.start, End: end, Written: p.written, Evicted: p.run.start, Below: p.below}
}
func (j *JobOutput) ReadSegments(offset, limit int64, holdPartial bool) SegmentRead {
	p := j.planRange(StreamCombined, offset, false, readLimit(limit))
	end := p.start + min(readLimit(limit), p.run.end-p.start)
	out := SegmentRead{Start: p.start, End: end, Written: p.written, Evicted: p.run.start}
	for _, part := range p.run.parts {
		a, b := max(p.start, part.start), min(end, part.start+int64(len(part.data)))
		if a >= b {
			continue
		}
		data := part.data[a-part.start : b-part.start]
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
func (j *JobOutput) TailLines(s Stream, lines int) string {
	if !s.valid() {
		return ""
	}
	p := j.plan(s, 0, true)
	parts := make([][]byte, 0, len(p.run.parts))
	size := 0
	for _, part := range p.run.parts {
		parts = append(parts, part.data)
		size += len(part.data)
	}
	out, _ := textreader.TailReader(&partsReader{parts: parts}, lines, size+1)
	return out
}
func (j *JobOutput) Grep(s Stream, pattern string, before, after, maxMatches int, regex bool) (textreader.GrepResult, error) {
	if !s.valid() {
		return textreader.GrepResult{}, fmt.Errorf("invalid stream %q", s.String())
	}
	if maxMatches <= 0 {
		maxMatches = textreader.DefaultMaxMatches
	}
	if maxMatches > textreader.MaxMatchesLimit {
		maxMatches = textreader.MaxMatchesLimit
	}
	// Advance run by run so only one run's payload is materialized at once.
	var out textreader.GrepResult
	cursor := int64(-1)
	for {
		p := j.plan(s, cursor, false)
		data := p.run.copy(p.start, p.run.end)
		lines, err := textreader.ReadLines(bytes.NewReader(data), len(data)+1)
		if err != nil {
			return out, err
		}
		res, err := textreader.GrepLines("", lines, int(p.run.lines)+1, pattern, before, after, maxMatches-len(out.Matches), regex)
		if err != nil {
			return out, err
		}
		for _, m := range res.Matches {
			if maxMatches > 0 && len(out.Matches) >= maxMatches {
				out.Truncated = true
				return out, nil
			}
			out.Matches = append(out.Matches, m)
		}
		if res.Truncated {
			out.Truncated = true
			return out, nil
		}
		if p.run.end >= p.written || p.run.end <= cursor {
			return out, nil
		}
		cursor = p.run.end
	}
}
