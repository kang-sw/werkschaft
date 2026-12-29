package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func callServerTool(t *testing.T, s *mcp.Server, id int, key, name string, args map[string]any) string {
	t.Helper()
	callArgs := map[string]any{"session_key": key}
	for k, v := range args {
		callArgs[k] = v
	}
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": callArgs,
		},
	}
	rawReq, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.ServeStdio(context.Background(), strings.NewReader(string(rawReq)+"\n"), &out); err != nil {
		t.Fatalf("%s ServeStdio: %v", name, err)
	}
	respBytes := bytes.TrimSpace(out.Bytes())
	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBytes, &env); err != nil {
		t.Fatalf("%s unmarshal response: %v\n%s", name, err, respBytes)
	}
	if env.Error != nil {
		t.Fatalf("%s RPC error: %s", name, env.Error.Message)
	}
	if env.Result.IsError {
		text := ""
		if len(env.Result.Content) > 0 {
			text = env.Result.Content[0].Text
		}
		t.Fatalf("%s tool error: %s", name, text)
	}
	if len(env.Result.Content) == 0 {
		return ""
	}
	return env.Result.Content[0].Text
}

func TestDaemonWorkerNotesWiringWarmCacheAndLiveUpdates(t *testing.T) {
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	t.Setenv("WS_CONFIG_HOME", configHome)

	root := t.TempDir()
	runGit(t, root, "init")

	notes := wsnote.NewCache()
	srv := mcp.NewServerWithOptions(mcp.ServerOptions{
		Root:    root,
		Notes:   notes,
		Version: "test",
	})
	defer srv.Close()
	keys := mcp.NewAgentKeyStore()
	leadKey, err := keys.MintLead(root)
	if err != nil {
		t.Fatalf("MintLead: %v", err)
	}

	// Write exposed machine note, exposed clone note, unflagged clone note, and muted exposed clone note via daemon MCP server.
	callServerTool(t, srv, 1, leadKey, "note.write", map[string]any{
		"layer":  "machine",
		"reason": "test fixture: global worker rule",
		"notes": []any{
			map[string]any{"key": "m.global", "value": "use remote builder", "priority": 10, "expose_to_workers": true},
		},
	})
	callServerTool(t, srv, 2, leadKey, "note.write", map[string]any{
		"layer":  "clone",
		"reason": "test fixture: clone worker rules",
		"notes": []any{
			map[string]any{"key": "c.exposed", "value": "clone-rule", "priority": 5, "expose_to_workers": true},
			map[string]any{"key": "c.private", "value": "lead-only-secret", "priority": 9},
			map[string]any{"key": "c.muted", "value": "muted-clone-rule", "priority": 8, "expose_to_workers": true},
		},
	})
	callServerTool(t, srv, 3, leadKey, "note.mute", map[string]any{
		"layer": "clone",
		"keys":  []any{"c.muted"},
	})

	cfg := wsconfig.Options{ConfigHome: configHome, CacheHome: cacheHome}
	for _, tier := range []string{"small", "medium", "large"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(cfg, tier, "", "provider/"+tier, wsagent.BackendClaude, "low"); err != nil {
			t.Fatalf("SetGlobalAgentsTierForHarness(%s): %v", tier, err)
		}
	}

	backend := &cliTokenBackend{starts: make(chan wsagent.StartSpec, 8)}
	runner := wsagent.NewRunner(wsagent.Options{
		Dir:         t.TempDir(),
		Config:      cfg,
		Keys:        keys,
		WorkerNotes: workerNotesHook(notes),
		Backends: map[string]wsagent.BackendRegistration{
			wsagent.BackendClaude: {
				Backend:       backend,
				WorkerCapable: true,
				WorkerProfile: wsagent.AgentWorkerProfile(wsagent.BackendClaude),
				Permission:    wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude].Permission,
			},
		},
		WSMCP: func(string) (wsagent.MCPCommand, error) { return wsagent.MCPCommand{Command: "unused"}, nil },
		Log:   io.Discard,
	})
	runner.Start(nil)
	defer runner.Close()
	parent := wsagent.LeadCaller("parentreplyid", root, wsagent.BackendClaude, cfg)

	spawnAndReadInstructions := func(prompt string) string {
		t.Helper()
		_, err := runner.AgentSpawn(parent, wsagent.AgentSpawnRequest{
			Prompt:    prompt,
			Tier:      "medium",
			Authority: "read-only",
		})
		if err != nil {
			t.Fatalf("AgentSpawn(%q): %v", prompt, err)
		}
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		select {
		case spec := <-backend.starts:
			raw, err := os.ReadFile(spec.Instructions)
			if err != nil {
				t.Fatalf("read instructions %q: %v", spec.Instructions, err)
			}
			return string(raw)
		case <-timer.C:
			t.Fatalf("timed out waiting for backend start (%q)", prompt)
			return ""
		}
	}

	// First spawn warms any cold layer (worktree/repo) and receives exposed notes only.
	first := spawnAndReadInstructions("first")
	for _, want := range []string{
		"# Worker Notes\nBinding operating rules exposed to spawned workers. An agent you spawn receives this block too.",
		"- [machine] m.global: use remote builder",
		"- [clone] c.exposed: clone-rule",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("first spawn instructions missing %q:\n%s", want, first)
		}
	}
	for _, absent := range []string{"c.private", "lead-only-secret", "c.muted", "muted-clone-rule"} {
		if strings.Contains(first, absent) {
			t.Fatalf("first spawn instructions leaked %q:\n%s", absent, first)
		}
	}

	// Attach read-seam counter now that cache is warm.
	var fileReads atomic.Int64
	notes.SetLoaders(
		func(p string) (map[string]wsnote.Record, error) {
			fileReads.Add(1)
			return wsnote.Load(p)
		},
		nil,
	)

	// Second spawn hits warm cache with zero note-file reads.
	second := spawnAndReadInstructions("second")
	if !strings.Contains(second, "- [clone] c.exposed: clone-rule") {
		t.Fatalf("second spawn missing exposed clone note:\n%s", second)
	}
	if n := fileReads.Load(); n != 0 {
		t.Fatalf("warm spawn performed %d local note-file reads, want 0", n)
	}

	// Daemon note.write setting expose_to_workers=true on a local layer appears on next spawn without force.
	callServerTool(t, srv, 4, leadKey, "note.write", map[string]any{
		"layer": "worktree",
		"notes": []any{
			map[string]any{"key": "wt.dynamic", "value": "added-live", "priority": 7, "expose_to_workers": true},
		},
	})
	third := spawnAndReadInstructions("third")
	if !strings.Contains(third, "- [worktree] wt.dynamic: added-live") {
		t.Fatalf("third spawn missing live-published worktree note:\n%s", third)
	}
	if n := fileReads.Load(); n != 0 {
		t.Fatalf("post-write spawn performed %d local note-file reads, want 0", n)
	}

	// Daemon note.write overwriting without expose_to_workers clears it on next spawn without force.
	callServerTool(t, srv, 5, leadKey, "note.write", map[string]any{
		"layer": "worktree",
		"notes": []any{
			map[string]any{"key": "wt.dynamic", "value": "now-private", "priority": 7},
		},
	})
	fourth := spawnAndReadInstructions("fourth")
	if strings.Contains(fourth, "wt.dynamic") || strings.Contains(fourth, "now-private") {
		t.Fatalf("fourth spawn still contains cleared note:\n%s", fourth)
	}
	if n := fileReads.Load(); n != 0 {
		t.Fatalf("post-clear spawn performed %d local note-file reads, want 0", n)
	}

	// Empty root resolves machine notes only with no error.
	emptyRootBlock, err := workerNotesHook(notes)("", "")
	if err != nil {
		t.Fatalf("workerNotesHook empty root err = %v, want nil", err)
	}
	if !strings.Contains(emptyRootBlock, "- [machine] m.global: use remote builder") {
		t.Fatalf("empty root block missing machine note:\n%s", emptyRootBlock)
	}
	if strings.Contains(emptyRootBlock, "c.exposed") {
		t.Fatalf("empty root block leaked clone note:\n%s", emptyRootBlock)
	}
}
