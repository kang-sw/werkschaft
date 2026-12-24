package wsdevassets

import "testing"

func TestStatusSwapWithStatusCoherentAcrossPublications(t *testing.T) {
	replaceWatcher(t, func(*Root, func()) (watcherStop, error) { return closedStop(), nil })
	// Earlier tests may still be draining async watcher cleanup.
	drainRetirements(t)

	root := openTree(t)
	before := CurrentStatus()
	first := SwapWithStatus(root)
	if first.Snapshot == nil || first.Snapshot.Root != root || first.Snapshot != Current() {
		t.Fatalf("SwapWithStatus(root) snapshot = %+v, Current %+v", first.Snapshot, Current())
	}
	if first.Epoch != before.Epoch+1 {
		t.Fatalf("epoch = %d, want before+1 = %d", first.Epoch, before.Epoch+1)
	}
	if first.Retiring != 0 {
		t.Fatalf("retiring = %d after mount from inactive, want 0", first.Retiring)
	}

	// A same-root refresh keeps the watcher, so the epoch is unchanged while
	// the generation advances; the earlier capture still describes its own
	// instant.
	second := SwapWithStatus(root)
	if second.Epoch != first.Epoch || second.Snapshot.Gen != first.Snapshot.Gen+1 || second.Snapshot != Current() {
		t.Fatalf("same-root status = %+v (gen %d), want epoch %d gen %d", second, second.Snapshot.Gen, first.Epoch, first.Snapshot.Gen+1)
	}
	if first.Snapshot.Root != root || first.Snapshot.Gen != second.Snapshot.Gen-1 {
		t.Fatalf("earlier capture mutated: %+v", first.Snapshot)
	}

	other := openTree(t)
	third := SwapWithStatus(other)
	if third.Epoch != second.Epoch+1 || third.Snapshot.Root != other || third.Snapshot.Gen != second.Snapshot.Gen+1 {
		t.Fatalf("remount status = %+v (gen %d), want epoch %d", third, third.Snapshot.Gen, second.Epoch+1)
	}
	drainRetirements(t)
	if got := CurrentStatus(); got.Snapshot != third.Snapshot || got.Epoch != third.Epoch || got.Retiring != 0 {
		t.Fatalf("CurrentStatus after drain = %+v, want snapshot/epoch of %+v with retiring 0", got, third)
	}

	reverted := SwapWithStatus(nil)
	if reverted.Snapshot.Root != nil || reverted.Snapshot.Gen != third.Snapshot.Gen+1 || reverted.Epoch != third.Epoch+1 {
		t.Fatalf("revert status = %+v (gen %d), want epoch %d", reverted, reverted.Snapshot.Gen, third.Epoch+1)
	}
	// A no-op revert publishes nothing, so its snapshot and epoch repeat the
	// capture (retiring may have drained in between).
	if again := SwapWithStatus(nil); again.Snapshot != reverted.Snapshot || again.Epoch != reverted.Epoch {
		t.Fatalf("inactive revert status = %+v, want %+v", again, reverted)
	}
}
