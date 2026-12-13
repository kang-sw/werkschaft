package execjob

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestHostedHUDPublicationWithoutProofSink(t *testing.T) {
	for _, nilProjector := range []bool{true, false} {
		t.Run(fmt.Sprintf("nilProjector=%v", nilProjector), func(t *testing.T) {
			var locks LockProjector
			if !nilProjector {
				locks = &testLockProjector{}
			}
			h := hudChangesFixture(t, locks, nil)
			h.opts.MaxResidentBytes = 1
			for i := 0; i < 32; i++ {
				j := hudChangesJob(t, h, "lead", fmt.Sprintf("remote-%d", i), OriginAgent, fmt.Sprintf("domain-%d", i), false)
				h.mu.Lock()
				j.row.LockProfile = "ssh"
				h.hudTouchLocked(j)
				h.hudProofChangedLocked(j)
				dirtyOnAdmission := len(h.hud.proofDirty)
				j.row.State = HostedExited
				h.endLocked(j)
				j.endStored = true
				h.mu.Unlock()
				h.pruneBeforeAdmit()
				h.mu.Lock()
				dirty, remote := len(h.hud.proofDirty), len(h.hud.remote)
				h.mu.Unlock()
				if dirtyOnAdmission != 0 || dirty != 0 || remote != 0 {
					t.Fatalf("iteration %d: dirty on admission=%d after eviction=%d retained remote=%d", i, dirtyOnAdmission, dirty, remote)
				}
			}
		})
	}
}

// Insert an active fixture without a lifecycle notification. A terminal-only
// publication must not discover it and call Track as a side effect.
func hudPublicationUntrackedActive(h *Hosted) *hostedJob {
	h.mu.Lock()
	defer h.mu.Unlock()
	j := &hostedJob{row: HostedJobRow{ID: "independent", Owner: "lead", State: HostedRunning, LockDomain: "independent-domain", LockLane: "build"}, out: h.rings.NewJob(""), done: make(chan struct{})}
	h.jobs[j.row.ID] = j
	h.retentionRefreshLocked(j)
	h.hudTouchLocked(j)
	return j
}

func TestHostedHUDPublicationTerminalPruneSkipsLifecycle(t *testing.T) {
	for _, incremental := range []bool{true, false} {
		t.Run(fmt.Sprintf("incremental=%v", incremental), func(t *testing.T) {
			deltaSink := &hudChangesProofSink{}
			legacySink := &cleanupGateProjector{}
			var locks LockProjector = deltaSink
			if !incremental {
				locks = legacySink
			}
			var wakes int
			h := hudChangesFixture(t, locks, func() { wakes++ })
			j := hudChangesJob(t, h, "lead", "terminal", OriginAgent, "remote", true)
			h.mu.Lock()
			j.row.LockProfile = "ssh"
			j.row.RemoteCleanupState = RemoteCleanupAcked
			h.hudTouchLocked(j)
			h.hudProofChangedLocked(j)
			h.mu.Unlock()
			h.runningChanged()
			projector := &deltaSink.testLockProjector
			if !incremental {
				projector = &legacySink.testLockProjector
			}
			projector.mu.Lock()
			beforeUntracked := len(projector.untracked)
			projector.mu.Unlock()
			active := hudPublicationUntrackedActive(h)
			base := hudChangesRead(t, h, HUDScope{Root: "lead"}, "")
			wakes = 0
			// The callback must run after proof removal and outside lockMu.
			h.opts.OnRunning = func() {
				wakes++
				if !h.lockMu.TryLock() {
					t.Error("HUD callback ran under lockMu")
				} else {
					h.lockMu.Unlock()
				}
				if incremental {
					deltaSink.mu.Lock()
					if len(deltaSink.removed) == 0 || !slices.Equal(deltaSink.removed[len(deltaSink.removed)-1], []string{"remote"}) {
						t.Error("wake preceded remote proof removal")
					}
					deltaSink.mu.Unlock()
				} else {
					legacySink.mu.Lock()
					if _, retained := legacySink.byDomain["remote"]; retained {
						t.Error("wake preceded legacy proof removal")
					}
					legacySink.mu.Unlock()
				}
			}
			h.opts.MaxResidentBytes = 1
			h.pruneBeforeAdmit()
			if wakes != 1 {
				t.Fatalf("changed batch wakes=%d, want 1", wakes)
			}
			if _, tracked := h.lockTracked[active.row.LockDomain]; tracked {
				t.Error("terminal-only pruning tracked independently admitted active job")
			}
			projector.mu.Lock()
			tracked, untracked := len(projector.tracked), len(projector.untracked)
			projector.mu.Unlock()
			if tracked != 0 || untracked != beforeUntracked {
				t.Errorf("terminal-only pruning performed lifecycle work: tracked=%d extra untracked=%d", tracked, untracked-beforeUntracked)
			}
			d := hudChangesRead(t, h, HUDScope{Root: "lead"}, base.Cursor)
			if d.Reset || !slices.Equal(d.Removed, []string{"terminal"}) || len(d.Upserts) != 0 {
				t.Fatalf("terminal eviction delta=%+v", d)
			}
			h.pruneBeforeAdmit()
			if wakes != 1 {
				t.Fatalf("no-op prune woke HUD: %d", wakes)
			}
			// A real lifecycle notification must still discover and track it.
			h.opts.OnRunning = nil
			h.runningChanged()
			if _, tracked := h.lockTracked[active.row.LockDomain]; !tracked {
				t.Error("real lifecycle notification failed to track active job")
			}
		})
	}
}

func TestHostedHUDPublicationStopNoticeSkipsLifecycle(t *testing.T) {
	p := &testLockProjector{}
	var wakes int
	h := hudChangesFixture(t, p, func() { wakes++ })
	j := hudChangesJob(t, h, "lead", "stopped", OriginAgent, "", true)
	h.mu.Lock()
	j.row.State = HostedStopped
	j.userStopped, j.stopOwed = true, true
	h.hudTouchLocked(j)
	h.mu.Unlock()
	active := hudPublicationUntrackedActive(h)
	wakes = 0
	h.noticeStopped(j)
	if wakes != 1 || j.stopNotice != StopNoticeSent {
		t.Fatalf("notice outcome=%q wakes=%d", j.stopNotice, wakes)
	}
	if _, tracked := h.lockTracked[active.row.LockDomain]; tracked {
		t.Error("stop-notice-only publication tracked independent active job")
	}
	h.noticeStopped(j)
	if wakes != 1 {
		t.Fatalf("no-op notice woke HUD: %d", wakes)
	}
}

func TestHostedHUDPublicationComparisonAvoidsArgvJoin(t *testing.T) {
	h := hudChangesFixture(t, nil, nil)
	j := hudChangesJob(t, h, "lead", "argv", OriginAgent, "", false)
	h.mu.Lock()
	defer h.mu.Unlock()
	j.row.Command = ""
	j.row.Argv = []string{"build", strings.Repeat("argument", 1024)}
	h.hudTouchLocked(j)
	allocs := testing.AllocsPerRun(100, func() { h.hudTouchLocked(j) })
	t.Logf("no-op HUD touch allocations with argv: %.0f", allocs)
	if allocs > 1 {
		t.Errorf("comparison joined argv: %.0f allocations, want at most summary storage", allocs)
	}
	if got := h.summaryLocked(j).Command; got != strings.Join(j.row.Argv, " ") {
		t.Errorf("wire display command changed: %q", got)
	}
	if j.hudSummary.Command != "" {
		t.Error("comparison retained joined argv")
	}
}
