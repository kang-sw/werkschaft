package wsrationale

import (
	"context"
	"errors"
	"fmt"
)

// errBuildSlotDeadline reports a deadline that ended a wait for the build slot.
// classifyScanError needs to tell it from other deadlines, because a narrower
// query would wait for the same slot.
var errBuildSlotDeadline = fmt.Errorf("waited for other history indexes: %w", context.DeadlineExceeded)

// corpusInputs is what one caller acquired for itself. A shared or retained
// corpus is used only if its digests match these inputs exactly.
type corpusInputs struct {
	key          corpusCacheKey
	commits      []rawCommit
	truncatedAt  int
	commitDigest corpusDigest // digestCommits over commits and truncatedAt

	// ticketRoot is the repository whose live ticket files ticketDigest covers.
	// Fixtures without a repository leave it empty and set tickets instead.
	ticketRoot   string
	tickets      []liveTicketFile
	ticketDigest corpusDigest

	// pathspecPrefixes are the literal prefixes behind key.pathspecs. Tickets
	// that match none of them get no records, since no query with this key can
	// select them.
	pathspecPrefixes []string
}

// corpusBuildFunc builds the calling query's corpus. With retain set the entry
// must carry its key, digests and size, since the cache may keep it and share
// it, unless it is unstoreable. Otherwise only records and stats are used. The
// records never alias the caller's inputs.
type corpusBuildFunc func(ctx context.Context, retain bool) (*corpusCacheEntry, error)

// corpusFlight is one build that concurrent misses on key wait for. The
// caller that registered it builds synchronously on its own context, so no
// work outlives its caller.
type corpusFlight struct {
	key  corpusCacheKey
	done chan struct{} // closed when the flight ends

	ended bool // guarded by CorpusCache.mu

	// entry and retry are written before done closes and read only after.
	// With neither set, waiters build for themselves.
	entry *corpusCacheEntry // the corpus the cache admitted
	retry bool              // the leader's context ended; start over
}

// acquire returns a corpus matching in, for a caller whose lookup did not
// yield one. stale is the entry that caller already found not to match, or
// nil. The caller reuses an entry stored since its lookup, waits for a build
// in flight, or leads a new one. A waiter returns its own ctx.Err when its
// context ends. It starts over if the leader's context ended, and calls build
// itself, retaining nothing, if the flight gave no corpus matching in.
func (c *CorpusCache) acquire(ctx context.Context, in corpusInputs, stale *corpusCacheEntry, build corpusBuildFunc) (*corpusCacheEntry, error) {
	missed := false
	for {
		found, flight, leader := c.joinFlight(in.key, stale, missed)
		if found != nil {
			if validateCorpus(ctx, found, in.commitDigest, in.ticketDigest) {
				if !missed {
					c.recordHit()
				}
				return found, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			stale = found
			continue
		}
		missed = true
		if leader {
			return c.leadFlight(ctx, flight, in, build)
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-flight.done:
		}
		if flight.entry != nil && validateCorpus(ctx, flight.entry, in.commitDigest, in.ticketDigest) {
			c.recordShared()
			return flight.entry, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !flight.retry {
			return build(ctx, false)
		}
	}
}

// joinFlight re-checks the entries and joins or registers a flight in one
// critical section, so a build that finished since the caller's lookup is
// never repeated. It returns either an entry other than stale, still to be
// validated, or a flight and whether the caller leads it. Joining or
// registering counts the caller's miss unless missed says it was counted.
func (c *CorpusCache) joinFlight(key corpusCacheKey, stale *corpusCacheEntry, missed bool) (found *corpusCacheEntry, flight *corpusFlight, leader bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	if el, ok := c.entries[key]; ok && el.Value.(*corpusCacheEntry) != stale {
		return c.touchLocked(el), nil, false
	}
	if !missed {
		c.misses++
	}
	if flight, ok := c.inflight[key]; ok {
		return nil, flight, false
	}
	flight = &corpusFlight{key: key, done: make(chan struct{})}
	c.inflight[key] = flight
	return nil, flight, true
}

// leadFlight builds the corpus for the caller that registered flight. The
// flight ends on every exit, including a panic in build, which propagates to
// the leader's caller. If no corpus for the key can be retained, the flight
// ends before the build, since waiters could not reuse it. They then build for
// themselves, as they do after an unstoreable corpus.
func (c *CorpusCache) leadFlight(ctx context.Context, flight *corpusFlight, in corpusInputs, build corpusBuildFunc) (entry *corpusCacheEntry, err error) {
	var built *corpusCacheEntry
	defer func() { c.endFlight(flight, built, isContextError(err)) }()

	admit, err := c.preflight(ctx, in.key)
	if err != nil {
		return nil, err
	}
	if !admit {
		c.recordBypass()
		c.endFlight(flight, nil, false)
		return build(ctx, false)
	}
	entry, err = build(ctx, true)
	if err != nil {
		return nil, err
	}
	if !entry.unstoreable {
		built = entry
	}
	return entry, nil
}

// endFlight stores entry, if any, removes the flight and wakes its waiters.
// Only the first call has an effect. A flight that Clear detached stores and
// shares nothing and leaves any replacement flight alone.
func (c *CorpusCache) endFlight(flight *corpusFlight, entry *corpusCacheEntry, retry bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if flight.ended {
		return
	}
	flight.ended = true
	defer close(flight.done)
	if c.inflight[flight.key] != flight {
		// Clear detached this build. Its waiters must also finish uncached
		// even if the leader was canceled during shutdown.
		return
	}
	flight.retry = retry
	delete(c.inflight, flight.key)
	if entry != nil && c.putLocked(entry) {
		flight.entry = entry
	}
}

// withBuildSlot runs build while holding the cache's only build slot, so cold
// corpora are built one at a time across all keys. It waits for the slot on
// ctx, without holding mu, and returns ctx.Err without calling build if ctx
// has ended by the time the slot is granted. If the slot was taken and the
// deadline ended the wait, the error is errBuildSlotDeadline instead. The slot
// is released on every exit, including a panic in build, which propagates.
// build runs on the caller's goroutine and must not take the slot again or
// wait for a flight. It must not do disk I/O either, since slow storage would
// then hold up the builds of every other key.
func (c *CorpusCache) withBuildSlot(ctx context.Context, build func() (*corpusCacheEntry, error)) (*corpusCacheEntry, error) {
	c.mu.Lock()
	c.ensureInitLocked()
	slot := c.buildSlot
	c.mu.Unlock()

	queued := false
	select {
	case slot <- struct{}{}:
	default:
		queued = true
		c.recordBuildWait()
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			return nil, slotWaitError(ctx.Err())
		}
	}
	defer func() { <-slot }()
	// The grant may have raced the end of ctx.
	if err := ctx.Err(); err != nil {
		if queued {
			err = slotWaitError(err)
		}
		return nil, err
	}
	return build()
}

// slotWaitError maps the context error that ended a wait for the build slot.
func slotWaitError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errBuildSlotDeadline
	}
	return err
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
