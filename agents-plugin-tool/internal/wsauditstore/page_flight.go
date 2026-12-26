package wsauditstore

import (
	"context"
	"errors"
	"runtime/debug"
	"sync"
)

// errPageScanPanic is a scan that never returned a result.
var errPageScanPanic = errors.New("audit page scan failed unexpectedly")

// pageFlights shares one scan among concurrent readers of the same query under
// the same fence. mu is never held while scanning, flushing or waiting on the
// writer; reads.mu may be taken under it.
type pageFlights struct {
	mu      sync.Mutex
	running map[pageKey]*pageFlight
	base    context.Context // outlives every request; ends with the store
	stop    context.CancelCauseFunc
	wg      sync.WaitGroup
}

type pageFlight struct {
	waiters int // under pageFlights.mu
	cancel  context.CancelCauseFunc
	done    chan struct{}

	// Owned by the scan until done closes, read-only afterwards.
	fence pageFence
	page  EventPage
	err   error
	stats *ReadStats // nil when the starter counts nothing
}

type pageScan func(ctx context.Context, fence *pageFence, stats *ReadStats) (EventPage, error)

func (f *pageFlights) open() {
	f.running = map[pageKey]*pageFlight{}
	f.base, f.stop = context.WithCancelCause(context.Background())
}

// close ends every scan and waits for it.
func (f *pageFlights) close() {
	f.mu.Lock()
	f.stop(ErrClosed)
	f.mu.Unlock()
	f.wg.Wait()
}

// leave gives up one caller's interest. The last one ends the scan and frees
// its key, so that no later caller joins a cancelled scan.
func (f *pageFlights) leave(key pageKey, fl *pageFlight) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl.waiters--
	if fl.waiters == 0 {
		fl.cancel(context.Canceled)
		f.remove(key, fl)
	}
}

func (f *pageFlights) remove(key pageKey, fl *pageFlight) {
	if f.running[key] == fl {
		delete(f.running, key)
	}
}

// scanPage returns the caller's own copy of the page scan yields for key,
// joining a running scan of the same key when shared. stats and fence are the
// caller's: only the caller that started the scan receives the scan's counters
// and any fence it adopted, and only while it still waits. A joiner keeps its
// own fence, so it still rejects a page that changed the history it had read.
func (s *Store) scanPage(ctx context.Context, key pageKey, shared bool, fence *pageFence, stats *ReadStats, scan pageScan) (EventPage, error) {
	f := &s.scans
	f.mu.Lock()
	if f.base.Err() != nil {
		f.mu.Unlock()
		return EventPage{}, ErrClosed
	}
	var fl *pageFlight
	if shared {
		fl = f.running[key]
	}
	starter := fl == nil
	if starter {
		if shared {
			// A scan may have finished since the caller's own lookup.
			if page, ok := s.cachedPage(key); ok {
				f.mu.Unlock()
				return page, nil
			}
		}
		// Not derived from ctx: the scan may outlive the request that started
		// it, and must not reach that request's values.
		scanCtx, cancel := context.WithCancelCause(f.base)
		fl = &pageFlight{cancel: cancel, done: make(chan struct{}), fence: key.pageFence}
		if stats != nil {
			fl.stats = new(ReadStats)
		}
		if shared {
			f.running[key] = fl
		}
		f.wg.Add(1)
		go s.runPageFlight(scanCtx, key, shared, fl, scan)
	}
	fl.waiters++
	f.mu.Unlock()

	select {
	case <-fl.done:
	case <-ctx.Done():
		f.leave(key, fl)
		return EventPage{}, ctx.Err()
	}
	if starter {
		*fence = fl.fence
		if stats != nil {
			stats.add(*fl.stats)
		}
	}
	if fl.err != nil {
		return EventPage{}, fl.err
	}
	return clonePage(fl.page), nil
}

func (s *Store) runPageFlight(ctx context.Context, key pageKey, shared bool, fl *pageFlight, scan pageScan) {
	defer s.scans.wg.Done()
	defer func() {
		// Nothing above this goroutine recovers: a panic would end the daemon.
		if r := recover(); r != nil {
			fl.page, fl.err = EventPage{}, errPageScanPanic
			s.logf("page scan panic: %v\n%s", r, debug.Stack())
		}
		s.scans.mu.Lock()
		s.scans.remove(key, fl)
		s.scans.mu.Unlock()
		fl.cancel(nil)
		close(fl.done)
	}()
	fl.err = errPageScanPanic // stands if scan never returns
	page, err := scan(ctx, &fl.fence, fl.stats)
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	// A repeated incomplete read must scan again, further over the metadata
	// this one warmed. Caching precedes removal: a caller finds one or the other.
	if err == nil && shared && !page.Incomplete && s.pageCurrent(fl.fence) {
		s.cachePage(pageKey{pageFence: fl.fence, query: key.query}, page)
	}
	fl.page, fl.err = page, err
}
