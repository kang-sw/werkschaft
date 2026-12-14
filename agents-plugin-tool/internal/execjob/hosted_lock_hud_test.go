package execjob

import (
	"errors"
	"os"
	"path/filepath"

	"testing"
	"time"

	"github.com/google/uuid"
)

type cachedHUDProjector struct {
	testLockProjector
	h        *Hosted
	state    string
	position int
	calls    int
}

func (p *cachedHUDProjector) Status(string, string) (string, int) { panic("HUD must never refresh") }
func (p *cachedHUDProjector) CachedStatus(string, string) (string, int) {
	if !p.h.mu.TryLock() {
		panic("projector called while hosted mutex held")
	}
	p.h.mu.Unlock()
	p.calls++
	return p.state, p.position
}
func (*cachedHUDProjector) Notice(string) string { return "worker notice" }
func (p *cachedHUDProjector) CachedEnqueuedAt(domain string) int64 {
	if !p.h.mu.TryLock() {
		panic("projector called while hosted mutex held")
	}
	p.h.mu.Unlock()
	if domain != "domain" {
		return 0
	}
	return 1234
}

func TestHostedSummaryLockFieldsUseCachedStatus(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := fx.asyncJob(HostedLaunch{})
	p := &cachedHUDProjector{h: fx.h, state: "queued", position: 2}
	fx.h.opts.Locks = p
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane, j.row.LockProfile = "domain", "heavy", "build"
	j.row.LockETA, j.row.LockNotice = "15m", "stored"
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()
	for _, state := range []string{"queued", "syncing", "running", "fetching", "absent"} {
		p.state = state
		sum := fx.h.Jobs("lead")[0]
		want := state
		if state == "absent" {
			want = "queued"
		}
		if sum.LockState != want || sum.LockLane != "heavy" || sum.LockProfile != "build" || sum.LockETA != "15m" || sum.LockNotice != "stored; worker notice" {
			t.Fatal(sum)
		}
		if sum.LockEnqueuedAt != 1234 {
			t.Fatal("cached enqueued clock", sum)
		}
		if state != "absent" && sum.QueuePosition != 2 {
			t.Fatal(sum)
		}
		out, err := fx.h.ReadOutput("lead", v.ID, 0, 100)
		if err != nil || out.Job.LockState != want {
			t.Fatal(out, err)
		}
		sums := fx.h.JobsForOwners(map[string]bool{"lead": true}, OriginAgent)
		if len(sums) != 1 || sums[0].LockState != want {
			t.Fatal(sums)
		}
	}
	calls := p.calls
	fx.holders.exit(v.HolderID, 0)
	sum := fx.h.Jobs("lead")[0]
	if sum.LockState != "done" || sum.QueuePosition != 0 || sum.LockEnqueuedAt != 0 || sum.LockNotice != "stored; worker notice" || p.calls != calls {
		t.Fatal(sum, p.calls)
	}

	// A plain row remains free of lock metadata.
	plain := fx.asyncJob(HostedLaunch{})
	for _, s := range fx.h.Jobs("lead") {
		if s.ID == plain.ID && (s.LockState != "" || s.QueuePosition != 0 || s.LockLane != "" || s.LockProfile != "" || s.LockETA != "" || s.LockNotice != "" || s.LockEnqueuedAt != 0) {
			t.Fatal(s)
		}
	}
}

func TestCancelLockUsesUserStopAndNotifiesOwner(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := fx.asyncJob(HostedLaunch{})
	domain := uuid.NewString()
	root := t.TempDir()
	fx.h.opts.LockRoot = root
	// This fixture publishes only a queue token; its fake holder has no OS domain.
	fx.h.opts.Locks = &testLockProjector{}
	queue := filepath.Join(root, "heavy", ".tmp")
	if err := os.MkdirAll(queue, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(queue, domain+".queue-ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	fx.h.jobs[v.ID].row.LockDomain = domain
	fx.h.jobs[v.ID].row.LockLane = "heavy"
	fx.h.hudTouchLocked(fx.h.jobs[v.ID])
	fx.h.hudProofChangedLocked(fx.h.jobs[v.ID])
	fx.h.mu.Unlock()
	if err := fx.h.CancelLock("missing"); !errors.Is(err, ErrExecNotFound) {
		t.Fatal(err)
	}
	stopFailure := errors.New("fixture holder stop failed")
	fx.holders.mu.Lock()
	fx.holders.stopErr = stopFailure
	fx.holders.mu.Unlock()
	if err := fx.h.CancelQueuedLock(domain); !errors.Is(err, stopFailure) {
		t.Fatal(err)
	}
	if fx.h.Jobs("lead")[0].Terminal() || len(stopNotices(fx)) != 0 {
		t.Fatal("failed stop claimed a terminal cancellation")
	}
	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	if err := fx.h.CancelQueuedLock(domain); err != nil {
		t.Fatal("retry of consumed cancellation token", err)
	}
	sum := fx.h.Jobs("lead")[0]
	if !sum.StoppedByUser || sum.State != HostedStopped || sum.LockState != "stopped" || sum.StopNotice != StopNoticeSent {
		t.Fatal(sum)
	}
	if notes := stopNotices(fx); len(notes) != 1 || notes[0].event != "exec:"+v.ID+":stopped-by-user" {
		t.Fatal(notes)
	}
	if err := fx.h.CancelQueuedLock(domain); !errors.Is(err, ErrExecNotFound) {
		t.Fatal(err)
	}
}

// A projector implementing only the original interface cannot force a HUD read
// onto disk; it gets the safe queued default instead.
func TestHostedSummaryLegacyProjectorDefaultsQueued(t *testing.T) {
	h := &Hosted{}
	h.opts.Locks = &testLockProjector{}
	s := h.summaryLockView(HostedSummary{lockDomain: "domain", State: HostedRunning})
	if s.LockState != "queued" || s.QueuePosition != 0 || s.LockEnqueuedAt != 0 {
		t.Fatal(s)
	}
}
