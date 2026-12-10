//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockRemoteControllerJobRsyncCapability(t *testing.T) {
	for _, driver := range []string{wslockremote.SyncDriverAuto, wslockremote.SyncDriverRsync} {
		t.Run(driver, func(t *testing.T) {
			f := newControllerFixture(t)
			localBin, remoteBin := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
			quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
			write := func(path, script string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			// The remote worker advertises rsync support independently of the
			// unsupported local client, which exists only in opts.Env's PATH.
			write(filepath.Join(remoteBin, "rsync"), "#!/bin/sh\nexit 0\n")
			probeLog := filepath.Join(localBin, "probe")
			write(filepath.Join(localBin, "rsync"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+quote(probeLog)+"\nexit 1\n")
			ssh := filepath.Join(remoteBin, "ssh")
			write(ssh, "#!/bin/sh\nPATH="+quote(remoteBin)+"; export PATH\nexec "+quote(f.self)+" \"$@\"\n")
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: driver}})
			controllerPut(t, filepath.Join(f.work, "tree/input"), "fallback contents")
			opts := f.opts
			opts.Remote.SSHProgram, opts.Remote.SFTPProgram = ssh, f.self
			opts.Remote.Sync = []string{"tree"}
			upload := filepath.Join(localBin, "uploaded")
			opts.Env = append(opts.Env, "PATH="+localBin, "LOCK_CONTROLLER_FAKE_SFTP=1", "LOCK_CONTROLLER_UPLOAD="+upload)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			if driver == wslockremote.SyncDriverRsync {
				a.wait(t, 3)
				if !strings.Contains(a.stderr.String(), "--protect-args") {
					t.Fatalf("diagnostic=%s", a.stderr.String())
				}
			} else {
				a.wait(t, 0)
				// A capable peer now uses mux tar even when local rsync cannot
				// support protected args; auto compression bypasses sftp.
				if _, err := os.Stat(upload); !os.IsNotExist(err) {
					t.Fatalf("auto tar unexpectedly invoked sftp: %v", err)
				}
				work := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy", "tree/input")
				raw, err := os.ReadFile(work)
				if err != nil || string(raw) != "fallback contents" {
					t.Fatalf("remote input=%q err=%v", raw, err)
				}
			}
			raw, err := os.ReadFile(probeLog)
			if err != nil || string(raw) != "-s --version\n" {
				t.Fatalf("local probe=%q err=%v", raw, err)
			}
		})
	}
}
