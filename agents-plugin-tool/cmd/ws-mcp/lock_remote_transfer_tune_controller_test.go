package main

import (
	"context"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteControllerTransferTune(t *testing.T) {
	for _, tc := range []struct{ compression, driver string }{
		{wslockremote.CompressionAuto, wslockremote.SyncDriverTar},
		{wslockremote.CompressionOff, wslockremote.SyncDriverSftp},
	} {
		t.Run(tc.compression, func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {
				Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self,
				SyncDriver: wslockremote.SyncDriverAuto, Compression: tc.compression,
			}})
			opts := f.opts
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=transfer-tune")
			starts := make(chan wslockremote.Control, 1)
			a := f.start(t, opts, lockRemoteControllerDeps{
				LookRsync: func() string { return "" },
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlStart {
						starts <- m
					}
					return c.SendControl(m)
				},
				Wakes: controllerWakeEvents(make(chan wsdashboard.LockWakeBody, 64)),
				Telemetry: func(profile string) *lockRemoteTelemetryForwarder {
					return newLockRemoteTelemetrySender(profile, func(context.Context) remoteTelemetrySender { return nil })
				},
			})
			a.wait(t, 0) // Orphan transfer_stats did not trigger unexpected-control exit.
			select {
			case start := <-starts:
				if start.Transport != tc.driver {
					t.Fatalf("compression=%s driver=%s want=%s", tc.compression, start.Transport, tc.driver)
				}
			default:
				t.Fatal("no start frame")
			}
		})
	}
}
