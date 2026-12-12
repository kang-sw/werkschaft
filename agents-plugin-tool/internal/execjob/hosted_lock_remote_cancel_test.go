package execjob

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedRemoteLockStopWaitsForFetchCompletion(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	address, token, err := newRemoteCancelEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	cancelled, complete, err := wslockremote.ListenCancel(address, token)
	if err != nil {
		t.Fatal(err)
	}
	defer complete()
	fx.h.mu.Lock()
	j := fx.h.jobs[v.ID]
	j.row.LockDomain, j.row.LockLane, j.row.LockProfile = "domain", "build", "builder"
	j.remoteCancelAddress, j.remoteCancelToken = address, token
	fx.h.hudTouchLocked(j)
	fx.h.hudProofChangedLocked(j)
	fx.h.mu.Unlock()

	// A holder Stop would apply its five-second kill grace immediately.
	// Keep fetch behind an explicit completion event, so only the controller's
	// completion acknowledgment can make that call safe on either OS.
	stopped := make(chan struct{})
	var stopOnce sync.Once
	fx.holders.beforeStop = func(string) { stopOnce.Do(func() { close(stopped) }) }
	result := make(chan error, 1)
	go func() { _, err := fx.h.Stop("lead", v.ID); result <- err }()
	wstestutil.WaitSignal(t, "controller received cancellation", cancelled)
	if got := fx.holders.stops(); len(got) != 0 {
		t.Fatalf("holder killed live fetch: %v", got)
	}
	select {
	case <-stopped:
		t.Fatal("holder escalation began before fetch completion")
	default:
	}
	complete()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, time.Minute)))
	defer timer.Stop()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("stop did not finish after fetch completion")
	}
	wstestutil.WaitSignal(t, "holder retired after completion", stopped)
}

func TestHostedRemoteLockCancellationMetadataSurvivesAttach(t *testing.T) {
	address, token, err := newRemoteCancelEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	session, err := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: "exec_remote", LockDomain: "domain", LockLane: "build", LockProfile: "builder", CancelAddress: address, CancelToken: token})
	if err != nil {
		t.Fatal(err)
	}
	j := &hostedJob{stdinUnknown: true}
	stdinFromHolderLocked(j, wsholder.Info{Session: session})
	if j.remoteCancelAddress != address || j.remoteCancelToken != token {
		t.Fatal("controller cancellation capability lost on attach")
	}
}

func TestStopAllRemoteLockCannotUseLocalAbsence(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.Locks = &survivorProjection{empty: true}
	row := HostedJobRow{ID: "exec_remote", HolderID: "holder", State: HostedExited, LockDomain: "remote-domain", LockLane: "build", LockProfile: "builder"}
	failure := fx.h.lockFailure(row)
	if failure == nil || !strings.Contains(failure.Error, "not been acknowledged") {
		t.Fatalf("remote domain certified empty: %+v", failure)
	}
	var session hostedHolderSession
	if err := json.Unmarshal(failure.Session, &session); err != nil || session.LockProfile != "builder" {
		t.Fatalf("profile missing from failure: %+v %v", session, err)
	}
	fx.h.rememberOrphanLock(wsholder.Info{ID: row.HolderID, Session: failure.Session})
	if got := fx.h.LockSurvivors(); len(got) != 1 {
		t.Fatalf("unacknowledged remote orphan forgotten: %+v", got)
	}
	if err := fx.h.reapHolderLocks(row.HolderID); err == nil {
		t.Fatal("remote orphan reaped using local proof")
	}
}

func TestHostedRemoteLockLateCensusRestoresCancelBeforeReplayAndStop(t *testing.T) {
	for _, reconcile := range []bool{false, true} {
		t.Run(map[bool]string{false: "stop", true: "replay"}[reconcile], func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
			if err != nil {
				t.Fatal(err)
			}
			address, token, err := newRemoteCancelEndpoint()
			if err != nil {
				t.Fatal(err)
			}
			session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: v.ID, LockProfile: "builder", CancelAddress: address, CancelToken: token})
			fx.holders.mu.Lock()
			fx.holders.live[v.HolderID] = session
			fx.holders.mu.Unlock()
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			j.row.LockProfile = "builder"
			fx.h.hudTouchLocked(j)
			fx.h.hudProofChangedLocked(j)
			fx.h.mu.Unlock()
			if reconcile {
				fx.h.reconcileUnlisted([]*hostedJob{j})
			} else {
				fx.h.refreshRemoteCancel(j)
			}
			fx.h.mu.Lock()
			gotAddress, gotToken := j.remoteCancelAddress, j.remoteCancelToken
			fx.h.mu.Unlock()
			if gotAddress != address || gotToken != token {
				t.Fatal("late census lost cancellation endpoint")
			}
			fx.holders.exit(v.HolderID, 0)
		})
	}
}
