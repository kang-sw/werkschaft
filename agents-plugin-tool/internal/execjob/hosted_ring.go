package execjob

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/textreader"
)

// Stream names one output stream of a job.
type Stream int

const (
	StreamCombined Stream = iota // interleaved stdout+stderr in arrival order
	StreamStdout
	StreamStderr
)

const streamCount = 3

func (s Stream) String() string {
	switch s {
	case StreamCombined:
		return "combined"
	case StreamStdout:
		return "stdout"
	case StreamStderr:
		return "stderr"
	default:
		return fmt.Sprintf("Stream(%d)", int(s))
	}
}

func (s Stream) valid() bool { return s >= StreamCombined && s <= StreamStderr }

// ParseStream resolves a reader's stream argument. An empty name selects
// stdout, matching the legacy file-backed readers.
func ParseStream(name string) (Stream, string, error) {
	if strings.TrimSpace(name) == "" {
		name = "stdout"
	}
	switch name {
	case "stdout":
		return StreamStdout, name, nil
	case "stderr":
		return StreamStderr, name, nil
	case "combined":
		return StreamCombined, name, nil
	default:
		return StreamStdout, "", fmt.Errorf("invalid stream %q", name)
	}
}

// ringChunkMax bounds one stored record, so trimming the front of a record
// pins at most this much evicted backing memory per job.
const ringChunkMax = 64 << 10

// ringRecord is one run of bytes from one stream, stored once. A record from
// Append belongs to the combined stream and to its own stream; a restored
// preview record belongs to exactly one of them.
type ringRecord struct {
	seq      uint64 // global arrival order across jobs
	stream   Stream // StreamStdout, StreamStderr, or StreamCombined for a restored combined-only tail
	combined bool   // part of the combined stream
	cstart   int64  // absolute combined offset of data[0] (when combined)
	sstart   int64  // absolute own-stream offset of data[0] (when stream != StreamCombined)
	data     []byte // never mutated in place once stored; only resliced or extended
}

func (rec *ringRecord) in(s Stream) bool {
	if s == StreamCombined {
		return rec.combined
	}
	return rec.stream == s
}

func (rec *ringRecord) start(s Stream) int64 {
	if s == StreamCombined {
		return rec.cstart
	}
	return rec.sstart
}

// OutputRings bounds every hosted job's retained output: each job keeps at
// most perJob bytes (counted on the combined stream), and all jobs together
// at most total bytes; the oldest bytes are evicted first. A non-positive
// bound disables that bound. All methods, and the methods of every JobOutput
// it creates, are safe for concurrent use.
type OutputRings struct {
	mu     sync.Mutex
	perJob int64
	total  int64
	used   int64
	seq    uint64
	last   *JobOutput // job of the globally newest record, for in-place merging
	jobs   map[*JobOutput]struct{}

	appendHook func() // Test seam; invoked under mu, nil in production.
}

func NewOutputRings(perJob, total int64) *OutputRings {
	return &OutputRings{perJob: perJob, total: total, jobs: map[*JobOutput]struct{}{}}
}

// NewJob registers an empty job. The job counts toward the aggregate until
// Release.
func (r *OutputRings) NewJob() *JobOutput {
	j := &JobOutput{rings: r}
	r.mu.Lock()
	r.jobs[j] = struct{}{}
	r.mu.Unlock()
	return j
}

// Used reports the bytes retained across all live jobs.
func (r *OutputRings) Used() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.used
}

// JobOutput is one job's retained output. Offsets are absolute byte offsets in
// the job's whole stream since it started, so eviction never renumbers them.
type JobOutput struct {
	rings        *OutputRings
	recs         []ringRecord // recs[head:] are retained, oldest first
	head         int
	retained     int64
	written      [streamCount]int64
	evicted      [streamCount]int64
	evictedLines [streamCount]int64 // newlines in evicted bytes, for absolute line numbers
	released     bool
}

type Slice struct {
	Stream  Stream
	Data    []byte // raw retained bytes
	Start   int64  // absolute offset of Data[0] in the stream
	End     int64  // Start+len(Data)
	Written int64  // total bytes the stream ever received
	Evicted int64  // absolute offset below which bytes are gone (0 when nothing evicted)
}

