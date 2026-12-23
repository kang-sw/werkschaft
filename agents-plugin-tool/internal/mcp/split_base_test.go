package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func splitBaseCallTool(t *testing.T, s *Server, name string, arguments map[string]any) response {
	t.Helper()
	body, err := json.Marshal(map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		t.Fatal(err)
	}
	return s.callTool(context.Background(), request{ID: json.RawMessage("41"), Method: "tools/call", Params: body})
}

func splitBaseResponseText(t *testing.T, resp response) string {
	t.Helper()
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	return toolText(t, string(raw))
}

func TestSplitBaseIsSplitCanonicalEquality(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		root, cwd string
		wantSplit bool
	}{
		{"identical", root, root, false},
		{"trailing separator", root, root + string(filepath.Separator), false},
		{"dot segment", root, filepath.Join(root, "."), false},
		{"cleaned missing tail", root, filepath.Join(root, "missing", ".."), false},
		{"subdirectory", root, sub, true},
		{"missing subdirectory", root, filepath.Join(root, "missing"), true},
		{"empty cwd fails open", root, "", false},
		{"empty root fails open", "", sub, false},
	}
	for _, tc := range cases {
		if got := splitBaseIsSplit(tc.root, tc.cwd); got != tc.wantSplit {
			t.Errorf("%s: splitBaseIsSplit(%q, %q) = %v, want %v", tc.name, tc.root, tc.cwd, got, tc.wantSplit)
		}
	}
	link := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-link")
	if err := os.Symlink(root, link); err == nil {
		if splitBaseIsSplit(root, link) {
			t.Errorf("symlink spelling of root: split = true, want false (link %q)", link)
		}
		if splitBaseIsSplit(link, root+string(filepath.Separator)) {
			t.Errorf("symlink root vs trailing-separator cwd: split = true, want false")
		}
	}
}

