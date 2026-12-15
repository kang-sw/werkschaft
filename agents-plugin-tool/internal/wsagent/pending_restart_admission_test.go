package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPendingRestartRechecksPinnedClaudeSlot(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	for _, scenario := range []string{"lost-auth", "newer-queue", "replaced-home"} {
		t.Run(scenario, func(t *testing.T) {
			reg, dir := compactionSlotRegistry(t, BackendClaude)
			other := t.TempDir()
			writeTestClaudeAuth(t, other, "other")
			if _, err := reg.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: "other", ConfigDir: other}); err != nil {
				t.Fatal(err)
			}
			rev, _, err := reg.SetActiveWithRevision(BackendClaude, wscred.DefaultAccountSlotID)
			if err != nil {
				t.Fatal(err)
			}

			// No native transcript exists in the isolated home. The 2a copy
			// fails before launch, forcing Restart through the pooled 2b path.
			b := &claudeSlotTestBackend{}
			root := t.TempDir()
			r, _ := newMultiHarnessSlotRunner(t, root, reg, t.TempDir(), map[string]Backend{BackendClaude: b}, nil)
			pool := newControlledSummaryPool()
			installPooledSummary(t, r, pool)
			st, err := r.CreateLead(BackendClaude, root, LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			settleWarmTurn(t, r, &b.wsCompactBackend, st.ID, "source-session")
			c := r.conv(st.ID)
			pending := "slot-next"
			if _, err := r.QueueConversationAccountSlot(st.ID, pending); err != nil {
				t.Fatal(err)
			}
			assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, pending, rev)

			// A committed global selection awaiting fan-out gives Restart a
			// newer cursor that it must only consume on successful rotation.
			activeRev, _, err := reg.SetActiveWithRevision(BackendClaude, "other")
			if err != nil || activeRev <= rev {
				t.Fatalf("advance active cursor from %d to %d: %v", rev, activeRev, err)
			}
			done := make(chan struct{})
			var restartErr error
			go func() {
				defer close(done)
				_, restartErr = r.Restart(st.ID)
			}()
			release := sync.OnceFunc(func() { close(pool.release) })
			defer func() {
				release()
				wstestutil.WaitSignal(t, "pending restart returned", done)
			}()
			request := awaitSummaryRequest(t, pool)
			if request.Acquire.Harness != BackendClaude || request.Acquire.AccountSlotID != pending || b.migrations.Load() != 1 {
				t.Fatalf("unexpected summary for %q/%q after %d migrations", request.Acquire.Harness, request.Acquire.AccountSlotID, b.migrations.Load())
			}
			wantErr := "account slot rotation target: claude_slot_unauthenticated"
			if scenario == "replaced-home" {
				if err := reg.RemoveSlot(BackendClaude, pending); err != nil {
					t.Fatal(err)
				}
				replacement := t.TempDir()
				writeTestClaudeAuth(t, replacement, "replacement")
				if _, err := reg.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: pending, ConfigDir: replacement}); err != nil {
					t.Fatal(err)
				}
				wantErr = "account slot rotation target: account_slot_not_found"
			} else if err := os.Remove(filepath.Join(dir, ".credentials.json")); err != nil {
				t.Fatal(err)
			}
			if scenario == "newer-queue" {
				pending, rev = "other", activeRev
				if _, err := r.QueueConversationAccountSlot(st.ID, pending); err != nil {
					t.Fatal(err)
				}
			}
			release()
			wstestutil.WaitSignal(t, "pooled restart refusal", done)
			if restartErr == nil || restartErr.Error() != wantErr {
				t.Errorf("restart error = %v, want %q", restartErr, wantErr)
			}
			assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, pending, rev)
			if starts, _, _ := b.snapshot(); len(starts) != 1 {
				t.Errorf("got %d launches, want only the warm turn", len(starts))
			}
			saved, err := ReadRecord(r.opts.Dir, st.ID)
			if err != nil {
				t.Fatal(err)
			}
			if saved.SessionID != "source-session" || saved.AccountSlotID != "" || saved.PendingAccountSlotID != pending || saved.AccountSlotRev != rev {
				t.Errorf("saved session %q slot %q pending %q revision %d, want source-session on default with %q at %d",
					saved.SessionID, saved.AccountSlotID, saved.PendingAccountSlotID, saved.AccountSlotRev, pending, rev)
			}
		})
	}
}

