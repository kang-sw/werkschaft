package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func writeRemoteProfilesConfig(t *testing.T, rawProfiles string) {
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

func TestCheckRemoteReadOnlyAndDirectHostedGuard(t *testing.T) {
	cases := []struct {
		name string
		req  HostedLaunch
		want string
	}{
		{
			name: "sync_dirs_refused_explicitly",
			req:  HostedLaunch{Argv: []string{"git", "status"}, Lock: &LockSpec{Profile: "win", Sync: []string{"src"}}},
			want: "sync_dirs",
		},
		{
			name: "fetch_paths_refused_explicitly",
			req:  HostedLaunch{Argv: []string{"git", "status"}, Lock: &LockSpec{Profile: "win", Fetch: []string{"out"}}},
			want: "fetch_paths",
		},
		{
			name: "windows_sort_slash_O_refused_regardless_of_host_os",
			req:  HostedLaunch{Argv: []string{"sort", "input.txt", "/O", "pwned.txt"}, Lock: &LockSpec{Profile: "win"}},
			want: "read-only",
		},
		{
			name: "shell_sort_slash_O_refused",
			req:  HostedLaunch{Argv: []string{"sort input.txt /O pwned.txt"}, Command: "sort input.txt /O pwned.txt", Lock: &LockSpec{Profile: "win", Shell: true}},
			want: "read-only",
		},
		{
			name: "env_override_refused",
			req:  HostedLaunch{Argv: []string{"git", "status"}, Env: map[string]string{"GIT_PAGER": "sh"}, Lock: &LockSpec{Profile: "win"}},
			want: "environment override",
		},
		{
			name: "all_remote_readonly_refused_including_safe_git",
			req:  HostedLaunch{Argv: []string{"git", "status"}, Lock: &LockSpec{Profile: "win"}},
			want: "remote exec.locked",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckRemoteReadOnly(&tc.req, Reach{})
			var refusal *ErrReadOnlyLaunch
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckRemoteReadOnly err=%v want substring %q", err, tc.want)
			}
		})
	}

	// Direct Hosted.Launch with ReadOnly=true cannot bypass MCP refusal.
	writeRemoteProfilesConfig(t, `{"win":{"host":"win-host","remote_root":"C:/work","os_hint":"windows"}}`)
	for _, tc := range cases {
		t.Run("direct_hosted_"+tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			fx.h.opts.LockBinary = "/native/ws-mcp"
			fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
			root := t.TempDir()
			req := tc.req
			req.Owner = "lead"
			req.Tool = "exec.locked"
			req.Root = root
			req.Cwd = root
			req.ReadOnly = true
			req.Async = true
			_, err := fx.launch(context.Background(), nil, req)
			var refusal *ErrReadOnlyLaunch
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("direct Hosted.Launch err=%v want substring %q", err, tc.want)
			}
			if len(fx.holders.spawned) != 0 {
				t.Fatalf("refused ReadOnly launch spawned holder: %+v", fx.holders.spawned)
			}
		})
	}
}