func TestSplitBaseRefusalTextMatrix(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}})
	entry := sessionEntry{root: root, cwd: sub}
	rigEntry := sessionEntry{root: root, cwd: sub, companionRole: CompanionRoleRigStudio}
	abs := filepath.Join(root, "file.txt")

	cases := []struct {
		name  string
		tool  string
		args  map[string]any
		entry sessionEntry
		found bool
		retry string // required retry phrase suffix; "" means no refusal
	}{
		{"fs.read relative", "fs.read", map[string]any{"path": "file.txt"}, entry, true, "absolute path"},
		{"fs.read absolute", "fs.read", map[string]any{"path": abs}, entry, true, ""},
		{"fs.read omitted falls through", "fs.read", map[string]any{}, entry, true, ""},
		{"fs.read malformed falls through", "fs.read", map[string]any{"path": 42}, entry, true, ""},
		{"fs.list relative", "fs.list", map[string]any{"path": "."}, entry, true, "absolute path"},
		{"fs.grep relative", "fs.grep", map[string]any{"path": "sub"}, entry, true, "absolute path"},
		{"fs.glob omitted", "fs.glob", map[string]any{}, entry, true, "absolute path"},
		{"fs.glob empty", "fs.glob", map[string]any{"path": ""}, entry, true, "absolute path"},
		{"fs.glob relative", "fs.glob", map[string]any{"path": "sub"}, entry, true, "absolute path"},
		{"fs.glob absolute", "fs.glob", map[string]any{"path": root}, entry, true, ""},
		{"fs.write relative", "fs.write", map[string]any{"path": "x.txt", "content": "y"}, entry, true, "absolute path"},
		{"fs.edit relative", "fs.edit", map[string]any{"path": "x.txt"}, entry, true, "absolute path"},
		{"fs.write absolute", "fs.write", map[string]any{"path": abs, "content": "y"}, entry, true, ""},
		{"rigstudio pack read excluded", "fs.read", map[string]any{"path": "pack/file.txt"}, rigEntry, true, ""},
		{"exec.shell cwd omitted", "exec.shell", map[string]any{"cmd": "true"}, entry, true, "absolute cwd"},
		{"exec.shell cwd relative", "exec.shell", map[string]any{"cmd": "true", "cwd": "sub"}, entry, true, "absolute cwd"},
		{"exec.shell cwd absolute", "exec.shell", map[string]any{"cmd": "true", "cwd": root}, entry, true, ""},
		{"exec.shell legacy working_dir relative", "exec.shell", map[string]any{"command": "true", "working_dir": "sub"}, entry, true, "absolute working_dir"},
		{"exec.shell legacy working_dir omitted", "exec.shell", map[string]any{"command": "true"}, entry, true, "absolute working_dir"},
		{"exec.shell legacy working_dir absolute", "exec.shell", map[string]any{"command": "true", "working_dir": root}, entry, true, ""},
		{"exec.shell mixed forms fall through", "exec.shell", map[string]any{"cmd": "true", "command": "true", "cwd": "sub"}, entry, true, ""},
		{"exec.shell remote profile excluded", "exec.shell", map[string]any{"cmd": "true", "cwd": "sub", "profile": "lab"}, entry, true, ""},
		{"exec.shell malformed profile not excluded", "exec.shell", map[string]any{"cmd": "true", "cwd": "sub", "profile": 42}, entry, true, "absolute cwd"},
		{"exec.shell malformed cwd falls through", "exec.shell", map[string]any{"cmd": "true", "cwd": 42}, entry, true, ""},
		{"exec.run cwd omitted", "exec.run", map[string]any{"exe": "true"}, entry, true, "absolute cwd"},
		{"exec.run remote profile excluded", "exec.run", map[string]any{"exe": "true", "cwd": "sub", "profile": "lab"}, entry, true, ""},
		{"exec.run empty profile not excluded", "exec.run", map[string]any{"exe": "true", "cwd": "sub", "profile": ""}, entry, true, "absolute cwd"},
		{"exec.spawn working_dir relative", "exec.spawn", map[string]any{"cmd": "true", "working_dir": "sub"}, entry, true, "absolute working_dir"},
		{"exec.spawn working_dir omitted", "exec.spawn", map[string]any{"cmd": "true"}, entry, true, "absolute working_dir"},
		{"exec.spawn working_dir absolute", "exec.spawn", map[string]any{"cmd": "true", "working_dir": root}, entry, true, ""},
		{"exec.locked local relative", "exec.locked", map[string]any{"cmd": "make", "cwd": "sub"}, entry, true, "absolute cwd"},
		{"exec.locked remote run excluded", "exec.locked", map[string]any{"cmd": "make", "cwd": "sub", "profile": "lab"}, entry, true, ""},
		{"exec.locked remote run explicit excluded", "exec.locked", map[string]any{"cmd": "make", "cwd": "sub", "profile": "lab", "mode": "run"}, entry, true, ""},
		{"exec.locked hold guarded", "exec.locked", map[string]any{"cmd": "make", "cwd": "sub", "profile": "lab", "mode": "hold"}, entry, true, "absolute cwd"},
		{"exec.locked hold omitted cwd guarded", "exec.locked", map[string]any{"cmd": "make", "profile": "lab", "mode": "hold"}, entry, true, "absolute cwd"},
		{"exec.locked malformed mode not excluded", "exec.locked", map[string]any{"cmd": "make", "cwd": "sub", "profile": "lab", "mode": 42}, entry, true, "absolute cwd"},
		{"git excluded", "git.status", map[string]any{"path": "sub"}, entry, true, ""},
		{"agent.spawn excluded", "agent.spawn", map[string]any{"cwd": "sub"}, entry, true, ""},
		{"unknown cwd fails open", "fs.read", map[string]any{"path": "file.txt"}, sessionEntry{root: root}, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := s.splitBaseRefusalText(tc.tool, tc.args, "caller-key", tc.entry, tc.found)
			if tc.retry == "" {
				if got != "" {
					t.Fatalf("refusal = %q, want none", got)
				}
				return
			}
			want := "session root: " + root + "\ncwd: " + sub + "\nRetry with an explicit " + tc.retry + "."
			if got == "" || !strings.Contains(got, want) || !strings.HasPrefix(got, tc.tool+": ") {
				t.Fatalf("refusal = %q, want containing %q with tool prefix", got, want)
			}
		})
	}

	// One exact-text pin: both bases verbatim, single-spaced, unnormalized.
	exact := s.splitBaseRefusalText("fs.read", map[string]any{"path": "file.txt"}, "caller-key", entry, true)
	wantExact := "fs.read: refused in a split session (the session root and cwd differ)\nsession root: " + root + "\ncwd: " + sub + "\nRetry with an explicit absolute path."
	if exact != wantExact {
		t.Fatalf("exact refusal =\n%q\nwant:\n%q", exact, wantExact)
	}
}

