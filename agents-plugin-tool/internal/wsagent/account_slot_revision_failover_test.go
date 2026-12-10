package wsagent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

func assertRevisionFailoverSlot(t *testing.T, c *conv, slot, pending string, rev uint64) {
	t.Helper()
	var rec Record
	var cur slotCursor
	c.do(func() { rec, cur = c.record(), c.harnessSlotCursor })
	if wscred.NormalizeAccountSlotID(rec.AccountSlotID) != slot || rec.PendingAccountSlotID != pending || rec.AccountSlotRev != rev || cur.rev != rev {
		t.Fatalf("slot provenance = %s/%s@%d cursor=%+v, want %s/%s@%d", rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev, cur, slot, pending, rev)
	}
	stamp := rec.AccountSlotStamp
	if stamp == nil || stamp.Harness != rec.Backend || stamp.SlotID != slot || stamp.Pending != pending {
		t.Fatalf("slot stamp = %+v, want %s/%s/%s", stamp, rec.Backend, slot, pending)
	}
}

func TestAccountSlotRevisionHarnessRollbackRestoresFailoverState(t *testing.T) {
	t.Parallel()
	env := newSwitchTestEnv(t, nil)
	st := env.createLead(BackendClaude, LeadOptions{})
	env.sendAndSettle(st.ID, "keep interrupted context", env.claude, "claude-revision-rollback")
	c := env.runner.resident(st.ID)
	const rev = uint64(7)
	until := time.Now().Add(time.Hour).UnixMilli()
	c.do(func() {
		c.update(func(rec *Record) {
			rec.AccountSlotID = "slot-a"
			rec.PendingAccountSlotID = "slot-c"
			rec.stampAccountSlot(rev)
		})
		c.harnessSlotCursor = slotCursor{rev: rev, epoch: 3}
		c.slot2aVerifyPending, c.slot2aVerifyGen, c.slot2aFallbackRetried = true, 9, true
		c.slotExhaustedUntil = map[string]int64{slotExhaustedKey(BackendClaude, "slot-a"): until}
		c.quotaFailoverSlot = "slot-b"
		c.quotaFailoverNotice = &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "retain quota alert"}
		c.quotaFailoverManualOnly = true
	})
	env.codex.mu.Lock()
	env.codex.failStartAt = 1
	env.codex.mu.Unlock()
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err == nil {
		t.Fatal("expected target start failure")
	}
	assertRevisionFailoverSlot(t, c, "slot-a", "slot-c", rev)
	var restored bool
	c.do(func() {
		restored = c.harnessSlotCursor.epoch == 3 && c.slot2aVerifyPending && c.slot2aVerifyGen == 9 && c.slot2aFallbackRetried &&
			c.slotExhaustedUntil[slotExhaustedKey(BackendClaude, "slot-a")] == until && c.quotaFailoverSlot == "slot-b" &&
			c.quotaFailoverNotice != nil && c.quotaFailoverNotice.Text == "retain quota alert" && c.quotaFailoverManualOnly
	})
	if !restored {
		t.Fatal("harness rollback lost source cursor or failover state")
	}
	rec := env.diskRecord(st.ID)
	if rec.AccountSlotRev != rev || rec.AccountSlotStamp == nil || rec.AccountSlotStamp.Harness != BackendClaude || rec.AccountSlotStamp.SlotID != "slot-a" || rec.AccountSlotStamp.Pending != "slot-c" {
		t.Fatalf("persisted rollback provenance = %+v", rec)
	}
}

func TestAccountSlotRevisionFreshQuotaFailoverPreservesExhaustedPending(t *testing.T) {
	t.Parallel()
	root, home := t.TempDir(), t.TempDir()
	now := time.Now()
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	for _, id := range []string{"slot-b", "slot-c"} {
		dir := t.TempDir()
		writeTestAgyAuth(t, dir, "ya29."+id)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: id, Harness: BackendAgy, ConfigDir: dir}); err != nil {
			t.Fatal(err)
		}
	}
	oldRev, _, err := reg.SetActiveWithRevision(BackendAgy, wscred.DefaultAccountSlotID)
	if err != nil {
		t.Fatal(err)
	}
	b := &wsCompactBackend{}
	runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
		opts.Now = func() time.Time { return now }
		opts.QuotaResetAtForSlot = func(_, slot, _ string) int64 {
			if slot == "slot-c" {
				return now.Add(time.Hour).UnixMilli()
			}
			return 0
		}
	})
	st, err := runner.CreateLead(BackendAgy, root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	settleWarmTurn(t, runner, b, st.ID, "quota-revision-a")
	rev, _, err := reg.SetActiveWithRevision(BackendAgy, "slot-b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-c"); err != nil {
		t.Fatal(err)
	}
	c := runner.conv(st.ID)
	var switched bool
	c.do(func() {
		c.quotaFailoverSlot = "slot-b"
		switched = c.executeQuotaSlotFailover(false)
	})
	if !switched {
		t.Fatal("fresh quota failover failed")
	}
	assertRevisionFailoverSlot(t, c, "slot-b", "slot-c", rev)
	starts, _, _ := b.snapshot()
	if len(starts) != 2 || starts[1].AccountSlotID != "slot-b" || starts[1].SessionID != "" {
		t.Fatalf("fresh failover starts = %+v", starts)
	}
	if q, s, err := runner.QueueHarnessAccountSlotAt(BackendAgy, wscred.DefaultAccountSlotID, oldRev); err != nil || q != 0 || s != 0 {
		t.Fatalf("stale broadcast = (%d, %d, %v)", q, s, err)
	}
	assertRevisionFailoverSlot(t, c, "slot-b", "slot-c", rev)
}

