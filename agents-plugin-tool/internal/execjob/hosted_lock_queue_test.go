package execjob

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Status sees a queued job. The subsequent cache observation may already
// have a newer position or even a different phase.
type launchQueueProjector struct {
	testLockProjector
	observation LockQueueObservation
	reads       [][3]string
}

func (p *launchQueueProjector) CachedLockQueue(profile, lane, domain string) LockQueueObservation {
	p.reads = append(p.reads, [3]string{profile, lane, domain})
	return p.observation
}

func TestExclusiveWaitLaunchObservation(t *testing.T) {
	row := HostedJobRow{State: HostedRunning, LockDomain: "job", LockLane: "requested", LockProfile: "target", LockExclusive: true}
	active, queued := 0, 4
	counts := LockQueueCounts{NonExclusiveActive: &active, NonExclusiveQueued: &queued}
	for _, outcome := range []HostedOutcome{OutcomeAsync, OutcomeConverted} {
		p := &launchQueueProjector{observation: LockQueueObservation{State: "queued", Position: 5, Counts: counts}}
		h := &Hosted{opts: HostedOptions{Locks: p}}
		launch := HostedView{HostedJobRow: row, Outcome: outcome}
		got := h.lockView(launch)
		if !got.QueuedNormalExclusive() || got.QueuePosition != 5 || !reflect.DeepEqual(got.LockQueue, counts) {
			t.Fatalf("outcome %v, early launch = %+v", outcome, got)
		}
		if len(p.reads) != 1 || p.reads[0] != [3]string{"target", "requested", "job"} {
			t.Fatalf("queue lookups = %v", p.reads)
		}
		got.LockHosts = []LockHost{{Profile: "local", Fresh: true}, {Profile: "target"}}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		got.LockQueue = LockQueueCounts{}
		got.LockHosts = nil
		withoutCounts, err := json.Marshal(got)
		if err != nil || !bytes.Equal(encoded, withoutCounts) {
			t.Fatalf("in-memory counts changed view JSON: %s vs %s, err=%v", encoded, withoutCounts, err)
		}
		p.observation = LockQueueObservation{State: "running"}
		got = h.lockView(launch)
		if got.QueuedNormalExclusive() || got.LockState != "running" || got.QueuePosition != 0 {
			t.Fatalf("admission after Status = %+v", got)
		}
	}
	// A plain read of the same queued job must not scan the queue for counts.
	p := &launchQueueProjector{}
	h := &Hosted{opts: HostedOptions{Locks: p}}
	if got := h.lockView(HostedView{HostedJobRow: row}); got.LockState != "queued" || len(p.reads) != 0 {
		t.Fatalf("nonlaunch view=%+v reads=%v", got, p.reads)
	}
}

func TestExclusiveWaitRestoredPayloadBeforeReplay(t *testing.T) {
	for _, profile := range []string{"", "target"} {
		name := "local"
		if profile != "" {
			name = "remote hold"
		}
		t.Run(name, func(t *testing.T) {
			f := newPayloadPIDFixture(t, 4321, false)
			f.row.LockExclusive, f.row.LockProfile, f.row.LockLane = true, profile, "build"
			if profile != "" {
				f.row.LockMode = wslockremote.ModeHold
			}
			store := hostedStoreTestOpen(t, f.path)
			if err := store.Put(f.row); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			f.open()
			p := &launchQueueProjector{observation: LockQueueObservation{State: "queued", ObservedWaiting: true, Position: 1}}
			f.h.opts.Locks = p
			got, err := f.h.Get("lead", f.row.ID)
			if err != nil || got.LockState != "running" || got.QueuePosition != 0 || got.PayloadPID != 4321 || got.QueuedNormalExclusive() {
				t.Fatalf("restored before replay = %+v, err=%v", got, err)
			}
			if got = f.h.view(f.h.job(f.row.ID), OutcomeAsync); got.LockState != "running" || got.QueuedNormalExclusive() || len(p.reads) != 0 {
				t.Fatalf("restored launch view = %+v, reads=%v", got, p.reads)
			}
		})
	}
}
