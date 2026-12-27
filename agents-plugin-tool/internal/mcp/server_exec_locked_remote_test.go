package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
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
		{"dest local", map[string]any{"exe": "remote", "fetch_dest": "copies"}, "requires"},
		{"dest no fetch", map[string]any{"exe": "remote", "profile": "builder", "fetch_dest": "copies"}, "requires"},
		{"dest dot no fetch", map[string]any{"exe": "remote", "profile": "builder", "fetch_dest": "."}, "requires"},
		{"dest dotdot", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"out"}, "fetch_dest": ".."}, "relative"},
		{"dest dot parent", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"out"}, "fetch_dest": "a/.."}, "relative"},
		{"dest slash dot", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"out"}, "fetch_dest": "/."}, "relative"},
		{"dest traversal", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"out"}, "fetch_dest": "../bad"}, "relative"},
		{"dest absolute", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"out"}, "fetch_dest": "/bad"}, "relative"},
		{"dest hold", map[string]any{"exe": "remote", "mode": "hold", "profile": "builder", "fetch_dest": "copies"}, "hold"},
		{"exclude local", map[string]any{"exe": "remote", "sync_excludes": []string{"cache/"}}, "sync_excludes requires a remote profile"},
		{"exclude type", map[string]any{"exe": "remote", "profile": "builder", "sync_excludes": []any{7}}, "sync_excludes must be a string array"},
		{"exclude invalid", map[string]any{"exe": "remote", "profile": "builder", "sync_excludes": []string{"../bad"}}, "sync_excludes:"},
		{"unknown", map[string]any{"exe": "remote", "profile": "missing"}, "unknown remote profile"},
		{"invalid", map[string]any{"exe": "remote", "profile": "../bad"}, "invalid profile name"},
		{"sync local", map[string]any{"exe": "remote", "sync_dirs": []string{"src"}}, "requires a remote profile"},
		{"fetch local", map[string]any{"exe": "remote", "fetch_paths": []string{"out"}}, "requires a remote profile"},
		{"traversal", map[string]any{"exe": "remote", "profile": "builder", "sync_dirs": []string{"../src"}}, "relative"},
		{"absolute", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"/out"}}, "relative"},
		{"fetch root", map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"."}}, "relative"},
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
	spec, err := lockedLaunchSpec(map[string]any{"exe": "target-only", "profile": "builder", "sync_dirs": []any{"src"}, "fetch_dest": "copies", "fetch_paths": []string{"out/bin"}, "sync_excludes": []any{"cache/"}})
	if err != nil || spec.FetchDest != "copies" || spec.Profile != "builder" || len(spec.Sync) != 1 || len(spec.Fetch) != 1 || len(spec.SyncExcludes) != 1 || spec.SyncExcludes[0] != "cache/" {
		t.Fatalf("%+v %v", spec, err)
	}
	for _, dest := range []string{".", "./"} {
		rooted, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": "builder", "fetch_paths": []string{"out"}, "fetch_dest": dest})
		if err != nil || rooted.FetchDest != "" {
			t.Fatalf("fetch_dest %q: %+v %v", dest, rooted, err)
		}
	}
	typed, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": "builder", "sync_excludes": []string{"cache/"}})
	if err != nil || len(typed.SyncExcludes) != 1 {
		t.Fatalf("%+v %v", typed, err)
	}
	rootSpec, err := lockedLaunchSpec(map[string]any{"exe": "remote", "profile": "builder", "sync_dirs": []any{"."}})
	if err != nil || len(rootSpec.Sync) != 1 || rootSpec.Sync[0] != "." {
		t.Fatalf("root sync=%+v err=%v", rootSpec, err)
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
			if len(raw) > 2200 {
				t.Fatalf("tool schema %d B exceeds cap", len(raw))
			}
			if strings.Contains(string(raw), "reserved") {
				t.Fatal("stale reserved fields")
			}
		}
	}
}