func TestSplitBaseRootsResolutionPrecedence(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	helloCwd := filepath.Join(root, "hello")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(helloCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	equalEntry := sessionEntry{root: root, cwd: root}
	splitEntry := sessionEntry{root: root, cwd: sub}
	relRead := map[string]any{"path": "file.txt"}

	// Keyless on a hello-bound connection: server root vs hello cwd.
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, ConnectionCwd: helloCwd})
	if got := s.splitBaseRefusalText("fs.read", relRead, "", sessionEntry{}, false); !strings.Contains(got, "cwd: "+helloCwd) {
		t.Fatalf("keyless hello refusal = %q, want hello cwd", got)
	}
	// Keyless with no bound source at all: fail open.
	plain := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}})
	if got := plain.splitBaseRefusalText("fs.read", relRead, "", sessionEntry{}, false); got != "" {
		t.Fatalf("keyless unbound refusal = %q, want fail-open", got)
	}
	// Unknown explicit key: no connection fallback even when hello is split.
	if got := s.splitBaseRefusalText("fs.read", relRead, "unknown-key", sessionEntry{}, false); got != "" {
		t.Fatalf("unknown-key refusal = %q, want fail-open", got)
	}

	// Authenticated keyless binding: FileWriteSession cwd beats hello cwd.
	bound := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", Env: []string{}, Conversation: "bound", ConnectionCwd: helloCwd,
		FileWrites: &FileWriteSession{Root: root, Cwd: sub, Authority: wsfs.AuthorityWorkdirWrite},
	})
	if got := bound.splitBaseRefusalText("fs.read", relRead, "", sessionEntry{}, false); !strings.Contains(got, "\ncwd: "+sub+"\n") {
		t.Fatalf("keyless binding refusal = %q, want binding cwd", got)
	}
	if got := bound.splitBaseRefusalText("fs.read", relRead, "unknown-key", sessionEntry{}, false); got != "" {
		t.Fatalf("unknown-key on bound connection = %q, want fail-open", got)
	}

	// Matching known caller: connection cwd beats its own entry cwd.
	const connKey = "conn-key-for-test"
	matching := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test",
		Env:           []string{wsagent.EnvAgentSessionKey + "=" + connKey},
		ConnectionCwd: helloCwd,
	})
	if got := matching.splitBaseRefusalText("fs.read", relRead, connKey, equalEntry, true); !strings.Contains(got, "\ncwd: "+helloCwd+"\n") {
		t.Fatalf("matching caller refusal = %q, want hello cwd over entry", got)
	}
	// Non-matching known caller: only its entry counts.
	if got := matching.splitBaseRefusalText("fs.read", relRead, "other-key", equalEntry, true); got != "" {
		t.Fatalf("non-matching caller refusal = %q, want none (entry cwd == root)", got)
	}
	if got := matching.splitBaseRefusalText("fs.read", relRead, "other-key", splitEntry, true); !strings.Contains(got, "\ncwd: "+sub+"\n") {
		t.Fatalf("non-matching split entry refusal = %q, want entry cwd", got)
	}
}

