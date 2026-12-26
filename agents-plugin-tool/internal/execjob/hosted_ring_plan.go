package execjob

import "sort"

// hydrateRead installs descriptors and fallback previews once, outside the
// payload planner. Store I/O always runs without the ring mutex. Every
// explicit non-resident read (window and scan plans) passes here, so it also
// issues the throttled cold access-time touch.
func (j *JobOutput) hydrateRead() {
	r := j.rings
	r.mu.Lock()
	r.sweepLocked()
	needed := !j.hydrated && !j.released
	if !needed {
		r.touchColdLocked(j)
	}
	id := j.id
	r.mu.Unlock()
	if !needed {
		return
	}
	var h ColdHydration
	if r.opts.Hydrate != nil {
		h, _ = r.opts.Hydrate(id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.hydrated || j.released {
		return
	}
	// A rehydration replaces the previous fallback preview rather than
	// leaking its charged bytes.
	if old := j.previewChunk; old != nil {
		r.evictChunkLocked(old)
	}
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
	// Recharge the descriptor estimate for the rebuilt rings.
	r.unlinkJobLocked(j)
	r.touchJobLocked(j)
	r.touchColdLocked(j)
}

type windowChunk struct {
	c       *outChunk
	key     ChunkKey
	gen     uint64
	records []ChunkRecord
	context bool // holds only context bytes, none of the window's own
}

// captureRecords copies only record headers intersecting the window. Projected
// offsets are monotone even for the other stream's records, permitting a
// binary seek without scanning a chunk's prefix on every HUD poll.
func captureRecords(records []ChunkRecord, s Stream, from, to int64) []ChunkRecord {
	position := func(rec ChunkRecord) int64 {
		if s == StreamCombined {
			return rec.CStart
		}
		if rec.Stream == s {
			return rec.SStart
		}
		return rec.CStart - rec.SStart
	}
	i := sort.Search(len(records), func(i int) bool {
		rec := records[i]
		end := position(rec)
		if s == StreamCombined || rec.Stream == s {
			end += int64(len(rec.Data))
		}
		return end > from
	})
	var out []ChunkRecord
	for ; i < len(records); i++ {
		rec := records[i]
		start := position(rec)
		if start >= to {
			break
		}
		if s != StreamCombined && rec.Stream != s {
			continue
		}
		a, b := max(from, start), min(to, start+int64(len(rec.Data)))
		if a >= b {
			continue
		}
		rec.Data = rec.Data[a-start : b-start]
		rec.CStart += a - start
		rec.SStart += a - start
		out = append(out, rec)
	}
	return out
}

// windowPlan captures one run's bytes for a read of at most limit bytes, and up
// to margin bytes of context on each side of them where the run still has any.
func (j *JobOutput) windowPlan(s Stream, offset int64, tail bool, limit, margin int64, resident, promote bool) readPlan {
	r := j.rings
	if !resident {
		j.hydrateRead()
	}
	// Failed loads remove descriptors only from this call's view. Replanning
	// may clamp into the next run, whose window is resolved in turn.
	var unavailable map[*outChunk]bool
	for {
		r.mu.Lock()
		r.sweepLocked()
		p := selectRun(j.runsLocked(s, resident, unavailable), j.written[s], offset, tail)
		first, last := planBounds(p, tail, limit)
		from, to := first, last
		if first < last {
			from, to = max(p.run.start, first-margin), min(p.run.end, last+margin)
		}
		var chunks []windowChunk
		j.eachChunkLocked(func(c *outChunk) {
			if unavailable[c] || c.meta.First[s] >= to || c.meta.End[s] <= from {
				return
			}
			w := windowChunk{c: c, key: c.meta.ChunkKey, gen: c.putGeneration, context: c.meta.First[s] >= last || c.meta.End[s] <= first}
			w.records = captureRecords(c.records, s, from, to)
			if len(w.records) > 0 || (!resident && c.cold == coldCommitted && r.opts.Cold != nil) {
				chunks = append(chunks, w)
			}
		})
		preview := j.preview[s]
		previewStart := j.previewEnd[s] - int64(len(preview))
		previewChunk := j.previewChunk
		r.mu.Unlock()

		failed := false
		for i := range chunks {
			w := &chunks[i]
			if len(w.records) > 0 {
				continue
			}
			loaded, ok, err := r.opts.Cold.LoadChunk(w.key)
			if err == nil && ok {
				r.mu.Lock()
				ok = !j.released && !w.c.detached && w.c.putGeneration == w.gen && w.c.cold == coldCommitted
				if ok {
					w.records = captureRecords(loaded.Records, s, from, to)
					if promote {
						if len(w.c.records) == 0 {
							w.c.records = loaded.Records
							w.c.residentBytes = recordBytes(loaded.Records)
							r.used += w.c.residentBytes
						}
						r.touch(w.c)
						r.touchJobLocked(j)
					}
				}
				r.mu.Unlock()
			}
			if err != nil || !ok {
				if w.context {
					continue // The window itself is whole; only its context is short.
				}
				if unavailable == nil {
					unavailable = make(map[*outChunk]bool)
				}
				unavailable[w.c] = true
				failed = true
			}
		}
		if failed {
			continue
		}
		for _, w := range chunks {
			for _, rec := range w.records {
				start := rec.SStart
				if s == StreamCombined {
					start = rec.CStart
				}
				// The fallback preview takes precedence in overlaps, matching
				// Restore's historical segment attribution.
				end := start + int64(len(rec.Data))
				if len(preview) > 0 && start < previewStart+int64(len(preview)) && end > previewStart {
					if start < previewStart {
						p.run.parts = append(p.run.parts, readPart{start: start, data: rec.Data[:previewStart-start], stream: rec.Stream, chunk: w.c})
					}
					cut := previewStart + int64(len(preview)) - start
					if cut >= int64(len(rec.Data)) {
						continue
					}
					start += cut
					rec.Data = rec.Data[cut:]
				}
				p.run.parts = append(p.run.parts, readPart{start: start, data: rec.Data, stream: rec.Stream, chunk: w.c})
			}
		}
		a, b := max(from, previewStart), min(to, previewStart+int64(len(preview)))
		if a < b {
			p.run.parts = append(p.run.parts, readPart{start: a, data: preview[a-previewStart : b-previewStart], stream: StreamCombined, chunk: previewChunk})
			sort.SliceStable(p.run.parts, func(a, b int) bool { return p.run.parts[a].start < p.run.parts[b].start })
		}
		r.mu.Lock()
		if promote {
			var last *outChunk
			for _, part := range p.run.parts {
				if part.chunk != nil && part.chunk != last {
					r.touch(part.chunk)
					last = part.chunk
				}
			}
			r.touchJobLocked(j)
		}
		r.enforceLocked()
		r.mu.Unlock()
		return p
	}
}