func TestExecLockedHoldMode(t *testing.T) {
	t.Parallel()

	for _, mode := range []any{"bad", 3, nil} {
		if _, err := lockedLaunchSpec(map[string]any{"exe": "echo", "mode": mode}); err == nil {
			t.Fatalf("accepted %v", mode)
		}
	}
	if _, err := lockedLaunchSpec(map[string]any{"exe": "echo", "mode": "hold"}); err == nil {
		t.Fatal("hold without profile")
	}
	for _, field := range []string{"sync_dirs", "sync_excludes", "fetch_paths", "sync_mode", "job_breakaway"} {
		if _, err := lockedLaunchSpec(map[string]any{"exe": "echo", "profile": "builder", "mode": "hold", field: nil}); err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: %v", field, err)
		}
	}
	spec, err := lockedLaunchSpec(map[string]any{"exe": "echo"})
	if err != nil || spec.Mode != "run" {
		t.Fatalf("%+v %v", spec, err)
	}
}

func TestExecLockedHoldNestingOverlay(t *testing.T) {
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"},"alias":{"host":"build-host","remote_root":"/build"},"other":{"host":"build-host","remote_root":"/other"}}`)
	root := t.TempDir()
	sentinel := `[{"profile":"builder","host":"build-host","remote_root":"/build","lane":"default","lease_id":"lease"}]`
	for _, mode := range []string{"run", "hold"} {
		for _, tc := range []struct {
			profile, lane, raw string
			reject             bool
		}{
			{"builder", "BUILD", sentinel, true}, {"alias", "build", sentinel, true},
			{"builder", "test", sentinel, true}, {"other", "build", sentinel, false},
			{"builder", "build", "broken", true},
		} {
			s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: execjob.OverlayEnv(os.Environ(), map[string]string{"WS_LOCK_HOLD_CONTEXT": "broken"})})
			args := map[string]any{"exe": "echo", "profile": tc.profile, "lane": tc.lane, "mode": mode}
			spec, err := lockedLaunchSpec(args)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.remoteLockedLaunch("lead", "exec.locked", root, "", args, map[string]string{"WS_LOCK_HOLD_CONTEXT": tc.raw}, spec, false, execjob.Reach{})
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "hold_nesting") {
					t.Fatalf("%+v: %v", tc, err)
				}
			} else if err != nil {
				t.Fatalf("%+v: %v", tc, err)
			}
		}
	}
	// Local parsing never interprets a remote hold sentinel.
	t.Setenv("WS_LOCK_HOLD_CONTEXT", "broken")
	if _, err := lockedLaunchSpec(map[string]any{"exe": "echo"}); err != nil {
		t.Fatal(err)
	}
	spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "profile": "builder", "mode": "hold"})
	if err != nil || spec.Mode != "hold" {
		t.Fatalf("%+v %v", spec, err)
	}
}

func TestExecLockedHoldFormat(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{LockDomain: "domain", LockMode: "hold", LockLane: "build"}}
	formatHostedLock(&b, v, false)
	if !strings.Contains(b.String(), "mode: hold") || strings.Contains(b.String(), "lane:") {
		t.Fatal(b.String())
	}
	b.Reset()
	v.LockMode = "run"
	formatHostedLock(&b, v, false)
	if strings.Contains(b.String(), "mode:") {
		t.Fatal(b.String())
	}
}