func TestSplitBaseDispatchKnownKeyPrecedenceAndMarker(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	helloCwd := t.TempDir()
	for _, dir := range []string{sub, helloCwd} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cache := t.TempDir()
	cacheEnv := []string{wsstate.EnvCacheHome + "=" + cache}
	pre := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: cacheEnv})
	connKey, err := pre.sessions.mintCwd(root, roleLead, "", root)
	if err != nil {
		t.Fatal(err)
	}
	splitKey, err := pre.sessions.mintCwd(root, roleLead, "", sub)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := pre.sessions.mintCwd(root, roleLead, "", root)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test", ConnectionCwd: helloCwd,
		Env: append(append([]string{}, cacheEnv...), wsagent.EnvAgentSessionKey+"="+connKey),
	})

	advertised := s.connectionDescriptor().aliases.advertised("exec.shell")
	resp := splitBaseCallTool(t, s, advertised, map[string]any{"session_key": splitKey, "cmd": "true"})
	text := splitBaseResponseText(t, resp)
	if resp.splitBaseRefusal == "" || resp.splitBaseRefusal != text {
		t.Fatalf("alias split refusal marker = %q, text = %q, want verbatim marker", resp.splitBaseRefusal, text)
	}
	if !strings.Contains(text, "session root: "+root+"\ncwd: "+sub+"\nRetry with an explicit absolute cwd.") {
		t.Fatalf("entry-cwd refusal = %q", text)
	}

	// The connection's own key resolves cwd from the hello source.
	resp = splitBaseCallTool(t, s, "exec.shell", map[string]any{"session_key": connKey, "cmd": "true"})
	text = splitBaseResponseText(t, resp)
	if !strings.Contains(text, "\ncwd: "+helloCwd+"\n") {
		t.Fatalf("matching-key refusal = %q, want hello cwd", text)
	}

	// A different known key is judged by its own entry only.
	resp = splitBaseCallTool(t, s, "exec.shell", map[string]any{"session_key": otherKey, "cmd": "true"})
	if resp.splitBaseRefusal != "" {
		t.Fatalf("non-matching refusal marker = %q, want none; text = %q", resp.splitBaseRefusal, splitBaseResponseText(t, resp))
	}
	// An explicit unknown key never falls back to the connection sources.
	resp = splitBaseCallTool(t, s, "exec.shell", map[string]any{"session_key": "unknown-key", "cmd": "true"})
	if resp.splitBaseRefusal != "" {
		t.Fatalf("unknown-key refusal marker = %q, want none", resp.splitBaseRefusal)
	}
	// Absolute cwd passes the guard (the handler may still refuse).
	resp = splitBaseCallTool(t, s, "exec.shell", map[string]any{"session_key": splitKey, "cmd": "true", "cwd": root})
	if resp.splitBaseRefusal != "" {
		t.Fatalf("absolute cwd refusal marker = %q, want none", resp.splitBaseRefusal)
	}
}

func TestSplitBaseDispatchNoEffectsFileWrite(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	recorded := 0
	binding := &FileWriteSession{Root: root, Cwd: sub, Authority: wsfs.AuthorityWorkdirWrite}
	binding.Record = func(context.Context, FileWriteCall) error {
		recorded++
		return nil
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: binding})
	body, err := json.Marshal(map[string]any{
		"name": "fs.write", "arguments": map[string]any{"path": "escape.txt", "content": "x"},
		"_meta": map[string]string{mcpframe.ToolCallIDMeta: "split-call"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := s.callTool(context.Background(), request{ID: json.RawMessage("42"), Method: "tools/call", Params: body})
	text := splitBaseResponseText(t, resp)
	if resp.splitBaseRefusal != text || !strings.Contains(text, "session root: "+root) || !strings.Contains(text, "cwd: "+sub) {
		t.Fatalf("relative write refusal = %q (marker %q)", text, resp.splitBaseRefusal)
	}
	if recorded != 0 {
		t.Fatalf("Record calls = %d, want 0 (refusal precedes recording/approval)", recorded)
	}
	for _, candidate := range []string{filepath.Join(root, "escape.txt"), filepath.Join(sub, "escape.txt")} {
		if _, err := os.Stat(candidate); !os.IsNotExist(err) {
			t.Fatalf("refused write left %q (stat err %v)", candidate, err)
		}
	}
	// The absolute retry records and writes exactly once.
	target := filepath.Join(sub, "escape.txt")
	if text, failed := rawCorrelatedToolCall(t, s, "fs.write", "split-call", map[string]any{"path": target, "content": "x"}); failed {
		t.Fatalf("absolute write failed: %s", text)
	}
	if recorded != 1 {
		t.Fatalf("Record calls after absolute retry = %d, want 1", recorded)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "x" {
		t.Fatalf("absolute write target = %q, %v", data, err)
	}
}

func TestSplitBaseSchemaOnlyBypass(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	s := newCallTestServerWithEnv(root, []string{wsstate.EnvCacheHome + "=" + cache})
	// Admit direct fs.read discovery for this role so the call reaches
	// the schemaOnly return instead of the fs-read admission refusal.
	s.conversation, s.execCutover = "bound", wsagent.BackendWerk
	splitKey, err := s.sessions.mintCwd(root, roleLead, "", sub)
	if err != nil {
		t.Fatal(err)
	}
	resp := splitBaseCallTool(t, s, "call", map[string]any{"tool": "fs.read", "session_key": splitKey})
	text := splitBaseResponseText(t, resp)
	if resp.splitBaseRefusal != "" || strings.Contains(text, "session root:") {
		t.Fatalf("schemaOnly discovery = %q (marker %q), want open discovery", text, resp.splitBaseRefusal)
	}
	if !strings.Contains(text, "inputSchema") {
		t.Fatalf("schemaOnly discovery text = %q, want a schema", text)
	}
}
