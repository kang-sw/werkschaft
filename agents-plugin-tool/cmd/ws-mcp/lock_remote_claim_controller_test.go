package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if len(os.Args) < 2 || os.Args[1] != "claim-sync-env" {
		return
	}
	data, err := json.Marshal(map[string]string{"mode": os.Getenv("WS_SYNC_MODE"), "work": os.Getenv("WS_SYNC_REMOTE_WORKDIR")})
	if err != nil || os.WriteFile(os.Getenv("CLAIM_SYNC_ENV_OUTPUT"), data, 0600) != nil {
		os.Exit(91)
	}
	os.Exit(0)
}

func remoteClaimControllerProtocolFixture(c *wslockremote.Conn) {
	_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing",
		WorkDir: os.Getenv("CLAIM_CONTROLLER_WORKDIR"), EffectiveSyncMode: os.Getenv("CLAIM_CONTROLLER_EFFECTIVE_MODE")})
	for req := range c.Controls() {
		if req.Type == wslockremote.ControlRun {
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: 0, Outcome: "pass"})
		}
		if req.Type == wslockremote.ControlFinish {
			_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: 0, Outcome: "pass"})
			return
		}
	}
}

func TestRemoteClaimControllerEffectiveSyncModeReachesDriver(t *testing.T) {
	for _, tc := range []struct{ initial, effective, want string }{
		{"incremental", "ephemeral", "ephemeral"},
		{"incremental", "", "incremental"},
		{"incremental", "future-mode", "incremental"},
		{"ephemeral", "incremental", "ephemeral"},
	} {
		t.Run(tc.initial+"/"+tc.effective, func(t *testing.T) {
			output := filepath.Join(wstestutil.CanonicalTempDir(t), "hook-env.json")
			promoted := filepath.Join(wstestutil.CanonicalTempDir(t), "private-work")
			t.Setenv("CLAIM_SYNC_ENV_OUTPUT", output)
			t.Setenv("CLAIM_CONTROLLER_EFFECTIVE_MODE", tc.effective)
			t.Setenv("CLAIM_CONTROLLER_WORKDIR", promoted)
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {
				Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self,
				SyncDriver: wslockremote.SyncDriverExternal, SyncExternalCmd: fmt.Sprintf("%q claim-sync-env", filepath.ToSlash(f.self)),
			}})
			opts := f.opts
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=claim-effective-mode")
			opts.Remote.SyncMode = tc.initial
			opts.Remote.Sync = []string{"tree"}
			if err := os.Mkdir(filepath.Join(f.work, "tree"), 0700); err != nil {
				t.Fatal(err)
			}
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			body, err := os.ReadFile(output)
			if err != nil {
				t.Fatalf("sync hook output: %v; %s", err, a.stderr.String())
			}
			var got map[string]string
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if got["mode"] != tc.want || got["work"] != promoted {
				t.Fatalf("hook=%v want mode=%s work=%s", got, tc.want, promoted)
			}
		})
	}
}
