package wsagent

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// countSnapshotWrites counts atomic snapshot writes of the writer.
func countSnapshotWrites(w *liveWriter) *int {
	n := 0
	inner := w.writeSnapshotFile
	w.writeSnapshotFile = func(path string, data []byte, mode os.FileMode) error {
		n++
		return inner(path, data, mode)
	}
	return &n
}

// A hosted session's idle heartbeats are RAM-only: ten minutes of 30s beats
// with an unchanged projection write the snapshot once (write + rename), and
// a material change is written at the next beat past the interval.
func TestHostedIdleHeartbeatsWriteSnapshotOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1000, 0)
	w := newLiveWriter(dir, "idle", "pi", func() time.Time { return now }, io.Discard)
	slot := &idleSnapshotSlot{}
	w.slot = slot
	writes := countSnapshotWrites(w)
	w.writeSnapshot()
	for range 20 {
		now = now.Add(wslive.HeartbeatInterval)
		w.heartbeatSnapshot()
		if slot.snapshot.UpdatedAt != now.UnixMilli() || slot.snapshot.Stale(now) {
			t.Fatalf("RAM liveness lapsed: %+v", slot.snapshot)
		}
	}
	if *writes != 1 {
		t.Fatalf("idle hosted heartbeats wrote %d snapshots, want 1", *writes)
	}
	w.setAdapter("claude")
	now = now.Add(wslive.HeartbeatInterval)
	w.heartbeatSnapshot()
	if *writes != 2 {
		t.Fatalf("material change wrote %d snapshots total, want 2", *writes)
	}
}

// A file-only writer has no RAM channel: readers (SnapshotCache, pageview)
// derive staleness from the file's UpdatedAt, so each beat must still write.
func TestFileOnlyHeartbeatKeepsStaleClockOnDisk(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Unix(1000, 0)
	w := newLiveWriter(dir, "idle", "pi", func() time.Time { return now }, io.Discard)
	writes := countSnapshotWrites(w)
	w.writeSnapshot()
	for i := range wslive.StaleAfterBeats + 2 {
		now = now.Add(wslive.HeartbeatInterval)
		w.heartbeatSnapshot()
		got, err := wslive.ReadSnapshot(wslive.SnapshotPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		if got.UpdatedAt != now.UnixMilli() || got.Stale(now) {
			t.Fatalf("beat %d: file-only snapshot went stale: %+v", i, got)
		}
	}
	if want := wslive.StaleAfterBeats + 3; *writes != want {
		t.Fatalf("file-only writes=%d, want %d", *writes, want)
	}
}
