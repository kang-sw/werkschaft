package main

import (
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestHostedLockForcesTarAndSkipsRsyncProbe(t *testing.T) {
	for _, tc := range []struct {
		name, driver string
	}{
		{name: "auto"},
		{name: wslockremote.SyncDriverRsync, driver: wslockremote.SyncDriverRsync},
		{name: wslockremote.SyncDriverSftp, driver: wslockremote.SyncDriverSftp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {
				Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: tc.driver,
			}})
			controllerPut(t, f.work+"/tree/input", "hosted contents")
			opts := f.opts
			opts.Remote.Sync = []string{"tree"}
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=transfer-tune", "LOCK_CONTROLLER_RSYNC_HELLO=1")
			rt := processLockRuntime()
			rt.HostedInHolder = true
			opts.Runtime = &rt
			looked := 0
			starts := make(chan wslockremote.Control, 1)
			a := f.start(t, opts, lockRemoteControllerDeps{
				LookRsync: func() string {
					looked++
					return f.self
				},
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlStart {
						starts <- m
					}
					return c.SendControl(m)
				},
			})
			a.wait(t, 0)
			start := <-starts
			if start.Transport != wslockremote.SyncDriverTar {
				t.Fatalf("hosted profile driver=%q selected transport=%q", tc.name, start.Transport)
			}
			if looked != 0 {
				t.Fatalf("hosted controller called LookRsync %d times", looked)
			}
			if rt.Executable != "" {
				t.Fatalf("hosted runtime retained bridge executable %q", rt.Executable)
			}
			notices := strings.Count(a.stderr.String(), "ws-mcp lock: notice:")
			wantNotices := 0
			if tc.driver != "" && tc.driver != wslockremote.SyncDriverTar {
				wantNotices = 1
				if !strings.Contains(a.stderr.String(), "profile sync_driver \""+tc.driver+"\" applies to the CLI") {
					t.Fatalf("stderr=%s", a.stderr.String())
				}
			}
			if notices != wantNotices {
				t.Fatalf("notice count=%d want=%d stderr=%s", notices, wantNotices, a.stderr.String())
			}
		})
	}
}

func TestHostedLockHoldAndProbeSelectNone(t *testing.T) {
	hello := wslockremote.Control{HasRsync: true, Features: remoteWorkerFeatures(runtime.GOOS)}
	profile := wslockremote.Profile{SyncDriver: wslockremote.SyncDriverRsync}
	for _, mode := range []string{wslockremote.ModeHold, wslockremote.ModeProbe} {
		t.Run(mode, func(t *testing.T) {
			drivers, err := selectLockRemoteSyncDrivers(profile, wslockremote.Control{Mode: mode}, hello, "rsync", true)
			if err != nil {
				t.Fatal(err)
			}
			if len(drivers) != 1 || drivers[0].Name() != wslockremote.SyncDriverNone {
				t.Fatalf("mode=%s drivers=%v", mode, drivers)
			}
		})
	}
}
