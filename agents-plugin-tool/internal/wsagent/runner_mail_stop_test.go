package wsagent

import "testing"

// Replacing the mail watcher stops the previous handle exactly once and
// outside c.mu (the previous stop here takes c.mu, so calling it under
// c.mu would deadlock); stopMailWatch then fences late installs.
func TestInstallMailStopReplacesOutsideMuAndFencesLateInstalls(t *testing.T) {
	c := &conv{}
	var aStops, bStops, cStops, dStops int
	stopA := func() { c.mu.Lock(); aStops++; c.mu.Unlock() }
	stopB := func() { bStops++ }
	stopC := func() { cStops++ }
	stopD := func() { dStops++ }

	if !c.installMailStop(stopA) {
		t.Fatal("first install refused")
	}
	if c.installMailStop(nil) {
		t.Fatal("nil stop installed")
	}
	if aStops != 0 {
		t.Fatalf("previous watch stopped by nil install: %d", aStops)
	}

	if !c.installMailStop(stopB) {
		t.Fatal("replacement install refused")
	}
	if aStops != 1 {
		t.Fatalf("replaced watch stops = %d, want 1", aStops)
	}
	if !c.installMailStop(stopC) {
		t.Fatal("second replacement refused")
	}
	if bStops != 1 {
		t.Fatalf("second replaced watch stops = %d, want 1", bStops)
	}

	c.stopMailWatch()
	if cStops != 1 {
		t.Fatalf("installed watch stops on stopMailWatch = %d, want 1", cStops)
	}
	c.mu.Lock()
	installed := c.stopMail
	fenced := c.mailStopped
	c.mu.Unlock()
	if installed != nil || !fenced {
		t.Fatal("stopMailWatch left a watch installed or unfenced")
	}

	if c.installMailStop(stopD) {
		t.Fatal("late install after fencing accepted")
	}
	if dStops != 1 {
		t.Fatalf("late watch stops = %d, want immediate stop", dStops)
	}
	// Fencing is idempotent: no handle is stopped twice.
	c.stopMailWatch()
	if aStops != 1 || bStops != 1 || cStops != 1 || dStops != 1 {
		t.Fatalf("double stop: a=%d b=%d c=%d d=%d", aStops, bStops, cStops, dStops)
	}

	closed := &conv{closed: true}
	lateStops := 0
	if closed.installMailStop(func() { lateStops++ }) {
		t.Fatal("install on closed conv accepted")
	}
	if lateStops != 1 {
		t.Fatalf("closed-conv watch stops = %d, want immediate stop", lateStops)
	}
}
