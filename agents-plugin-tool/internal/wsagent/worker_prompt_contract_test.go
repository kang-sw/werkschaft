package wsagent

import (
	"os"
	"strings"
	"testing"
)

func TestHostedWorkerCoResidentInstructions(t *testing.T) {
	for _, tc := range []struct {
		name, builtin, steer string
		mailbox, dedup       bool
	}{
		{"codex-hosted", "agent-worker-codex", "Never use the native `spawn_agent` tool. " + hostedSpawnSteer, true, true},
		{"agy-hosted", "agent-worker-agy", "Never use the native `invoke_subagent` tool. " + hostedSpawnSteer, true, true},
		{"no-mailbox", "agent-worker-codex", "Never use the native `spawn_agent` tool. " + hostedSpawnSteer, false, true},
		{"standalone", "agent-worker-codex", "", true, false},
		{"other-steer", "agent-worker-agy", "custom steer", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := []string{"agent.spawn"}
			if tc.mailbox {
				tools = append(tools, "mailbox.send")
			}
			p := Profile{Instructions: "builtin:" + tc.builtin, WSTools: tools}
			rec := Record{Root: t.TempDir(), WSKey: "worker-key"}
			path, err := composeInstructions(t.TempDir(), rec, p, "assignment sentinel", "notes sentinel", tc.steer)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			for _, want := range []string{"assignment sentinel", "notes sentinel", "worker-key", rec.Root, "never rebound", "native subagent tools"} {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q: %s", want, text)
				}
			}
			if tc.builtin == "agent-worker-codex" && !strings.Contains(text, "End your turn immediately") {
				t.Error("lost async exec cutover")
			}
			if tc.dedup {
				if strings.Contains(text, "For child work") {
					t.Error("retained duplicated builtin/steer coaching")
				}
				if strings.Count(text, "agent.spawn_playbook") != 1 || !strings.Contains(text, "when current tool discovery advertises it") {
					t.Error("lost discovery-gated bundled dispatch")
				}
			} else if !strings.Contains(text, "For child work") {
				t.Error("changed standalone builtin")
			}
			if !tc.mailbox && strings.Contains(text, "mailbox.send") {
				t.Error("offered unavailable mailbox tool")
			}
		})
	}
	p := Profile{Instructions: "builtin:explore"}
	text, _ := p.BuiltinInstructions()
	got := trimHostedWorkerCoaching(text, "native sentinel "+hostedSpawnSteer)
	if got != text {
		t.Fatal("altered unrelated builtin")
	}
}
