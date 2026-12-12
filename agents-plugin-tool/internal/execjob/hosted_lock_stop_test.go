package execjob

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type survivorProjection struct {
	testLockProjector
	empty bool
	err   error
}

func (p *survivorProjection) DomainEmpty(string, string) (bool, error) { return p.empty, p.err }

type survivorHolders struct {
	*fakeExecHolders
	probe func() []wsholder.StopFailure
}

func (h *survivorHolders) SetDomainSurvivors(probe func() []wsholder.StopFailure) { h.probe = probe }

func TestHostedLockSurvivorProbeIncludesTerminalRows(t *testing.T) {
	for _, test := range []struct {
		name  string
		empty bool
		err   error
		want  int
	}{
		{"absent-or-empty", true, nil, 0}, {"non-empty", false, nil, 1}, {"unknown", false, errors.New("access denied"), 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newMemHostedStore()
			store.rows["exec_domain"] = HostedJobRow{ID: "exec_domain", HolderID: "ended-holder", State: HostedExited, LockDomain: "domain", LockLane: "build"}
			holders := &survivorHolders{fakeExecHolders: newFakeExecHolders()}
			p := &survivorProjection{empty: test.empty, err: test.err}
			h, err := NewHosted(HostedOptions{Holders: holders, Store: store, Sessions: newFakeExecSessions(), ExitDir: t.TempDir(), Locks: p})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			if holders.probe == nil {
				t.Fatal("full-stop hook was not installed")
			}
			got := holders.probe()
			if len(got) != test.want {
				t.Fatalf("survivors=%+v", got)
			}
			if test.want != 0 && (got[0].ID != "ended-holder" || got[0].LockDomain != "domain" || !strings.Contains(got[0].Error, "not proven empty")) {
				t.Fatalf("survivor=%+v", got)
			}
		})
	}
}
func TestHostedUnownedLockRetainedUntilEmpty(t *testing.T) {
	fx := newHostedFixture(t, 0)
	defer fx.h.Close()
	p := &survivorProjection{}
	fx.h.opts.Locks = p
	fx.h.rememberOrphanLock(wsholder.Info{ID: "orphan", Session: []byte(`{"kind":"exec","exec_id":"gone-job","lock_domain":"domain","lock_lane":"build"}`)})
	if err := fx.h.reapHolderLocks("orphan"); err == nil {
		t.Fatal("non-empty orphan counted as stopped")
	}
	if len(fx.h.LockSurvivors()) != 1 {
		t.Fatal("orphan domain was forgotten")
	}
	p.empty = true
	if err := fx.h.reapHolderLocks("orphan"); err != nil {
		t.Fatal(err)
	}
	if len(fx.h.lockOrphans) != 0 || len(fx.h.LockSurvivors()) != 0 {
		t.Fatal("empty orphan retained")
	}
}

type stopFenceProjection struct {
	survivorProjection
	calls int
}

func (p *stopFenceProjection) FenceDomain(context.Context, string, string) (bool, error) {
	p.calls++
	return p.empty, p.err
}
func TestHostedLockedExplicitStopFencesDomain(t *testing.T) {
	for _, empty := range []bool{true, false} {
		t.Run(fmt.Sprint(empty), func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := fx.asyncJob(HostedLaunch{})
			p := &stopFenceProjection{survivorProjection: survivorProjection{empty: empty}}
			fx.h.opts.Locks = p
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			j.row.LockDomain, j.row.LockLane = "domain", "build"
			j.row.LockJobBreakaway = true
			j.row.Error = "prior process diagnostic"
			fx.h.hudTouchLocked(j)
			fx.h.hudProofChangedLocked(j)
			fx.h.mu.Unlock()
			var got HostedView
			var err error
			if empty {
				got, err = fx.h.Stop("lead", v.ID)
			} else {
				_, err = fx.h.StopByUser("lead", v.ID)
				got, _ = fx.h.Get("lead", v.ID)
			}
			if p.calls != 1 || (err == nil) != empty {
				t.Fatalf("calls=%d view=%+v err=%v", p.calls, got, err)
			}
			if !strings.Contains(got.LockNotice, "outside JobObject accounting") {
				t.Fatal(got)
			}
			if !empty && (!strings.Contains(got.Error, "prior process diagnostic") || !strings.Contains(got.Error, "not proven empty") || !strings.Contains(fx.h.Jobs("lead")[0].LockNotice, "not proven empty")) {
				t.Fatal(got)
			}
		})
	}
}

