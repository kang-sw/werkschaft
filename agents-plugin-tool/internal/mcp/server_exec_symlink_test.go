package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWritableExecShellWorkingDirAlias(t *testing.T) {
	fx := newHostedExecFixture(t, time.Second)
	root, err := filepath.EvalSymlinks(fx.root)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, args := range []map[string]any{
		{"cmd": "echo alias-ok", "cwd": filepath.Join(alias, "sub")},
		{"command": "echo alias-ok", "working_dir": filepath.Join(alias, "sub")},
	} {
		out, failed := fx.call("exec.shell", args)
		if failed || !strings.Contains(out, "alias-ok") {
			t.Fatalf("exec.shell: failed=%v %s", failed, out)
		}
	}
}
