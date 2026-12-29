package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostedExecLockedGuidanceEligibility(t *testing.T) {
	for _, tc := range []struct {
		mode                            string
		name                            string
		lead, cutover, readOnly, noExec bool
		tools                           []string
		want                            bool
	}{
		{name: "worker_cutover", cutover: true, tools: []string{"exec.locked"}, want: true},
		{name: "worker_no_cutover", tools: []string{"exec.locked"}},
		{name: "worker_no_tools", cutover: true},
		{name: "worker_missing_locked", cutover: true, tools: []string{"exec.shell"}},
		{name: "readonly_worker_checked_exec_off", mode: "off", cutover: true, readOnly: true, noExec: true, tools: []string{"exec.locked"}, want: true},
		{name: "readonly_worker_checked_exec_shadow", mode: "shadow", cutover: true, readOnly: true, noExec: true, tools: []string{"exec.locked"}, want: true},
		{name: "readonly_worker_checked_exec_warn", mode: "warn", cutover: true, readOnly: true, noExec: true, tools: []string{"exec.locked"}, want: true},
		{name: "readonly_worker_checked_exec_enforce", mode: "enforce", cutover: true, readOnly: true, noExec: true, tools: []string{"exec.locked"}},
		{name: "readonly_worker_checked_exec", cutover: true, readOnly: true, noExec: true, tools: []string{"exec.locked"}, want: true},
		{name: "lead_unrestricted", lead: true, cutover: true, want: true},
		{name: "lead_no_cutover", lead: true},
		{name: "lead_restricted", lead: true, cutover: true, tools: []string{"exec.shell"}},
		{name: "readonly_lead_denied", lead: true, cutover: true, readOnly: true, noExec: true},
		{name: "readonly_lead_supported", lead: true, cutover: true, readOnly: true, want: true},
		{name: "readonly_lead_allowlist_denied", lead: true, cutover: true, readOnly: true, noExec: true, tools: []string{"exec.locked"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			level := PermissionWorkdirWrite
			if tc.readOnly {
				level = PermissionReadOnly
			}
			got := hostedExecLockedAvailable(Record{Lead: tc.lead}, Profile{WSTools: tc.tools}, level, tc.cutover, LifecyclePolicy{ReadOnlyNoExec: tc.noExec}, tc.mode)
			if got != tc.want {
				t.Fatalf("eligibility=%v want=%v", got, tc.want)
			}
		})
	}
}

func TestHostedExecLockedGuidanceCompositionAllBackends(t *testing.T) {
	for _, mode := range []string{"off", "shadow", "warn", "enforce"} {
		t.Run("readonly_worker_checked_exec/"+mode, func(t *testing.T) {
			rec := Record{Root: t.TempDir(), WSKey: "worker"}
			p := Profile{WSTools: []string{"do", "prepare", "exec.locked"}}
			available := hostedExecLockedAvailable(rec, p, PermissionReadOnly, true, LifecyclePolicy{ReadOnlyNoExec: true}, mode)
			path, _, err := composeInstructionsWithPrepare(t.TempDir(), rec, p, PermissionReadOnly, available, "Body", "", "", "", "", WorkerToolProjection{PrepareMode: mode})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), hostedExecLockedGuidance) != (mode != "enforce") {
				t.Fatal("read-only guidance mode branch disagrees")
			}
		})
	}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC, BackendWerk} {
		for _, lead := range []bool{false, true} {
			noRepoCases := []bool{false, true}
			if lead {
				noRepoCases = []bool{false}
			}
			for _, noRepo := range noRepoCases {
				for _, cutover := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/lead_%v/no_repo_%v/cutover_%v", backend, lead, noRepo, cutover), func(t *testing.T) {
						root := t.TempDir()
						manuals := filepath.Join(root, "ai-docs", "manuals")
						if err := os.MkdirAll(manuals, 0755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(manuals, "fixture.md"), []byte("---\nsummary: private-manual-fixture\n---\n# Fixture\n"), 0600); err != nil {
							t.Fatal(err)
						}
						rec := Record{Backend: backend, Lead: lead, Root: root, WSKey: "fixture-key", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}}
						profile := builtinProfile(t, AgentWorkerProfile(backend))
						system := "Execute fixture."
						if noRepo {
							system = PlaybookNoRepoContextMarker + "\n" + system
						}
						available := hostedExecLockedAvailable(rec, profile, PermissionWorkdirWrite, cutover, BuiltinLifecycle(backend))
						if available != cutover {
							t.Fatalf("builtin profile eligibility=%v cutover=%v", available, cutover)
						}
						var path string
						var size int
						var err error
						if lead {
							path, size, err = composeLeadInstructionsWithBytes(t.TempDir(), rec, "fixture workflow", "", false, available, "")
						} else {
							path, size, err = composeInstructionsWithBytes(t.TempDir(), rec, profile, PermissionReadOnly, available, system, "private-worker-note-fixture", "", "", "", "")
						}
						if err != nil {
							t.Fatal(err)
						}
						raw, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						body := string(raw)
						if size != len(raw) {
							t.Fatalf("accounted=%d actual=%d", size, len(raw))
						}
						want := 0
						if available {
							want = 1
						}
						if n := strings.Count(body, hostedExecLockedGuidance); n != want {
							t.Fatalf("guidance blocks=%d want=%d: %s", n, want, body)
						}
						if !lead {
							if strings.Count(body, hostedAsyncWaitGuidance) != 1 {
								t.Fatal("async-wake guidance missing or duplicated")
							}
							for _, marker := range []string{"private-worker-note-fixture", "# Manuals", "private-manual-fixture"} {
								if strings.Contains(body, marker) == noRepo {
									t.Fatalf("noRepo=%v marker=%q", noRepo, marker)
								}
							}
						}
						if available {
							for _, tool := range []string{"exec.locked", "exec.shell", "exec.run", "cmd", "exe", "args", "reason", "profile"} {
								if !strings.Contains(hostedExecLockedGuidance, tool) {
									t.Errorf("guidance lacks tool/argument %q", tool)
								}
							}
						}
					})
				}
			}
		}
	}
}
