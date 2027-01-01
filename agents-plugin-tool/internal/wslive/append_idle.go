package wslive

import (
	"container/list"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	appendIdleTTL   = 2 * time.Minute
	appendIdleBatch = 32
)

var liveAppendHandles appendIdleQueue

// appendIdleQueue tracks open handles without taking its mutex on warm writes.
// now is optional and immutable once the queue is used; nil selects time.Now.
// The mutex protects only the list, never writer state or file operations.
type appendIdleQueue struct {
	mu   sync.Mutex
	open list.List
	now  func() time.Time
}

// appendIdleHandle belongs to a writer and is protected by that writer's mutex.
// A nil queue disables tracking for private, one-shot writers.
type appendIdleHandle struct {
	queue *appendIdleQueue
	used  time.Time
	entry *list.Element
}

// Each open gets a new immutable registration and list element. A sweep may
// retain them after removal, so they must never be reused for a later open.
type appendIdleRegistration struct {
	handle *appendIdleHandle
	mu     *sync.Mutex
	expire func() error
}

// opened records a successful open while the writer mutex is held. expire runs
// under the same mutex and owns handle-only close and unregister, including on
// close errors. It may leave the handle registered if preparation fails.
func (h *appendIdleHandle) opened(mu *sync.Mutex, expire func() error) {
	if h.queue == nil {
		return
	}
	h.noteUse()
	q := h.queue
	q.mu.Lock()
	h.entry = q.open.PushBack(appendIdleRegistration{handle: h, mu: mu, expire: expire})
	q.mu.Unlock()
}

// noteUse records actual write attempts, including partial or failed writes.
// Reads, snapshots and pin refreshes must not extend the handle's idle TTL.
func (h *appendIdleHandle) noteUse() {
	if h.queue == nil {
		return
	}
	if now := h.queue.now; now != nil {
		h.used = now()
	} else {
		h.used = time.Now()
	}
}

// closed unregisters every released handle, even when closing it failed.
// The caller holds the writer mutex.
func (h *appendIdleHandle) closed() {
	if h.entry == nil {
		return
	}
	q := h.queue
	q.mu.Lock()
	q.open.Remove(h.entry)
	h.entry = nil
	q.mu.Unlock()
}

// ExpireIdleAppendHandles releases idle append handles while preserving their
// writers' RAM and ownership. Each call inspects at most 32 registrations;
// busy writers and stale registrations consume that budget too.
func ExpireIdleAppendHandles(now time.Time) error {
	return liveAppendHandles.expire(now)
}

func (q *appendIdleQueue) expire(now time.Time) error {
	var batch [appendIdleBatch]struct {
		entry *list.Element
		reg   appendIdleRegistration
	}
	q.mu.Lock()
	n := min(appendIdleBatch, q.open.Len())
	for i := 0; i < n; i++ {
		entry := q.open.Front()
		batch[i].entry = entry
		batch[i].reg = entry.Value.(appendIdleRegistration)
		// Moving each inspected entry to the back provides a resumable cursor
		// even when it is busy, still active, or rejected by its callback.
		q.open.MoveToBack(entry)
	}
	q.mu.Unlock()

	var errs []error
	for _, candidate := range batch[:n] {
		reg := candidate.reg
		if !reg.mu.TryLock() {
			continue
		}
		if reg.handle.entry == candidate.entry && now.Sub(reg.handle.used) >= appendIdleTTL {
			if err := reg.expire(); err != nil {
				errs = append(errs, fmt.Errorf("expire idle append handle: %w", err))
			}
		}
		reg.mu.Unlock()
	}
	return errors.Join(errs...)
}
