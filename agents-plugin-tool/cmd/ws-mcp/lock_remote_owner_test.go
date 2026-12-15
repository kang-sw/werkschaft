package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestLockRemoteWorkerOwner(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("WS_CACHE_HOME", t.TempDir())
			f := newControllerFixture(t)
			rt := lockRuntime{Dir: f.work, Executable: f.self, Env: f.opts.Env}
			flags := []string{"--profile", f.opts.Remote.Profile, "--project", f.opts.Remote.Project,
				"--ssh-program", f.self, "--lane", f.opts.Lane}
			if mode == wslockremote.ModeHold {
				flags = append(flags, "--hold")
			}
			dir, err := wslock.LaneDir(f.root, f.opts.Lane)
			if err != nil {
				t.Fatal(err)
			}
			a := startOwnerAttempt(t, rt, "team A/α", flags...)
			a.waitRecord(t, dir, "held")
			// The same remote lease guards a local payload only in hold mode.
			line := a.out.line(t, "RUNTIME ")
			if local := strings.HasPrefix(line, "RUNTIME "+f.work+" "); local != (mode == wslockremote.ModeHold) {
				t.Fatalf("mode=%s local worktree=%q payload=%q", mode, f.work, line)
			}
			a.release(t)
			remoteEmpty(t, f.root, f.opts.Lane, a.domain)
		})
	}
}

func TestLockRemoteOwnerWithoutWave2aFeatures(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	f := newControllerFixture(t)
	startPath := filepath.Join(t.TempDir(), "start.json")
	opts := f.opts
	opts.Owner = "team A/α"
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker-no-wave2a", "LOCK_CONTROLLER_START="+startPath)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 0)
	raw, err := os.ReadFile(startPath)
	if err != nil {
		t.Fatal(err)
	}
	var start wslockremote.Control
	if err := json.Unmarshal(raw, &start); err != nil || start.Type != wslockremote.ControlStart || start.Owner != opts.Owner {
		t.Fatalf("old worker received %s, want start with owner %q, err=%v", raw, opts.Owner, err)
	}
}
