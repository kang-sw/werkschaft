package execjob

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
)

type hudChangesSource struct {
	testLockProjector
	mu         sync.Mutex
	revision   uint64
	changed    chan struct{}
	calls      chan struct{}
	domains    []string
	state      string
	position   int
	notice     string
	enqueued   int64
	outcome    string
	overflow   bool
	enrichGate func()
}

func newHUDChangesSource() *hudChangesSource {
	return &hudChangesSource{changed: make(chan struct{}), calls: make(chan struct{}, 128), state: "queued", position: 2}
}
func (p *hudChangesSource) HUDLockChanges(after uint64) (uint64, []string, bool, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case p.calls <- struct{}{}:
	default:
	}
	var domains []string
	if after < p.revision {
		domains = slices.Clone(p.domains)
	}
	return p.revision, domains, p.overflow && after < p.revision, p.changed
}
func (p *hudChangesSource) HUDLockRevision() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision
}
func (p *hudChangesSource) CachedStatus(string, string) (string, int) {
	p.mu.Lock()
	gate := p.enrichGate
	p.enrichGate = nil
	s, pos := p.state, p.position
	p.mu.Unlock()
	if gate != nil {
		gate()
	}
	return s, pos
}
func (p *hudChangesSource) CachedEnqueuedAt(string) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.enqueued
}
func (p *hudChangesSource) Notice(string) string { p.mu.Lock(); defer p.mu.Unlock(); return p.notice }
func (p *hudChangesSource) LockOutcome(string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.outcome
}
func (p *hudChangesSource) change(domains ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.domains = slices.Clone(domains)
	p.revision++
	if p.changed != nil {
		close(p.changed)
		p.changed = make(chan struct{})
	}
}
func (p *hudChangesSource) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.changed != nil {
		close(p.changed)
		p.changed = nil
	}
}

func TestHostedHUDChangesWatcherSynchronousReaderAndClose(t *testing.T) {
	for _, closeSource := range []bool{false, true} {
		t.Run(fmt.Sprintf("sourceClose=%v", closeSource), func(t *testing.T) {
			p := newHUDChangesSource()
			entered, release, woke := make(chan struct{}), make(chan struct{}), make(chan struct{}, 128)
			var arm atomic.Bool
			var once sync.Once
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			h := hudChangesFixture(t, p, func() {
				if arm.Load() {
					once.Do(func() { close(entered); <-release })
				}
				woke <- struct{}{}
			})
			hudChangesWait(t, p.calls, "watcher initial subscription")
			hudChangesJob(t, h, "lead", "locked", OriginAgent, "domain", false)
			scope := HUDScope{Root: "lead"}
			base := hudChangesRead(t, h, scope, "")
			for len(woke) > 0 {
				<-woke
			}
			arm.Store(true)
			p.change("domain")
			hudChangesWait(t, entered, "watcher entered first callback")
			// The watcher is deterministically held in its callback while a synchronous
			// read consumes a second source revision under Hosted.hudLockMu.
			p.mu.Lock()
			p.position = 1
			p.mu.Unlock()
			p.change("domain")
			d := hudChangesRead(t, h, scope, base.Cursor)
			if d.Reset || len(d.Upserts) != 1 || d.Upserts[0].QueuePosition != 1 {
				t.Fatalf("synchronous reconciliation=%+v", d)
			}
			unblock()
			// First callback completion, then the revision already consumed by the
			// synchronous read must still produce the watcher's own callback.
			hudChangesWait(t, woke, "first watcher callback")
			hudChangesWait(t, woke, "watcher callback after synchronous reconciliation")
			if closeSource {
				p.close()
			}
			done := make(chan struct{})
			go func() { _ = h.Close(); close(done) }()
			hudChangesWait(t, done, "watcher exits on source close or Hosted quit")
		})
	}
}

