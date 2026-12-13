package execjob

import (
	"bytes"
	"sync"
	"time"
	"unsafe"
)

const ringChunkMax = 64 << 10

var newline = []byte{'\n'}

// RingOptions controls chunk geometry and the resident working set.
type RingOptions struct {
	ChunkBytes             int64
	HeadChunks, TailChunks int
	RAMBytes               int64
	IdleTTL                time.Duration
	RetainedBytes          int64
	Now                    func() time.Time
}

type coldState uint8

const (
	coldNone coldState = iota
	coldQueued
	coldCommitted
	coldFailed
)

type lruNode struct {
	prev, next *lruNode
	at         int64
	chunk      *outChunk
	linked     bool
}

type outChunk struct {
	residentBytes int64
	meta          ChunkMeta
	records       []ChunkRecord
	job           *JobOutput
	index         int // head or circular roll cell; permits O(1) removal
	node          lruNode
	sealed        bool
	cold          coldState
	putGeneration uint64
	preview       bool
}

// ringSpill is a lock-local notification seam. Implementations must not do
// I/O or call Hosted while rings.mu is held.
type ringSpill interface {
	onSealLocked(*outChunk)
	onDropLocked(*outChunk)
}

// OutputRings owns the RAM LRU. It never calls back into Hosted; the lock
// order remains Hosted.mu -> OutputRings.mu.
type OutputRings struct {
	mu          sync.Mutex
	opts        RingOptions
	used        int64
	front, back *lruNode
	spill       ringSpill
}

