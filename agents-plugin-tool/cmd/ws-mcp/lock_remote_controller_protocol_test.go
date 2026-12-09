package main

import (
	"bytes"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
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
