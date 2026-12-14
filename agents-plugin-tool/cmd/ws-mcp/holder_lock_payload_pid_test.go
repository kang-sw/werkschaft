package main

import (
	"fmt"
	"testing"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func waitHolderPayloadPID(t *testing.T, f *inProcessHolderFixture, id string) int {
	t.Helper()
	f.waitText(t, id, "READY")
	var actual int
	wstestutil.Wait(t, "payload READY PID", func() (bool, string) {
		text := f.events.text(id, "stdout")
		n, _ := fmt.Sscanf(text, "READY %d\n", &actual)
		return n == 1 && actual > 0, text
	})
	wstestutil.Wait(t, "holder publishes admitted payload PID", func() (bool, string) {
		st := f.status(t, id)
		if st.PID != f.record.PID {
			t.Fatalf("holder identity changed: %+v", st)
		}
		return st.PayloadPID == actual, fmt.Sprint(st)
	})
	if actual == f.record.PID {
		t.Fatal("payload used holder PID")
	}
	return actual
}

func TestHolderLockPayloadPIDAdmissionQueueAndExit(t *testing.T) {
	f := newInProcessHolderFixture(t)
	first, _, _ := f.spawn(t, "pid", "--exclusive")
	firstPID := waitHolderPayloadPID(t, f, first)
	second, _, domain := f.spawn(t, "queued")
	f.waitQueued(t, second, domain)
	if st := f.status(t, second); st.PayloadPID != 0 || st.PID != f.record.PID {
		t.Fatalf("queued status=%+v", st)
	}
	f.signal(t, second, "KILL")
	if st := f.waitState(t, second, "exited"); st.PayloadPID != 0 {
		t.Fatalf("cancelled queued status=%+v", st)
	}
	f.input(t, first, "release\n", true)
	if st := f.waitState(t, first, "exited"); st.PayloadPID != firstPID || st.PID != f.record.PID {
		t.Fatalf("exited status lost identity: %+v", st)
	}
	// An unacknowledged exited child retains the admitted PID in inventory too.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	inv, err := f.client.List(ctx, core.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]core.Status{}
	for _, st := range inv.Children {
		seen[st.ChildID] = st
	}
	if seen[first].PayloadPID != firstPID || seen[second].PayloadPID != 0 || seen[second].ChildID != second {
		t.Fatalf("exited inventory lost payload PIDs: %+v", inv)
	}
}