func TestHostedHUDChangesLockDomainsLateFenceOverflowAndCoherence(t *testing.T) {
	p := newHUDChangesSource()
	h := hudChangesFixture(t, p, nil)
	active := hudChangesJob(t, h, "lead", "active", OriginAgent, "domain", false)
	h.mu.Lock()
	active.row.LockProfile = "ssh"
	h.hudTouchLocked(active)
	h.hudProofChangedLocked(active)
	h.mu.Unlock()
	terminal := hudChangesJob(t, h, "lead", "terminal", OriginAgent, "late", true)
	hudChangesJob(t, h, "peer", "unrelated", OriginAgent, "other", true)
	scope := HUDScope{Root: "lead"}
	base := hudChangesRead(t, h, scope, "")
	p.mu.Lock()
	p.position = 1
	p.notice = "remote warning"
	p.enqueued = 123
	p.mu.Unlock()
	p.change("domain")
	d := hudChangesRead(t, h, scope, base.Cursor)
	if d.Reset || len(d.Upserts) != 1 || d.Upserts[0].QueuePosition != 1 || d.Upserts[0].LockNotice != "remote warning" || d.Upserts[0].LockEnqueuedAt != 123 {
		t.Fatalf("lock-only=%+v", d)
	}
	// A projection overtaking enrichment forces a read retry; the returned
	// revision cannot pair with the old queue position.
	p.mu.Lock()
	p.enrichGate = func() { p.mu.Lock(); p.position = 4; p.mu.Unlock(); p.change("domain") }
	p.mu.Unlock()
	p.change("domain")
	coherent := hudChangesRead(t, h, scope, d.Cursor)
	if len(coherent.Upserts) != 1 || coherent.Upserts[0].QueuePosition != 4 {
		t.Fatalf("incoherent projection=%+v", coherent)
	}
	// Retained terminal domains stay indexed for late durable fence attribution.
	if _, err := h.CommitLockFence("late"); err != nil {
		t.Fatal(err)
	}
	late := hudChangesRead(t, h, scope, coherent.Cursor)
	if len(late.Upserts) != 1 || late.Upserts[0].ID != terminal.row.ID || late.Upserts[0].LockOutcome != wslock.OutcomeFenced {
		t.Fatalf("late fence=%+v", late)
	}
	p.mu.Lock()
	p.overflow = true
	p.mu.Unlock()
	p.change("domain")
	overflow := hudChangesRead(t, h, scope, late.Cursor)
	if !overflow.Reset || len(overflow.Upserts) != 2 {
		t.Fatalf("source overflow not reset=%+v", overflow)
	}
	p.close()
}

type hudChangesProofSink struct {
	testLockProjector
	mu      sync.Mutex
	full    int
	batches [][]HostedJobRow
	removed [][]string
}

func (p *hudChangesProofSink) SetRemoteCleanupProofs(rows []HostedJobRow) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.full++
	p.batches = append(p.batches, slices.Clone(rows))
}
func (p *hudChangesProofSink) UpdateRemoteCleanupProofs(rows []HostedJobRow, removed []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.batches = append(p.batches, slices.Clone(rows))
	p.removed = append(p.removed, slices.Clone(removed))
}

func TestHostedHUDChangesIncrementalProofPublicationOrdering(t *testing.T) {
	p := &hudChangesProofSink{}
	h := hudChangesFixture(t, p, nil)
	j := hudChangesJob(t, h, "lead", "proof", OriginAgent, "remote", false)
	h.mu.Lock()
	j.row.LockProfile = "ssh"
	h.hudTouchLocked(j)
	h.hudProofChangedLocked(j)
	h.mu.Unlock()
	h.runningChanged()
	h.mu.Lock()
	j.row.State = HostedExited
	j.remoteCleanupPending = true
	j.row.RemoteCleanupState = RemoteCleanupAcked
	h.endLocked(j)
	h.hudProofChangedLocked(j)
	h.mu.Unlock()
	h.runningChanged()
	p.mu.Lock()
	last := p.batches[len(p.batches)-1]
	full := p.full
	p.mu.Unlock()
	if full != 1 || len(last) != 1 || last[0].RemoteCleanupState != "" {
		t.Fatalf("pending write published proof: full=%d rows=%+v", full, last)
	}
	// Commit eligibility becomes visible only after the terminal Put succeeds.
	h.mu.Lock()
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	if err := h.save(j, row, rev); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	j.remoteCleanupPending = false
	h.hudProofChangedLocked(j)
	h.mu.Unlock()
	h.runningChanged()
	p.mu.Lock()
	last = p.batches[len(p.batches)-1]
	batches := len(p.batches)
	p.mu.Unlock()
	if len(last) != 1 || last[0].RemoteCleanupState != RemoteCleanupAcked {
		t.Fatalf("committed proof missing: %+v", last)
	}
	for i := 0; i < 8; i++ {
		h.runningChanged()
	}
	p.mu.Lock()
	if p.full != 1 || len(p.batches) != batches {
		t.Error("no-op copied remote proofs")
	}
	p.mu.Unlock()
	// Eviction removes exactly this domain from the delta sink.
	h.mu.Lock()
	j.endStored = true
	h.opts.MaxResidentBytes = 1
	h.mu.Unlock()
	h.pruneBeforeAdmit()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.removed) == 0 || !slices.Equal(p.removed[len(p.removed)-1], []string{"remote"}) {
		t.Fatalf("proof deletion missing: %+v", p.removed)
	}
}