// Append records data from s (StreamStdout or StreamStderr) once, in arrival
// order, then enforces both bounds. Other streams, empty data, and released
// jobs are ignored. data is copied; the caller may reuse it.
func (r *OutputRings) Append(j *JobOutput, s Stream, data []byte) {
	if len(data) == 0 || (s != StreamStdout && s != StreamStderr) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.released {
		return
	}
	r.appendLocked(j, s, data)
}

// AppendAt is Append for data that starts at absolute offset own in s and
// combined in the combined stream, as a holder's record says. Bytes of a
// stream that never arrived before its offset (a replay that starts after
// the holder evicted records, or records a lagging reader missed) count as
// written and evicted, so offsets stay absolute and a read below them
// reports the gap. The combined stream holds both streams' bytes, so
// combined-own is where the other stream stands: a stream whose bytes all
// left before the replay reached it gets its offset from there. A stream's
// window stays contiguous: its bytes retained before a gap go with it.
// Offsets at or below what was written append as Append does.
func (r *OutputRings) AppendAt(j *JobOutput, s Stream, data []byte, own, combined int64) {
	if len(data) == 0 || (s != StreamStdout && s != StreamStderr) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.released {
		return
	}
	other := StreamStderr
	if s == StreamStderr {
		other = StreamStdout
	}
	r.skipTo(j, s, own)
	r.skipTo(j, other, combined-own)
	r.skipTo(j, StreamCombined, combined)
	r.appendLocked(j, s, data)
}

// AdvanceTo moves stdout, stderr and combined up to the totals a holder
// reported, as AppendAt does for the bytes before a record: what never
// arrived counts as written and evicted. Totals at or below what was
// written change nothing.
func (r *OutputRings) AdvanceTo(j *JobOutput, stdout, stderr, combined int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.released {
		return
	}
	r.skipTo(j, StreamStdout, stdout)
	r.skipTo(j, StreamStderr, stderr)
	r.skipTo(j, StreamCombined, combined)
}

// skipTo moves s's written and evicted marks up to at when bytes before it
// never arrived, first dropping the oldest records through the last one
// holding s's bytes. The gap's newlines are unknown, so absolute grep line
// numbers past it count from what arrived. r.mu is held.
func (r *OutputRings) skipTo(j *JobOutput, s Stream, at int64) {
	if at <= j.written[s] {
		return
	}
	last := -1
	for i := len(j.recs) - 1; i >= j.head; i-- {
		if j.recs[i].in(s) {
			last = i
			break
		}
	}
	for n := last - j.head + 1; n > 0; n-- {
		r.evictFront(j, math.MaxInt64)
	}
	j.written[s], j.evicted[s] = at, at
}

// appendLocked is Append under r.mu for a live job.
func (r *OutputRings) appendLocked(j *JobOutput, s Stream, data []byte) {
	if r.appendHook != nil {
		r.appendHook()
	}
	if limit := r.limit(); limit > 0 && int64(len(data)) > limit {
		// The new bytes alone fill the bound: everything older goes, and the
		// prefix that would be evicted at once is never copied.
		for j.head < len(j.recs) {
			r.evictFront(j, math.MaxInt64)
		}
		drop := int64(len(data)) - limit
		lines := int64(bytes.Count(data[:drop], newline))
		for _, st := range [...]Stream{StreamCombined, s} {
			j.written[st] += drop
			j.evicted[st] = j.written[st]
			j.evictedLines[st] += lines
		}
		data = data[drop:]
	}
	n := int64(len(data))
	if r.last == j && j.head < len(j.recs) {
		if rec := &j.recs[len(j.recs)-1]; rec.combined && rec.stream == s && len(rec.data) < ringChunkMax {
			// No other job appended since this record: extending it keeps
			// global arrival order exact. Bytes past a reader's snapshot
			// length are never read by that reader.
			room := ringChunkMax - len(rec.data)
			if room > len(data) {
				room = len(data)
			}
			rec.data = append(rec.data, data[:room]...)
			data = data[room:]
		}
	}
	cstart := j.written[StreamCombined] + n - int64(len(data))
	sstart := j.written[s] + n - int64(len(data))
	r.pushChunks(j, ringRecord{stream: s, combined: true, cstart: cstart, sstart: sstart}, data)
	j.written[StreamCombined] += n
	j.written[s] += n
	j.retained += n
	r.used += n
	r.last = j
	r.enforce(j)
}

