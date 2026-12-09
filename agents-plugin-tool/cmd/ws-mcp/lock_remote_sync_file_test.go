package main

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockRemoteSingleFileOptions(t *testing.T) {
	for _, scenario := range []string{"regular", "external", "symlink"} {
		t.Run(scenario, func(t *testing.T) {
			f := newControllerFixture(t)
			controllerPut(t, filepath.Join(f.work, "pyproject.toml"), "file")
			opts := f.opts
			opts.Remote.Sync = []string{"pyproject.toml"}
			if scenario == "external" {
				f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverExternal, SyncExternalCmd: "must-not-run"}})
			}
			if scenario == "symlink" {
				if err := os.Symlink("pyproject.toml", filepath.Join(f.work, "link")); err != nil {
					t.Skip(err)
				}
				opts.Remote.Sync = []string{"link"}
			}
			_, _, err := prepareLockRemote(&opts)
			if scenario == "regular" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted invalid file operand")
			}
			want := "directory or regular file"
			if scenario == "external" {
				want = "external sync driver accepts directories only"
			}
			if !strings.Contains(err.Error(), want) {
				t.Fatal(err)
			}
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 2)
			if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
				t.Fatalf("SSH started: %v", err)
			}
		})
	}
}

func TestLockRemoteSingleFileGateBeforeStart(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, filepath.Join(f.work, "pyproject.toml"), "file")
	opts := f.opts
	opts.Remote.Sync = []string{"pyproject.toml"}
	// This existing old-worker fixture advertises ordinary options but no file support.
	startFile := filepath.Join(wstestutil.CanonicalTempDir(t), "start.json")
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker-no-syncv2", "LOCK_CONTROLLER_START="+startFile)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 3)
	msg := a.stderr.String()
	for _, want := range []string{"pyproject.toml", "sync_file", "upgrade remote_bin_path"} {
		if !strings.Contains(msg, want) {
			t.Fatal(msg)
		}
	}
	if _, err := os.Stat(startFile); !os.IsNotExist(err) {
		t.Fatal("start was sent", err)
	}
}

func TestLockRemoteSingleFileControllerTransfer(t *testing.T) {
	for _, rel := range []string{"pyproject.toml", "sub/config.json"} {
		t.Run(rel, func(t *testing.T) {
			f := newControllerFixture(t)
			controllerPut(t, filepath.Join(f.work, rel), "single file")
			controllerPut(t, filepath.Join(f.work, "sub/keep.json"), "local sibling")
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverTar}})
			opts := f.opts
			opts.Remote.Sync = []string{rel}
			opts.Payload = []string{f.self, "-test.run=^TestLockRemoteSingleFilePayload$"}
			opts.Env = append(opts.Env, "LOCK_SINGLE_FILE_PAYLOAD="+rel)
			a := f.start(t, opts, lockRemoteControllerDeps{LookRsync: func() string { return "" }})
			a.wait(t, 0)
			if !strings.Contains(a.out.String(), "single file") {
				t.Fatal(a.out.String())
			}
		})
	}
}

// The payload reads the operand inside the real worker workspace.
func TestLockRemoteSingleFilePayload(t *testing.T) {
	rel := os.Getenv("LOCK_SINGLE_FILE_PAYLOAD")
	if rel == "" {
		return
	}
	body, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout.Write(body)
}
