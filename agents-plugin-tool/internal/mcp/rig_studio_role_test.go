package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func rigStudioCallTool(t *testing.T, s *Server, name string, arguments map[string]any) (string, bool) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		t.Fatal(err)
	}
	resp := s.callTool(context.Background(), request{ID: json.RawMessage("1"), Method: "tools/call", Params: body})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		return resp.Error.Message, true
	}
	return toolText(t, string(raw)), toolIsError(t, string(raw))
}

func TestRigStudioRoleInventoryAndExactRoot(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	cmd := exec.Command("git", "init", root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	pack := filepath.Join(root, "nested-pack")
	if err := os.Mkdir(pack, 0700); err != nil {
		t.Fatal(err)
	}
	keys := NewAgentKeyStore()
	key, err := keys.MintCompanionLead(pack, CompanionRoleRigStudio)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.EnsureCompanionLead(pack, key, CompanionRoleRigStudio); err != nil {
		t.Fatal(err)
	}
	s := NewServer(pack, "test")
	entry, ok := s.lookupSession(key)
	if !ok || entry.root != pack || entry.companionRole != CompanionRoleRigStudio {
		t.Fatalf("incorrect marker/root: %+v", entry)
	}
	allowed := map[string]bool{
		"convention.read":         true,
		"mailbox.send":            true,
		"mailbox.recv":            true,
		"mailbox.history":         true,
		"mailbox.read":            true,
		"mailbox.lookup_peers":    true,
		"mailbox.workspace_peers": true,
		"mailbox.recipients":      true,

		"fs.read":                true,
		"fs.list":                true,
		"fs.grep":                true,
		"fs.glob":                true,
		"fs.edit":                true,
		"fs.write":               true,
		"studio.inspect":         true,
		"studio.capture":         true,
		"studio.view_attachment": true,
		"studio.unpack":          true,
		"studio.materialize":     true,
	}
	for _, name := range []string{"convention.read", "fs.read", "fs.list", "fs.grep", "code.symbols", "fs.glob", "fs.edit", "fs.write", "studio.inspect", "studio.capture", "studio.view_attachment", "studio.unpack", "studio.materialize", "mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.lookup_peers", "mailbox.workspace_peers", "mailbox.recipients", "whiteboard.update", "whiteboard.query", "exec.list", "worktree.acquire", "call", "workflow_manual", "agent.spawn", "exec.shell", "exec.run", "tickets.query", "companion.act", "git.status", "git.commit", "config.get"} {
		refusal := s.companionMarkerAllowsTool(entry, name)
		if (refusal == "") != allowed[name] {
			t.Fatalf("%s: %q", name, refusal)
		}
	}
}

func TestRigStudioDiscoveryHasStudioToolSet(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	s := NewServer(root, "test")
	key := mintCompanionTestKey(t, s, root, CompanionRoleRigStudio)
	entry, _ := s.lookupSession(key)
	names := discoveryToolNames(s.callDiscoveryTools(key, entry, true))
	want := []string{"do", "doc", "convention.read", "fs.read", "fs.list", "fs.grep", "fs.glob", "fs.edit", "fs.write",
		"studio.std_list", "studio.std_read", "studio.unpack", "studio.materialize", "studio.inspect", "studio.capture", "studio.view_attachment", "studio.preview", "studio.file_delete", "studio.file_rename", "agenda.set", "agenda.clear", "agenda.list", "todo.add", "todo.check", "todo.erase", "todo.clear", "todo.list", "todo.read", "todo.reorder", "workflow_state", "session.call_user", "mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.lookup_peers", "mailbox.workspace_peers", "mailbox.recipients", "compact"}
	if len(names) != len(want) {
		t.Fatalf("Studio inventory = %v, want %v", names, want)
	}
	for _, name := range want {
		if !names[name] {
			t.Fatalf("Studio inventory missing %s: %v", name, names)
		}
	}

	// Verify filteredTools and public tools/list respect hosted Rig Studio harnesses (including DirectTools on agy).
	for _, harness := range []string{wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendWerk, wsagent.BackendClaude} {
		srv := NewServerWithOptions(ServerOptions{
			Root: root, Version: "test", Harness: harness, Conversation: wsmailbox.ReplyID(key),
			Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key},
		})
		srvNames := map[string]bool{}
		aliases := srv.connectionDescriptor().aliases
		for _, tool := range srv.filteredTools() {
			srvNames[aliases.canonical(tool["name"].(string))] = true
		}
		if len(srvNames) != len(want) {
			t.Fatalf("%s Studio filteredTools = %v, want %v", harness, srvNames, want)
		}
		for _, name := range want {
			if !srvNames[name] {
				t.Fatalf("%s Studio filteredTools missing %s: %v", harness, name, srvNames)
			}
		}
	}
}