// Release drops all of j's retained bytes from the aggregate and forgets the
// job; later appends to it are ignored. Its marks stay readable, with every
// stream fully evicted.
func (r *OutputRings) Release(j *JobOutput) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.released {
		return
	}
	for j.head < len(j.recs) {
		r.evictFront(j, math.MaxInt64)
	}
	j.recs, j.head = nil, 0
	j.released = true
	delete(r.jobs, j)
	if r.last == j {
		r.last = nil
	}
}

// Restore seeds a fresh JobOutput from a persisted preview: retained
// combined/stdout/stderr tails plus the absolute Written totals (indexed by
// Stream), so offsets and evicted marks stay right after a daemon restart.
// The preview carries no line counts, so Grep numbers restored lines from 1
// at each stream's retained window. Any previously retained bytes are
// dropped.
func (r *OutputRings) Restore(j *JobOutput, written [3]int64, stdoutTail, stderrTail, combinedTail []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.released {
		return
	}
	for j.head < len(j.recs) {
		r.evictFront(j, math.MaxInt64)
	}
	j.recs, j.head = nil, 0
	j.evictedLines = [streamCount]int64{}
	tails := [streamCount][]byte{combinedTail, stdoutTail, stderrTail}
	for s := range tails {
		if written[s] < int64(len(tails[s])) {
			written[s] = int64(len(tails[s]))
		}
		start := written[s] - int64(len(tails[s]))
		j.written[s] = written[s]
		j.evicted[s] = start
		if len(tails[s]) == 0 {
			continue
		}
		tmpl := ringRecord{stream: Stream(s)}
		if Stream(s) == StreamCombined {
			tmpl.combined, tmpl.cstart = true, start
		} else {
			tmpl.sstart = start
		}
		r.pushChunks(j, tmpl, tails[s])
		j.retained += int64(len(tails[s]))
		r.used += int64(len(tails[s]))
	}
	r.last = nil
	r.enforce(j)
}

// limit is the tightest enabled bound, or 0 when none is.
func (r *OutputRings) limit() int64 {
	switch {
	case r.perJob > 0 && r.total > 0:
		return min(r.perJob, r.total)
	case r.perJob > 0:
		return r.perJob
	default:
		return r.total
	}
}

// pushChunks stores data as records of at most ringChunkMax bytes, each with
// its own arrival sequence. tmpl supplies stream membership and the starting
// offsets.
func (r *OutputRings) pushChunks(j *JobOutput, tmpl ringRecord, data []byte) {
	for len(data) > 0 {
		k := min(len(data), ringChunkMax)
		r.seq++
		rec := tmpl
		rec.seq = r.seq
		rec.data = append([]byte(nil), data[:k]...)
		j.recs = append(j.recs, rec)
		tmpl.cstart += int64(k)
		tmpl.sstart += int64(k)
		data = data[k:]
	}
}

func (r *OutputRings) enforce(j *JobOutput) {
	if r.perJob > 0 {
		for j.retained > r.perJob {
			r.evictFront(j, j.retained-r.perJob)
		}
	}
	if r.total > 0 {
		for r.used > r.total {
			oldest := r.oldest()
			if oldest == nil {
				return
			}
			r.evictFront(oldest, r.used-r.total)
		}
	}
}

// oldest returns the live job whose front record arrived first. Jobs are few
// (bounded by the job list cap), so a scan beats maintaining a heap.
func (r *OutputRings) oldest() *JobOutput {
	var best *JobOutput
	var bestSeq uint64
	for j := range r.jobs {
		if j.head >= len(j.recs) {
			continue
		}
		if seq := j.recs[j.head].seq; best == nil || seq < bestSeq {
			best, bestSeq = j, seq
		}
	}
	return best
}

