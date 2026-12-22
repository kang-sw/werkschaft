package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func canonicalForDiagnostic(t *testing.T, path string) string {
	t.Helper()
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// TestFileWriteToolsCwdDiagnosticAbsoluteOutside pins the absolute
// outside-root write diagnostic through the tool surface: a split session
// (cwd below root) names both bases and the recovery once, while a
// same-root session keeps the single-root message.
func TestFileWriteToolsCwdDiagnosticAbsoluteOutside(t *testing.T) {
	t.Parallel()

	root, outside := t.TempDir(), t.TempDir()
	cwd := filepath.Join(root, "sub")
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "escaped")
	newServer := func(bindingCwd string) *Server {
		binding := &FileWriteSession{Root: root, Cwd: bindingCwd, Authority: wsfs.AuthorityWorkdirWrite}
		return NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{}, Conversation: "bound", ExecCutover: wsagent.BackendWerk, FileWrites: binding})
	}

	text, failed := rawCorrelatedToolCall(t, newServer(cwd), "fs.write", "diag", map[string]any{"path": target, "content": "forbidden"})
	if !failed {
		t.Fatalf("split-session outside write succeeded: %s", text)
	}
	for _, want := range []string{
		"outside the session's worktree",
		"session root: " + filepath.Clean(root),
		"cwd: " + cwd,
		"worktree: " + cwd,
		"agent.grant",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("split diagnostic %q missing %q", text, want)
		}
	}
	if n := strings.Count(text, "agent.grant"); n != 1 {
		t.Errorf("agent.grant hint appears %d times in %q", n, text)
	}

	text, failed = rawCorrelatedToolCall(t, newServer(root), "fs.write", "diag", map[string]any{"path": target, "content": "forbidden"})
	if !failed || !strings.Contains(text, "outside the session's worktree") {
		t.Fatalf("same-root outside write = %v, %s", failed, text)
	}
	if strings.Contains(text, "session root: ") {
		t.Errorf("same-root diagnostic gained a dual-base suffix: %q", text)
	}
}

// TestHostedExecLaunchCwdDiagnostic pins the local hosted exec refusals
// (run, locked, writable shell) naming both bases with the recovery hint
// exactly once, before any launch.
func TestHostedExecLaunchCwdDiagnostic(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}
	fx := newHostedExecFixture(t, 10*time.Second)
	outside := t.TempDir()
	wantRoot := canonicalForDiagnostic(t, fx.root)
	wantCwd := canonicalForDiagnostic(t, outside)

	cases := []struct {
		name string
		args map[string]any
	}{
		{"exec.run", map[string]any{"exe": "printf", "args": []string{"hi"}, "cwd": outside}},
		{"exec.locked", map[string]any{"exe": "echo", "cwd": outside}},
		{"exec.shell", map[string]any{"cmd": "echo hi", "cwd": outside}},
	}
	for _, tc := range cases {
		text, failed := fx.call(tc.name, tc.args)
		if !failed {
			t.Errorf("%s with an external cwd succeeded: %s", tc.name, text)
			continue
		}
		for _, want := range []string{
			"session root: " + wantRoot,
			"cwd: " + wantCwd,
			"worktree: " + wantCwd,
			"agent.grant extra_paths",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s diagnostic %q missing %q", tc.name, text, want)
			}
		}
		if n := strings.Count(text, "agent.grant"); n != 1 {
			t.Errorf("%s: agent.grant hint appears %d times in %q", tc.name, n, text)
		}
	}
}
