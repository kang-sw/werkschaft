//go:build !windows

package main

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockRemoteRsyncDirectRootFiltersAndQuotedSSH(t *testing.T) {
	if wslockremote.LookRsync() == "" {
		t.Skip("real rsync parser unavailable; fake-client tests cover selection")
	}
	f := newControllerFixture(t)
	ssh := filepath.Join(wstestutil.CanonicalTempDir(t), `ssh "quoted" bridge`)
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(f.self, "'", "'\\''") + "' \"$@\"\n"
	if err := os.WriteFile(ssh, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(wstestutil.CanonicalTempDir(t), "identity-key")
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", User: "build-user", Port: 2200, IdentityFile: identity, RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverRsync, SyncExcludes: []string{"a/**/b"}}})
	controllerPut(t, filepath.Join(f.work, "tree/input"), "body")
	controllerPut(t, filepath.Join(f.work, "a/b/unsent"), "excluded")
	controllerPut(t, filepath.Join(f.work, ".ws-staging/local/unsent"), "excluded")
	work := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy")
	for _, name := range []string{"a/b/protected", "a/x/b/protected", ".ws-staging/stale/protected", ".ws-ephemeral/stale/protected", "obsolete"} {
		controllerPut(t, filepath.Join(work, name), "receiver")
	}
	opts := f.opts
	opts.Remote.Sync, opts.Remote.SSHProgram = []string{"."}, ssh
	argvLog := filepath.Join(wstestutil.CanonicalTempDir(t), "ssh-argv.json")
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_SSH_ARGV="+argvLog)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 0)
	for _, name := range []string{"a/b/protected", "a/x/b/protected", ".ws-staging/stale/protected", ".ws-ephemeral/stale/protected", "tree/input"} {
		if _, err := os.Stat(filepath.Join(work, name)); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"obsolete", "a/b/unsent", ".ws-staging/local/unsent"} {
		if _, err := os.Stat(filepath.Join(work, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	b, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	if err := json.Unmarshal(b, &args); err != nil {
		t.Fatal(err)
	}
	found := false
	for i, arg := range args {
		if arg == "-i" && i+1 < len(args) && args[i+1] == identity {
			found = true
		}
	}
	if !found {
		t.Fatalf("identity argv boundary lost: %v", args)
	}
}

func TestLockRemoteSftpAutoAndExplicit(t *testing.T) {
	for _, mode := range []string{"auto-no-local", "auto-transport", "auto-stall", "sftp"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			bin := wstestutil.CanonicalTempDir(t)
			script := "#!/bin/sh\nexec '" + strings.ReplaceAll(f.self, "'", "'\\''") + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "sftp"), []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			rsync := filepath.Join(bin, "rsync")
			if err := os.WriteFile(rsync, []byte("#!/bin/sh\nexit 12\n"), 0755); err != nil {
				t.Fatal(err)
			}
			driver := wslockremote.SyncDriverAuto
			if mode == "sftp" {
				driver = wslockremote.SyncDriverSftp
			}
			// Exercise the rsync/sftp fallback ladder explicitly. Compression
			// auto with a capable worker now prefers mux tar instead.
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: driver, KeepaliveSec: 5, Compression: wslockremote.CompressionOff}})
			controllerPut(t, filepath.Join(f.work, "tree/input"), "from out-of-band sftp")
			opts := f.opts
			opts.Remote.Sync = []string{"tree"}
			opts.Cwd = "tree"
			upload := filepath.Join(wstestutil.CanonicalTempDir(t), "uploaded")
			// PATH and the fake-client marker exist only in the job environment.
			opts.Env = append(opts.Env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "LOCK_CONTROLLER_FAKE_SFTP=1", "LOCK_CONTROLLER_UPLOAD="+upload)
			deps := lockRemoteControllerDeps{LookRsync: func() string { return rsync }}
			if mode == "auto-no-local" {
				deps.LookRsync = func() string { return "" }
			}
			if mode == "auto-stall" {
				if wslockremote.LookRsync() == "" {
					t.Skip("real rsync timeout unavailable; fake-client tests cover timeout classification")
				}
				deps.LookRsync = wslockremote.LookRsync
				opts.Env = append(opts.Env, "LOCK_CONTROLLER_RSYNC_STALL=1")
			}
			a := f.start(t, opts, deps)
			a.wait(t, 0)
			target, err := os.ReadFile(upload)
			if err != nil || !strings.HasSuffix(string(target), "/changes.tar") {
				t.Fatalf("upload=%s err=%v", target, err)
			}
			work := filepath.Join(f.remote, "Projects", "my-project", wslockremote.WorktreeKey(f.work)+"__heavy")
			body, err := os.ReadFile(filepath.Join(work, "tree/input"))
			if err != nil || string(body) != "from out-of-band sftp" {
				t.Fatalf("body=%s err=%v", body, err)
			}
			stages, err := os.ReadDir(filepath.Join(work, ".ws-staging"))
			if err != nil || len(stages) != 0 {
				t.Fatalf("stages=%v err=%v", stages, err)
			}
			f.connections(t, 1)
		})
	}
}

func TestLockRemoteSyncWorkDirReply(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "profile"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "work", "lane", "hold", 0)
	p.send(t, s)
	m := p.state(t, "syncing")
	want := filepath.Join(s.RemoteRoot, "Projects", s.Project, s.WorktreeKey+"__"+s.Lane)
	if m.WorkDir != want {
		t.Fatalf("work_dir=%q want=%q", m.WorkDir, want)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
}
