package execjob

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// LoadTails reads one row's bounded compatibility previews on explicit access.
func (s *SQLiteHostedStore) LoadTails(id string) ([3][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var tails [3][]byte
	if s.closed {
		return tails, ErrHostedStoreClosed
	}
	err := hostedSQLiteRetry(context.Background(), func() error {
		return s.db.QueryRow("SELECT tail_combined, tail_stdout, tail_stderr FROM exec_jobs WHERE id = ?", id).Scan(&tails[0], &tails[1], &tails[2])
	})
	return tails, err
}

func hostedHydrator(opts HostedOptions) func(string) (ColdHydration, error) {
	return func(id string) (ColdHydration, error) {
		var result ColdHydration
		var metaErr, tailErr error
		if opts.ColdStore != nil {
			result.Metas, metaErr = opts.ColdStore.ChunkMetas(id)
		}
		if lazy, ok := opts.Store.(LazyHostedStore); ok {
			result.Previews, tailErr = lazy.LoadTails(id)
		}
		return result, errors.Join(metaErr, tailErr)
	}
}

// resumeOutput reads only running jobs' descriptors and final partial payload.
// Restored identities never go through NewJob's stale-ID delete.
func (h *Hosted) resumeOutput(row HostedJobRow) *JobOutput {
	var metas []ChunkMeta
	var last *ColdChunk
	if s := h.opts.ColdStore; s != nil {
		var err error
		metas, err = s.ChunkMetas(row.ID)
		if err != nil {
			// Without descriptors, holder replay would rebuild front-holed
			// chunks whose upserts replace committed ones: stop cold writes
			// before ResumeJob can queue any.
			h.rings.Degrade(fmt.Errorf("resume cold output %s: %w", row.ID, err))
		} else if len(metas) > 0 {
			m := metas[len(metas)-1]
			if m.End[0] < m.Start+h.rings.opts.ChunkBytes {
				// A missing or unreadable final partial stays a reported hole.
				chunk, ok, loadErr := s.LoadChunk(m.ChunkKey)
				if loadErr != nil {
					h.logf("resume cold output %s: %v", row.ID, loadErr)
				} else if ok {
					last = &chunk
				}
			}
		}
	}
	// Without cold data the holder replay establishes totals, as before.
	return h.rings.ResumeJob(row.ID, [3]int64{}, metas, last)
}

// coldPolicy is called outside h.mu and captures immutable GC inputs.
func (h *Hosted) coldPolicy(live bool) ColdGCPolicy {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.coldPolicyLocked(live)
}

func (h *Hosted) coldPolicyLocked(live bool) ColdGCPolicy {
	p := ColdGCPolicy{Running: map[string]struct{}{}, Now: h.opts.Now(), TTL: h.opts.HistoryTTL, Cap: coldDiskBytes, LowWater: coldDiskLowWater}
	if live {
		p.Live = map[string]struct{}{}
	}
	for id, j := range h.jobs {
		if live {
			p.Live[id] = struct{}{}
		}
		if !j.row.Terminal() {
			p.Running[id] = struct{}{}
		}
	}
	return p
}

func (h *Hosted) scheduleColdGC() {
	if h.opts.ColdStore == nil {
		return
	}
	h.mu.Lock()
	h.rings.mu.Lock()
	committed := h.rings.committedBytes
	h.rings.mu.Unlock()
	if h.closed || (h.opts.Now().Sub(h.lastColdGC) < time.Hour && committed-h.lastColdGCBytes < 64<<20) {
		h.mu.Unlock()
		return
	}
	h.lastColdGC = h.opts.Now()
	h.lastColdGCBytes = committed
	policy := h.coldPolicyLocked(false)
	// Preserve scheduling order with terminal/admission state changes.
	h.rings.ScheduleGC(policy)
	h.mu.Unlock()
}

// armOutputSweep uses the existing injectable timer seam and joins each fired
// callback through background; Close cancels the outstanding timer.
func (h *Hosted) armOutputSweep() {
	ttl := h.rings.opts.IdleTTL
	if ttl < 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.cancelSweep = h.opts.DeadlineAfter(max(ttl/4, time.Nanosecond), func() {
		h.goBackground(func() {
			h.rings.Sweep()
			h.scheduleColdGC()
			h.armOutputSweep()
		})
	})
}
