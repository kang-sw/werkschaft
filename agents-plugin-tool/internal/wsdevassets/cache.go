package wsdevassets

import "sync"

// Cache shares one build per immutable (generation, content revision) snapshot
// among every caller. Failed revisions are cached too; later publications retry.
//
// An ordinary zero-value Cache retains one completed build (the newest
// generation) plus the last good output, all in RAM. Clear drops both and
// fences builders that started before it: they still deliver their result to
// their callers and waiters, but never reinsert an entry or last-good output.
//
// A cache registered with RegisterRevertClear instead memoizes its entry on
// the Snapshot itself, keyed by the cache's identity. Caller-held snapshots
// therefore keep serving their own prior build after newer revisions publish
// or after a revert clears the cache, while the cache itself globally roots
// only the last-good value. A direct Clear, unlike a revert fence, drops
// that memo as well as the global state. Registration is for fixed
// package-level caches only: their identity must stay stable for the life
// of the process.
type Cache[T any] struct {
	mu         sync.Mutex
	epoch      uint64
	memoFloor  uint64
	registered bool
	fenced     bool
	fencedGen  uint64
	inflight   map[*Snapshot]*cacheEntry[T]
	curSnap    *Snapshot
	curEntry   *cacheEntry[T]
	curGen     uint64
	good       cacheEntry[T]
	goodRoot   *Root
	goodGen    uint64
}

type cacheEntry[T any] struct {
	done  chan struct{}
	epoch uint64
	value T
	err   error
	valid bool
}

// RegisterRevertClear marks c as a process-wide cache that publishLocked
// clears when an active root reverts to nil (Swap(nil), Revert, or the
// owning WatchOwner's Close). Call it once from init on a package-level
// Cache; repeating it is a no-op. Registration also enables the
// snapshot-owned memoization described on Cache.
func (c *Cache[T]) RegisterRevertClear() {
	c.mu.Lock()
	if c.registered {
		c.mu.Unlock()
		return
	}
	c.registered = true
	c.mu.Unlock()
	publication.Lock()
	revertClears = append(revertClears, func(epoch uint64) { c.clearEpoch(epoch, true) })
	publication.Unlock()
}

// Clear drops every retained entry and last-good output and fences in-flight
// builders: a build that started before Clear still resolves its callers and
// waiters with its own result, but it cannot resurrect an entry or last-good
// output when it finishes. Loads started after Clear build and retain
// normally. On a registered cache Clear also drops the snapshot-held memo
// (lazily, at the next Load), so even a caller-held snapshot rebuilds
// instead of joining a pre-Clear build; the revert fence in clearEpoch
// deliberately leaves that memo intact, preserving a held snapshot's
// byte-identical build across a revert without the cache retaining it.
func (c *Cache[T]) Clear() { c.clearEpoch(0, false) }

func (c *Cache[T]) clearEpoch(fence uint64, fenced bool) {
	c.mu.Lock()
	c.epoch++
	c.inflight = nil
	c.curSnap = nil
	c.curEntry = nil
	c.curGen = 0
	c.good = cacheEntry[T]{}
	c.goodRoot = nil
	c.goodGen = 0
	if fenced {
		c.fenced = true
		c.fencedGen = fence
	} else {
		c.memoFloor = c.epoch
	}
	c.mu.Unlock()
}

