package wsfs

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestCwdDiagnosticOutsideWriteNamesBothBases pins the split-session
// outside-worktree write diagnostic: the preserved tested substring stays,
// both bases are named, and the recovery (worktree for a Git checkout, a
// write grant otherwise) appears exactly once.
func TestCwdDiagnosticOutsideWriteNamesBothBases(t *testing.T) {
	root := newTree(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "w.txt")

	for _, f := range []*Files{
		{Root: root, Cwd: filepath.Join(root, "src"), Authority: AuthorityWorkdirWrite},
		{Root: root, Cwd: outside, Authority: AuthorityWorkdirWrite},
	} {
		_, class, err := f.ClassifyWrite(target)
		if class != WriteTargetOutside || err == nil {
			t.Fatalf("classify outside: class %v, err %v", class, err)
		}
		msg := err.Error()
		for _, want := range []string{
			"is outside the session's worktree; workdir-write may write inside it only",
			"session root: " + root,
			"cwd: " + f.Cwd,
			"worktree: " + f.Cwd,
			"agent.grant",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("diagnostic %q missing %q", msg, want)
			}
		}
		if n := strings.Count(msg, "agent.grant"); n != 1 {
			t.Errorf("agent.grant hint appears %d times in %q", n, msg)
		}
		if _, err := call(t, f, "write", map[string]any{"path": target, "content": "no"}); err == nil || !strings.Contains(err.Error(), "session root: "+root) {
			t.Errorf("write diagnostic = %v", err)
		}
	}
}

// TestCwdDiagnosticSameRootOutsideWriteUnchanged pins the legacy
// single-root diagnostic: with cwd == root (including a trailing-separator
// spelling) no dual-base suffix is appended.
func TestCwdDiagnosticSameRootOutsideWriteUnchanged(t *testing.T) {
	root := newTree(t)
	target := filepath.Join(t.TempDir(), "w.txt")
	for _, cwd := range []string{root, root + string(filepath.Separator)} {
		f := &Files{Root: root, Cwd: cwd, Authority: AuthorityWorkdirWrite}
		_, _, err := f.ClassifyWrite(target)
		if err == nil || !strings.Contains(err.Error(), "outside the session's worktree") {
			t.Fatalf("cwd %q: err = %v", cwd, err)
		}
		if strings.Contains(err.Error(), "session root: ") {
			t.Errorf("cwd %q: same-root diagnostic gained a dual-base suffix: %v", cwd, err)
		}
	}
}
