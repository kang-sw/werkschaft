package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsreview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the real renderer, composeLeadInstructions, instruction-file write,
// and first-turn delivery together; backend model execution alone is a fixture.
func TestHostedInstructionsStableAcrossVolatileMutations(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.name", "Test")
	runGit(t, root, "config", "user.email", "test@example.invalid")
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "root\n")
	write("AGENTS.md", "<!-- Template Version: v0001 -->\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "root")
	frontier := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	if err := wsreview.Append(root, wsreview.Entry{Base: frontier, Head: frontier, Verdict: wsreview.VerdictPass}); err != nil {
		t.Fatal(err)
	}
	backend := &companionTestBackend{handler: func(p *companionTestProc, _ string) { p.emitTurn("done", "") }}
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend, reg.ProcessKind = wsagent.WrapDurableBackend(backend), wsagent.ProcessDurable
	keys := mcp.NewAgentKeyStore()
	var runner *wsagent.Runner
	descriptor := func() mcp.HostedRender { return hostedRender(reg, nil, runner) }
	runner = wsagent.NewRunner(wsagent.Options{
		Dir:      t.TempDir(),
		Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
		Keys:     keys, LeadKeys: keys, Log: io.Discard,
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/unused/ws-mcp"}, nil
		},
		DaemonMCP:  func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{}, nil },
		LeadManual: func(_, dir, key string) (string, error) { return renderLeadManual(descriptor(), dir, key) },
		LeadSessionState: func(_, dir, key string) (wsagent.LeadStartState, error) {
			return renderHostedLeadStartState(descriptor(), dir, key)
		},
		RestoreBundle: func(_, dir, key string, cause wsagent.RestoreCause, children []wsagent.AgentChild) (string, error) {
			return renderHostedRestoreBundle(descriptor(), dir, key, cause, children)
		},
	})
	runner.SetEndpoint("http://127.0.0.1:1")
	runner.Start(nil)
	t.Cleanup(runner.Close)
	lead, err := runner.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := mcp.NewServer(root, "test")
	t.Cleanup(s.Close)
	note := func(value string) {
		t.Helper()
		rec, ok := runner.RecordByReplyID(lead.ID)
		if !ok || rec.WSKey == "" {
			t.Fatal("lead has no session key")
		}
		req, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "note.write", "arguments": map[string]any{
				"session_key": rec.WSKey, "layer": "worktree",
				"notes": []any{map[string]any{"key": "cache.note", "value": value}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := s.ServeStdio(context.Background(), bytes.NewReader(append(req, '\n')), &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "wrote 1 note(s)") {
			t.Fatalf("write note: %s", &out)
		}
	}
	var permanent string
	cycle := func(wants ...string) {
		t.Helper()
		before := len(backend.procsFor(""))
		// Keep the session's display mode fixed across process launches.
		if _, err := runner.SetWhiteboardOnly(lead.ID, true); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(lead.ID, "continue"); err != nil {
			t.Fatal(err)
		}
		var proc *companionTestProc
		wstestutil.Wait(t, "fresh lead launch accepts its first turn", func() (bool, string) {
			procs := backend.procsFor("")
			if len(procs) <= before {
				state, _ := runner.Get(lead.ID)
				return false, fmt.Sprintf("procs %d; state %+v", len(procs), state)
			}
			proc = procs[len(procs)-1]
			proc.mu.Lock()
			defer proc.mu.Unlock()
			return len(proc.sends) == 1, fmt.Sprintf("sends %d", len(proc.sends))
		})
		raw, err := os.ReadFile(proc.spec.Instructions)
		if err != nil {
			t.Fatal(err)
		}
		if permanent == "" {
			permanent = string(raw)
		} else if string(raw) != permanent {
			t.Fatal("instructions.md changed after a volatile mutation")
		}
		for _, unwanted := range []string{"\n# Notes", "\n# Manuals", "Bootstrap template is stale", "review watermark is"} {
			if strings.Contains(string(raw), unwanted) {
				t.Fatalf("permanent instructions contain %q", unwanted)
			}
		}
		proc.mu.Lock()
		input := proc.sends[0]
		proc.mu.Unlock()
		for _, want := range append(wants, "Bootstrap template is stale") {
			if !strings.Contains(input, want) {
				t.Fatalf("first turn lacks %q:\n%s", want, input)
			}
		}
		wstestutil.Wait(t, "fixture turn settles", func() (bool, string) {
			state, err := runner.Get(lead.ID)
			return err == nil && state.Status == wsagent.StatusIdle, fmt.Sprintf("%+v; %v", state, err)
		})
		if _, err := runner.Stop(lead.ID); err != nil {
			t.Fatal(err)
		}
	}
	cycle()
	note("body-before")
	cycle("body-before")
	note("body-after")
	cycle("body-after")
	write("ai-docs/manuals/added.md", "---\nsummary: Fresh manual\n---\n")
	cycle("body-after", "# Manuals", "ai-docs/manuals/added.md")
	// Advance the ledger's uncovered range to the shipped line threshold.
	write("changed.txt", strings.Repeat("changed\n", wsreview.DefaultLinesThreshold))
	runGit(t, root, "add", "changed.txt")
	runGit(t, root, "commit", "-m", "reviewable change")
	cycle("body-after", "ai-docs/manuals/added.md", "review watermark is")
}