var newline = []byte{'\n'}

// evictFront drops up to limit bytes from the front of j's oldest record and
// advances the evicted marks of the streams that record belongs to.
func (r *OutputRings) evictFront(j *JobOutput, limit int64) {
	rec := &j.recs[j.head]
	k := int64(len(rec.data))
	if limit < k {
		k = limit
	}
	lines := int64(bytes.Count(rec.data[:k], newline))
	if rec.combined {
		j.evicted[StreamCombined] = rec.cstart + k
		j.evictedLines[StreamCombined] += lines
	}
	if rec.stream != StreamCombined {
		j.evicted[rec.stream] = rec.sstart + k
		j.evictedLines[rec.stream] += lines
	}
	rec.data = rec.data[k:]
	rec.cstart += k
	rec.sstart += k
	j.retained -= k
	r.used -= k
	if len(rec.data) == 0 {
		j.recs[j.head] = ringRecord{}
		j.head++
		j.compact()
	}
}

func (j *JobOutput) compact() {
	switch {
	case j.head == len(j.recs):
		j.recs, j.head = j.recs[:0], 0
	case j.head >= 32 && j.head*2 >= len(j.recs):
		n := copy(j.recs, j.recs[j.head:])
		clear(j.recs[n:])
		j.recs, j.head = j.recs[:n], 0
	}
}

// rowSnapshot captures totals and bounded exit previews with one ring lock,
// rather than taking that global lock separately for every total and tail.
// Caller may hold Hosted.mu; do not call back into Hosted while rings.mu is held.
func (j *JobOutput) rowSnapshot(terminal bool) (written [3]int64, tails [3][]byte) {
	var starts, pres [3]int64
	j.rings.mu.Lock()
	written = j.written
	if terminal {
		for s := Stream(0); s < streamCount; s++ {
			start := max(j.evicted[s], written[s]-HostedPreviewBytes)
			pre := max(j.evicted[s], start-(utf8.UTFMax-1))
			starts[s], pres[s] = start, pre
			tails[s] = j.copyRange(s, pre, written[s])
		}
	}
	j.rings.mu.Unlock()
	if terminal {
		for s := Stream(0); s < streamCount; s++ {
			lead := int(starts[s] - pres[s])
			skip := runeAlign(tails[s], lead, starts[s] > 0)
			tails[s] = tails[s][lead+skip:]
		}
	}
	return
}

func (j *JobOutput) Written(s Stream) int64 {
	if !s.valid() {
		return 0
	}
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	return j.written[s]
}

func (j *JobOutput) Evicted(s Stream) int64 {
	if !s.valid() {
		return 0
	}
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	return j.evicted[s]
}

// Tail returns the last <= max bytes of s (max <= 0 means InlineBudget). When
// the cut falls inside a multi-byte UTF-8 sequence, the start moves forward
// to the next rune boundary (at most 3 bytes).
func (j *JobOutput) Tail(s Stream, max int) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	if max <= 0 {
		max = InlineBudget
	}
	j.rings.mu.Lock()
	written, evicted := j.written[s], j.evicted[s]
	start := written - int64(max)
	if start < evicted {
		start = evicted
	}
	pre := start - (utf8.UTFMax - 1)
	if pre < evicted {
		pre = evicted
	}
	buf := j.copyRange(s, pre, written)
	j.rings.mu.Unlock()
	lead := int(start - pre)
	skip := runeAlign(buf, lead, start > 0)
	return Slice{Stream: s, Data: buf[lead+skip:], Start: start + int64(skip), End: written, Written: written, Evicted: evicted}
}

