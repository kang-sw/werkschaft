package execjob

import (
	"sync"
)

// spillOp is a FIFO node. Enqueue is O(1), including while a store call is
// blocked; no store operation or completion runs with the queue mutex held.
type spillOp struct {
	next  *spillOp
	bytes int64
	run   func(ColdOutputStore) error
	done  func(error)
}
type outputSpill struct {
	mu              sync.Mutex
	cond            *sync.Cond
	first, last     *spillOp
	bytes           int64
	limit           int64
	closing, closed bool
	failed          error
	store           ColdOutputStore
	stopped         chan struct{}
}

func newOutputSpill(store ColdOutputStore, limit int64) *outputSpill {
	s := &outputSpill{store: store, limit: limit, stopped: make(chan struct{})}
	s.cond = sync.NewCond(&s.mu)
	go s.loop()
	return s
}
func (s *outputSpill) enqueue(op *spillOp) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	if s.last == nil {
		s.first = op
	} else {
		s.last.next = op
	}
	s.last = op
	s.bytes += op.bytes
	s.cond.Broadcast()
	return true
}
func (s *outputSpill) loop() {
	defer close(s.stopped)
	for {
		s.mu.Lock()
		for s.first == nil && !s.closing {
			s.cond.Wait()
		}
		if s.first == nil {
			s.closed = true
			s.cond.Broadcast()
			s.mu.Unlock()
			return
		}
		op := s.first
		s.first = op.next
		if s.first == nil {
			s.last = nil
		}
		err := s.failed
		s.mu.Unlock()
		if err == nil && op.run != nil {
			err = op.run(s.store)
		}
		// Publish degradation before waking backpressure waiters.
		s.mu.Lock()
		if err != nil && s.failed == nil {
			s.failed = err
		}
		s.mu.Unlock()
		if op.done != nil {
			op.done(err)
		}
		s.mu.Lock()
		s.bytes -= op.bytes
		s.cond.Broadcast()
		s.mu.Unlock()
	}
}
func (s *outputSpill) wait() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.bytes > s.limit && s.failed == nil && !s.closing {
		s.cond.Wait()
	}
}
func (s *outputSpill) flush() {
	done := make(chan struct{})
	if s.enqueue(&spillOp{done: func(error) { close(done) }}) {
		<-done
	} else {
		<-s.stopped
	}
}
func (s *outputSpill) close() {
	s.mu.Lock()
	s.closing = true
	s.cond.Broadcast()
	s.mu.Unlock()
	<-s.stopped
}

func (r *OutputRings) WaitSpillRoom() {
	if r.writer != nil {
		r.writer.wait()
	}
}
func (r *OutputRings) Flush() {
	if r.writer != nil {
		r.writer.flush()
	}
}
func (r *OutputRings) CloseCold() {
	if r.writer == nil {
		return
	}
	r.mu.Lock()
	if !r.coldClosed {
		for _, j := range r.jobs {
			if !j.terminal && j.open != nil && !j.open.sealed {
				r.snapshotLocked(j.open)
			}
		}
		r.coldClosed = true
	}
	r.mu.Unlock()
	r.writer.close()
}
func (r *OutputRings) coldOpLocked(run func(ColdOutputStore) error) {
	if r.writer == nil || r.coldClosed {
		return
	}
	r.writer.enqueue(&spillOp{run: run, done: func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.degradeLocked(err)
	}})
}
func (r *OutputRings) DeleteCold(ids ...string) {
	ids = append([]string(nil), ids...)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.coldOpLocked(func(s ColdOutputStore) error { return s.DeleteJobs(ids) })
}
func (r *OutputRings) onSealColdLocked(c *outChunk) { r.snapshotLocked(c) }
func (r *OutputRings) snapshotLocked(c *outChunk) {
	if !r.healthyLocked() || r.coldClosed || c.detached {
		return
	}
	c.putGeneration++
	gen := c.putGeneration
	snapshot := ColdChunk{Meta: c.meta, Records: append([]ChunkRecord(nil), c.records...)}
	snapshot.Meta.Jumps = append([]ChunkJump(nil), c.meta.Jumps...)
	c.cold = coldQueued
	r.unlink(&c.node)
	r.writer.enqueue(&spillOp{bytes: c.meta.Size, run: func(s ColdOutputStore) error {
		return s.PutChunks([]ColdChunk{snapshot})
	}, done: func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.degradeLocked(err)
		if err == nil {
			r.committedBytes += snapshot.Meta.Size
		}
		if c.detached || c.putGeneration != gen {
			return
		}
		if err == nil {
			c.cold = coldCommitted
		} else {
			c.cold = coldFailed
		}
		r.touch(c)
		r.touchJobLocked(c.job)
		r.enforceLocked()
	}})
}

// Degrade disables cold writes for the process lifetime after an I/O error
// observed outside the writer, e.g. unreadable descriptors at resume, where
// replay could otherwise upsert front-holed chunks over committed ones.
func (r *OutputRings) Degrade(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.degradeLocked(err)
}
func (r *OutputRings) degradeLocked(err error) {
	if err == nil || r.degraded {
		return
	}
	r.degraded = true
	if r.writer != nil {
		r.writer.mu.Lock()
		if r.writer.failed == nil {
			r.writer.failed = err
		}
		r.writer.cond.Broadcast()
		r.writer.mu.Unlock()
	}
	if r.opts.Logf != nil {
		r.opts.Logf("cold output store degraded: %v", err)
	}
	// One transition scan releases all formerly exempt open/queued chunks.
	for _, j := range r.jobs {
		r.unlinkJobLocked(j)
		j.eachChunkLocked(func(c *outChunk) {
			if c.residentBytes > 0 {
				r.touch(c)
			}
		})
	}
	r.enforceLocked()
}
func (r *OutputRings) ScheduleGC(policy ColdGCPolicy) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writer == nil || r.coldClosed {
		return
	}
	var result ColdGCResult
	r.writer.enqueue(&spillOp{run: func(s ColdOutputStore) error {
		// A job admitted after the caller's snapshot is still running when
		// this queued pass executes: protect every non-terminal ring job in a
		// copy of the snapshot. The store call runs after r.mu is released.
		pass := policy
		pass.Running = make(map[string]struct{}, len(policy.Running))
		for id := range policy.Running {
			pass.Running[id] = struct{}{}
		}
		r.mu.Lock()
		for id, j := range r.jobs {
			if !j.terminal {
				pass.Running[id] = struct{}{}
			}
		}
		r.mu.Unlock()
		var err error
		result, err = s.GC(pass)
		return err
	}, done: func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.degradeLocked(err)
		if err == nil {
			r.applyGCLocked(result)
		}
	}})
}
func (r *OutputRings) GCNow(policy ColdGCPolicy) (ColdGCResult, error) {
	if r.opts.Cold == nil {
		return ColdGCResult{}, nil
	}
	// Startup-only, before admissions. Resume may already have queued
	// DeleteChunk ops that run concurrently on the writer; the store
	// serializes them behind its own mutex.
	result, err := r.opts.Cold.GC(policy)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.degradeLocked(err)
	if err == nil {
		r.applyGCLocked(result)
	}
	return result, err
}