func NewOutputRings(opts RingOptions) *OutputRings {
	if opts.ChunkBytes <= 0 {
		opts.ChunkBytes = coldChunkBytes
	}
	if opts.HeadChunks <= 0 {
		opts.HeadChunks = coldHeadChunks
	}
	if opts.TailChunks <= 0 {
		opts.TailChunks = coldTailChunks
	}
	if opts.RAMBytes == 0 {
		opts.RAMBytes = hostedRAMBytes
	}
	if opts.IdleTTL == 0 {
		opts.IdleTTL = hostedRAMIdleTTL
	}
	if opts.RetainedBytes <= 0 {
		opts.RetainedBytes = hostedJobBytes
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &OutputRings{opts: opts}
}

type JobOutput struct {
	rings               *OutputRings
	written, lines      [streamCount]int64
	head                []*outChunk
	roll                []*outChunk
	rollHead, rollCount int
	open                *outChunk
	preview             [streamCount][]byte
	previewEnd          [streamCount]int64
	previewChunk        *outChunk
	released            bool
}

func (r *OutputRings) NewJob() *JobOutput { return &JobOutput{rings: r} }
func (r *OutputRings) Used() int64        { r.mu.Lock(); defer r.mu.Unlock(); r.sweepLocked(); return r.used }
func (r *OutputRings) unlink(n *lruNode) {
	if !n.linked {
		return
	}
	if n.prev != nil {
		n.prev.next = n.next
	} else {
		r.front = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else {
		r.back = n.prev
	}
	n.prev, n.next, n.linked = nil, nil, false
}
func (r *OutputRings) touch(c *outChunk) {
	n := &c.node
	r.unlink(n)
	n.at = r.opts.Now().UnixMilli()
	n.chunk = c
	n.linked = true
	n.next = r.front
	if r.front != nil {
		r.front.prev = n
	} else {
		r.back = n
	}
	r.front = n
}
func (r *OutputRings) sweepLocked() {
	if r.opts.IdleTTL < 0 {
		return
	}
	cutoff := r.opts.Now().Add(-r.opts.IdleTTL).UnixMilli()
	for r.back != nil && r.back.at < cutoff {
		r.evictChunkLocked(r.back.chunk)
	}
}
func (r *OutputRings) Sweep() { r.mu.Lock(); defer r.mu.Unlock(); r.sweepLocked() }
func (r *OutputRings) enforceLocked() {
	for r.opts.RAMBytes > 0 && r.used > r.opts.RAMBytes && r.back != nil {
		r.evictChunkLocked(r.back.chunk)
	}
}
func (r *OutputRings) onSealLocked(c *outChunk) {
	if c == nil || c.sealed {
		return
	}
	c.sealed = true
	if r.spill != nil {
		r.spill.onSealLocked(c)
	}
}
func (r *OutputRings) onDropLocked(c *outChunk) {
	if r.spill != nil {
		r.spill.onDropLocked(c)
	}
}
func (r *OutputRings) Seal(j *JobOutput) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	r.onSealLocked(j.open)
}

// evictChunkLocked centralizes payload eviction. A committed cold descriptor
// remains addressable; uncommitted data becomes a hole in the retained runs.
func (r *OutputRings) evictChunkLocked(c *outChunk) {
	r.unlink(&c.node)
	r.used -= c.residentBytes
	c.records = nil
	c.residentBytes = 0
	j := c.job
	if c.preview {
		j.preview = [streamCount][]byte{}
		j.previewChunk = nil
		return
	}
	if c.cold == coldCommitted {
		return
	}
	if j.open == c {
		j.open = nil
	}
	if c.meta.PinnedHead {
		j.head[c.index] = nil
	} else {
		j.roll[c.index] = nil
	}
}
func (r *OutputRings) dropLocked(c *outChunk) {
	if c == nil {
		return
	}
	r.onDropLocked(c)
	c.cold = coldNone
	r.evictChunkLocked(c)
}
func (r *OutputRings) chunkLocked(j *JobOutput) *outChunk {
	slot := j.written[StreamCombined] / r.opts.ChunkBytes
	if c := j.open; c != nil && c.meta.Start == slot*r.opts.ChunkBytes {
		c.sealed = false
		return c
	}
	r.onSealLocked(j.open)
	c := &outChunk{job: j, meta: ChunkMeta{ChunkKey: ChunkKey{Start: slot * r.opts.ChunkBytes}, First: j.written, End: j.written, LineStart: j.lines, PinnedHead: slot < int64(r.opts.HeadChunks)}}
	if c.meta.PinnedHead {
		if j.head == nil {
			j.head = make([]*outChunk, r.opts.HeadChunks)
		}
		c.index = int(slot)
		j.head[c.index] = c
	} else {
		if j.roll == nil {
			j.roll = make([]*outChunk, r.opts.TailChunks)
		}
		if j.rollCount == len(j.roll) {
			old := j.roll[j.rollHead]
			r.onSealLocked(old)
			r.dropLocked(old)
			j.roll[j.rollHead] = nil
			j.rollHead = (j.rollHead + 1) % len(j.roll)
			j.rollCount--
		}
		c.index = (j.rollHead + j.rollCount) % len(j.roll)
		j.roll[c.index] = c
		j.rollCount++
	}
	j.open = c
	return c
}
func (r *OutputRings) Append(j *JobOutput, s Stream, data []byte) {
	if len(data) == 0 || (s != StreamStdout && s != StreamStderr) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	if !j.released {
		r.appendLocked(j, s, data)
	}
}
func (r *OutputRings) advanceLocked(j *JobOutput, next [streamCount]int64) {
	from := j.written
	for s := range next {
		j.written[s] = max(j.written[s], next[s])
	}
	if from == j.written || j.open == nil {
		return
	}
	if from[0]/r.opts.ChunkBytes != j.written[0]/r.opts.ChunkBytes {
		r.onSealLocked(j.open)
		j.open = nil
	} else {
		j.open.meta.Jumps = append(j.open.meta.Jumps, ChunkJump{From: from, To: j.written})
	}
}
func (r *OutputRings) AppendAt(j *JobOutput, s Stream, data []byte, own, combined int64) {
	if len(data) == 0 || (s != StreamStdout && s != StreamStderr) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	if j.released {
		return
	}
	next := [streamCount]int64{combined, combined - own, combined - own}
	next[s] = own
	r.advanceLocked(j, next)
	r.appendLocked(j, s, data)
}
func (r *OutputRings) AdvanceTo(j *JobOutput, stdout, stderr, combined int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	if !j.released {
		r.advanceLocked(j, [streamCount]int64{combined, stdout, stderr})
	}
}
func (r *OutputRings) appendLocked(j *JobOutput, s Stream, data []byte) {
	// Count every newline before discard, including the middle of a huge write.
	// Slot-level rotation bounds residency without ever discarding pinned head.
	finalSlot := (j.written[0] + int64(len(data)) - 1) / r.opts.ChunkBytes
	for len(data) > 0 {
		slot := j.written[0] / r.opts.ChunkBytes
		n := min(int64(len(data)), r.opts.ChunkBytes-j.written[0]%r.opts.ChunkBytes)
		if slot >= int64(r.opts.HeadChunks) && slot <= finalSlot-int64(r.opts.TailChunks) {
			r.onSealLocked(j.open)
			j.open = nil
			b := data[:n]
			lines := int64(bytes.Count(b, newline))
			j.lines[0] += lines
			j.lines[s] += lines
			j.written[0] += n
			j.written[s] += n
			data = data[n:]
			continue
		}
		c := r.chunkLocked(j)
		if c.meta.First[s] == c.meta.End[s] {
			c.meta.First[s] = j.written[s]
			c.meta.LineStart[s] = j.lines[s]
		}
		b := data[:n]
		for len(b) > 0 {
			k := min(len(b), ringChunkMax)
			if m := len(c.records); m > 0 {
				last := &c.records[m-1]
				if last.Stream == s && last.CStart+int64(len(last.Data)) == j.written[0] && last.SStart+int64(len(last.Data)) == j.written[s] && len(last.Data) < ringChunkMax {
					k = min(k, ringChunkMax-len(last.Data))
					last.Data = append(last.Data, b[:k]...)
				} else {
					c.records = append(c.records, ChunkRecord{Stream: s, CStart: j.written[0], SStart: j.written[s], Data: append([]byte(nil), b[:k]...)})
				}
			} else {
				c.records = append(c.records, ChunkRecord{Stream: s, CStart: j.written[0], SStart: j.written[s], Data: append([]byte(nil), b[:k]...)})
			}
			lines := int64(bytes.Count(b[:k], newline))
			j.lines[0] += lines
			j.lines[s] += lines
			c.meta.LineCount[0] += lines
			c.meta.LineCount[s] += lines
			j.written[0] += int64(k)
			j.written[s] += int64(k)
			c.meta.Size += int64(k)
			c.residentBytes += int64(k)
			r.used += int64(k)
			b = b[k:]
		}
		c.meta.End = j.written
		r.touch(c)
		if j.written[0]%r.opts.ChunkBytes == 0 {
			r.onSealLocked(c)
		}
		data = data[n:]
	}
	r.enforceLocked()
}
func (r *OutputRings) clearLocked(j *JobOutput) {
	for _, c := range j.head {
		r.dropLocked(c)
	}
	for _, c := range j.roll {
		r.dropLocked(c)
	}
	if j.previewChunk != nil {
		r.dropLocked(j.previewChunk)
	}
	j.head, j.roll, j.open = nil, nil, nil
	j.rollHead, j.rollCount = 0, 0
}
func (r *OutputRings) Release(j *JobOutput) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	r.clearLocked(j)
	j.released = true
}
func (r *OutputRings) Restore(j *JobOutput, written [3]int64, stdoutTail, stderrTail, combinedTail []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	if j.released {
		return
	}
	r.clearLocked(j)
	j.lines = [streamCount]int64{}
	tails := [streamCount][]byte{combinedTail, stdoutTail, stderrTail}
	c := &outChunk{job: j, preview: true}
	for s, b := range tails {
		written[s] = max(written[s], int64(len(b)))
		j.preview[s] = append([]byte(nil), b...)
		c.meta.Size += int64(len(b))
	}
	j.written = written
	j.previewEnd = written
	if c.meta.Size > 0 {
		j.previewChunk = c
		c.residentBytes = c.meta.Size
		r.used += c.meta.Size
		r.touch(c)
	}
	r.enforceLocked()
}
func (j *JobOutput) Written(s Stream) int64 {
	if !s.valid() {
		return 0
	}
	j.rings.mu.Lock()
	defer j.rings.mu.Unlock()
	j.rings.sweepLocked()
	return j.written[s]
}
func (j *JobOutput) residentBytesLocked() int64 {
	n := residentOutputBaseBytes + int64(cap(j.head)+cap(j.roll))*int64(unsafe.Sizeof((*outChunk)(nil)))
	add := func(c *outChunk) {
		if c != nil {
			n += int64(unsafe.Sizeof(outChunk{})) + int64(cap(c.records))*residentRecordBytes + int64(cap(c.meta.Jumps))*int64(unsafe.Sizeof(ChunkJump{}))
			for _, rec := range c.records {
				n += int64(cap(rec.Data))
			}
		}
	}
	for _, c := range j.head {
		add(c)
	}
	for _, c := range j.roll {
		add(c)
	}
	add(j.previewChunk)
	for _, b := range j.preview {
		n += int64(cap(b))
	}
	return n
}
