package wsagent

import (
	"context"
	"strings"
	"testing"
)

func TestCompanionModesCapRestartAndLeaveOrdinaryLeadsAlone(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Backends: BuiltinBackendRegistrations()})
	for _, tc := range []struct{ backend, widened, want string }{
		{BackendCodex, "danger-full-access", "workspace-write"},
		{BackendWerk, "full-access", "workspace-write"},
		{BackendAgy, "bypass", "default"},
	} {
		for _, role := range []string{companionRoleBody, companionRoleWork} {
			for _, mode := range []string{"", tc.widened, tc.want} {
				rec := Record{Backend: tc.backend, Lead: true, CompanionRole: role, PermissionMode: mode}
				if got := r.companionLaunchMode(rec); got != tc.want {
					t.Fatalf("%s %s %q => %q", tc.backend, role, mode, got)
				}
				rec.CompanionRole = ""
				if got := r.companionLaunchMode(rec); got != "" {
					t.Fatalf("ordinary lead overridden: %q", got)
				}
				rec.CompanionRole = companionRoleRigStudio
				if got := r.companionLaunchMode(rec); got != "" {
					t.Fatalf("Studio override replaced: %q", got)
				}
			}
		}
	}
}

func TestCodexCompanionLaunchAndRestartKeepApprovalPolicy(t *testing.T) {
	t.Parallel()
	h, _ := newCodexLeadHarness(t)
	h.startAt(codexSyntheticEndpoint)
	id := h.lead(BackendCodex, LeadOptions{CompanionRole: companionRoleWork}).ID
	h.send(id, "first companion turn")
	holder := h.holder(id)
	check := func(holder, method string) {
		t.Helper()
		inputs := h.holders.acpInputs(holder, method)
		if len(inputs) != 1 || jsonAt(inputs[0], "sandbox") != "workspace-write" || jsonAt(inputs[0], "approvalPolicy") != "on-request" {
			t.Fatalf("%s companion controls: %s", method, inputs)
		}
	}
	check(holder, "thread/start")
	h.holders.out(holder, codexSyntheticEnd("t1", "done", "completed"))
	h.idle(id)
	c := h.runner.conv(id)
	c.do(func() { c.update(func(rec *Record) { rec.PermissionMode = "danger-full-access" }) })
	h.holders.exit(holder, 0)
	eventually(t, "companion process exit", func() bool { return !h.state(id).Process })
	h.send(id, "resumed companion turn")
	check(h.holder(id), "thread/resume")
}

func TestCompanionSwitchSelectsApprovalMode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ backend, mode string }{{BackendCodex, "workspace-write"}, {BackendAgy, "default"}} {
		t.Run(tc.backend, func(t *testing.T) {
			e := newSwitchTestEnv(t, nil)
			st := e.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, PermissionMode: "bypassPermissions"})
			key := e.diskRecord(st.ID).WSKey
			if err := e.runner.SwitchCompanionHarness(context.Background(), key, HarnessSwitchSpec{Backend: tc.backend}); err != nil {
				t.Fatal(err)
			}
			rec := e.diskRecord(st.ID)
			if rec.PermissionMode != tc.mode || rec.AgyBypass {
				t.Fatalf("switched companion: %+v", rec)
			}
		})
	}
}

func TestCompanionUnsafeHeldModesAreRefused(t *testing.T) {
	t.Parallel()
	e := newSwitchTestEnv(t, nil)
	st := e.createLead(BackendCodex, LeadOptions{CompanionRole: companionRoleWork})
	c := e.runner.resident(st.ID)
	rec := e.diskRecord(st.ID)
	rec.PermissionMode = "danger-full-access"
	var err error
	c.do(func() { err = c.startLead(rec, builtinProfile(t, LeadProfileCodex), true) })
	if err == nil || !strings.Contains(err.Error(), "unsafe permission mode") {
		t.Fatalf("unsafe companion attach: %v", err)
	}
}
