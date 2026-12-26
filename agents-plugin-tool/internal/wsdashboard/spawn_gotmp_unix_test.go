//go:build !windows

package wsdashboard

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestSpawnEnvironmentDaemonDropsInheritedGoTmp(t *testing.T) {
	// Temporary paths precede the synthetic GOTMPDIR.
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing-daemon")
	for value, kept := range map[string]bool{"/tmp/ws-gotmp-0123456789ab/exec_a": false, "/tmp/user-gotmp": true} {
		t.Setenv("GOTMPDIR", value)
		cmd, err := startDetachedWithPipes(missing, nil, dir, nil, nil, detachCold, "WS_GOTMP_EXTRA=1")
		if err == nil {
			t.Fatal("missing executable started")
		}
		if slices.Contains(cmd.Env, "GOTMPDIR="+value) != kept {
			t.Errorf("daemon GOTMPDIR for %q: want kept=%t", value, kept)
		}
		if !slices.Contains(cmd.Env, "PWD="+dir) || !slices.Contains(cmd.Env, "WS_GOTMP_EXTRA=1") {
			t.Error("lost PWD or the extra entry")
		}
	}
}