// Keep these fixtures serial. The Claude Keychain override is process-wide.
func TestPendingRestartAdmissionOffLoop(t *testing.T) {
	for _, mode := range []string{"pooled", "sync"} {
		t.Run(mode, func(t *testing.T) {
			scenarios := []string{"close", "success"}
			if mode == "pooled" {
				scenarios = append(scenarios, "registry-drift", "newer-queue")
			}
			for _, scenario := range scenarios {
				t.Run(scenario, func(t *testing.T) {
					testPendingRestartProbe(t, mode == "pooled", scenario)
				})
			}
		})
	}
}

func testPendingRestartProbe(t *testing.T, pooled bool, scenario string) {
	t.Helper()
	reg, dir := compactionSlotRegistry(t, BackendClaude)
	other := t.TempDir()
	writeTestClaudeAuth(t, other, "other")
	if _, err := reg.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: "other", ConfigDir: other}); err != nil {
		t.Fatal(err)
	}
	rev, _, err := reg.SetActiveWithRevision(BackendClaude, wscred.DefaultAccountSlotID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".credentials.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	k := &createSlotKeychain{entered: make(chan struct{}), release: make(chan struct{})}
	k.items = map[string][]byte{wscred.ClaudeKeychainServiceName(dir): raw}
	t.Cleanup(wscred.SetClaudeKeychainForTest(k))

	b := &claudeSlotTestBackend{}
	log := &logBuffer{}
	root := t.TempDir()
	r, _ := newMultiHarnessSlotRunner(t, root, reg, t.TempDir(), map[string]Backend{BackendClaude: b}, func(o *Options) { o.Log = log })
	pool := newControlledSummaryPool()
	if pooled {
		installPooledSummary(t, r, pool)
	}
	a, err := r.CreateLead(BackendClaude, root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var unrelated State
	if scenario == "close" {
		unrelated, err = r.CreateLead(BackendClaude, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	// No native transcript, so 2a cannot launch. Both paths must rotate via 2b.
	settleWarmTurn(t, r, &b.wsCompactBackend, a.ID, "source-session")
	c := r.conv(a.ID)
	pending := "slot-next"
	if _, err := r.QueueConversationAccountSlot(a.ID, pending); err != nil {
		t.Fatal(err)
	}
	assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, pending, rev)

	releaseSummary := sync.OnceFunc(func() { close(pool.release) })
	releaseProbe := sync.OnceFunc(func() { close(k.release) })
	// Even a wait failure must open both gates before joining callers and
	// letting runner cleanup join the off-loop workers.
	start := func(name string, call func() error) func() error {
		done := make(chan struct{})
		var result error
		go func() {
			defer close(done)
			result = call()
		}()
		t.Cleanup(func() {
			releaseSummary()
			releaseProbe()
			wstestutil.WaitSignal(t, name+" joined", done)
		})
		return func() error {
			wstestutil.WaitSignal(t, name+" returned", done)
			return result
		}
	}

	// The credential file wins over Keychain. Switch to the identical
	// Keychain-only credential at the exact boundary under test.
	if !pooled {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	restart := start("restart", func() error {
		_, err := r.Restart(a.ID)
		return err
	})
	if pooled {
		request := awaitSummaryRequest(t, pool)
		if request.Acquire.Harness != BackendClaude || request.Acquire.AccountSlotID != pending || b.migrations.Load() != 1 {
			t.Fatalf("unexpected summary for %q/%q after %d migrations", request.Acquire.Harness, request.Acquire.AccountSlotID, b.migrations.Load())
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		releaseSummary()
	}
	wstestutil.WaitSignal(t, "pending target Keychain read", k.entered)
	if !pooled && b.migrations.Load() != 0 {
		t.Fatal("synchronous restart reached migration before initial admission")
	}
	wstestutil.Wait(t, "input admission available during Keychain read", func() (bool, string) {
		if !c.inputMu.TryLock() {
			return false, "inputMu held"
		}
		c.inputMu.Unlock()
		return true, ""
	})

	switch scenario {
	case "close":
		closeLead := func(id string) func() error {
			return start("close "+id, func() error {
				_, err := r.CloseConversation(id)
				return err
			})
		}
		closeA, closeB := closeLead(a.ID), closeLead(unrelated.ID)
		if err := closeB(); err != nil {
			t.Fatal(err)
		}
		if err := closeA(); err != nil {
			t.Fatal(err)
		}
		if err := restart(); !errors.Is(err, context.Canceled) {
			t.Fatalf("restart after close = %v, want cancellation", err)
		}
		// Close completes the caller independently of the worker. Observe
		// pooled reentry before shutdown, then join the worker via Runner.Close.
		releaseProbe()
		if pooled {
			assertSummaryLog(t, log, a.ID, "outcome", "aborted")
		}
		r.Close()
	case "registry-drift", "newer-queue":
		before := reg.Revision()
		change := start(scenario, func() error {
			if scenario == "registry-drift" {
				return reg.UpdateSlotLabel(BackendClaude, "other", "unrelated")
			}
			_, err := r.QueueConversationAccountSlot(a.ID, "other")
			return err
		})
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if scenario == "registry-drift" {
			if reg.Revision() <= before {
				t.Fatal("unrelated write did not advance registry revision")
			}
		} else {
			pending = "other"
			if reg.Revision() != before {
				t.Fatal("queue change also changed registry revision")
			}
		}
		if id, activeRev := reg.ActiveSlotState(BackendClaude); id != wscred.DefaultAccountSlotID || activeRev != rev {
			t.Fatalf("active cursor changed to %q at %d, want default at %d", id, activeRev, rev)
		}
		releaseProbe()
		if err := restart(); err == nil || err.Error() != "account slot rotation target: account_slot_not_found" {
			t.Fatalf("restart with obsolete admission = %v, want target refusal", err)
		}
		assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, pending, rev)
	case "success":
		releaseProbe()
		if err := restart(); err != nil {
			t.Fatal(err)
		}
		assertRevisionFailoverSlot(t, c, pending, "", rev)
		starts, _, _ := b.snapshot()
		if len(starts) != 2 || starts[1].SessionID != "" || starts[1].AccountSlotID != pending || starts[1].AccountConfigDir != dir {
			t.Fatalf("expected one fresh launch on %q after warm-up, got %d total launches", pending, len(starts))
		}
		if b.migrations.Load() != 1 || k.reads.Load() != 1 {
			t.Fatalf("got %d migrations and %d Keychain reads, want one each", b.migrations.Load(), k.reads.Load())
		}
		return
	}

	if starts, _, _ := b.snapshot(); len(starts) != 1 {
		t.Errorf("got %d launches, want only the warm turn", len(starts))
	}
	saved, err := ReadRecord(r.opts.Dir, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range []Record{c.record(), saved} {
		if rec.SessionID != "source-session" || rec.AccountSlotID != "" || rec.PendingAccountSlotID != pending || rec.AccountSlotRev != rev {
			t.Errorf("session %q slot %q pending %q revision %d, want source-session on default with %q at %d",
				rec.SessionID, rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev, pending, rev)
		}
		if scenario == "close" && rec.ClosedAt == "" {
			t.Error("conversation no longer closed after probe completed")
		}
	}
}