func TestAccountSlotRevisionReconcileAuthAndCancellation(t *testing.T) {
	t.Parallel()
	for _, native := range []bool{false, true} {
		name := "processless"
		if native {
			name = "native_session"
		}
		t.Run(name, func(t *testing.T) {
			root, home, dir := t.TempDir(), t.TempDir(), t.TempDir()
			writeTestCodexAuth(t, filepath.Join(home, ".codex"), "tok-default")
			reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(reg.Close)
			if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendCodex, ConfigDir: dir}); err != nil {
				t.Fatal(err)
			}
			b := &slotTestBackend{}
			runner, id := newSlotTestRunner(t, root, "", reg, home, b)
			c := runner.conv(id)
			if native {
				c.do(func() { c.update(func(rec *Record) { rec.SessionID = "existing-native" }) })
			}
			revB, _, err := reg.SetActiveWithRevision(BackendCodex, "slot-b")
			if err != nil {
				t.Fatal(err)
			}
			c.do(func() { c.reconcileAdoptedAccountSlot() })
			assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, "slot-b", revB)
			var startErr error
			c.do(func() { startErr = c.startProcess() })
			if startErr != nil {
				t.Fatal(startErr)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 1 || starts[0].AccountSlotID != wscred.DefaultAccountSlotID {
				t.Fatalf("unauthenticated global target launched: %+v", starts)
			}
			assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, "slot-b", revB)
			revA, _, err := reg.SetActiveWithRevision(BackendCodex, wscred.DefaultAccountSlotID)
			if err != nil {
				t.Fatal(err)
			}
			c.do(func() { c.reconcileAdoptedAccountSlot() })
			assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, "", revA)
			// A later authenticated B remains eligible after the cancelled switch.
			writeTestCodexAuth(t, dir, "tok-b")
			revB, _, err = reg.SetActiveWithRevision(BackendCodex, "slot-b")
			if err != nil {
				t.Fatal(err)
			}
			c.do(func() {
				c.reconcileAdoptedAccountSlot()
				startErr = c.coldRestartPendingAccountSlot("test_auth_recovery")
			})
			if startErr != nil {
				t.Fatal(startErr)
			}
			assertRevisionFailoverSlot(t, c, "slot-b", "", revB)
		})
	}
}

func TestAccountSlotRevisionProcesslessStartCommitsPendingStamp(t *testing.T) {
	t.Parallel()
	root, home, dir := t.TempDir(), t.TempDir(), t.TempDir()
	writeTestCodexAuth(t, dir, "tok-b")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendCodex, ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
	b := &slotTestBackend{}
	runner, id := newSlotTestRunner(t, root, "", reg, home, b)
	c := runner.conv(id)
	// A queued choice exists before a newer global revision commits. Start
	// must stamp the admitted cursor only after its process accepts the launch.
	if _, err := runner.QueueConversationAccountSlot(id, "slot-b"); err != nil {
		t.Fatal(err)
	}
	rev, _, err := reg.SetActiveWithRevision(BackendCodex, "slot-b")
	if err != nil {
		t.Fatal(err)
	}
	var startErr error
	c.do(func() { startErr = c.startProcess() })
	if startErr != nil {
		t.Fatal(startErr)
	}
	assertRevisionFailoverSlot(t, c, "slot-b", "", rev)
	starts, _, _ := b.snapshot()
	if len(starts) != 1 || starts[0].AccountSlotID != "slot-b" {
		t.Fatalf("processless pending start = %+v", starts)
	}
}
