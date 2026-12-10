package wsagent

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Pause A after it installs on the first live conversation, then commit B
// without delivering B's callback. A must skip the remaining conversation, and
// the earlier pending A must be refreshed before any live account boundary.
func TestQueueHarnessAccountSlotMidFanoutLiveBoundary(t *testing.T) {
	t.Parallel()
	for _, boundary := range []string{"clear", "compact", "cold_restart", "retire"} {
		t.Run(boundary, func(t *testing.T) {
			root, home := t.TempDir(), t.TempDir()
			reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(reg.Close)
			dirs := map[string]string{}
			for _, id := range []string{"slot-a", "slot-b"} {
				dirs[id] = t.TempDir()
				writeTestCodexAuth(t, dirs[id], "tok-"+id)
				if _, err := reg.AddSlot(wscred.AccountSlot{ID: id, Harness: BackendCodex, ConfigDir: dirs[id]}); err != nil {
					t.Fatal(err)
				}
			}
			backend := &slotTestBackend{rejectClearCmd: true}
			runner, first := newSlotTestRunner(t, root, wsconfig.CompactionModeNative, reg, home, backend)
			second, err := runner.CreateLead(BackendCodex, root, LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			ids := []string{first, second.ID}
			for i, id := range ids {
				if _, err := runner.Send(id, "warm up"); err != nil {
					t.Fatal(err)
				}
				waitWSCompact(t, "warm process", func() bool {
					starts, _, _ := backend.snapshot()
					if len(starts) != i+1 {
						return false
					}
					sends, _ := backend.latest().sent()
					return len(sends) == 1
				})
				p := backend.latest()
				p.events <- Event{SessionID: "native-" + id}
				p.events <- Event{TurnStart: true}
				p.events <- Event{TurnEnd: true}
				waitWSCompact(t, "idle live conversation", func() bool {
					var ready bool
					c := runner.conv(id)
					c.do(func() { ready = c.proc != nil && !c.turn && c.rec.SessionID == "native-"+id })
					return ready
				})
			}

			entered := make(chan string, 1)
			gate := make(chan struct{})
			var pause, release sync.Once
			unblock := func() { release.Do(func() { close(gate) }) }
			defer unblock()
			for _, id := range ids {
				c := runner.conv(id)
				c.do(func() {
					c.onPersistRecord = func(rec Record) error {
						if rec.PendingAccountSlotID == "slot-a" {
							pause.Do(func() { entered <- rec.ReplyID; <-gate })
						}
						return nil
					}
				})
			}
			revA, _, err := reg.SetActiveWithRevision(BackendCodex, "slot-a")
			if err != nil {
				t.Fatal(err)
			}
			type fanoutResult struct {
				queued, skipped int
				err             error
			}
			finished := make(chan fanoutResult, 1)
			go func() {
				q, s, err := runner.QueueHarnessAccountSlotAt(BackendCodex, "slot-a", revA)
				finished <- fanoutResult{q, s, err}
			}()
			var appliedID string
			select {
			case appliedID = <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("A did not reach the mid-fan-out barrier")
			}
			revB, _, err := reg.SetActiveWithRevision(BackendCodex, "slot-b")
			if err != nil || revB <= revA {
				t.Fatalf("commit B = (%d, %v), A = %d", revB, err, revA)
			}
			unblock()
			select {
			case result := <-finished:
				if result.err != nil || result.queued != 1 || result.skipped != 0 {
					t.Fatalf("A fan-out = %+v, want exactly the pre-B installation", result)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("A fan-out did not finish")
			}
			for _, id := range ids {
				if id != appliedID {
					rec := runner.conv(id).record()
					if rec.PendingAccountSlotID != "" || rec.AccountSlotRev != 0 {
						t.Fatalf("A installed after B committed: %+v", rec)
					}
				}
			}
			c := runner.conv(appliedID)
			if rec := c.record(); rec.PendingAccountSlotID != "slot-a" || rec.AccountSlotRev != revA {
				t.Fatalf("pre-B pending choice = %+v", rec)
			}
			// B's callback is still withheld. Only boundary reconciliation can
			// prevent the already-pending A from being consumed by this holder.
			var boundaryErr error
			if boundary == "clear" || boundary == "compact" {
				if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: boundary}}, time.Now()); err != nil {
					t.Fatal(err)
				}
				c.signalInbox()
			} else {
				c.do(func() {
					if boundary == "retire" {
						boundaryErr = c.retireAndCommitPendingSlot()
					} else {
						boundaryErr = c.coldRestartPendingAccountSlot("test_boundary")
					}
				})
			}
			if boundaryErr != nil {
				t.Fatal(boundaryErr)
			}
			waitSlotRecord(t, runner, appliedID, "slot-b", "live boundary must consume B")
			if got := c.record().AccountSlotRev; got != revB {
				t.Fatalf("boundary revision = %d, want %d", got, revB)
			}
			starts, _, _ := backend.snapshot()
			for _, spec := range starts {
				if spec.AccountConfigDir == dirs["slot-a"] {
					t.Fatal("superseded A was launched")
				}
			}
			if boundary != "retire" && starts[len(starts)-1].AccountConfigDir != dirs["slot-b"] {
				t.Fatalf("boundary launch = %+v, want B", starts[len(starts)-1])
			}
			if _, _, err := runner.QueueHarnessAccountSlotAt(BackendCodex, "slot-b", revB); err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				rec := runner.conv(id).record()
				if rec.AccountSlotID != "slot-b" && rec.PendingAccountSlotID != "slot-b" {
					t.Fatalf("B callback failed to converge %s: %+v", id, rec)
				}
			}
		})
	}
}

