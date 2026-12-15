package wsagent

import (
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