// runeAlign returns how many bytes past buf[lead] the next rune boundary is.
// buf[:lead] holds retained bytes just before the cut; cut reports whether the
// stream had any bytes before buf[lead].
func runeAlign(buf []byte, lead int, cut bool) int {
	for k := 1; k <= lead; k++ {
		if utf8.RuneStart(buf[lead-k]) {
			if _, size := utf8.DecodeRune(buf[lead-k:]); size > k {
				return size - k
			}
			return 0
		}
	}
	if !cut || lead >= utf8.UTFMax-1 {
		return 0
	}
	// The sequence's lead byte is evicted: skip its orphaned continuation bytes.
	n := 0
	for lead+n < len(buf) && lead+n < utf8.UTFMax-1 && !utf8.RuneStart(buf[lead+n]) {
		n++
	}
	return n
}

// Read returns bytes [max(offset, Evicted), +limit) of s. An offset past
// Written clamps to Written; limit <= 0 means textreader.DefaultReadLimit, and
// limit is capped at textreader.MaxReadLimit.
func (j *JobOutput) Read(s Stream, offset, limit int64) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	if limit <= 0 {
		limit = textreader.DefaultReadLimit
	}
	if limit > textreader.MaxReadLimit {
		limit = textreader.MaxReadLimit
	}
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	written, evicted := j.written[s], j.evicted[s]
	start := max(offset, evicted)
	if start > written {
		start = written
	}
	end := min(start+limit, written)
	return Slice{Stream: s, Data: j.copyRange(s, start, end), Start: start, End: end, Written: written, Evicted: evicted}
}

// Segment is one run of combined output from one stream. Stream is
// StreamStdout or StreamStderr, or StreamCombined for a run restored from a
// preview (the stream is not known).
type Segment struct {
	Stream Stream
	Data   []byte
}

// SegmentRead is a stream-attributed read of the combined stream: Segments
// are contiguous from Start to End (absolute combined offsets); Written and
// Evicted are the stream's totals at the read.
type SegmentRead struct {
	Segments         []Segment
	Start, End       int64
	Written, Evicted int64
}

// ReadSegments returns the combined bytes [max(offset, Evicted), +limit) as
// runs that keep the stream each arrived on (Read on the combined stream
// returns the same bytes flat). An offset past Written clamps to Written;
// limit <= 0 means textreader.DefaultReadLimit and is capped at
// textreader.MaxReadLimit. holdPartial (a job still running) and a read that
// stops short of Written both leave an incomplete UTF-8 sequence at the end
// for the next read, so a reader that decodes each read never splits a
// character. It copies retained memory and does no I/O.
func (j *JobOutput) ReadSegments(offset, limit int64, holdPartial bool) SegmentRead {
	if limit <= 0 {
		limit = textreader.DefaultReadLimit
	}
	if limit > textreader.MaxReadLimit {
		limit = textreader.MaxReadLimit
	}
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	written, evicted := j.written[StreamCombined], j.evicted[StreamCombined]
	start := max(offset, evicted)
	if start > written {
		start = written
	}
	end := min(start+limit, written)
	out := SegmentRead{Start: start, End: end, Written: written, Evicted: evicted}
	if start >= end {
		out.End = start
		return out
	}
	first := j.head
	for i := len(j.recs) - 1; i >= j.head; i-- {
		if rec := &j.recs[i]; rec.combined && rec.cstart <= start {
			first = i
			break
		}
	}
	for i := first; i < len(j.recs); i++ {
		rec := &j.recs[i]
		if !rec.combined {
			continue
		}
		rs := rec.cstart
		if rs >= end {
			break
		}
		re := rs + int64(len(rec.data))
		if re <= start {
			continue
		}
		data := append([]byte(nil), rec.data[max(start, rs)-rs:min(end, re)-rs]...)
		if n := len(out.Segments); n > 0 && out.Segments[n-1].Stream == rec.stream {
			out.Segments[n-1].Data = append(out.Segments[n-1].Data, data...)
			continue
		}
		out.Segments = append(out.Segments, Segment{Stream: rec.stream, Data: data})
	}
	if end < written || holdPartial {
		if n := len(out.Segments); n > 0 {
			last := out.Segments[n-1].Data
			for k := 1; k <= utf8.UTFMax && k <= len(last); k++ {
				if !utf8.RuneStart(last[len(last)-k]) {
					continue
				}
				if !utf8.FullRune(last[len(last)-k:]) {
					last = last[:len(last)-k]
					out.End -= int64(k)
				}
				break
			}
			if len(last) == 0 {
				out.Segments = out.Segments[:n-1]
			} else {
				out.Segments[n-1].Data = last
			}
		}
	}
	return out
}

