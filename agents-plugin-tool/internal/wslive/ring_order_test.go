package wslive

import (
	"errors"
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

func TestRingRetryReferencesAndReplacement(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	release := LockRingOrder(dir)
	failure := errors.New("retry refused")
	old := RegisterRingRetry(dir, func() error { return failure })
	if !HasRingRetry(dir) || !errors.Is(FlushRingRetry(dir), failure) {
		t.Fatal("failed retry disappeared")
	}
	release()
	// A pending retry must pin the exact fence after the failed intake leaves.
	release = LockRingOrder(dir)
	calls := 0
	var cancel func()
	cancel = RegisterRingRetry(dir, func() error { calls++; cancel(); return nil })
	old() // A stale owner's cancellation must not clear a replacement.
	if !HasRingRetry(dir) || FlushRingRetry(dir) != nil || HasRingRetry(dir) || calls != 1 {
		t.Fatal("replacement retry was lost or not retired")
	}
	cancel() // Idempotent teardown after the external writer drained it.
	release()
	ringOrders.Lock()
	_, retained := ringOrders.active[dir]
	ringOrders.Unlock()
	if retained {
		t.Fatal("drained retry retained its ordering reference")
	}
}