func TestRigStudioCompactIsSelfOnlyAndWorksWithoutAgenda(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	runner := &compactAccessRunner{}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
	key := mintCompanionTestKey(t, s, root, CompanionRoleRigStudio)

	text, failed := rigStudioCallTool(t, s, "compact", map[string]any{"session_key": key})
	if failed || runner.caller != key {
		t.Fatalf("Rig Studio compact without agenda failed: %v, %s", failed, text)
	}

	text, failed = rigStudioCallTool(t, s, "compact", map[string]any{"session_key": key, "target": "other-session"})
	if !failed || !strings.Contains(text, "may compact only themselves") {
		t.Fatalf("Rig Studio compact target override was accepted: %v, %s", failed, text)
	}
}

func TestRigStudioFSConfinementAndNonAllowlistedTools(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	parent := t.TempDir()
	pack := filepath.Join(parent, "pack")
	outside := filepath.Join(parent, "outside.txt")
	if err := os.MkdirAll(filepath.Join(pack, "clips-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("top-secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "clips-v2", "wave.clip2.json"), []byte(`{"key":"wave","duration":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(pack, "leak-link.txt")); err != nil {
		t.Fatal(err)
	}

	s := NewServer(pack, "test")
	key := mintCompanionTestKey(t, s, pack, CompanionRoleRigStudio)

	// Allowed read/list/grep/write/edit inside pack root.
	if text, failed := rigStudioCallTool(t, s, "fs.list", map[string]any{"session_key": key, "path": "."}); failed || !strings.Contains(text, "clips-v2/") {
		t.Fatalf("fs.list = %v, %s", failed, text)
	}
	if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"session_key": key, "path": "clips-v2/wave.clip2.json"}); failed || !strings.Contains(text, `"key":"wave"`) {
		t.Fatalf("fs.read = %v, %s", failed, text)
	}
	if text, failed := rigStudioCallTool(t, s, "fs.grep", map[string]any{"session_key": key, "path": ".", "pattern": "wave"}); failed || !strings.Contains(text, "wave.clip2.json") {
		t.Fatalf("fs.grep = %v, %s", failed, text)
	}
	// Symbol search stays outside the Studio toolset: the call is refused.
	if _, failed := rigStudioCallTool(t, s, "code.symbols", map[string]any{"session_key": key, "path": ".", "pattern": "wave"}); !failed {
		t.Fatal("code.symbols in Rig Studio session was not refused")
	}
	if text, failed := rigStudioCallTool(t, s, "fs.edit", map[string]any{
		"session_key": key,
		"path":        "clips-v2/wave.clip2.json",
		"edits":       []map[string]string{{"oldText": `"duration":1`, "newText": `"duration":2`}},
	}); failed || !strings.Contains(text, `"duration":2`) {
		t.Fatalf("fs.edit = %v, %s", failed, text)
	}
	if data, err := os.ReadFile(filepath.Join(pack, "clips-v2", "wave.clip2.json")); err != nil || !strings.Contains(string(data), `"duration":2`) {
		t.Fatalf("fs.edit target = %q, %v", data, err)
	}
	if text, failed := rigStudioCallTool(t, s, "fs.write", map[string]any{
		"session_key": key,
		"path":        "clips-v2/nod.clip2.json",
		"content":     `{"key":"nod"}`,
	}); failed {
		t.Fatalf("fs.write = %v, %s", failed, text)
	}

	// Verify durable FileWriteSession binding (werk) also works with omitted session_key
	// (via hosted session env) and stays confined to pack root.
	recorded := 0
	werkSrv := NewServerWithOptions(ServerOptions{
		Root: pack, Version: "test", Conversation: wsmailbox.ReplyID(key), ExecCutover: wsagent.BackendWerk,
		Env:        []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key},
		FileWrites: &FileWriteSession{Root: pack, Cwd: pack, Authority: wsfs.AuthorityWorkdirWrite, Record: func(context.Context, FileWriteCall) error { recorded++; return nil }},
	})
	if text, failed := rigStudioCallTool(t, werkSrv, "fs.read", map[string]any{"path": "clips-v2/wave.clip2.json"}); failed || !strings.Contains(text, `"key":"wave"`) {
		t.Fatalf("werk Studio omitted-key fs.read = %v, %s", failed, text)
	}
	body, err := json.Marshal(map[string]any{
		"name":      "fs.write",
		"arguments": map[string]any{"path": "clips-v2/werk.clip2.json", "content": `{"key":"werk"}`},
		"_meta":     map[string]string{mcpframe.ToolCallIDMeta: "werk-call-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := werkSrv.callTool(context.Background(), request{ID: json.RawMessage("2"), Method: "tools/call", Params: body})
	raw, _ := json.Marshal(resp)
	if resp.Error != nil || toolIsError(t, string(raw)) || recorded != 1 {
		t.Fatalf("werk Studio fs.write failed: resp=%s recorded=%d", raw, recorded)
	}
	// Root directory write with durable FileWrites must still be rejected.
	rootBody, _ := json.Marshal(map[string]any{
		"name":      "fs.write",
		"arguments": map[string]any{"path": ".", "content": "x"},
		"_meta":     map[string]string{mcpframe.ToolCallIDMeta: "werk-call-2"},
	})
	rootResp := werkSrv.callTool(context.Background(), request{ID: json.RawMessage("3"), Method: "tools/call", Params: rootBody})
	rootRaw, _ := json.Marshal(rootResp)
	if !toolIsError(t, string(rootRaw)) || recorded != 1 {
		t.Fatalf("werk Studio root write not rejected: %s recorded=%d", rootRaw, recorded)
	}
	// fs.edit through the durable FileWrites binding records once and edits the pack file.
	editBody, _ := json.Marshal(map[string]any{
		"name":      "fs.edit",
		"arguments": map[string]any{"path": "clips-v2/werk.clip2.json", "edits": []map[string]string{{"oldText": `"werk"`, "newText": `"werk2"`}}},
		"_meta":     map[string]string{mcpframe.ToolCallIDMeta: "werk-call-3"},
	})
	editResp := werkSrv.callTool(context.Background(), request{ID: json.RawMessage("4"), Method: "tools/call", Params: editBody})
	editRaw, _ := json.Marshal(editResp)
	if data, err := os.ReadFile(filepath.Join(pack, "clips-v2", "werk.clip2.json")); editResp.Error != nil || toolIsError(t, string(editRaw)) || recorded != 2 || err != nil || !strings.Contains(string(data), `"werk2"`) {
		t.Fatalf("werk Studio fs.edit: resp=%s recorded=%d data=%q err=%v", editRaw, recorded, data, err)
	}
	// A read-only Studio session is refused both fs write tools before any write.
	for _, ro := range []*Server{
		NewServerWithOptions(ServerOptions{
			Root: pack, Version: "test", Conversation: wsmailbox.ReplyID(key),
			Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key, wsagent.EnvPermissionLevel + "=" + string(wsagent.PermissionReadOnly)},
		}),
		NewServerWithOptions(ServerOptions{
			Root: pack, Version: "test", Conversation: wsmailbox.ReplyID(key), ExecCutover: wsagent.BackendWerk,
			Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key},
			FileWrites: &FileWriteSession{Root: pack, Cwd: pack, Authority: wsfs.AuthorityReadOnly,
				CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly },
				Record:           func(context.Context, FileWriteCall) error { recorded++; return nil }},
		}),
	} {
		for _, tc := range []map[string]any{
			{"path": "clips-v2/ro.clip2.json", "content": "{}"},
			{"path": "clips-v2/wave.clip2.json", "edits": []map[string]string{{"oldText": `"duration":2`, "newText": `"duration":3`}}},
		} {
			tool := "fs.write"
			if tc["edits"] != nil {
				tool = "fs.edit"
			}
			if text, failed := rigStudioCallTool(t, ro, tool, tc); !failed {
				t.Fatalf("read-only Studio %s succeeded: %s", tool, text)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(pack, "clips-v2", "ro.clip2.json")); !os.IsNotExist(err) || recorded != 2 {
		t.Fatalf("read-only Studio wrote: err=%v recorded=%d", err, recorded)
	}
	if data, _ := os.ReadFile(filepath.Join(pack, "clips-v2", "wave.clip2.json")); !strings.Contains(string(data), `"duration":2`) {
		t.Fatalf("read-only Studio edited: %q", data)
	}

	// Path traversals, external absolute paths, external symlinks, and pack-root writes must fail closed.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"fs.read", map[string]any{"session_key": key, "path": "../outside.txt"}},
		{"fs.read", map[string]any{"session_key": key, "path": outside}},
		{"fs.read", map[string]any{"session_key": key, "path": "leak-link.txt"}},
		{"fs.list", map[string]any{"session_key": key, "path": ".."}},
		{"fs.list", map[string]any{"session_key": key, "path": parent}},
		{"fs.grep", map[string]any{"session_key": key, "path": "..", "pattern": "top-secret"}},
		{"fs.grep", map[string]any{"session_key": key, "path": parent, "pattern": "top-secret"}},
		{"fs.write", map[string]any{"session_key": key, "path": "../escape.txt", "content": "x"}},
		{"fs.write", map[string]any{"session_key": key, "path": outside, "content": "x"}},
		{"fs.write", map[string]any{"session_key": key, "path": "leak-link.txt", "content": "x"}},
		{"fs.write", map[string]any{"session_key": key, "path": ".", "content": "x"}},
		{"fs.write", map[string]any{"session_key": key, "path": pack, "content": "x"}},
		{"fs.edit", map[string]any{"session_key": key, "path": ".", "edits": []map[string]string{{"oldText": "a", "newText": "b"}}}},
		{"fs.edit", map[string]any{"session_key": key, "path": "../outside.txt", "edits": []map[string]string{{"oldText": "top", "newText": "bot"}}}},
	} {
		if text, failed := rigStudioCallTool(t, s, tc.tool, tc.args); !failed {
			t.Fatalf("%s(%v) unexpectedly succeeded: %s", tc.tool, tc.args["path"], text)
		}
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "top-secret\n" {
		t.Fatalf("outside file mutated: %q, %v", data, err)
	}

	// Non-allowlisted MCP tools must fail closed.
	for _, tool := range []string{"exec.shell", "exec.run", "git.status", "git.commit", "agent.spawn", "tickets.query", "call"} {
		if text, failed := rigStudioCallTool(t, s, tool, map[string]any{"session_key": key}); !failed {
			t.Fatalf("non-allowlisted tool %s unexpectedly succeeded: %s", tool, text)
		}
	}
}
