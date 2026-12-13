package execjob

import (
	"sort"
	"unsafe"
)

// ColdHydration loads terminal history only on explicit reader access.
type ColdHydration struct {
	Metas    []ChunkMeta
	Previews [3][]byte
}

func (r *OutputRings) healthyLocked() bool { return r.writer != nil && !r.degraded && !r.coldClosed }
func (j *JobOutput) eachChunkLocked(f func(*outChunk)) {
	for _, c := range j.head {
		if c != nil {
			f(c)
		}
	}
	for i := 0; i < j.rollCount; i++ {
		if c := j.roll[(j.rollHead+i)%len(j.roll)]; c != nil {
			f(c)
		}
	}
}
func (r *OutputRings) NewJob(id string) *JobOutput {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := &JobOutput{rings: r, id: id, hydrated: true}
	r.jobs[id] = j
	r.coldOpLocked(func(s ColdOutputStore) error { return s.DeleteJobs([]string{id}) })
	return j
}
func (r *OutputRings) NewRestoredJob(id string, written [3]int64) *JobOutput {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := &JobOutput{rings: r, id: id, written: written, terminal: true}
	r.jobs[id] = j
	return j
}

// installMetasLocked rebuilds the circular rolling-key ring, not just the
// payload window: future rolls must also delete chunks from before restart.
func (r *OutputRings) installMetasLocked(j *JobOutput, metas []ChunkMeta, prune bool) {
	metas = append([]ChunkMeta(nil), metas...)
	existing := make(map[ChunkKey]*outChunk)
	j.eachChunkLocked(func(c *outChunk) { existing[c.meta.ChunkKey] = c })
	if len(existing) > 0 {
		merged := make(map[ChunkKey]ChunkMeta)
		for _, m := range metas {
			merged[m.ChunkKey] = m
		}
		for key, c := range existing {
			merged[key] = c.meta
		}
		metas = nil
		for _, m := range merged {
			metas = append(metas, m)
		}
		j.head, j.roll = nil, nil
		j.rollHead, j.rollCount = 0, 0
	}
	sort.Slice(metas, func(a, b int) bool { return metas[a].Start < metas[b].Start })
	var rolling []ChunkMeta
	for _, m := range metas {
		if !m.PinnedHead {
			rolling = append(rolling, m)
		}
	}
	if len(rolling) > r.opts.TailChunks {
		extra := rolling[:len(rolling)-r.opts.TailChunks]
		if prune {
			for _, m := range extra {
				key := m.ChunkKey
				r.coldOpLocked(func(s ColdOutputStore) error { return s.DeleteChunk(key) })
			}
		}
		rolling = rolling[len(rolling)-r.opts.TailChunks:]
	}
	for _, m := range metas {
		if !m.PinnedHead {
			continue
		}
		slot := int(m.Start / r.opts.ChunkBytes)
		if slot < 0 || slot >= r.opts.HeadChunks {
			continue
		}
		if j.head == nil {
			j.head = make([]*outChunk, r.opts.HeadChunks)
		}
		m.Job = j.id
		c := existing[m.ChunkKey]
		if c == nil {
			c = &outChunk{job: j, meta: m, cold: coldCommitted, sealed: true}
		}
		c.index = slot
		j.head[slot] = c
	}
	if len(rolling) > 0 {
		j.roll = make([]*outChunk, r.opts.TailChunks)
	}
	for i, m := range rolling {
		m.Job = j.id
		c := existing[m.ChunkKey]
		if c == nil {
			c = &outChunk{job: j, meta: m, cold: coldCommitted, sealed: true}
		}
		c.index = i
		j.roll[i] = c
		j.rollCount++
	}
}
func (r *OutputRings) ResumeJob(id string, written [3]int64, metas []ChunkMeta, last *ColdChunk) *JobOutput {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := &JobOutput{rings: r, id: id, written: written, hydrated: true}
	r.jobs[id] = j
	r.installMetasLocked(j, metas, true)
	var latest *outChunk
	j.eachChunkLocked(func(c *outChunk) {
		if latest == nil || c.meta.Start > latest.meta.Start {
			latest = c
		}
	})
	if latest != nil {
		for s := range written {
			j.written[s] = max(j.written[s], latest.meta.End[s])
			j.lines[s] = latest.meta.LineStart[s] + latest.meta.LineCount[s]
		}
		if latest.meta.End[0] < latest.meta.Start+r.opts.ChunkBytes {
			// A missing partial payload is a hole, never permission to replace
			// a committed prefix with replay starting halfway through its slot.
			j.open = latest
		}
		if latest.meta.End[0] < latest.meta.Start+r.opts.ChunkBytes && last != nil && last.Meta.ChunkKey == latest.meta.ChunkKey {
			latest.records = cloneColdRecords(last.Records)
			latest.residentBytes = recordBytes(latest.records)
			r.used += latest.residentBytes
			latest.sealed = false
			if latest.meta.End != j.written && latest.meta.End[0]/r.opts.ChunkBytes == j.written[0]/r.opts.ChunkBytes {
				latest.meta.Jumps = append(latest.meta.Jumps, ChunkJump{From: latest.meta.End, To: j.written})
			}
			j.open = latest
			r.touch(latest)
		}
	}
	r.enforceLocked()
	return j
}
func recordBytes(records []ChunkRecord) int64 {
	var n int64
	for _, rec := range records {
		n += int64(len(rec.Data))
	}
	return n
}
func cloneColdRecords(records []ChunkRecord) []ChunkRecord {
	out := append([]ChunkRecord(nil), records...)
	for i := range out {
		out[i].Data = append([]byte(nil), out[i].Data...)
	}
	return out
}
func (r *OutputRings) unlinkJobLocked(j *JobOutput) {
	r.unlink(&j.node)
	r.used -= j.nodeBytes
	j.nodeBytes = 0
}
func (r *OutputRings) touchJobLocked(j *JobOutput) {
	if !j.terminal || !j.hydrated || !r.healthyLocked() || j.released {
		return
	}
	eligible := true
	j.eachChunkLocked(func(c *outChunk) {
		if c.cold != coldCommitted {
			eligible = false
		}
	})
	if !eligible {
		return
	}
	if j.nodeBytes == 0 {
		// Descriptor estimate plus fallback previews are charged separately from
		// payloads. Preview payloads already have their own chunk LRU node.
		j.nodeBytes = int64(cap(j.head)+cap(j.roll))*int64(unsafe.Sizeof((*outChunk)(nil))) + residentOutputBaseBytes
		j.eachChunkLocked(func(c *outChunk) {
			j.nodeBytes += int64(unsafe.Sizeof(outChunk{})) + int64(cap(c.records))*residentRecordBytes + int64(cap(c.meta.Jumps))*int64(unsafe.Sizeof(ChunkJump{}))
		})
		r.used += j.nodeBytes
	}
	r.linkFront(&j.node)
	j.node.job = j
}
func (r *OutputRings) evictNodeLocked(n *lruNode) {
	if n.job == nil {
		r.evictChunkLocked(n.chunk)
		return
	}
	j := n.job
	resident := false
	j.eachChunkLocked(func(c *outChunk) {
		if c.residentBytes > 0 {
			resident = true
		}
	})
	if j.previewChunk != nil && j.previewChunk.residentBytes > 0 {
		resident = true
	}
	if resident {
		r.linkFront(n)
		return
	}
	r.unlinkJobLocked(j)
	j.eachChunkLocked(func(c *outChunk) { c.detached = true })
	if j.written[0]%r.opts.ChunkBytes != 0 {
		j.lateUntil = (j.written[0]/r.opts.ChunkBytes + 1) * r.opts.ChunkBytes
	}
	j.head, j.roll, j.open = nil, nil, nil
	j.rollCount, j.rollHead = 0, 0
	j.preview = [3][]byte{}
	j.previewChunk = nil
	j.hydrated = false
}
func (r *OutputRings) applyGCLocked(result ColdGCResult) {
	drop := func(j *JobOutput, key *ChunkKey) {
		r.unlinkJobLocked(j)
		j.eachChunkLocked(func(c *outChunk) {
			// GC describes committed store state. A later queued generation
			// is ordered after that pass and must retain its RAM exemption.
			if c.cold != coldCommitted {
				return
			}
			if key != nil && c.meta.ChunkKey != *key {
				return
			}
			if key == nil && c.residentBytes > 0 {
				c.cold = coldNone
				return
			}
			c.cold = coldNone
			r.evictChunkLocked(c)
		})
	}
	for _, id := range result.DroppedJobs {
		if j := r.jobs[id]; j != nil {
			drop(j, nil)
		}
	}
	for _, key := range result.DroppedChunks {
		if j := r.jobs[key.Job]; j != nil {
			drop(j, &key)
		}
	}
}

