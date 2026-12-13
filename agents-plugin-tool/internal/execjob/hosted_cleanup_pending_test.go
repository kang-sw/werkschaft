package execjob

import (
	"errors"
	"testing"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedCleanupPendingExit(t *testing.T) {
	for _, pending := range []bool{true, false} {
		name := "refused"
		if pending {
			name = "cleanup_pending"
		}
		t.Run(name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := fx.asyncJob(HostedLaunch{})
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			j.row.LockDomain, j.row.LockLane = "domain", "build"
			fx.h.hudTouchLocked(j)
			fx.h.hudProofChangedLocked(j)
			fx.h.mu.Unlock()
			fx.h.opts.Locks = &stopFenceProjection{survivorProjection: survivorProjection{empty: true}}
			failure := errors.New("termination refused")
			if pending {
				failure = &core.Error{Code: "cleanup_pending", Message: "owned child has not completed cleanup"}
			}
			fx.holders.mu.Lock()
			fx.holders.stopErr = failure
			fx.holders.mu.Unlock()
			if _, err := fx.h.StopByUser("lead", v.ID); err == nil {
				t.Fatal("expected stop error")
			}
			fx.h.mu.Lock()
			stopping, intent := j.stopping, j.stopIntent
			fx.h.mu.Unlock()
			if stopping != pending || intent != pending {
				t.Fatalf("stopping=%v intent=%v", stopping, intent)
			}
			done := make(chan struct{})
			go func() { defer close(done); fx.holders.exit(v.HolderID, 1) }()
			wstestutil.WaitSignal(t, "exit event delivered", done)
			got, err := fx.h.Get("lead", v.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantState, wantOutcome := HostedExited, wslock.OutcomeFail
			if pending {
				wantState, wantOutcome = HostedStopped, wslock.OutcomeCancelled
			}
			if got.State != wantState || got.LockOutcome != wantOutcome {
				t.Fatalf("view=%+v want %s/%s", got, wantState, wantOutcome)
			}
		})
	}
}

func TestHostedCleanupPendingFenceRetry(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := fx.asyncJob(HostedLaunch{})
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane = "domain", "build"
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()
	p := &stopFenceProjection{}
	fx.h.opts.Locks = p
	fx.holders.mu.Lock()
	fx.holders.stopErr = &core.Error{Code: "cleanup_pending", Message: "cleanup in flight"}
	fx.holders.mu.Unlock()
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := fx.h.Stop("lead", v.ID); err == nil {
			t.Fatal("pending stop succeeded")
		}
		if p.calls != attempt {
			t.Fatalf("fence calls=%d", p.calls)
		}
	}
	fx.holders.exit(v.HolderID, 1)
	got, _ := fx.h.Get("lead", v.ID)
	if got.State != HostedStopped || got.Error == "" {
		t.Fatalf("fence failure lost: %+v", got)
	}
	p.empty = true
	if _, err := fx.h.Stop("lead", v.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = fx.h.Get("lead", v.ID)
	if p.calls != 3 || got.Error != "" {
		t.Fatalf("retry: calls=%d view=%+v", p.calls, got)
	}
}

// The projection reports an acquired lane so settlement must retain stopped,
// rather than the queued attempt's cancelled outcome.
type runningPendingFence struct{ blockingStopFenceProjection }

func (*runningPendingFence) Status(string, string) (string, int) { return "running", 0 }

func TestHostedCleanupPendingExitDuringFence(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := fx.asyncJob(HostedLaunch{})
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane = "domain", "build"
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()
	p := &runningPendingFence{blockingStopFenceProjection: blockingStopFenceProjection{entered: make(chan struct{}), release: make(chan struct{})}}
	fx.h.opts.Locks = p
	fx.holders.mu.Lock()
	fx.holders.stopErr = &core.Error{Code: "cleanup_pending", Message: "cleanup in flight"}
	fx.holders.mu.Unlock()
	done := make(chan struct{})
	var stopErr error
	defer func() {
		select {
		case <-p.release:
		default:
			close(p.release)
		}
		wstestutil.WaitSignal(t, "stop joined", done)
	}()
	go func() { defer close(done); _, stopErr = fx.h.Stop("lead", v.ID) }()
	wstestutil.WaitSignal(t, "fence entered", p.entered)
	fx.holders.exit(v.HolderID, 1)
	got, _ := fx.h.Get("lead", v.ID)
	if got.State != HostedStopped || got.LockOutcome != wslock.OutcomeStopped {
		t.Fatalf("exit during fence: %+v", got)
	}
	close(p.release)
	wstestutil.WaitSignal(t, "fence failure returned", done)
	if stopErr == nil {
		t.Fatal("fence failure hidden")
	}
	got, _ = fx.h.Get("lead", v.ID)
	if got.Error == "" {
		t.Fatal("late fence failure missing")
	}
	p.empty.Store(true)
	if _, err := fx.h.Stop("lead", v.ID); err != nil {
		t.Fatal(err)
	}
}