// Retained returns every retained byte of s in one slice: [Evicted, Written).
// It is bounded by the job's ring (one copy of at most the per-job cap).
func (j *JobOutput) Retained(s Stream) Slice {
	if !s.valid() {
		return Slice{Stream: s}
	}
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	written, evicted := j.written[s], j.evicted[s]
	return Slice{Stream: s, Data: j.copyRange(s, evicted, written), Start: evicted, End: written, Written: written, Evicted: evicted}
}

// copyRange copies the retained bytes of s in [from, to). Caller holds the
// rings lock and passes a range inside [Evicted, Written].
func (j *JobOutput) copyRange(s Stream, from, to int64) []byte {
	out := make([]byte, 0, to-from)
	if from >= to {
		return out
	}
	first := j.head
	for i := len(j.recs) - 1; i >= j.head; i-- {
		if rec := &j.recs[i]; rec.in(s) && rec.start(s) <= from {
			first = i
			break
		}
	}
	for i := first; i < len(j.recs); i++ {
		rec := &j.recs[i]
		if !rec.in(s) {
			continue
		}
		rs := rec.start(s)
		if rs >= to {
			break
		}
		re := rs + int64(len(rec.data))
		if re <= from {
			continue
		}
		out = append(out, rec.data[max(from, rs)-rs:min(to, re)-rs]...)
	}
	return out
}

// snapshot captures the retained record bytes of s without copying them; the
// stored bytes are never mutated, so they are safe to scan after unlocking.
func (j *JobOutput) snapshot(s Stream) (parts [][]byte, size int, evictedLines int64) {
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	for i := j.head; i < len(j.recs); i++ {
		if rec := &j.recs[i]; rec.in(s) {
			parts = append(parts, rec.data)
			size += len(rec.data)
		}
	}
	return parts, size, j.evictedLines[s]
}

// TailLines applies textreader.Tail's contract to the retained bytes of s.
func (j *JobOutput) TailLines(s Stream, lines int) string {
	if !s.valid() {
		return ""
	}
	parts, size, _ := j.snapshot(s)
	// The line bound covers the whole snapshot, so scanning cannot fail.
	out, _ := textreader.TailReader(&partsReader{parts: parts}, lines, size+1)
	return out
}

// Grep applies textreader.Grep's semantics to the retained bytes of s. Line
// numbers are absolute: newlines evicted before the retained window still
// count, so line N stays line N after eviction.
func (j *JobOutput) Grep(s Stream, pattern string, before, after, max int, regex bool) (textreader.GrepResult, error) {
	if !s.valid() {
		return textreader.GrepResult{}, fmt.Errorf("invalid stream %q", s.String())
	}
	parts, size, evictedLines := j.snapshot(s)
	lines, err := textreader.ReadLines(&partsReader{parts: parts}, size+1)
	if err != nil {
		return textreader.GrepResult{}, err
	}
	return textreader.GrepLines("", lines, int(evictedLines)+1, pattern, before, after, max, regex)
}

// SearchMaxContextLines caps the context lines a retained-buffer search may
// surround each match with.
const SearchMaxContextLines = 20

// SearchLine is one retained line a Search shows. Line is its 1-based
// absolute line number (newlines evicted before the retained window still
// count, as Grep's do), Start and End its raw byte offsets in the stream
// (End excludes the line's newline), Hunk the ordinal of the run of shown
// lines it belongs to, and Match reports whether the line matched itself.
type SearchLine struct {
	Line  int
	Text  string
	Match bool
	Start int64
	End   int64
	Hunk  int
}