func TestPrepareRemoteLockTimeoutPresenceAndLockedArgv(t *testing.T) {
	writeRemoteProfilesConfig(t, `{"builder":{"host":"build-host","remote_root":"/build","default_timeout_sec":30}}`)

	cases := []struct {
		name           string
		timeoutSec     int
		timeoutSet     bool
		wantTimeoutSec int
		wantTimeoutArg bool
	}{
		{name: "omitted_inherits_profile_default", timeoutSec: 0, timeoutSet: false, wantTimeoutSec: 30, wantTimeoutArg: false},
		{name: "legacy_nonzero_without_set_retains_value", timeoutSec: 7, timeoutSet: false, wantTimeoutSec: 7, wantTimeoutArg: false},
		{name: "explicit_zero_disables_profile_default", timeoutSec: 0, timeoutSet: true, wantTimeoutSec: 0, wantTimeoutArg: false},
		{name: "explicit_nonzero_uses_invocation", timeoutSec: 12, timeoutSet: true, wantTimeoutSec: 12, wantTimeoutArg: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			defer fx.h.Close()
			fx.h.opts.LockBinary = "/native/ws-mcp"
			fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")
			spec := &LockSpec{
				Lane:       "build",
				Profile:    "builder",
				Project:    "project",
				TimeoutSec: tc.timeoutSec,
				TimeoutSet: tc.timeoutSet,
			}
			v, err := fx.launch(context.Background(), nil, HostedLaunch{
				Tool:    "exec.locked",
				Argv:    []string{"remote-tool", "--version"},
				Environ: []string{"HOST_ONLY_SECRET=topsecret", "PATH=/bin"},
				Async:   true,
				Lock:    spec,
			})
			if err != nil {
				t.Fatal(err)
			}
			if v.LockTimeoutSec != tc.wantTimeoutSec {
				t.Fatalf("LockTimeoutSec=%d want=%d", v.LockTimeoutSec, tc.wantTimeoutSec)
			}
			argv := fx.holders.spawnOf(v.HolderID).Argv
			if !hasFlagPair(argv, "--timeout-sec", stringInt(tc.wantTimeoutSec)) {
				t.Fatalf("missing --timeout-sec %d in argv=%q", tc.wantTimeoutSec, argv)
			}
			gotTimeoutArg := hasFlagPair(argv, "--timeout", stringInt(tc.wantTimeoutSec)+"s")
			if gotTimeoutArg != tc.wantTimeoutArg {
				t.Fatalf("--timeout %ds present=%v want=%v in argv=%q", tc.wantTimeoutSec, gotTimeoutArg, tc.wantTimeoutArg, argv)
			}
			if slices.Contains(argv, "--env-json") {
				t.Fatalf("unexpected --env-json when req.Env is empty: %q", argv)
			}
			for _, arg := range argv {
				if strings.Contains(arg, "HOST_ONLY_SECRET") || strings.Contains(arg, "topsecret") {
					t.Fatalf("req.Environ leaked into controller argv: %q", argv)
				}
			}
			fx.holders.exit(v.HolderID, 0)
		})
	}
}

func TestRemoteLockedEnvJSONPassesOnlyExplicitOverlay(t *testing.T) {
	writeRemoteProfilesConfig(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	fx := newHostedFixture(t, time.Hour)
	defer fx.h.Close()
	fx.h.opts.LockBinary = "/native/ws-mcp"
	fx.h.opts.LockProfileFile = filepath.Join(fx.exitDir, "absent-profile.json")

	overlay := map[string]string{"FOO": "bar", "CC": "clang"}
	spec := &LockSpec{Lane: "build", Profile: "builder", Project: "project"}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{
		Tool:    "exec.locked",
		Argv:    []string{"remote-tool"},
		Environ: []string{"HOST_SECRET=never-send", "FOO=host-value", "PATH=/usr/bin"},
		Env:     overlay,
		Async:   true,
		Lock:    spec,
	})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Env != nil || spec.TimeoutSet {
		t.Fatalf("caller LockSpec was mutated: %+v", spec)
	}
	argv := fx.holders.spawnOf(v.HolderID).Argv
	rawEnv, ok := flagValue(argv, "--env-json")
	if !ok {
		t.Fatalf("missing --env-json in argv=%q", argv)
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(rawEnv), &decoded); err != nil {
		t.Fatalf("invalid --env-json %q: %v", rawEnv, err)
	}
	if !reflect.DeepEqual(decoded, overlay) {
		t.Fatalf("--env-json=%v want=%v", decoded, overlay)
	}
	for _, arg := range argv {
		if strings.Contains(arg, "HOST_SECRET") || strings.Contains(arg, "never-send") {
			t.Fatalf("req.Environ leaked into controller argv: %q", argv)
		}
	}
	fx.holders.exit(v.HolderID, 0)

	// Invalid env key is refused before spawning a holder.
	_, err = fx.launch(context.Background(), nil, HostedLaunch{
		Tool: "exec.locked",
		Argv: []string{"remote-tool"},
		Env:  map[string]string{"BAD=KEY": "1"},
		Lock: &LockSpec{Lane: "build", Profile: "builder", Project: "project"},
	})
	if err == nil || !strings.Contains(err.Error(), "environment override") {
		t.Fatalf("expected invalid env key refusal, got %v", err)
	}
}

func hasFlagPair(argv []string, flag, value string) bool {
	got, ok := flagValue(argv, flag)
	return ok && got == value
}

func flagValue(argv []string, flag string) (string, bool) {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "--" {
			return "", false
		}
		if argv[i] == flag {
			return argv[i+1], true
		}
	}
	return "", false
}

func stringInt(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