// A /clear already consumed for a pending switch still has to clear the native
// session when a newer global choice cancels that switch during persistence.
func TestAccountSlotCancelledSwitchPreservesConsumedBoundary(t *testing.T) {
	t.Parallel()
	for _, boundary := range []string{"clear", "compact", "cold_restart", "retire"} {
		t.Run(boundary, func(t *testing.T) {
			runner, backend, id, _, _ := setupSlotRegressionLead(t)
			writeTestCodexAuth(t, runner.resolveAccountSlotHome(BackendCodex, "slot-b"), "tok-b")
			// Use the implicit default as A, with a real native thread already
			// alive there; B is the isolated slot supplied by the fixture.
			reg := runner.opts.AccountSlots
			if _, _, err := reg.SetActiveWithRevision(BackendCodex, wscred.DefaultAccountSlotID); err != nil {
				t.Fatal(err)
			}
			revB, _, err := reg.SetActiveWithRevision(BackendCodex, "slot-b")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := runner.QueueHarnessAccountSlotAt(BackendCodex, "slot-b", revB); err != nil {
				t.Fatal(err)
			}
			if boundary == "compact" {
				resolver := wsconfig.NewResolver(runner.opts.Config, nil, nil, nil)
				if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendCodex, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				NotifyCompactionConfigChanged()
			}
			oldProc := backend.latest()
			c := runner.conv(id)
			entered, gate := make(chan struct{}), make(chan struct{})
			var pause, release sync.Once
			unblock := func() { release.Do(func() { close(gate) }) }
			defer unblock()
			c.do(func() {
				c.onPersistRecord = func(rec Record) error {
					if rec.PendingAccountSlotID == "slot-b" && len(rec.Queued) == 0 {
						pause.Do(func() { close(entered); <-gate })
					}
					return nil
				}
			})
			completed := make(chan struct{})
			var boundaryErr error
			if boundary == "clear" || boundary == "compact" {
				if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: boundary}}, time.Now()); err != nil {
					t.Fatal(err)
				}
				c.signalInbox()
			} else {
				go func() {
					c.do(func() {
						// Model the caller consuming its admitted boundary before
						// the helper gets the newly authoritative registry state.
						c.update(func(rec *Record) { rec.Queued = nil })
						if boundary == "retire" {
							boundaryErr = c.retireAndCommitPendingSlot()
						} else {
							boundaryErr = c.coldRestartPendingAccountSlot("compact_boundary")
						}
					})
					close(completed)
				}()
			}
			wait(t, "consumed boundary persistence", entered)
			revA, _, err := reg.SetActiveWithRevision(BackendCodex, wscred.DefaultAccountSlotID)
			if err != nil || revA <= revB {
				t.Fatalf("return to A = (%d, %v), B = %d", revA, err, revB)
			}
			unblock()
			if boundary == "cold_restart" || boundary == "retire" {
				wait(t, "boundary completion", completed)
				if boundaryErr != nil {
					t.Fatal(boundaryErr)
				}
			}
			waitWSCompact(t, "cancelled switch settles at A and executes boundary", func() bool {
				rec := c.record()
				if rec.AccountSlotID != "" || rec.PendingAccountSlotID != "" || rec.AccountSlotRev != revA {
					return false
				}
				oldProc.mu.Lock()
				defer oldProc.mu.Unlock()
				if boundary == "compact" {
					return len(oldProc.commands) == 1 && oldProc.commands[0].Name == "compact"
				}
				return oldProc.closed && rec.SessionID == "" && rec.SessionFile == ""
			})
			// Synchronize past the reset/registration work after the record commit.
			c.do(func() {})
			rec := c.record()
			if rec.AccountSlotStamp == nil || rec.AccountSlotStamp.SlotID != wscred.DefaultAccountSlotID || rec.AccountSlotStamp.Pending != "" || len(rec.Queued) != 0 {
				t.Fatalf("boundary state = %+v", rec)
			}
			starts, _, _ := backend.snapshot()
			wantStarts := 2
			if boundary == "retire" || boundary == "compact" {
				wantStarts = 1
			}
			if len(starts) != wantStarts {
				t.Fatalf("process starts = %d, want %d", len(starts), wantStarts)
			}
			for _, spec := range starts {
				if spec.AccountConfigDir != "" {
					t.Fatalf("cancelled B was launched: %+v", spec)
				}
			}
			if wantStarts == 2 && starts[1].SessionID != "" {
				t.Fatalf("old native thread resumed after boundary: %+v", starts[1])
			}
		})
	}
}