// SearchResult is one retained-buffer search. MatchesTotal counts every
// match in the scanned range; MatchesShown counts the shown ones (a match
// the byte budget cannot hold whole is shown truncated). Start and End bound
// the scanned range. When Truncated, NextFromByte is the raw offset of the
// first unshown line, so a follow-up search taking it as from_byte continues
// exactly where this one stopped; otherwise it is Written.
type SearchResult struct {
	Lines        []SearchLine
	MatchesShown int
	MatchesTotal int
	Truncated    bool
	NextFromByte int64
	Start        int64
	End          int64
	Written      int64
	Evicted      int64
	InvalidUTF8  bool
}

// Search scans the retained bytes of s for matches of re and returns the
// matching lines with contextLines lines of context around each, merged into
// hunks. A negative fromByte starts at the earliest retained byte; any other
// value clamps to max(fromByte, Evicted), and the scan runs to Written. The
// shown text stays within maxBytes (<= 0 means InlineBudget; above
// textreader.MaxReadLimit clamps to it): when a line does not fit, Truncated
// is set and NextFromByte marks where a follow-up search continues. Progress
// is guaranteed even on a single over-long matching line, which is shown
// truncated rather than blocking the cursor. Invalid UTF-8 decodes as
// U+FFFD (InvalidUTF8 reports it); the raw bytes stay untouched in the ring.
func (j *JobOutput) Search(s Stream, re *regexp.Regexp, fromByte int64, contextLines, maxBytes int) SearchResult {
	if !s.valid() || re == nil {
		return SearchResult{}
	}
	if maxBytes <= 0 {
		maxBytes = InlineBudget
	} else if maxBytes > textreader.MaxReadLimit {
		maxBytes = textreader.MaxReadLimit
	}
	contextLines = min(max(contextLines, 0), SearchMaxContextLines)

	j.rings.mu.Lock()
	written, evicted, evictedLines := j.written[s], j.evicted[s], j.evictedLines[s]
	start := evicted
	if fromByte >= 0 {
		start = max(fromByte, evicted)
	}
	if start > written {
		start = written
	}
	// One copy of the whole retained window (at most the job's ring) keeps
	// the scan off the lock; the stored records are never mutated in place.
	data := j.copyRange(s, evicted, written)
	j.rings.mu.Unlock()

	res := SearchResult{Start: start, End: written, Written: written, Evicted: evicted, NextFromByte: written}
	scan := int(start - evicted)
	if scan >= len(data) {
		return res
	}
	// The first scanned line is the one holding byte start, even mid-line;
	// evicted newlines still count, so its number stays absolute.
	lineNum := int(evictedLines) + 1 + bytes.Count(data[:scan], newline)

	// Include nearby pre-cursor matches only to recover their trailing
	// context. They neither count as matches on this page nor get emitted.
	lookback, firstWin := scan, 0
	for firstWin > -contextLines && lookback > 0 && (scan == 0 || data[scan-1] == '\n') {
		end := lookback
		if data[end-1] == '\n' {
			end--
		}
		lookback = bytes.LastIndexByte(data[:end], '\n') + 1
		firstWin--
	}
	// Pass 1: record the window-line index of every match, in order.
	var matches []int
	priorMatches := 0
	for idx, win := lookback, firstWin; idx < len(data); win++ {
		nl := bytes.IndexByte(data[idx:], '\n')
		textEnd := len(data)
		if nl >= 0 {
			textEnd = idx + nl
		}
		if re.Match(data[idx:textEnd]) {
			matches = append(matches, win)
			if win < 0 {
				priorMatches++
			}
		}
		if nl < 0 {
			break
		}
		idx = textEnd + 1
	}
	res.MatchesTotal = len(matches) - priorMatches
	if len(matches) == 0 {
		return res
	}

	// Pass 2: merge each match with its context into hunks. Context reaches
	// no line before the scan start; hunks touching or adjacent to the
	// previous one merge, the rest keep their own ordinal.
	type hunkRange struct{ from, to int }
	var hunks []hunkRange
	for _, m := range matches {
		from, to := max(m-contextLines, 0), m+contextLines
		if n := len(hunks); n > 0 && from <= hunks[n-1].to+1 {
			hunks[n-1].to = max(hunks[n-1].to, to)
			continue
		}
		hunks = append(hunks, hunkRange{from, to})
	}

	// Pass 3: emit the hunk lines in order while they fit the byte budget.
	used, hp, mi := 0, 0, priorMatches
	for idx, win := scan, 0; idx < len(data); win++ {
		nl := bytes.IndexByte(data[idx:], '\n')
		textEnd := len(data)
		if nl >= 0 {
			textEnd = idx + nl
		}
		for hp < len(hunks) && win > hunks[hp].to {
			hp++
		}
		if hp < len(hunks) && win >= hunks[hp].from {
			match := mi < len(matches) && matches[mi] == win
			if match {
				mi++
			}
			rawStart, rawEnd := evicted+int64(idx), evicted+int64(textEnd)
			text, replaced := DecodeText(data[idx:textEnd])
			if replaced {
				res.InvalidUTF8 = true
			}
			prefix := len(strconv.Itoa(lineNum)) + 2 // ": " or "- "
			cost := prefix + len(text) + 1
			if hp > 0 && win == hunks[hp].from {
				cost += 3 // the "--" separator line before this hunk
			}
			if used+cost <= maxBytes {
				res.Lines = append(res.Lines, SearchLine{Line: lineNum, Text: text, Match: match, Start: rawStart, End: rawEnd, Hunk: hp})
				used += cost
				if match {
					res.MatchesShown++
				}
			} else {
				res.Truncated = true
				// Where a follow-up search continues past this line: one byte
				// beyond its newline delimiter (a preceding \r belongs to the
				// line text, so LF and CRLF alike), or the line's own end at
				// EOF. Landing on the delimiter itself would begin the next
				// page with a spurious empty line - a fabricated match for
				// empty regexes ("" and x*) and corrupted boundary context.
				lineEnd := rawEnd
				if nl >= 0 {
					lineEnd = min(evicted+int64(textEnd+1), written)
				}
				if used == 0 && maxBytes-prefix-1 > 0 {
					// An over-long line with nothing shown yet:
					// show as much as fits on a rune boundary and step
					// past it, so pagination cannot stall on it.
					res.Lines = append(res.Lines, SearchLine{Line: lineNum, Text: runeSafeCut(text, maxBytes-prefix-1), Match: match, Start: rawStart, End: rawEnd, Hunk: hp})
					if match {
						res.MatchesShown++
					}
					res.NextFromByte = lineEnd
				} else {
					res.NextFromByte = rawStart
					if res.NextFromByte <= evicted+int64(scan) {
						// The first scanned line cannot move the cursor past
						// itself: step past its delimiter, never onto it.
						// lineEnd always lands beyond the scan start, so no
						// further fallback can be needed.
						res.NextFromByte = lineEnd
					}
				}
				return res
			}
		}
		if nl < 0 {
			break
		}
		idx = textEnd + 1
		lineNum++
	}
	return res
}

// runeSafeCut returns the longest prefix of s of at most budget bytes that
// ends on a rune boundary.
func runeSafeCut(s string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if len(s) <= budget {
		return s
	}
	cut := budget
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// partsReader reads a sequence of byte slices as one stream.
type partsReader struct {
	parts [][]byte
}

func (p *partsReader) Read(b []byte) (int, error) {
	for len(p.parts) > 0 && len(p.parts[0]) == 0 {
		p.parts = p.parts[1:]
	}
	if len(p.parts) == 0 {
		return 0, io.EOF
	}
	n := copy(b, p.parts[0])
	p.parts[0] = p.parts[0][n:]
	return n, nil
}

// DecodeText validates UTF-8: it returns the text with each invalid byte
// replaced by U+FFFD and reports whether any replacement happened. Raw bytes
// stay untouched in the ring.
func DecodeText(b []byte) (text string, replaced bool) {
	if utf8.Valid(b) {
		return string(b), false
	}
	var sb strings.Builder
	sb.Grow(len(b) + 8)
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			sb.WriteRune(utf8.RuneError)
		} else {
			sb.Write(b[:size])
		}
		b = b[size:]
	}
	return sb.String(), true
}