// Load returns a last-good value on a failed edit of the same source root.
// report receives the build error even when fallback makes Load successful.
// Different revisions can compile concurrently: an obsolete build never stalls
// requests for the new mount or overwrites its last-good output.
//
// While snap's mount is held (guard.go) Load never builds: it joins an
// existing entry, else returns the same-root last-good value or a
// *HoldError. A build that starts while the watcher has unevaluated changes,
// or overlaps a new change, is returned to its callers but neither memoized
// nor promoted to last-good, so dirty disk content is never retained.
func (c *Cache[T]) Load(snap *Snapshot, build func() (T, error), report func(error)) (T, error) {
	live := snap.live
	c.mu.Lock()
	var e *cacheEntry[T]
	if c.registered {
		snap.memoMu.Lock()
		// Entries predating a direct Clear are dropped; revert fences do
		// not advance memoFloor, so caller-held snapshots keep their build.
		if raw, ok := snap.memo[c]; ok && raw.(*cacheEntry[T]).epoch >= c.memoFloor {
			e = raw.(*cacheEntry[T])
		}
		snap.memoMu.Unlock()
	} else if c.curSnap == snap && c.curEntry != nil {
		e = c.curEntry
	} else if existing, ok := c.inflight[snap]; ok {
		e = existing
	}
	if e != nil {
		c.mu.Unlock()
		<-e.done
		return e.value, e.err
	}
	if reason, held := live.holdReason(); held && snap.Root != nil {
		value, err := c.heldLocked(snap, reason)
		c.mu.Unlock()
		return value, err
	}
	e = &cacheEntry[T]{done: make(chan struct{}), epoch: c.epoch}
	if c.registered {
		snap.memoMu.Lock()
		if snap.memo == nil {
			snap.memo = make(map[any]any)
		}
		snap.memo[c] = e
		snap.memoMu.Unlock()
	} else {
		if c.inflight == nil {
			c.inflight = make(map[*Snapshot]*cacheEntry[T])
		}
		c.inflight[snap] = e
	}
	c.mu.Unlock()
	var seq0, settled0 uint64
	if live != nil {
		seq0, settled0 = live.seq.Load(), live.settled.Load()
	}
	value, err := build()
	if report != nil {
		report(err)
	}
	// stable: the watcher had evaluated every change before the build
	// started, none arrived during it, and the mount is not held.
	stable := true
	if live != nil {
		_, held := live.holdReason()
		stable = seq0 == settled0 && live.seq.Load() == seq0 && !held
	}
	c.mu.Lock()
	// A builder fenced by Clear (or, for a registered cache, by a revert
	// at or after this snapshot's generation) resolves its waiters with
	// its own result but resurrects nothing and takes no fallback.
	fenced := e.epoch != c.epoch ||
		(c.registered && c.fenced && snap.Gen <= c.fencedGen)
	switch {
	case !stable:
		// Unsettled build: forget the entry so later loads rebuild, and
		// never let it become last-good. A hold that arrived meanwhile
		// replaces the result with last-good or the hold error.
		if c.registered {
			snap.memoMu.Lock()
			if snap.memo[c] == e {
				delete(snap.memo, c)
			}
			snap.memoMu.Unlock()
		}
		if reason, held := live.holdReason(); held {
			value, err = c.heldLocked(snap, reason)
		} else if err != nil && !fenced && c.good.valid && c.goodRoot == snap.Root {
			value, err = c.good.value, nil
		}
	case !fenced:
		// Stale successes never overwrite a newer good (the Gen guard
		// below); failures fall back to same-root good even when a newer
		// good finished first, as before the epoch work.
		if err == nil {
			if snap.Gen >= c.goodGen {
				c.goodGen = snap.Gen
				c.good = cacheEntry[T]{value: value, valid: true}
				c.goodRoot = snap.Root
			}
		} else if c.good.valid && c.goodRoot == snap.Root {
			value, err = c.good.value, nil
		}
		// Cap global retention at one completed build: only a strictly
		// newer generation replaces the retained entry, so a late older
		// completion cannot evict a newer successful or failed entry.
		if !c.registered && (c.curEntry == nil || snap.Gen > c.curGen) {
			c.curSnap, c.curEntry, c.curGen = snap, e, snap.Gen
		}
	}
	e.value, e.err = value, err
	if !c.registered && c.inflight[snap] == e {
		delete(c.inflight, snap)
	}
	close(e.done)
	c.mu.Unlock()
	return value, err
}

// heldLocked answers a load of a held mount without building: the same-root
// last-good value, else a *HoldError. c.mu is held.
func (c *Cache[T]) heldLocked(snap *Snapshot, reason string) (T, error) {
	if c.good.valid && c.goodRoot == snap.Root {
		return c.good.value, nil
	}
	var zero T
	return zero, &HoldError{Reason: reason}
}
