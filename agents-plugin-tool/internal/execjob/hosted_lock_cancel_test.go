package execjob

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

// The HUD may still say queued after the controller has claimed admission.
// Neither a stale projection nor a remote projection authorizes a user stop.
func TestCancelQueuedLockAcquireWinsDoesNotStop(t *testing.T) {
	for _, profile := range []string{"", "remote-build"} {
		t.Run("profile="+profile, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			v := fx.asyncJob(HostedLaunch{})
			domain := uuid.NewString()
			root := t.TempDir()
			fx.h.opts.LockRoot = root
			fx.h.opts.Locks = &testLockProjector{} // Deliberately stale queued status.
			dir := filepath.Join(root, "heavy", ".tmp")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			ready := filepath.Join(dir, domain+".queue-ready")
			if err := os.WriteFile(ready, nil, 0600); err != nil {
				t.Fatal(err)
			}
			// This is the same winning atomic rename used at Acquire's gate.
			if err := os.Rename(ready, filepath.Join(dir, domain+".queue-claimed")); err != nil {
				t.Fatal(err)
			}
			fx.h.mu.Lock()
			j := fx.h.jobs[v.ID]
			j.row.LockDomain, j.row.LockLane, j.row.LockProfile = domain, "heavy", profile
			fx.h.hudTouchLocked(j)
			fx.h.hudProofChangedLocked(j)
			fx.h.mu.Unlock()
			if err := fx.h.CancelQueuedLock(domain); !errors.Is(err, wslock.ErrNotQueued) {
				t.Fatal(err)
			}
			sum := fx.h.Jobs("lead")[0]
			if sum.Terminal() || sum.StoppedByUser || sum.LockState != "queued" || len(stopNotices(fx)) != 0 {
				t.Fatalf("one-click dequeue stopped an admitted job: %+v", sum)
			}
		})
	}
}
