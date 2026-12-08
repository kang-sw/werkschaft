package execjob

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsholder"
	"strings"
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
