package wsconfig

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRAMSnapshotAliasStalledProbe(t *testing.T) {
	for _, operation := range []string{"capture", "publish", "invalidate"} {
		t.Run(operation, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			reader := filepath.Join(dir, "config.json")
			other := filepath.Join(wstestutil.CanonicalTempDir(t), "config.json")
			events := quietSnapshotWatches(t)
			writeSnapshotFixture(t, reader, "old")
			writeSnapshotFixture(t, other, "other")
			old := checkSnapshotValue(t, reader, "old")
			warm := checkSnapshotValue(t, other, "other")
			pinSnapshotLeases(t, dir, filepath.Dir(other))

			// A distinct hint keeps the stalled reader stat in the candidate loop.
			writerDir := filepath.Join(dir, "alternate")
			writer := filepath.Join(writerDir, "config.json")
			p := aliasWriterProbe(writerDir, dir)
			var publication configPublication
			var raw []byte
			if operation == "publish" {
				publication = p.capture(writer)
				if m := publication[reader]; m.snapshot != old || m.uncertain || m.target == (wsstate.FileID{}) {
					t.Fatalf("expected a verified alias before publication: %+v", m)
				}
				raw = writeSnapshotFixture(t, reader, "writer")
			}

			entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			stall := sync.OnceFunc(func() {
				close(entered)
				<-resume
			})
			stat := p.statPath
			p.statPath = func(path string) (wsstate.FileStamp, error) {
				if path == dir {
					stall()
				}
				return stat(path)
			}
			var readDone chan struct{}
			finish := sync.OnceFunc(func() {
				close(resume)
				wstestutil.WaitSignal(t, "alias operation returned", done)
				if readDone != nil {
					wstestutil.WaitSignal(t, "warm reader returned", readDone)
				}
			})
			defer finish()
			go func() {
				defer close(done)
				if operation == "capture" {
					publication = p.capture(writer)
				} else {
					p.publish(writer, raw, publication)
				}
			}()
			wstestutil.WaitSignalOr(t, "alias directory stat entered", entered, done)

			// Bound this read independently so even a lock regression can
			// release the stalled probe and join both goroutines on failure.
			var got *fileSnapshot
			var err error
			readDone = make(chan struct{})
			go func() {
				defer close(readDone)
				got, err = configSnapshot(other)
			}()
			wstestutil.WaitSignal(t, "unrelated warm read during alias stat", readDone)
			if err != nil || got != warm {
				t.Fatalf("warm read = %p, %v, want unchanged %p", got, err, warm)
			}

			if operation == "publish" {
				// Replace the file pointer without advancing the watch revision.
				// A second edit distinguishes an own-path reload from a no-op.
				writeSnapshotFixture(t, reader, "intermediate")
				InvalidatePath(reader)
				replacement := cachedSnapshotCandidate(t, reader)
				if replacement.snapshot == old || replacement.snapshot.cfg.Overrides["x"] != "intermediate" {
					t.Fatal("intervening invalidation did not replace the original snapshot")
				}
			}
			writeSnapshotFixture(t, reader, "external")
			if operation != "publish" {
				events[dir]("config.json")
			}
			finish()

			if operation == "capture" {
				m := publication[reader]
				if m.snapshot != old || !m.uncertain || m.revision == cachedSnapshotCandidate(t, reader).revision {
					t.Fatalf("capture failed to flag an intervening event: %+v", m)
				}
				return
			}
			// Check before a read can repair a missed invalidation on revision drift.
			if got := cachedSnapshotCandidate(t, reader).snapshot.cfg.Overrides["x"]; got != "external" {
				t.Fatalf("cached value after %s = %q, want external", operation, got)
			}
		})
	}
}