// coldPlan captures payload references under the mutex and loads keys with no
// ring lock held. Local record snapshots survive immediate capacity eviction.
func (j *JobOutput) coldPlan(s Stream, offset int64, tail bool, limit int64) readPlan {
	r := j.rings
	r.mu.Lock()
	r.sweepLocked()
	hydrate := !j.hydrated && !j.released
	id := j.id
	r.mu.Unlock()
	if hydrate {
		var h ColdHydration
		if r.opts.Hydrate != nil {
			h, _ = r.opts.Hydrate(id)
		}
		r.mu.Lock()
		if !j.hydrated && !j.released {
			r.installMetasLocked(j, h.Metas, false)
			c := &outChunk{job: j, preview: true}
			for s, b := range h.Previews {
				j.preview[s] = append([]byte(nil), b...)
				c.residentBytes += int64(len(b))
			}
			j.previewEnd = j.written
			if c.residentBytes > 0 {
				j.previewChunk = c
				r.used += c.residentBytes
				r.touch(c)
			}
			j.hydrated = true
			r.touchJobLocked(j)
		}
		r.mu.Unlock()
	}
	type load struct {
		c   *outChunk
		key ChunkKey
		gen uint64
	}
	var loads []load
	r.mu.Lock()
	records := make(map[*outChunk][]ChunkRecord)
	j.eachChunkLocked(func(c *outChunk) {
		records[c] = append([]ChunkRecord(nil), c.records...)
		if len(c.records) == 0 && c.cold == coldCommitted && r.opts.Cold != nil {
			loads = append(loads, load{c, c.meta.ChunkKey, c.putGeneration})
		}
	})
	r.mu.Unlock()
	for _, l := range loads {
		loaded, ok, err := r.opts.Cold.LoadChunk(l.key)
		if err != nil || !ok {
			continue
		}
		r.mu.Lock()
		if !j.released && !l.c.detached && l.c.putGeneration == l.gen && l.c.cold == coldCommitted {
			records[l.c] = loaded.Records
			if len(l.c.records) == 0 {
				l.c.records = loaded.Records
				l.c.residentBytes = recordBytes(loaded.Records)
				r.used += l.c.residentBytes
			}
			r.touch(l.c)
			r.touchJobLocked(j)
		}
		r.mu.Unlock()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := selectRun(j.runsWithRecordsLocked(s, records), j.written[s], offset, tail)
	from, to := planBounds(p, tail, limit)
	j.touchRunLocked(p.run, from, to)
	r.touchJobLocked(j)
	r.enforceLocked()
	return p
}
func planBounds(p readPlan, tail bool, limit int64) (int64, int64) {
	from, to := p.run.start, p.run.end
	if limit >= 0 {
		from = p.start
		to = from + min(limit, p.run.end-from)
		if tail {
			from, to = max(p.run.start, p.written-limit), p.written
		}
	}
	return from, to
}
