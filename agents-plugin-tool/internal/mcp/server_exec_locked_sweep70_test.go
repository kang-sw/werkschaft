package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func setupSweep70RemoteProfiles(t *testing.T, rawProfiles string) {
	t.Helper()
	t.Setenv(wsconfig.EnvConfigHome, t.TempDir())
	path, err := wsconfig.GlobalPath(wsconfig.Options{})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"overrides":      map[string]string{"exec.lock_profiles": rawProfiles},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLockedLaunchSpecTimeoutPresenceAndReservedLocalProfile(t *testing.T) {
	setupSweep70RemoteProfiles(t, `{"win":{"host":"win-host","remote_root":"C:/work","os_hint":"windows","default_timeout_sec":30}}`)

	omitted, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": "win"})
	if err != nil || omitted.TimeoutSet || omitted.TimeoutSec != 0 {
		t.Fatalf("omitted timeout: spec=%+v err=%v", omitted, err)
	}
	zero, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": "win", "timeout_sec": float64(0)})
	if err != nil || !zero.TimeoutSet || zero.TimeoutSec != 0 {
		t.Fatalf("explicit zero timeout: spec=%+v err=%v", zero, err)
	}
	explicit, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": "win", "timeout_sec": float64(15)})
	if err != nil || !explicit.TimeoutSet || explicit.TimeoutSec != 15 {
		t.Fatalf("explicit timeout: spec=%+v err=%v", explicit, err)
	}

	for _, reserved := range []string{"local", "Local", "LOCAL"} {
		if _, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": reserved}); err == nil {
			t.Fatalf("lockedLaunchSpec accepted reserved profile %q", reserved)
		}
	}
}

func TestRemoteLockedLaunchRefusesAllReadOnlyAndSyncFetch(t *testing.T) {
	setupSweep70RemoteProfiles(t, `{"win":{"host":"win-host","remote_root":"C:/work","os_hint":"windows","default_timeout_sec":30}}`)
	root := t.TempDir()
	mustWrite(t, root, "input.txt", "b\na\n")

	for _, harness := range []string{"codex", "claude"} {
		t.Run(harness, func(t *testing.T) {
			env := execjob.OverlayEnv(os.Environ(), map[string]string{wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly)})
			worker := NewServerWithOptions(ServerOptions{
				Root:         root,
				Version:      "test",
				Env:          env,
				Harness:      harness,
				Conversation: "worker",
				ExecCutover:  harness,
				Exec:         func() *execjob.Hosted { return new(execjob.Hosted) },
			})
			key, _ := parseLoginResponse(t, callLogin(t, worker, 900070, root, nil))

			cases := []struct {
				name string
				args map[string]any
				want string
			}{
				{
					name: "fetch_paths_refused",
					args: map[string]any{"exe": "git", "args": []any{"status"}, "profile": "win", "fetch_paths": []any{"out"}},
					want: "fetch_paths",
				},
				{
					name: "sync_dirs_refused",
					args: map[string]any{"exe": "git", "args": []any{"status"}, "profile": "win", "sync_dirs": []any{"src"}},
					want: "sync_dirs",
				},
				{
					name: "windows_sort_slash_O_exe_refused_on_unix_controller",
					args: map[string]any{"exe": "sort", "args": []any{"input.txt", "/O", "pwned.txt"}, "profile": "win"},
					want: "read-only",
				},
				{
					name: "windows_sort_slash_O_shell_refused_on_unix_controller",
					args: map[string]any{"cmd": "sort input.txt /O pwned.txt", "profile": "win"},
					want: "read-only",
				},
				{
					name: "env_override_refused",
					args: map[string]any{"exe": "git", "args": []any{"status"}, "profile": "win", "env": map[string]any{"GIT_PAGER": "sh"}},
					want: "environment override",
				},
				{
					name: "all_remote_readonly_refused_exe",
					args: map[string]any{"exe": "git", "args": []any{"status", "--short"}, "profile": "win"},
					want: "remote exec.locked",
				},
				{
					name: "all_remote_readonly_refused_shell",
					args: map[string]any{"cmd": "git status --short", "profile": "win"},
					want: "remote exec.locked",
				},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					out, bad := callExecTool(t, worker, key, "exec.locked", tc.args)
					if !bad || !strings.Contains(out, tc.want) {
						t.Fatalf("got bad=%v out=%q want=%q", bad, out, tc.want)
					}
					spec, err := lockedLaunchSpec(tc.args)
					if err != nil {
						t.Fatal(err)
					}
					overlay := stringMapArgument(tc.args["env"])
					_, err = worker.remoteLockedLaunch("worker", "exec.locked", root, "", tc.args, overlay, spec, true, execjob.Reach{})
					var refusal *execjob.ErrReadOnlyLaunch
					if !errors.As(err, &refusal) || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("remoteLockedLaunch err=%v want=%q", err, tc.want)
					}
				})
			}
			if _, err := os.Stat(filepath.Join(root, "pwned.txt")); !os.IsNotExist(err) {
				t.Fatalf("refused sort created pwned.txt: %v", err)
			}
		})
	}
}

func TestRemoteLockedLaunchCopiesExplicitOverlayAndTimeoutSet(t *testing.T) {
	setupSweep70RemoteProfiles(t, `{"win":{"host":"win-host","remote_root":"C:/work","default_timeout_sec":30}}`)
	root := t.TempDir()
	s := NewServerWithOptions(ServerOptions{
		Root:    root,
		Version: "test",
		Env:     []string{"HOST_SECRET=only-controller", "PATH=/usr/bin"},
	})
	overlay := map[string]string{"TARGET_FLAG": "1"}
	args := map[string]any{"exe": "remote-tool", "profile": "win", "timeout_sec": float64(0), "env": map[string]any{"TARGET_FLAG": "1"}}
	spec, err := lockedLaunchSpec(args)
	if err != nil {
		t.Fatal(err)
	}
	req, err := s.remoteLockedLaunch("lead", "exec.locked", root, "", args, overlay, spec, false, execjob.Reach{})
	if err != nil {
		t.Fatal(err)
	}
	if !req.Lock.TimeoutSet || req.Lock.TimeoutSec != 0 {
		t.Fatalf("timeout presence lost: %+v", req.Lock)
	}
	if !reflect.DeepEqual(req.Lock.Env, overlay) {
		t.Fatalf("spec.Env=%v want=%v", req.Lock.Env, overlay)
	}
	overlay["TARGET_FLAG"] = "mutated"
	if req.Lock.Env["TARGET_FLAG"] != "1" {
		t.Fatalf("spec.Env aliased caller overlay: %v", req.Lock.Env)
	}
}
