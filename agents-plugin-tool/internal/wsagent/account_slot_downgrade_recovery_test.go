package wsagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func downgradeRecoveryRegistry(t *testing.T, path string) *wscred.AccountSlotRegistry {
	t.Helper()
	reg := wscred.NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)
	if err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	return reg
}

func downgradeRecoveryAddSlot(t *testing.T, reg *wscred.AccountSlotRegistry, id string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestClaudeAuth(t, dir, "tok-"+id)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: id, Harness: BackendClaude, ConfigDir: dir}); err != nil {
		t.Fatal(err)
	}
}

func downgradeRecoverySwitch(t *testing.T, reg *wscred.AccountSlotRegistry, id string, want uint64) {
	t.Helper()
	rev, pub, err := reg.SetActiveWithRevision(BackendClaude, id)
	if err != nil || !pub || rev != want {
		t.Fatalf("switch %s = (%d, %v, %v), want revision %d", id, rev, pub, err, want)
	}
}

func downgradeRecoveryAssertRecord(t *testing.T, rec Record, slot, pending string, rev uint64) {
	t.Helper()
	if wscred.NormalizeAccountSlotID(rec.AccountSlotID) != slot || rec.PendingAccountSlotID != pending || rec.AccountSlotRev != rev {
		t.Fatalf("record = (%s, pending=%s, rev=%d), want (%s, pending=%s, rev=%d)", rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev, slot, pending, rev)
	}
	if rec.AccountSlotStamp == nil || rec.AccountSlotStamp.Harness != BackendClaude || rec.AccountSlotStamp.SlotID != slot || rec.AccountSlotStamp.Pending != pending {
		t.Fatalf("stamp = %+v, want claude/%s/%s", rec.AccountSlotStamp, slot, pending)
	}
}

// Two separate downgrade cycles must retain the generation synthesized during
// the first upgrade, even when that upgrade only loads and creates a session.
func TestAccountSlotTwoDowngradeRecoveryRoundTrips(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
	reg := downgradeRecoveryRegistry(t, path)
	downgradeRecoveryAddSlot(t, reg, "b")
	downgradeRecoverySwitch(t, reg, "default", 1)
	reg.Close()
	legacyMutateAccountSlotsJSON(t, path, func(active map[string]string, _ *[]wscred.AccountSlot) { active[BackendClaude] = "b" })
	reg2 := downgradeRecoveryRegistry(t, path)
	if id, rev := reg2.ActiveSlotState(BackendClaude); id != "b" || rev != 2 {
		t.Fatalf("first upgrade = %s@%d", id, rev)
	}
	h := newLeadHarness(t)
	h.opts.ExplicitHome = t.TempDir()
	writeTestClaudeAuth(t, filepath.Join(h.opts.ExplicitHome, ".claude"), "tok-default")
	h.opts.AccountSlots = reg2
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	downgradeRecoveryAssertRecord(t, h.record(id), "b", "", 2)
	if _, err := h.runner.SetHidden(id, true); err != nil {
		t.Fatal(err)
	}
	h.runner.Close()
	reg2.Close()
	legacyMutateAccountSlotsJSON(t, path, func(active map[string]string, slots *[]wscred.AccountSlot) {
		delete(active, BackendClaude)
		kept := (*slots)[:0]
		for _, slot := range *slots {
			if slot.Harness != BackendClaude || slot.ID != "b" {
				kept = append(kept, slot)
			}
		}
		*slots = kept
	})
	reg3 := downgradeRecoveryRegistry(t, path)
	if slot, rev := reg3.ActiveSlotState(BackendClaude); slot != "default" || rev != 3 {
		t.Fatalf("second upgrade = %s@%d, want default@3", slot, rev)
	}
	h.opts.AccountSlots = reg3
	h.start()
	st, err := h.runner.SetHidden(id, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.Process {
		t.Fatal("unarchive launched a process")
	}
	downgradeRecoveryAssertRecord(t, h.record(id), "default", "", 3)
	downgradeRecoveryAddSlot(t, reg3, "c")
	downgradeRecoverySwitch(t, reg3, "c", 4)
	queued, skipped, err := h.runner.QueueHarnessAccountSlotAt(BackendClaude, "c", 4)
	if err != nil || queued != 1 || skipped != 0 {
		t.Fatalf("fanout = (%d, %d, %v)", queued, skipped, err)
	}
	downgradeRecoveryAssertRecord(t, h.record(id), "c", "", 4)
}

// Consuming a stamped pending choice retains the old cursor so newer globals
// apply. A genuinely different legacy choice anchors at the current cursor.
func TestAccountSlotLegacyConsumptionVersusExplicitChoiceAtNewerRegistry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, legacySlot, wantSlot, wantPending string }{
		{"consumed_pending_at_clear", "b", "b", "c"},
		{"explicit_choice_c", "c", "c", ""},
		{"explicit_choice_d", "d", "d", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), wscred.AccountSlotsFileName)
			reg := downgradeRecoveryRegistry(t, path)
			for _, slot := range []string{"a", "b", "c", "d"} {
				downgradeRecoveryAddSlot(t, reg, slot)
			}
			h := newLeadHarness(t)
			h.opts.AccountSlots = reg
			h.start()
			id := h.lead(BackendClaude, LeadOptions{}).ID
			c := h.runner.conv(id)
			var updateErr error
			if !c.do(func() {
				updateErr = c.update(func(rec *Record) { rec.AccountSlotID = "a"; rec.SessionID = "legacy-native-session" })
			}) {
				t.Fatal("conversation closed")
			}
			if updateErr != nil {
				t.Fatal(updateErr)
			}
			downgradeRecoverySwitch(t, reg, "b", 1)
			queued, _, err := h.runner.QueueHarnessAccountSlotAt(BackendClaude, "b", 1)
			if err != nil || queued != 1 {
				t.Fatalf("queue B = (%d, %v)", queued, err)
			}
			downgradeRecoveryAssertRecord(t, h.record(id), "a", "b", 1)
			if _, err := h.runner.SetHidden(id, true); err != nil {
				t.Fatal(err)
			}
			h.runner.Close()
			legacyMutateAgentJSON(t, wsdashboard.SessionDir(h.dir, id), func(fields map[string]json.RawMessage) {
				fields["account_slot_id"], _ = json.Marshal(tc.legacySlot)
				delete(fields, "pending_account_slot")
			})
			// The newer global predates restart: explicit legacy choices must be
			// preserved even though their stale stamp still says revision one.
			downgradeRecoverySwitch(t, reg, "c", 2)
			reg.Close()
			reg2 := downgradeRecoveryRegistry(t, path)
			h.opts.AccountSlots = reg2
			h.start()
			st, err := h.runner.SetHidden(id, false)
			if err != nil {
				t.Fatal(err)
			}
			if st.Process {
				t.Fatal("unarchive launched a process")
			}
			downgradeRecoveryAssertRecord(t, h.record(id), tc.wantSlot, tc.wantPending, 2)
			// A subsequent global must work for both the consumed and pinned cases.
			downgradeRecoverySwitch(t, reg2, "a", 3)
			queued, skipped, err := h.runner.QueueHarnessAccountSlotAt(BackendClaude, "a", 3)
			if err != nil || queued != 1 || skipped != 0 {
				t.Fatalf("next global = (%d, %d, %v)", queued, skipped, err)
			}
			downgradeRecoveryAssertRecord(t, h.record(id), tc.wantSlot, "a", 3)
		})
	}
}
