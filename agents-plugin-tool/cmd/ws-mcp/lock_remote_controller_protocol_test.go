package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockRemoteControllerProtocolDiagnostics(t *testing.T) {
	for _, mode := range []string{"mismatch", "protocol", "payload", "access_denied"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL="+mode)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			want := 3
			if mode == "protocol" {
				want = 2
			}
			a.wait(t, want)
			diagnostic := a.stderr.String()
			if mode == "mismatch" {
				if !strings.Contains(diagnostic, "remote_bin_path") || !strings.Contains(diagnostic, "upgrade") {
					t.Fatal(diagnostic)
				}
			} else if !strings.Contains(diagnostic, "fixture diagnostic") {
				t.Fatal(diagnostic)
			}
			f.connections(t, 1)
		})
	}
}

func TestLockRemoteSyncV2GateBeforeStart(t *testing.T) {
	for _, variant := range []string{"root", "exclude", "ephemeral"} {
		rootSync := variant == "root"
		t.Run(variant, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			if rootSync {
				opts.Remote.Sync = []string{"."}
			} else {
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncExcludes: []string{"**/cache/"}}})
			}
			if variant == "ephemeral" {
				controllerPut(t, filepath.Join(f.work, "tree", "input"), "ephemeral sync")
				opts.Remote.Sync = []string{"tree"}
				opts.Remote.SyncMode = "ephemeral"
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self}})
			}
			startFile := filepath.Join(wstestutil.CanonicalTempDir(t), "start.json")
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker-no-syncv2", "LOCK_CONTROLLER_START="+startFile)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 3)
			if msg := a.stderr.String(); !strings.Contains(msg, "sync_v2") || !strings.Contains(msg, "upgrade remote_bin_path") {
				t.Fatal(msg)
			}
			if _, err := os.Stat(startFile); !os.IsNotExist(err) {
				t.Fatal("start was sent", err)
			}
		})
	}
}

func TestLockRemoteSyncProfileAndRoot(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, f.work+"/tree/input", "root sync")
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self,
		SyncDriver: wslockremote.SyncDriverTar, SymlinkPolicy: wslockremote.SymlinkSkip, SyncExcludes: []string{"**/cache/"}}})
	opts := f.opts
	opts.Remote.Sync = []string{"."}
	_, start, err := prepareLockRemote(&opts)
	if err != nil || start.SyncDriver != wslockremote.SyncDriverTar || start.SymlinkPolicy != wslockremote.SymlinkSkip {
		t.Fatalf("start=%+v err=%v", start, err)
	}
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 0)
}

func TestLockRemoteControllerLeavesTargetRootSpellingAlone(t *testing.T) {
	f := newControllerFixture(t)
	root := `C:\cache\root`
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: root, RemoteBinPath: f.self}})
	opts := f.opts
	_, start, err := prepareLockRemote(&opts)
	if err != nil || start.RemoteRoot != root {
		t.Fatalf("start=%+v err=%v", start, err)
	}
}

func TestLockRemoteCLIFlagsAndShellArity(t *testing.T) {
	f := newControllerFixture(t)
	var stdout, stderr bytes.Buffer
	// Arity is rejected by the same CLI parser without starting SSH.
	got := lockMain([]string{"--profile", "build", "--project", "project", "--worktree", f.work, "--ssh-program", f.self, "--shell", "--", "echo", "extra"}, nil, &stdout, &stderr)
	if got != 2 || !strings.Contains(stderr.String(), "exactly one") {
		t.Fatalf("code=%d stderr=%s", got, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	got = lockMain([]string{"--sync", "tree", "--", "echo"}, nil, &stdout, &stderr)
	if got != 2 || !strings.Contains(stderr.String(), "--profile") {
		t.Fatalf("code=%d stderr=%s", got, &stderr)
	}
}

func TestLockRemoteControllerRejectsInvalidExcludeBeforeSSH(t *testing.T) {
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncExcludes: []string{"[ab]"}}})
	a := f.start(t, f.opts, lockRemoteControllerDeps{})
	a.wait(t, 2)
	if !strings.Contains(a.stderr.String(), "unsupported exclude") {
		t.Fatal(a.stderr.String())
	}
	if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
		t.Fatalf("unexpected SSH counter: %v", err)
	}
}

func TestLockRemoteControllerNoStdinStartsClosed(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, f.work+"/tree/input", "x")
	opts := f.opts
	opts.Remote.Sync = []string{"tree"}
	opts.Stdin = nil
	a := f.start(t, opts, lockRemoteControllerDeps{LookRsync: func() string { return "" }})
	a.wait(t, 0)
	if !strings.Contains(a.out.String(), "INPUT:") {
		t.Fatal(a.out.String())
	}
}

