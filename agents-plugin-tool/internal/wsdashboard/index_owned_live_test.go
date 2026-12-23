package wsdashboard

import (
	"testing"
	"time"
)

// A session the daemon's runner owns is live from memory: its registration
// heartbeat ages past LiveWindow on disk and the index still reports it
// live, and neither the clock tick nor the 5-minute sweep reads it again.
func TestOwnedLiveSessionNeedsNoHeartbeatOrReread(t *testing.T) {
	dir := t.TempDir()
	project := t.TempDir()
	src := newFakeSource()
	now := testNow
	owned := map[string]bool{"ownedchild": true}
	idx := NewIndex(IndexOptions{
		Dir: dir, Source: src, Now: func() time.Time { return now },
		OwnedLive: func(id string) bool { return owned[id] },
	})
	register(t, dir, "ownedchild", project, now)
	register(t, dir, "coldexternal", project, now)
	idx.Refresh()
	reads := src.readCounts()

	// Hours later, no heartbeat was ever rewritten.
	now = now.Add(6 * time.Hour)
	idx.RefreshClock()
	idx.Settle()
	idx.Refresh()
	idx.Settle()
	s, ok := idx.Session("ownedchild")
	if !ok || !s.Live || s.Lifecycle == SessionPendingDeletion {
		t.Fatalf("owned session = %+v, %v, want live from memory", s, ok)
	}
	if got := src.readCounts()["ownedchild"]; got != reads["ownedchild"] {
		t.Fatalf("owned session re-read %d times across clock ticks and a sweep", got-reads["ownedchild"])
	}
	cold, _ := idx.Session("coldexternal")
	if cold.Live {
		t.Fatal("an external session with a stale heartbeat reads live")
	}
	// The stale external one is read once more by the clock (its liveness
	// changed), then the sweep skips it while unchanged.
	after := src.readCounts()["coldexternal"]
	idx.Refresh()
	idx.Settle()
	if got := src.readCounts()["coldexternal"]; got != after {
		t.Fatalf("a cold unchanged session was re-read by the sweep (%d -> %d)", after, got)
	}
	// Once the runner lets go of it, it ages out as any other.
	owned["ownedchild"] = false
	if s, _ := idx.Session("ownedchild"); s.Live {
		t.Fatal("a released session still reads live")
	}
}

// Even when the directory-listing periodic revalidation clock expires across
// hours, an unchanged owned live session must not re-read its stores from disk.
func TestOwnedLiveSessionSkipsListedPeriodicRevalidation(t *testing.T) {
	dir := t.TempDir()
	project := t.TempDir()
	src := newFakeSource()
	clock := testNow
	oldListedNow := registrationListedNow
	registrationListedNow = func() time.Time { return clock }
	t.Cleanup(func() { registrationListedNow = oldListedNow })

	idx := NewIndex(IndexOptions{
		Dir: dir, Source: src, Now: func() time.Time { return clock },
		OwnedLive: func(id string) bool { return id == "ownedreval" },
	})
	register(t, dir, "ownedreval", project, clock)
	ageRegistration(t, dir, "ownedreval")
	idx.Refresh()
	reads := src.readCounts()["ownedreval"]

	clock = clock.Add(6 * time.Hour)
	idx.Refresh()
	idx.Settle()
	if got := src.readCounts()["ownedreval"]; got != reads {
		t.Fatalf("owned session re-read %d times on listed periodic revalidation", got-reads)
	}
}

// readLane checks ownership twice around the raw clone: gate, clone, then
// recheck. A handoff landing while the clone is taken must discard the
// pre-drop snapshot and take the authoritative disk read, never serve the
// stale clone.
func TestOwnedLiveHandoffDuringCloneRechecksDiskRead(t *testing.T) {
	dir := t.TempDir()
	project := t.TempDir()
	reg := register(t, dir, "clonehandoff", project, testNow)
	x := registrationIndex(t, dir)
	owned := true
	x.opts.OwnedLive = func(string) bool { return owned }
	x.Refresh()
	x.Settle()

	// Out-of-band replacement while owned: disk content differs from raw.
	external := reg
	external.HostExitReason = "external-replacement"
	external.HostStopped = true
	writeRegistrationOutOfBand(t, dir, external, time.Now().Add(-2*time.Hour))

	reads := 0
	x.registrationRead = func(dir, id string) (Registration, error) {
		reads++
		return ReadRegistrationFresh(dir, id)
	}
	var returns []bool
	x.opts.OwnedLive = func(string) bool {
		if len(returns) == 0 {
			returns = append(returns, true) // gate check, before the clone
			return true
		}
		owned = false                    // handoff lands while the raw row is cloned
		returns = append(returns, false) // recheck, after the clone
		return false
	}
	x.RefreshSession("clonehandoff")
	if len(returns) < 2 || !returns[0] || returns[1] {
		t.Fatalf("clone-window ownership returns=%v, want recheck [true false ...]", returns)
	}
	if reads != 1 {
		t.Fatalf("disk reads=%d, want 1 authoritative read after recheck discard", reads)
	}
	if raw, ok := x.Registration("clonehandoff"); !ok || raw.HostExitReason != "external-replacement" || !raw.HostStopped {
		t.Fatalf("stale pre-handoff clone served instead of disk row: %+v, %v", raw, ok)
	}
}
