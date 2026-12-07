package execjob

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsholder"
	"strings"
	"testing"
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