func TestPrepareLockRemoteSyncSelection(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, filepath.Join(f.work, "tree", "input"), "sync input")

	for _, mode := range []string{wslockremote.SyncModeIncremental, wslockremote.SyncModeEphemeral} {
		for _, tc := range []struct {
			name string
			dirs []string
		}{
			{"nil_sync", nil},
			{"empty_sync", []string{}},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				opts := f.opts
				opts.Remote.SyncMode = mode
				opts.Remote.Sync = tc.dirs
				// Broken hold context and negative timeout must not mask the sync selection check.
				opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"=broken")
				opts.Timeout = -1
				_, _, err := prepareLockRemote(&opts)
				if !errors.Is(err, wslockremote.ErrExplicitSyncModeWithoutDirs) {
					t.Fatalf("err=%v want ErrExplicitSyncModeWithoutDirs", err)
				}
			})
		}

		t.Run(mode+"/with_sync", func(t *testing.T) {
			opts := f.opts
			opts.Remote.SyncMode = mode
			opts.Remote.Sync = []string{"tree"}
			_, start, err := prepareLockRemote(&opts)
			if err != nil || start.SyncMode != mode || len(start.Sync) != 1 {
				t.Fatalf("start=%+v err=%v", start, err)
			}
		})
	}

	t.Run("omitted_both", func(t *testing.T) {
		opts := f.opts
		_, start, err := prepareLockRemote(&opts)
		if err != nil || start.SyncMode != "" || len(start.Sync) != 0 {
			t.Fatalf("start=%+v err=%v", start, err)
		}
	})

	t.Run("hold_precedence", func(t *testing.T) {
		opts := f.opts
		opts.Remote.Hold = true
		opts.Remote.SyncMode = wslockremote.SyncModeIncremental
		_, _, err := prepareLockRemote(&opts)
		if err == nil || !strings.Contains(err.Error(), "hold rejects") || errors.Is(err, wslockremote.ErrExplicitSyncModeWithoutDirs) {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("probe_precedence", func(t *testing.T) {
		opts := f.opts
		opts.Remote.Probe = true
		opts.Remote.SyncMode = wslockremote.SyncModeIncremental
		_, _, err := prepareLockRemote(&opts)
		if err == nil || !strings.Contains(err.Error(), "probe rejects") || errors.Is(err, wslockremote.ErrExplicitSyncModeWithoutDirs) {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestLockRemoteControllerEmptySyncNotice(t *testing.T) {
	wantLine := "ws-mcp lock: notice: " + wslockremote.EmptySyncNotice

	t.Run("omitted_both_emits_once_stderr_only", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Payload = []string{f.self, "remote-fixture", "hold-env", "0"}
		var mu sync.Mutex
		var wakes []wsdashboard.LockWakeBody
		a := f.start(t, opts, lockRemoteControllerDeps{
			Wakes: func(o lockControllerOptions) *lockWakes {
				return newLockWakesSender(o, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
					return func(_ context.Context, b wsdashboard.LockWakeBody) {
						mu.Lock()
						wakes = append(wakes, b)
						mu.Unlock()
					}
				})
			},
		})
		a.wait(t, 0)
		stderr := a.stderr.String()
		if count := strings.Count(stderr, wantLine); count != 1 {
			t.Fatalf("notice count=%d want=1 stderr=%s", count, stderr)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, w := range wakes {
			if strings.Contains(w.Notice, wslockremote.EmptySyncNotice) {
				t.Fatalf("empty-sync notice leaked into wake body: %+v", w)
			}
		}
	})

	t.Run("non_empty_sync_absent", func(t *testing.T) {
		f := newControllerFixture(t)
		controllerPut(t, filepath.Join(f.work, "tree", "input"), "x")
		opts := f.opts
		opts.Remote.Sync = []string{"tree"}
		a := f.start(t, opts, lockRemoteControllerDeps{LookRsync: func() string { return "" }})
		a.wait(t, 0)
		if strings.Contains(a.stderr.String(), wslockremote.EmptySyncNotice) {
			t.Fatalf("unexpected empty-sync notice: %s", a.stderr.String())
		}
	})

	t.Run("hold_absent", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Remote.Hold = true
		opts.Payload = []string{f.self, "remote-fixture", "hold-env", "0"}
		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 0)
		if strings.Contains(a.stderr.String(), wslockremote.EmptySyncNotice) {
			t.Fatalf("unexpected empty-sync notice in hold mode: %s", a.stderr.String())
		}
	})

	t.Run("helper_cases", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			opts lockRemoteOptions
			want bool
		}{
			{"omitted_both", lockRemoteOptions{}, true},
			{"with_sync", lockRemoteOptions{Sync: []string{"tree"}}, false},
			{"hold", lockRemoteOptions{Hold: true}, false},
			{"probe", lockRemoteOptions{Probe: true}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var buf bytes.Buffer
				noticeLockRemoteEmptySync(lockControllerOptions{Stderr: &buf, Remote: tc.opts})
				got := strings.Contains(buf.String(), wantLine)
				if got != tc.want {
					t.Fatalf("got=%v want=%v stderr=%q", got, tc.want, buf.String())
				}
			})
		}
	})
}

