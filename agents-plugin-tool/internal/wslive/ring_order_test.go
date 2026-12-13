package wslive

import (
	"path/filepath"
	"testing"
)

func TestRingOrderReferences(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	a, releaseA := RetainRingOrder(dir)
	b, releaseB := RetainRingOrder(filepath.Join(dir, "."))
	if a != b {
		t.Fatal("same ring directory received different fences")
	}
	a.Lock()
	if b.TryLock() {
		b.Unlock()
		t.Fatal("shared fence did not exclude a second writer")
	}
	other, releaseOther := RetainRingOrder(filepath.Join(t.TempDir(), "ring"))
	if !other.TryLock() {
		t.Fatal("different session blocked by held fence")
	}
	other.Unlock()
	releaseOther()
	a.Unlock()
	releaseA()
	// Releasing one reference must not retire a fence with another waiter.
	c, releaseC := RetainRingOrder(dir)
	if c != b {
		t.Fatal("active fence was retired")
	}
	releaseB()
	releaseC()
	ringOrders.Lock()
	_, retained := ringOrders.active[dir]
	ringOrders.Unlock()
	if retained {
		t.Fatal("idle ring ordering reference leaked")
	}
}
