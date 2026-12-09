package main

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func init() {
	if len(os.Args) != 2 || os.Args[1] != "wave2d-links-payload" {
		return
	}
	data, err := os.ReadFile(filepath.Join("cache", "sentinel"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(91)
	}
	fmt.Fprint(os.Stdout, string(data))
	os.Exit(0)
}

func TestWave2dRemoteLinksNormalLifecycle(t *testing.T) {
	wave2dNormalLifecycle(t, "wave2d-links-payload", 0)
}

type wave2dSyncTransport struct{ remoteProcessOpener }

func (o wave2dSyncTransport) SendControl(m wslockremote.Control) error { return o.p.c.SendControl(m) }

// Both retained runs sync real files. Worker-side protection must preserve
// links even when the sender does not declare link excludes.
func wave2dNormalLifecycle(t *testing.T, payload string, maxCPU int) {
	t.Helper()
	root, target, local := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(target, "sentinel"), "linked data")
	locks := filepath.Join(root, "locks")
	t.Setenv("LOCK_CONTROLLER_FAKE_SFTP", "1")
	t.Setenv("LOCK_CONTROLLER_UPLOAD", filepath.Join(root, "upload"))
	hello := wslockremote.Control{Features: []string{wslockremote.FeatureSyncV2, wslockremote.FeatureSyncSftp}}
	drivers, err := wslockremote.SelectSyncDriver(wslockremote.SyncDriverSftp, hello, "")
	if err != nil {
		t.Fatal(err)
	}
	var retained string
	for run := 1; run <= 2; run++ {
		controllerPut(t, filepath.Join(local, "normal"), strings.Repeat("updated", run))
		if run == 1 {
			controllerPut(t, filepath.Join(local, "remove-me"), "old")
		} else if err := os.Remove(filepath.Join(local, "remove-me")); err != nil {
			t.Fatal(err)
		}
		p := startRemoteWorker(t, locks, filepath.Join(root, "profile"), false)
		s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
		s.Argv = []string{os.Args[0], payload}
		s.StdinOpen, s.SyncMode = false, "incremental"
		s.Sync = []string{"."}
		s.RemoteLinks, s.MaxCPUCount = map[string]string{"cache": target}, maxCPU
		p.send(t, s)
		work := p.state(t, "syncing").WorkDir
		if run == 1 {
			retained = work
		} else if work != retained {
			t.Fatalf("workspace changed: %s != %s", work, retained)
		}
		if err := wslockremote.PushSyncDrivers(p.ctx, drivers, wslockremote.SyncPlan{LocalRoot: local, RemoteWorkdir: work, Dirs: s.Sync, Transport: wave2dSyncTransport{remoteProcessOpener{t, p}}, SftpProgram: os.Args[0], SSHProgram: os.Args[0], Env: os.Environ(), Hello: hello, Profile: wslockremote.Profile{Host: "fake-host"}}); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(work, "normal")); err != nil || string(data) != strings.Repeat("updated", run) {
			t.Fatalf("synced file=%q err=%v", data, err)
		}
		if run == 2 {
			if _, err := os.Stat(filepath.Join(work, "remove-me")); !os.IsNotExist(err) {
				t.Fatalf("delete diff: %v", err)
			}
		}
		p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
		p.state(t, "running")
		if m := p.state(t, "fetching"); m.Code != float64(0) {
			t.Fatalf("payload: %+v", m)
		}
		out, stderr := remoteOutput(t, p)
		if out != "linked data" || stderr != "" {
			t.Fatalf("stdout=%q stderr=%q", out, stderr)
		}
		p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
		if m := p.control(t, wslockremote.ControlExit); m.Code != float64(0) {
			t.Fatal(m)
		}
		p.wait(t, 0)
		link := filepath.Join(work, "cache")
		info, err := os.Lstat(link)
		if err != nil {
			t.Fatal(err)
		}
		// Go reports Windows directory junctions as ModeIrregular.
		// readRemoteLink requires a symlink on Unix and decodes reparse points on Windows.
		if got, linked, err := readRemoteLink(link, info); err != nil || !linked || !sameRemoteLinkTarget(got, target) {
			t.Fatalf("link target=%q linked=%v err=%v; want %q", got, linked, err, target)
		}
		if data, err := os.ReadFile(filepath.Join(link, "sentinel")); err != nil || string(data) != "linked data" {
			t.Fatalf("linked sentinel=%q err=%v", data, err)
		}
		if data, err := os.ReadFile(filepath.Join(target, "sentinel")); err != nil || string(data) != "linked data" {
			t.Fatalf("target=%q err=%v", data, err)
		}
		remoteEmpty(t, locks, s.Lane, s.Domain)
	}
}

func TestWave2dProbeCPUCapabilityGate(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, SyncDriver: wslockremote.SyncDriverNone, MaxCPUCount: 2}})
			opts := f.opts
			opts.Remote.Probe = true
			opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_OS="+goos, "LOCK_REMOTE_TEST_CODE=0", "LOCK_REMOTE_TEST_FEATURES="+wslockremote.FeatureProbe)
			sentStart := false
			a := f.start(t, opts, lockRemoteControllerDeps{SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlStart {
					sentStart = true
				}
				return c.SendControl(m)
			}})
			a.wait(t, 3)
			if sentStart || !strings.Contains(a.stderr.String(), "max_cpu_count") {
				t.Fatalf("sent=%v stderr=%s", sentStart, a.stderr.String())
			}
		})
	}
}