func TestLockRemoteControllerProtocolGuardMixedVersion(t *testing.T) {
	if wslockremote.ProtocolVersion != 1 {
		t.Fatalf("ProtocolVersion=%d want 1", wslockremote.ProtocolVersion)
	}
	var oldStart wslockremote.Control
	if err := json.Unmarshal([]byte(`{"type":"start","guard_processes":["inspect*","*","["]}`), &oldStart); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(oldStart.GuardProcesses, []string{"inspect*", "*", "["}) || oldStart.GuardProcessGlobs != nil {
		t.Fatalf("old start decoded=%+v", oldStart)
	}
	for _, raw := range []string{
		`{"type":"start","guard_process_globs":null}`,
		`{"type":"start","guard_process_globs":"app-*"}`,
		`{"type":"start","guard_process_globs":{}}`,
		`{"type":"start","guard_process_globs":[null]}`,
		`{"type":"start","guard_process_globs":[7]}`,
	} {
		var c wslockremote.Control
		if err := json.Unmarshal([]byte(raw), &c); err == nil {
			t.Fatalf("accepted invalid guard_process_globs %s", raw)
		}
	}
	for _, globs := range [][]string{nil, {}} {
		raw, err := json.Marshal(wslockremote.Control{Type: wslockremote.ControlStart, GuardProcesses: []string{"inspect*", "*", "["}, GuardProcessGlobs: globs})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "guard_process_globs") {
			t.Fatalf("empty globs encoded: %s", raw)
		}
	}
	t.Run("old worker refuses explicit globs before start", func(t *testing.T) {
		f := newControllerFixture(t)
		f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, GuardProcessGlobs: []string{"app-*"}}})
		opts := f.opts
		opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE=0", "LOCK_REMOTE_TEST_FEATURES="+wslockremote.FeatureGuard)
		sentStart := false
		a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
			if m.Type == wslockremote.ControlStart {
				sentStart = true
			}
			return c.SendControl(m)
		}})
		a.wait(t, 3)
		if stderr := a.stderr.String(); sentStart || !strings.Contains(stderr, wslockremote.FeatureGuardWildcards) || !strings.Contains(stderr, "upgrade remote_bin_path") {
			t.Fatalf("sent=%v stderr=%s", sentStart, stderr)
		}
	})
	t.Run("old worker keeps literal metacharacters and omits globs", func(t *testing.T) {
		f := newControllerFixture(t)
		literals := []string{"inspect*", "*", "["}
		f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, GuardProcesses: literals}})
		opts := f.opts
		opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE=0", "LOCK_REMOTE_TEST_FEATURES="+wslockremote.FeatureGuard)
		var startRaw []byte
		a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
			if m.Type == wslockremote.ControlStart {
				startRaw, _ = json.Marshal(m)
			}
			return c.SendControl(m)
		}})
		a.wait(t, 0)
		if startRaw == nil {
			t.Fatal("start was not sent")
		}
		var start wslockremote.Control
		if err := json.Unmarshal(startRaw, &start); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(start.GuardProcesses, literals) || len(start.GuardProcessGlobs) != 0 || strings.Contains(string(startRaw), "guard_process_globs") {
			t.Fatalf("start=%+v raw=%s", start, startRaw)
		}
	})
	t.Run("both tokens propagate globs", func(t *testing.T) {
		f := newControllerFixture(t)
		globs := []string{"app-*", "TOOL-?.EXE"}
		f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, GuardProcessGlobs: globs}})
		opts := f.opts
		opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE=0", "LOCK_REMOTE_TEST_FEATURES="+wslockremote.FeatureGuard+","+wslockremote.FeatureGuardWildcards)
		var startRaw []byte
		a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
			if m.Type == wslockremote.ControlStart {
				startRaw, _ = json.Marshal(m)
			}
			return c.SendControl(m)
		}})
		a.wait(t, 0)
		if startRaw == nil {
			t.Fatal("start was not sent")
		}
		var start wslockremote.Control
		if err := json.Unmarshal(startRaw, &start); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(start.GuardProcessGlobs, globs) || !strings.Contains(string(startRaw), `"guard_process_globs":["app-*","TOOL-?.EXE"]`) {
			t.Fatalf("start=%+v raw=%s", start, startRaw)
		}
	})
}
