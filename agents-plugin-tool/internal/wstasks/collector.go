package wstasks

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

const (
	reuseWindow = time.Second
	idleRelease = 30 * time.Second
)

// ErrClosed is returned by Snapshot after Close.
var ErrClosed = errors.New("task collector is closed")

// Collector samples the local host while someone is viewing it. The zero value
// is ready and holds nothing. The first request opens a view, and 30 seconds
// without a request release it. Methods may be used concurrently.
type Collector struct {
	mu     sync.Mutex // never held during a source or attribution call
	closed bool
	view   *view // nil while idle

	// Tests replace these. Nil selects the real one.
	clock func() time.Time
	after func(time.Duration, func()) idleTimer
	open  func() source
}

type idleTimer interface {
	Reset(time.Duration) bool
	Stop() bool
}

// view is everything that one viewing interval owns. Requests keep the view
// they entered. Once the collector has dropped it, the last of them closes the
// source, so a late result can only reach a view that nobody will read again.
type view struct {
	// Guarded by Collector.mu.
	idle  idleTimer
	used  time.Time // last request
	users int

	// gate serializes collection. Its holder owns these fields.
	gate   sync.Mutex
	source source
	rates  hostRates
	prior  processStateCache

	// Written with both locks held, so either one is enough to read. The times
	// are those of completion, and zero means never.
	host               Host
	tree               *Tree
	hostDone, treeDone time.Time
	live               liveRing
}

// Snapshot returns the current host sample, with the process tree and the last
// minute of history on request. Samples up to one second old are shared, and
// requests that arrive during a collection wait for its result. A failed
// measurement is reported in the statuses and not as an error.
//
// ring is only read for history and may be nil. attribution is called once for
// each new process pass. Without it the attribution is reported as degraded.
// Callers must not modify the answer, because it shares samples with others.
func (c *Collector) Snapshot(processes, history bool, ring *wsostelemetry.Ring, attribution func() Attribution) (Snapshot, error) {
	v, asked, ready := c.enter(processes)
	if v == nil {
		return Snapshot{}, ErrClosed
	}
	defer c.leave(v)
	if !ready {
		c.collect(v, asked, processes, attribution)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Snapshot{}, ErrClosed
	}
	out := Snapshot{Capabilities: capabilities(runtime.GOOS), Host: v.host}
	if processes {
		out.Tree = v.tree
	}
	if history {
		now := c.now()
		out.History = &History{Live: v.live.window(now)}
		out.History.Aggregate, out.History.StepMS = aggregateWindow(ring, now)
	}
	return out, nil
}

// Close ends the collector and releases its view. It does not wait for a
// collection in progress. That one closes the source when it is done, and its
// request returns ErrClosed.
func (c *Collector) Close() {
	c.mu.Lock()
	c.closed = true
	c.retire()
}

// enter joins the current view, or opens one. ready reports that the samples
// are recent enough to answer without collecting. The view is nil after Close.
func (c *Collector) enter(processes bool) (v *view, asked time.Time, ready bool) {
	var stale *view
	defer func() { stale.close() }() // runs after the unlock
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, time.Time{}, false
	}
	// Sampled before the timer is armed, so that the timer can never fire less
	// than idleRelease after the recorded request.
	asked = c.now()
	// The callback of an idle view may be late. Do not revive that view.
	if c.view != nil && asked.Sub(c.view.used) >= idleRelease {
		stale = c.detach()
	}
	if c.view == nil {
		v := &view{used: asked}
		expire := func() { c.expire(v) }
		if c.after != nil {
			v.idle = c.after(idleRelease, expire)
		} else {
			v.idle = time.AfterFunc(idleRelease, expire)
		}
		c.view = v
	} else {
		c.view.used = asked
		c.view.idle.Reset(idleRelease)
	}
	v = c.view
	v.users++
	return v, asked, recent(v.hostDone, asked) && (!processes || recent(v.treeDone, asked))
}

func (c *Collector) leave(v *view) {
	c.mu.Lock()
	v.users--
	last := v.users == 0 && c.view != v
	c.mu.Unlock()
	if last {
		v.close()
	}
}

func (c *Collector) expire(v *view) {
	c.mu.Lock()
	// A request may have renewed the view after the timer fired.
	if c.view != v || c.now().Sub(v.used) < idleRelease {
		c.mu.Unlock()
		return
	}
	c.retire()
}

// retire drops the view and unlocks c.mu, which the caller holds. With requests
// still in the view, the last one to leave closes it.
func (c *Collector) retire() {
	unused := c.detach()
	c.mu.Unlock()
	unused.close()
}

// detach drops the view. The caller holds c.mu. It returns the view if no
// request is in it, for the caller to close after unlocking.
func (c *Collector) detach() *view {
	v := c.view
	if v == nil {
		return nil
	}
	c.view = nil
	v.idle.Stop()
	if v.users > 0 {
		return nil
	}
	return v
}

// close runs once, when no request can reach the view any more. A nil view has
// nothing to close.
func (v *view) close() {
	if v != nil && v.source != nil {
		_ = v.source.Close()
	}
}

// collect refreshes the samples that are too old for a request made at asked.
func (c *Collector) collect(v *view, asked time.Time, processes bool, attribution func() Attribution) {
	v.gate.Lock()
	defer v.gate.Unlock()
	if c.isClosed() {
		return
	}
	if v.source == nil {
		if c.open != nil {
			v.source = c.open()
		} else {
			v.source = newSource()
		}
	}
	if !recent(v.hostDone, asked) {
		now := c.now()
		host := v.rates.build(now, runtime.GOOS, v.source.host(now))
		c.mu.Lock()
		v.host, v.hostDone = host, c.now()
		v.live.add(host.LivePoint)
		c.mu.Unlock()
	}
	if !processes || recent(v.treeDone, asked) || c.isClosed() {
		return
	}
	now := c.now()
	rows, err := v.source.processes()
	if c.isClosed() {
		return
	}
	var tree *Tree
	if err != nil {
		// An empty tree, so that the previous one never passes as current.
		tree = &Tree{Processes: []Process{}, Attribution: "degraded", Status: failed, TS: now.UnixMilli()}
		if errors.Is(err, errors.ErrUnsupported) {
			tree.Status = unsupported
		}
	} else {
		tags := Attribution{Degraded: true}
		if attribution != nil {
			tags = attribution()
		}
		tree = v.prior.build(now, v.host.CoreCount, os.Getpid(), rows, tags)
	}
	c.mu.Lock()
	v.tree, v.treeDone = tree, c.now()
	c.mu.Unlock()
}

// recent reports whether a sample completed at done can answer a request made
// at asked. That includes every request made before the sample completed.
func recent(done, asked time.Time) bool {
	return !done.IsZero() && asked.Sub(done) <= reuseWindow
}

func (c *Collector) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Collector) now() time.Time {
	if c.clock != nil {
		return c.clock()
	}
	return time.Now()
}