type blockingStopFenceProjection struct {
	testLockProjector
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	empty   atomic.Bool
	calls   atomic.Int32
}

func (p *blockingStopFenceProjection) FenceDomain(ctx context.Context, _, _ string) (bool, error) {
	p.calls.Add(1)
	p.once.Do(func() { close(p.entered) })
	select {
	case <-p.release:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if p.empty.Load() {
		return true, nil
	}
	return false, errors.New("fixture domain survivors")
}

func TestHostedLockedConcurrentStopsReportFenceFailure(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := fx.asyncJob(HostedLaunch{})
	p := &blockingStopFenceProjection{entered: make(chan struct{}), release: make(chan struct{})}
	fx.h.opts.Locks = p
	fx.h.mu.Lock()
	fx.h.jobs[v.ID].row.LockDomain, fx.h.jobs[v.ID].row.LockLane = "domain", "build"
	fx.h.hudTouchLocked(fx.h.jobs[v.ID])
	fx.h.hudProofChangedLocked(fx.h.jobs[v.ID])
	fx.h.mu.Unlock()
	var release sync.Once
	defer release.Do(func() { close(p.release) })
	firstDone := make(chan struct{})
	var firstErr error
	go func() { defer close(firstDone); _, firstErr = fx.h.Stop("lead", v.ID) }()
	wstestutil.WaitSignal(t, "first stop enters domain fence", p.entered)
	got, err := fx.h.Get("lead", v.ID)
	if err != nil || !got.Terminal() {
		t.Fatalf("holder not terminal during fence: %+v %v", got, err)
	}

	// The holder is already terminal while the first stop owns an unfinished
	// fence. Concurrent callers must see its failure (or a subsequent retry's
	// failure if scheduling places them after completion), never a nil shortcut.
	secondDone := make(chan struct{})
	var secondErr error
	go func() { defer close(secondDone); _, secondErr = fx.h.StopByUser("lead", v.ID) }()
	release.Do(func() { close(p.release) })
	wstestutil.WaitSignal(t, "first stop returns domain proof", firstDone)
	wstestutil.WaitSignal(t, "concurrent HUD stop returns domain proof", secondDone)
	for _, err := range []error{firstErr, secondErr} {
		if err == nil || !strings.Contains(err.Error(), "fixture domain survivors") {
			t.Fatalf("stop hid fence failure: %v", err)
		}
	}
}

func TestHostedLockedFailedFenceRetriesTerminalJob(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	v := fx.asyncJob(HostedLaunch{})
	p := &stopFenceProjection{}
	fx.h.opts.Locks = p
	fx.h.mu.Lock()
	fx.h.jobs[v.ID].row.LockDomain, fx.h.jobs[v.ID].row.LockLane = "domain", "build"
	fx.h.hudTouchLocked(fx.h.jobs[v.ID])
	fx.h.hudProofChangedLocked(fx.h.jobs[v.ID])
	fx.h.mu.Unlock()
	for attempt := 1; attempt <= 2; attempt++ {
		got, err := fx.h.Stop("lead", v.ID)
		if err == nil || !got.Terminal() || p.calls != attempt {
			t.Fatalf("attempt=%d calls=%d job=%+v err=%v", attempt, p.calls, got, err)
		}
		if attempt == 1 {
			// Stop 1's holder exit event triggers Hosted.event's asynchronous
			// stopHolder(id); wait for it to settle before counting terminal retries.
			wstestutil.Wait(t, "exit-triggered holder stop settles", func() (bool, string) {
				fx.holders.mu.Lock()
				calls := fx.holders.stopCalls
				fx.holders.mu.Unlock()
				return calls == 2, fmt.Sprintf("stopCalls=%d", calls)
			})
		}
	}
	p.empty = true
	if _, err := fx.h.StopByUser("lead", v.ID); err != nil || p.calls != 3 {
		t.Fatalf("clean retry calls=%d err=%v", p.calls, err)
	}
	fx.holders.mu.Lock()
	calls := fx.holders.stopCalls
	fx.holders.mu.Unlock()
	if calls != 2 {
		t.Fatalf("terminal fence retried holder termination: got %d total holder stops, want 2 (initial stop + exit-triggered stopHolder)", calls)
	}
}

func TestHostedLockedStopRetryClearsStaleFenceErrorAndBreakawayCaveat(t *testing.T) {
	const caveat = "job_breakaway enabled: broken-away helpers are outside JobObject accounting"
	for _, tc := range []struct {
		name      string
		priorErr  string
		breakaway bool
	}{
		{name: "plain", priorErr: "prior process diagnostic", breakaway: false},
		{name: "breakaway", priorErr: "", breakaway: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := fx.asyncJob(HostedLaunch{})
			p := &stopFenceProjection{survivorProjection: survivorProjection{empty: false, err: errors.New("survivor pid 42")}}
			fx.h.opts.Locks = p
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			j.row.LockDomain, j.row.LockLane = "domain", "build"
			j.row.LockJobBreakaway = tc.breakaway
			j.row.Error = tc.priorErr
			fx.h.hudTouchLocked(j)
			fx.h.hudProofChangedLocked(j)
			fx.h.mu.Unlock()

			// Two failed domain proofs must not duplicate the fence segment or caveat.
			for attempt := 1; attempt <= 2; attempt++ {
				got, err := fx.h.Stop("lead", v.ID)
				if err == nil || p.calls != attempt {
					t.Fatalf("attempt %d: calls=%d err=%v", attempt, p.calls, err)
				}
				if strings.Count(got.Error, "not proven empty") != 1 {
					t.Fatalf("attempt %d: duplicated or missing fence error: %q", attempt, got.Error)
				}
				if tc.priorErr != "" && !strings.Contains(got.Error, tc.priorErr) {
					t.Fatalf("attempt %d: lost prior process diagnostic: %q", attempt, got.Error)
				}
				if !strings.Contains(got.LockNotice, "not proven empty") {
					t.Fatalf("attempt %d: missing fence LockNotice: %q", attempt, got.LockNotice)
				}
				if tc.breakaway && strings.Count(got.LockNotice, caveat) != 1 {
					t.Fatalf("attempt %d: breakaway caveat count != 1: %q", attempt, got.LockNotice)
				}
			}

			// A succeeding retry clears the stale failure across Stop, Get, and Jobs.
			p.empty, p.err = true, nil
			got, err := fx.h.StopByUser("lead", v.ID)
			if err != nil || p.calls != 3 {
				t.Fatalf("clean retry: calls=%d err=%v view=%+v", p.calls, err, got)
			}
			fetched, err := fx.h.Get("lead", v.ID)
			if err != nil {
				t.Fatal(err)
			}
			jobs := fx.h.Jobs("lead")
			if len(jobs) != 1 {
				t.Fatalf("jobs=%+v", jobs)
			}
			wantNotice := ""
			if tc.breakaway {
				wantNotice = caveat
			}
			for _, check := range []struct {
				source, errText, notice string
			}{
				{"StopByUser", got.Error, got.LockNotice},
				{"Get", fetched.Error, fetched.LockNotice},
				{"Jobs", jobs[0].Error, jobs[0].LockNotice},
			} {
				if check.errText != tc.priorErr {
					t.Fatalf("%s Error = %q, want %q", check.source, check.errText, tc.priorErr)
				}
				if check.notice != wantNotice {
					t.Fatalf("%s LockNotice = %q, want %q", check.source, check.notice, wantNotice)
				}
			}

			// Repeated clean stop preserves the exact state without duplicating caveats.
			again, err := fx.h.Stop("lead", v.ID)
			if err != nil || again.Error != tc.priorErr || again.LockNotice != wantNotice {
				t.Fatalf("idempotent retry: err=%v view=%+v", err, again)
			}
		})
	}
}
