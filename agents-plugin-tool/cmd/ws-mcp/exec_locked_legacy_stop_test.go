//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Lost protocol access must not bypass TERM and orphan the Setsid supervisor.
func TestHostedLockedDetachedLegacyHolderStop(t *testing.T) {
	f := newExecLockedFixture(t, buildDashboardTestBin(t, ""))
	job := f.launch(t, f.request("tree", ""))
	f.output(t, job.ID, "PIDS ")
	f.wait(t, job.ID, "running")
	observer := lockObserver(t, filepath.Join(f.root, "locks"), "build")
	identity := waitLockAttempt(t, observer, job.LockDomain, "held", 0)
	domain, err := wslock.OpenDomain(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer domain.Close()
	f.holders.Close()
	dir := filepath.Join(f.root, wsholder.DirName, job.HolderID)
	desc, err := wsholder.ReadDescriptor(dir)
	if err != nil {
		t.Fatal(err)
	}
	desc.Token = "unavailable-attach-token"
	raw, err := json.Marshal(desc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "descriptor.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	manager := wsholder.New(wsholder.Options{Dir: filepath.Join(f.root, wsholder.DirName), Sink: f.h})
	defer manager.Close()
	manager.Scan()
	listing := manager.List()
	if len(listing.Holders) != 1 || listing.Holders[0].Attached {
		t.Fatalf("expected detached holder: %+v", listing)
	}
	if err = manager.Stop(job.HolderID); err != nil {
		t.Fatal(err)
	}
	// Refresh/Untrack only reaps an OS-proven-dead supervisor. This is also a
	// regression assertion: the old immediate SIGKILL left this supervisor Alive.
	f.projection.Untrack(job.LockDomain)
	wstestutil.Wait(t, "detached legacy stop emptied domain", func() (bool, string) {
		empty, err := domain.Empty()
		return empty && err == nil, fmt.Sprintf("empty=%t err=%v liveness=%v", empty, err, domain.Probe())
	})
	if domain.Probe() != wslock.Dead {
		t.Fatal("live supervisor survived holder stop")
	}
	snapshot, err := observer.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range snapshot.Attempts {
		if attempt.ID == job.LockDomain {
			t.Fatalf("lane not released: %+v", attempt)
		}
	}
}
