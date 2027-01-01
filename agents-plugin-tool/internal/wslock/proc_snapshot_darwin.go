//go:build darwin

package wslock

import (
	"errors"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// darwinProcIndex is one immutable kern.proc.all capture shared by every
// darwinDomain descendant watcher. It is never mutated after publication, so
// concurrent watchers read it without locks; each watcher walks only its own
// supervisor subtree.
type darwinProcIndex struct {
	// began is the cache clock reading taken before the sysctl call. A
	// domain created at or before began is guaranteed to be visible in it.
	began time.Time
	// live maps every non-zombie pid to its raw P_starttime.
	live map[int]uint64
	// zombies maps zombie pids to their raw P_starttime so a watcher can
	// distinguish an exited-but-unreaped supervisor from an absent one.
	zombies map[int]uint64
	// children maps a ppid to its live (non-zombie) child pids.
	children map[int][]int
}

func buildDarwinProcIndex(began time.Time, procs []unix.KinfoProc) *darwinProcIndex {
	idx := &darwinProcIndex{
		began:    began,
		live:     make(map[int]uint64, len(procs)),
		zombies:  make(map[int]uint64),
		children: make(map[int][]int, len(procs)/2+1),
	}
	for i := range procs {
		kp := &procs[i]
		pid := int(kp.Proc.P_pid)
		if pid <= 0 {
			continue
		}
		start := darwinStartTime(kp.Proc.P_starttime)
		if kp.Proc.P_stat == darwinSZOMB {
			idx.zombies[pid] = start
			continue
		}
		idx.live[pid] = start
		ppid := int(kp.Eproc.Ppid)
		idx.children[ppid] = append(idx.children[ppid], pid)
	}
	return idx
}

// lookup reports pid's raw start time and whether it is a zombie.
func (x *darwinProcIndex) lookup(pid int) (start uint64, zombie, ok bool) {
	if start, ok := x.live[pid]; ok {
		return start, false, true
	}
	if start, ok := x.zombies[pid]; ok {
		return start, true, true
	}
	return 0, false, false
}

var errDarwinSnapshotAborted = errors.New("wslock: kern.proc.all snapshot aborted")

// darwinSnapshotCall is one in-flight refresh shared by every caller that
// misses while it runs.
type darwinSnapshotCall struct {
	began time.Time
	done  chan struct{}
	idx   *darwinProcIndex
	err   error
}

// darwinSnapshotCache coalesces descendant-watcher kern.proc.all reads into
// at most one sysctl and one full-table index build per TTL window
// process-wide (plus refreshes forced by newly created domains, see get). It
// runs no goroutines: refreshes happen on demand in the caller, so an idle
// process with no live domains performs zero polling. Errors are never
// cached. Fence/Empty proof scans (scanWindow) never use this cache because
// they require fresh process-table visibility.
type darwinSnapshotCache struct {
	snapshot func() ([]unix.KinfoProc, error)
	pool     *darwinProcPool
	now      func() time.Time
	ttl      time.Duration

	mu       sync.Mutex
	current  *darwinProcIndex
	inflight *darwinSnapshotCall
	waiting  int // callers blocked on inflight; test observability only
}

func newDarwinSnapshotCache(snapshot func() ([]unix.KinfoProc, error), now func() time.Time, ttl time.Duration) *darwinSnapshotCache {
	return &darwinSnapshotCache{snapshot: snapshot, now: now, ttl: ttl}
}

// darwinWatchSnapshots is the production process-wide watcher cache.
var darwinWatchSnapshots = &darwinSnapshotCache{
	pool: darwinProcBuffers,
	now:  time.Now,
	ttl:  darwinSnapshotTTL,
}

// get returns a snapshot whose capture began at or after notBefore and at
// most one TTL ago. A cached or in-flight snapshot that began before
// notBefore (the caller domain's creation time) is never returned: the
// caller waits for any in-flight refresh to settle and then starts (or
// joins) a newer coalesced refresh, so a just-created supervisor is never
// judged absent from a capture that predates it.
func (c *darwinSnapshotCache) get(notBefore time.Time) (*darwinProcIndex, error) {
	c.mu.Lock()
	for {
		if cur := c.current; cur != nil && !cur.began.Before(notBefore) && c.now().Sub(cur.began) < c.ttl {
			c.mu.Unlock()
			return cur, nil
		}
		if call := c.inflight; call != nil {
			c.waiting++
			c.mu.Unlock()
			<-call.done
			c.mu.Lock()
			c.waiting--
			if !call.began.Before(notBefore) {
				c.mu.Unlock()
				return call.idx, call.err
			}
			continue
		}
		call := &darwinSnapshotCall{began: c.now(), done: make(chan struct{})}
		c.inflight = call
		c.mu.Unlock()
		c.refresh(call)
		return call.idx, call.err
	}
}

func (c *darwinSnapshotCache) refresh(call *darwinSnapshotCall) {
	defer func() {
		if call.idx == nil && call.err == nil {
			// The provider panicked; never hand waiters a nil snapshot.
			call.err = errDarwinSnapshotAborted
		}
		c.mu.Lock()
		if call.err == nil {
			c.current = call.idx
		}
		if c.inflight == call {
			c.inflight = nil
		}
		c.mu.Unlock()
		close(call.done)
	}()
	snapshot := c.snapshot
	if snapshot == nil {
		lease := c.pool.acquire()
		defer lease.release()
		// Keep scratch exclusive through index derivation, before publication.
		snapshot = lease.snapshot
	}
	procs, err := snapshot()
	if err != nil {
		call.err = err
		return
	}
	call.idx = buildDarwinProcIndex(call.began, procs)
}
