package main

import (
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCompanionProductionOmittedPermissionDefaults(t *testing.T) {
	for _, tc := range []struct{ backend, mode string }{
		{wsagent.BackendClaude, "auto"},
		{wsagent.BackendCodex, "workspace-write"},
		{wsagent.BackendAgy, "default"},
		{wsagent.BackendWerk, "workspace-write"},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			f := newCompanionFixture(t, "agent")
			f.rt.resolveLaunch = func(string) (companionLaunchSpec, bool) {
				return companionLaunchSpec{Backend: tc.backend, Model: "fixture-model"}, true
			}
			id, err := f.rt.ensureWorkSession(f.daemon)
			if err != nil {
				t.Fatal(err)
			}
			rec, ok := f.agents.CompanionRecord(id)
			if !ok || rec.CompanionRole != mcp.CompanionRoleWork || rec.PermissionMode != tc.mode || rec.AgyBypass {
				t.Fatalf("production companion default: %+v", rec)
			}
			if _, err := f.agents.Send(id, "exercise companion launch"); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "companion process start", func() (bool, string) {
				f.backend.mu.Lock()
				defer f.backend.mu.Unlock()
				return len(f.backend.procs) == 1, "waiting for work process"
			})
			f.backend.mu.Lock()
			proc := f.backend.procs[0]
			f.backend.mu.Unlock()
			if proc.spec.Lead == nil || proc.spec.Lead.PermissionMode != tc.mode {
				t.Fatalf("companion launch spec: %+v", proc.spec.Lead)
			}
			if tc.backend == wsagent.BackendWerk && proc.spec.PermissionLevel != wsagent.PermissionWorkdirWrite {
				t.Fatalf("Werk authority = %q", proc.spec.PermissionLevel)
			}
		})
	}
}
