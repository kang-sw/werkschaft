package mcp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The source line is replaced before namespace substitution. Any drift must
// fail here rather than silently restoring a hosted lead's recovery command.
func TestWorkflowManualSessionInvariant(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", "lead-workflow-manual", "lead-workflow-manual.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "\n"+workflowManualStandaloneInvariant+"\n") {
		t.Fatal("resource manual must contain the exact standalone invariant line")
	}
	for _, commands := range []bool{false, true} {
		t.Run(fmt.Sprintf("commands=%t", commands), func(t *testing.T) {
			setupWorkflowManualNoteEnv(t)
			t.Setenv(envNamespace, "wsflow")
			root := t.TempDir()
			initGit(t, root)
			key, err := NewAgentKeyStore().MintLead(root)
			if err != nil {
				t.Fatal(err)
			}
			render := HostedRender{Harness: "claude", PlaybookCommands: commands}
			t.Cleanup(func() { drainMCPBackground(t) })
			s, release, err := hostedRenderServer(os.Environ(), root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			body, _ := connectionRender(t, s, key, root, workflowManualPlaybookName)
			outputs := map[string]string{
				"workflow_manual": connectionManual(t, s, key),
				"playbook.read":   connectionRead(t, s, key, workflowManualPlaybookName),
				"playbook.render": body,
			}
			t.Cleanup(func() { drainMCPBackground(t) })
			manual, err := RenderLeadManual(os.Environ(), root, render, key)
			if err != nil {
				t.Fatal(err)
			}
			outputs["runner manual"] = manual
			want := strings.ReplaceAll(workflowManualStandaloneInvariant, "{{.SkillNamespace}}", "wsflow")
			if commands {
				want = workflowManualHostedInvariant
			}
			for path, text := range outputs {
				if !strings.Contains(text, "\n"+want+"\n") {
					t.Errorf("%s lacks invariant %q", path, want)
				}
				if commands && strings.Contains(text, "lead-revive") {
					t.Errorf("%s carries hosted recovery command", path)
				}
			}
			// Key injection must follow the entire sentence, never split it.
			if !strings.Contains(outputs["workflow_manual"], want+"\n> **Session key: `"+key+"`**") {
				t.Fatal("session key line must follow the complete invariant")
			}
		})
	}
}

// Daemon delegation alone does not imply the host delivers session state.
func TestWorkflowManualDaemonAgentsKeepStandaloneRecovery(t *testing.T) {
	f := daemonRenderFixture(t)
	var out bytes.Buffer
	if err := f.s.ServeStdio(context.Background(), strings.NewReader(codexInitDaemon+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	if f.s.descriptor.playbookCommands {
		t.Fatal("fixture must not enable playbook commands")
	}
	body, _ := connectionRender(t, f.s, f.leadKey, f.root, workflowManualPlaybookName)
	want := strings.ReplaceAll(workflowManualStandaloneInvariant, "{{.SkillNamespace}}", "ws")
	if !strings.Contains(body, want) || strings.Contains(body, workflowManualHostedInvariant) {
		t.Fatal("ClientDaemonAgents without commands must retain skill recovery")
	}
}
