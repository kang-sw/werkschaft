package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestExecLockedRemoteArguments(t *testing.T) {
	t.Setenv(wsconfig.EnvConfigHome, t.TempDir())
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	profiles := "{\"builder\":{\"host\":\"build-host\",\"remote_root\":\"/build\"}}"
	body, _ := json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{"exec.lock_profiles": profiles}})
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"unknown", map[string]any{"exe": "remote", "profile": "missing"}, "unknown remote profile"},
		{"invalid", map[string]any{"exe": "remote", "profile": "../bad"}, "invalid profile name"},
		{"sync local", map[string]any{"exe": "remote", "sync_dirs": []string{"src"}}, "requires a remote profile"},
		{"fetch local", map[string]any{"exe": "remote", "fetch_paths": []string{"out"}}, "requires a remote profile"},
		{"traversal", map[string]any{"exe": "remote", "profile": "builder", "sync_dirs": []string{"../src"}}, "relative"},
		{"absolute", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"/out"}}, "relative"},
		{"windows absolute", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"C:/out"}}, "relative"},
		{"bad array", map[string]any{"exe": "remote", "profile": "builder", "sync_dirs": []any{7}}, "string array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lockedLaunchSpec(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v want %s", err, tc.want)
			}
		})
	}
	spec, err := lockedLaunchSpec(map[string]any{"exe": "target-only", "profile": "builder", "sync_dirs": []any{"src"}, "fetch_paths": []string{"out/bin"}})
	if err != nil || spec.Profile != "builder" || len(spec.Sync) != 1 || len(spec.Fetch) != 1 {
		t.Fatalf("%+v %v", spec, err)
	}
	root := t.TempDir()
	s := NewServer(root, "test")
	_, err = s.remoteLockedLaunch("lead", "exec.locked", root, t.TempDir(), map[string]any{"cmd": "target-command"}, nil, spec, false, execjob.Reach{})
	if err == nil {
		t.Fatal("accepted outside cwd")
	}
	sub := filepath.Join(root, "src")
	if err = os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	req, err := s.remoteLockedLaunch("lead", "exec.locked", root, "src", map[string]any{"cmd": "target-command \"$PATH\""}, nil, spec, false, execjob.Reach{})
	if err != nil || len(req.Argv) != 1 || req.Argv[0] != "target-command \"$PATH\"" || !req.Lock.Shell {
		t.Fatalf("%+v %v", req, err)
	}
	for _, tool := range tools() {
		if tool["name"] == "exec.locked" {
			raw, _ := json.Marshal(tool)
			if len(raw) > 1900 {
				t.Fatalf("tool schema %d B exceeds cap", len(raw))
			}
			if strings.Contains(string(raw), "reserved") {
				t.Fatal("stale reserved fields")
			}
		}
	}
}
