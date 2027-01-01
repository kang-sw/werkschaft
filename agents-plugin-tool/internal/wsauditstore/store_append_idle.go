package wsauditstore

import (
	"container/list"
	"sync/atomic"
	"time"
)

const (
	appendIdleTTL   = 2 * time.Minute
	appendIdleBatch = 32
)

// appendIdleQueue owns one entry per open resident append handle. Actual use
// moves an entry to the back in O(1); close removes it immediately. The cursor
// bounds each idle pass even when many expired handles belong to unpinned
// rings. Those entries remain eligible if their rings are later pinned, without
// changing pin ownership or treating a pin refresh as append activity.
// All queue and handle metadata is owned exclusively by the store writer.
type appendIdleQueue struct {
	open  list.List
	next  *list.Element
	count atomic.Int64 // published open length; readers never inspect the list
}

type appendIdleHandle struct {
	queue *appendIdleQueue
	info  *sessionInfo
	now   func() time.Time
	used  time.Time
	entry *list.Element
}

// noteAppendUse records recovery/open or an actual append attempt, including
// partial and failed writes. Reads, heartbeats and pin changes never call it.
// Transient cold rings have no queue and retain their existing handle policy.
func (r *ring) noteAppendUse() {
	h := &r.appendIdle
	if h.queue == nil {
		return
	}
	h.used = h.now()
	if h.entry == nil {
		h.entry = h.queue.open.PushBack(r)
		h.queue.count.Store(int64(h.queue.open.Len()))
		return
	}
	if h.queue.next == h.entry {
		h.queue.next = h.entry.Next()
	}
	h.queue.open.MoveToBack(h.entry)
}

// releaseAppend leaves the published view, its revision and decoded/page
// caches untouched. write() reopens a fitting tail or honors forceRotate.
func (r *ring) releaseAppend() {
	h := &r.appendIdle
	if h.entry != nil {
		if h.queue.next == h.entry {
			h.queue.next = h.entry.Next()
		}
		h.queue.open.Remove(h.entry)
		h.queue.count.Store(int64(h.queue.open.Len()))
		h.entry = nil
	}
	if r.file != nil {
		_ = closeFile(r.file)
		r.file = nil
	}
}

// expireIdleAppends is a bounded writer-only pass on existing idle checks.
// Unpinned handles keep their normal unload policy. A no-progress pass waits
// for the next idle check rather than spinning over the remaining handles.
func (s *Store) expireIdleAppends() {
	q := &s.appendIdle
	entry := q.next
	if entry == nil {
		entry = q.open.Front()
	}
	now := s.opts.Now()
	for n := 0; n < appendIdleBatch && entry != nil; n++ {
		r := entry.Value.(*ring)
		if now.Sub(r.appendIdle.used) < appendIdleTTL {
			// Later entries were used more recently. Restart at the oldest
			// next time so a newly pinned, previously skipped ring is revisited.
			q.next = nil
			return
		}
		next := entry.Next()
		info := r.appendIdle.info
		info.mu.Lock()
		s.mu.Lock()
		pinned := s.pins[info.dir] > 0
		s.mu.Unlock()
		if pinned {
			r.releaseAppend()
		}
		info.mu.Unlock()
		entry = next
	}
	q.next = entry
}
