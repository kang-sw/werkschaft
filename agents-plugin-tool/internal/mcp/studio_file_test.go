package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestStudioFileTools(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	pack := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewServer(pack, "test")
	key := mintCompanionTestKey(t, s, pack, CompanionRoleRigStudio)
	s = NewServerWithOptions(ServerOptions{Root: pack, Version: "test", Conversation: wsmailbox.ReplyID(key), Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key}})
	call := func(tool string, args map[string]any, fail bool) {
		t.Helper()

		text, failed := rigStudioCallTool(t, s, tool, args)
		if failed != fail {
			t.Fatalf("%s %v: failed=%v text=%s", tool, args, failed, text)
		}
	}
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(pack, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "a")
	call(studioFileRenameTool, map[string]any{"from": "a", "to": "b"}, false)
	write("a", "new")
	call(studioFileRenameTool, map[string]any{"from": "a", "to": "b"}, true)
	if data, _ := os.ReadFile(filepath.Join(pack, "b")); string(data) != "a" {
		t.Fatal("collision changed destination")
	}
	call(studioFileRenameTool, map[string]any{"from": "a", "to": "b", "overwrite": true}, false)
	if data, _ := os.ReadFile(filepath.Join(pack, "b")); string(data) != "new" {
		t.Fatal("overwrite failed")
	}
	call(studioFileDeleteTool, map[string]any{"path": "b"}, false)
	if _, err := os.Stat(filepath.Join(pack, "b")); !os.IsNotExist(err) {
		t.Fatal("delete failed", err)
	}
	write("a", "a")
	if err := os.Mkdir(filepath.Join(pack, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".", pack, "..", "dir/../a", outside, "dir"} {
		call(studioFileDeleteTool, map[string]any{"path": path}, true)
		call(studioFileRenameTool, map[string]any{"from": path, "to": "dest"}, true)
		call(studioFileRenameTool, map[string]any{"from": "a", "to": path, "overwrite": true}, true)
	}
	call(studioFileRenameTool, map[string]any{"from": "a", "to": "missing/dest"}, true)
	for _, link := range []struct{ name, target string }{{"external", outside}, {"dangling", outside + "missing"}, {"internal", filepath.Join(pack, "a")}} {
		if err := os.Symlink(link.target, filepath.Join(pack, link.name)); err != nil {
			t.Log("symlink unavailable:", err)
			continue
		}
		call(studioFileDeleteTool, map[string]any{"path": link.name}, true)
		call(studioFileRenameTool, map[string]any{"from": link.name, "to": "dest"}, true)
		call(studioFileRenameTool, map[string]any{"from": "a", "to": link.name, "overwrite": true}, true)
	}
	for _, ro := range []*Server{
		NewServerWithOptions(ServerOptions{Root: pack, Version: "test", Conversation: wsmailbox.ReplyID(key), Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key, wsagent.EnvPermissionLevel + "=" + string(wsagent.PermissionReadOnly)}}),
		NewServerWithOptions(ServerOptions{Root: pack, Version: "test", Conversation: wsmailbox.ReplyID(key), Env: []string{wsagent.EnvHostedSession + "=1", wsagent.EnvHostedSessionKey + "=" + key}, FileWrites: &FileWriteSession{Authority: wsfs.AuthorityReadOnly}}),
	} {
		for _, tool := range []string{studioFileDeleteTool, studioFileRenameTool} {
			args := map[string]any{"path": "a"}
			if tool == studioFileRenameTool {
				args = map[string]any{"from": "a", "to": "dest"}
			}
			if text, failed := rigStudioCallTool(t, ro, tool, args); !failed {
				t.Fatalf("read-only mutation: %s", text)
			}
		}
	}
	if data, _ := os.ReadFile(outside); string(data) != "safe" {
		t.Fatal("outside file changed")
	}
}
