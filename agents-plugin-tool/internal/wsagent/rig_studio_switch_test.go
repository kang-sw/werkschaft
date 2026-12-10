package wsagent

import (
	"context"
	"testing"
)

func TestRigStudioSwitchRetainsPermissionPolicy(t *testing.T) {
	t.Parallel()
	env := newSwitchTestEnv(t, nil)
	st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleRigStudio})
	env.sendAndSettle(st.ID, "retain this history", env.claude, "studio-native")
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatal(err)
	}
	rec, ok := env.runner.CompanionRecord(st.ID)
	mode, err := env.runner.RigStudioPermissionMode(BackendCodex)
	if err != nil || !ok || rec.Backend != BackendCodex || rec.PermissionMode != mode {
		t.Fatalf("switched record: %+v, %v", rec, err)
	}
	if _, err := env.runner.Restart(st.ID); err != nil {
		t.Fatal(err)
	}
	rec, _ = env.runner.CompanionRecord(st.ID)
	if rec.Backend != BackendCodex || rec.PermissionMode != mode {
		t.Fatalf("restarted record: %+v", rec)
	}
}

func TestRigStudioRepairsLegacyModeAndReopensSwitchedHarness(t *testing.T) {
	t.Parallel()
	env := newSwitchTestEnv(t, nil)
	st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleRigStudio})
	env.sendAndSettle(st.ID, "history before switch", env.claude, "studio-native")
	if err := env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runner.act(st.ID, func(c *conv) error {
		c.update(func(rec *Record) { rec.PermissionMode = ""; rec.AgyBypass = true })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.runner.Restart(st.ID); err != nil {
		t.Fatal(err)
	}
	rec, _ := env.runner.CompanionRecord(st.ID)
	mode, _ := env.runner.RigStudioPermissionMode(BackendCodex)
	if rec.PermissionMode != mode || rec.AgyBypass {
		t.Fatalf("unsafe repair: %+v", rec)
	}
	opts := env.runner.opts
	env.runner.Close()
	reopened := NewRunner(opts)
	reopened.Start(nil)
	defer reopened.Close()
	rec, ok := reopened.CompanionRecord(st.ID)
	if !ok || rec.Backend != BackendCodex || rec.PermissionMode != mode {
		t.Fatalf("reopen lost switched identity: %+v", rec)
	}
}