func TestExecLockedHoldLocalShell(t *testing.T) {
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)
	root := t.TempDir()
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: os.Environ()})
	spec, err := lockedLaunchSpec(map[string]any{"cmd": "echo held", "profile": "builder", "mode": "hold"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := s.remoteLockedLaunch("lead", "exec.locked", root, "", map[string]any{"cmd": "echo held"}, nil, spec, false, execjob.Reach{})
	if err != nil {
		t.Fatal(err)
	}
	want, err := execjob.ShellArgv("echo held", os.Environ())
	if err != nil || strings.Join(req.Argv, "|") != strings.Join(want, "|") || spec.Shell {
		t.Fatalf("argv=%q want=%q shell=%v err=%v", req.Argv, want, spec.Shell, err)
	}
	if _, err := s.remoteLockedLaunch("lead", "exec.locked", root, "", map[string]any{"cmd": "echo held"}, nil, spec, true, execjob.Reach{}); err == nil {
		t.Fatal("read-only hold allowed")
	}
}

func TestExecLockedFetchDestStatus(t *testing.T) {
	t.Parallel()

	for _, dest := range []string{"", "copies"} {
		raw, err := json.Marshal(wslock.FetchStatus{Dest: dest})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"dest"`) != (dest != "") {
			t.Fatalf("%s", raw)
		}
	}
	if err := execjob.CheckRemoteReadOnly(&execjob.HostedLaunch{Lock: &execjob.LockSpec{FetchDest: "copies"}}, execjob.Reach{}); err == nil {
		t.Fatal("read-only accepted")
	}
}

func TestExecLockedSyncModeRequiresSyncDirs(t *testing.T) {
	setupRemoteLockProfiles(t, `{"builder":{"host":"build-host","remote_root":"/build"}}`)

	for _, mode := range []string{wslockremote.SyncModeIncremental, wslockremote.SyncModeEphemeral} {
		for _, tc := range []struct {
			name string
			args map[string]any
		}{
			{"omitted_sync_dirs", map[string]any{"exe": "echo", "profile": "builder", "sync_mode": mode}},
			{"empty_any_sync_dirs", map[string]any{"exe": "echo", "profile": "builder", "sync_mode": mode, "sync_dirs": []any{}}},
			{"empty_string_sync_dirs", map[string]any{"exe": "echo", "profile": "builder", "sync_mode": mode, "sync_dirs": []string{}}},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				_, err := lockedLaunchSpec(tc.args)
				if !errors.Is(err, wslockremote.ErrExplicitSyncModeWithoutDirs) || !strings.Contains(err.Error(), "sync_dirs") {
					t.Fatalf("err=%v want ErrExplicitSyncModeWithoutDirs mentioning sync_dirs", err)
				}
			})
		}

		for _, tc := range []struct {
			name string
			dirs any
		}{
			{"subdir", []any{"src"}},
			{"root", []string{"."}},
		} {
			t.Run(mode+"/accepted_"+tc.name, func(t *testing.T) {
				spec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "profile": "builder", "sync_mode": mode, "sync_dirs": tc.dirs})
				if err != nil || spec.SyncMode != mode || len(spec.Sync) == 0 {
					t.Fatalf("spec=%+v err=%v", spec, err)
				}
			})
		}
	}

	omittedSpec, err := lockedLaunchSpec(map[string]any{"exe": "echo", "profile": "builder"})
	if err != nil || omittedSpec.SyncMode != "" || len(omittedSpec.Sync) != 0 {
		t.Fatalf("omitted both: spec=%+v err=%v", omittedSpec, err)
	}

	localSpec, err := lockedLaunchSpec(map[string]any{"exe": "echo"})
	if err != nil || localSpec.Profile != "" {
		t.Fatalf("local: spec=%+v err=%v", localSpec, err)
	}

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"hold_precedence", map[string]any{"exe": "echo", "mode": "hold", "profile": "builder", "sync_mode": "incremental"}, "exec.locked: sync_mode is not permitted in hold mode"},
		{"invalid_sync_mode", map[string]any{"exe": "echo", "profile": "builder", "sync_mode": "bogus"}, "sync_mode must be incremental or ephemeral"},
		{"sync_mode_without_profile", map[string]any{"exe": "echo", "sync_mode": "ephemeral"}, "sync_mode requires a remote profile"},
		{"unknown_profile", map[string]any{"exe": "echo", "profile": "missing", "sync_mode": "ephemeral"}, "exec.locked: unknown remote profile"},
		{"malformed_sync_dirs", map[string]any{"exe": "echo", "profile": "builder", "sync_mode": "ephemeral", "sync_dirs": []string{"../bad"}}, "sync_dirs:"},
	} {
		t.Run("precedence/"+tc.name, func(t *testing.T) {
			_, err := lockedLaunchSpec(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, wslockremote.ErrExplicitSyncModeWithoutDirs) {
				t.Fatalf("err=%v want=%q", err, tc.want)
			}
		})
	}
}

func TestExecLockedRemotePIDOutputSplit(t *testing.T) {
	for _, tc := range []struct {
		name, mode, lockState, outcome, jobState string
		endedAt                                  int64
		holder, payload                          int
		wantPIDs, wantMeta                       string
	}{
		{
			name:      "remote_run_no_local_admission",
			mode:      wslockremote.ModeRun,
			lockState: "running",
			jobState:  execjob.HostedRunning,
			holder:    111,
			wantPIDs:  "holder_pid: 111\n",
			wantMeta:  "lock_state: running\nprofile: builder\nlock_notice: notice\n",
		},
		{
			name:      "remote_hold_no_local_admission",
			mode:      wslockremote.ModeHold,
			lockState: "queued",
			jobState:  execjob.HostedRunning,
			holder:    111,
			wantPIDs:  "holder_pid: 111\n",
			wantMeta:  "lock_state: queued\nqueue_position: 0\nmode: hold\nprofile: builder\nlock_notice: notice\n",
		},
		{
			name:      "remote_hold_admitted",
			mode:      wslockremote.ModeHold,
			lockState: "running",
			jobState:  execjob.HostedRunning,
			holder:    111,
			payload:   222,
			wantPIDs:  "holder_pid: 111\npayload_pid: 222\n",
			wantMeta:  "lock_state: running\nmode: hold\nprofile: builder\nlock_notice: notice\n",
		},
		{
			name:      "remote_hold_exited",
			mode:      wslockremote.ModeHold,
			lockState: "released",
			outcome:   "pass",
			jobState:  execjob.HostedExited,
			endedAt:   1000,
			holder:    111,
			payload:   222,
			wantPIDs:  "holder_pid: 111\npayload_pid: 222\n",
			wantMeta:  "lock_state: released\nmode: hold\nprofile: builder\nlock_outcome: pass\nlock_notice: notice\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := execjob.HostedView{
				HostedJobRow: execjob.HostedJobRow{
					ID:          "exec_remote",
					State:       tc.jobState,
					Argv:        []string{"echo", "ok"},
					Cwd:         "/work",
					PID:         tc.holder,
					PayloadPID:  tc.payload,
					EndedAt:     tc.endedAt,
					LockDomain:  "domain",
					LockMode:    tc.mode,
					LockProfile: "builder",
					LockOutcome: tc.outcome,
					LockNotice:  "notice",
				},
				LockState: tc.lockState,
			}
			for _, reason := range []string{"", "remote build"} {
				v.CallReason = reason
				for label, out := range map[string]string{
					"launch": formatHostedLaunchView(v, execjob.Slice{Below: true}, ""),
					"tail":   formatHostedView(v, execjob.Slice{Below: true}, ""),
					"list":   formatHostedList([]execjob.HostedView{v}, 0, nil),
				} {
					var pids strings.Builder
					for _, line := range strings.Split(out, "\n") {
						if strings.HasPrefix(line, "pid:") || strings.HasPrefix(line, "holder_pid:") || strings.HasPrefix(line, "payload_pid:") {
							pids.WriteString(line + "\n")
						}
					}
					if pids.String() != tc.wantPIDs {
						t.Fatalf("%s PID lines = %q, want %q\n%s", label, pids.String(), tc.wantPIDs, out)
					}
					if !strings.Contains(out, tc.wantMeta) {
						t.Fatalf("%s missing metadata %q:\n%s", label, tc.wantMeta, out)
					}
					if tc.mode == wslockremote.ModeRun && strings.Contains(out, "mode:") {
						t.Fatalf("%s unexpected mode line for run:\n%s", label, out)
					}
					wantReason := label == "launch" && reason == ""
					if strings.Contains(out, lockedEmptyReasonHint) != wantReason {
						t.Fatalf("%s reason hint:\n%s", label, out)
					}
					if wantReason && !strings.Contains(out, "lock_notice: notice\n"+lockedEmptyReasonHint) {
						t.Fatalf("%s reason hint ordering:\n%s", label, out)
					}
					if (label == "launch" || label == "tail") && !strings.Contains(out, "Read retained output (head: exec.tail {exec_id: \"exec_remote\", from_byte: 0, bytes: 65536}).\n") {
						t.Fatalf("%s retained output hint:\n%s", label, out)
					}
				}
			}
		})
	}
}
