package main

import (
	"fmt"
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

// Exercise setup, execution, finish, admission release and ephemeral removal
// through the real worker; the external target must survive all of them.
func wave2dNormalLifecycle(t *testing.T, payload string, maxCPU int) {
	t.Helper()
	root, target := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "sentinel"), []byte("linked data"), 0600); err != nil {
		t.Fatal(err)
	}
	locks := filepath.Join(root, "locks")
	p := startRemoteWorker(t, locks, filepath.Join(root, "profile"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "echo", 0)
	s.Argv = []string{os.Args[0], payload}
	s.StdinOpen, s.SyncMode = false, "ephemeral"
	s.RemoteLinks, s.MaxCPUCount = map[string]string{"cache": target}, maxCPU
	p.send(t, s)
	work := p.state(t, "syncing").WorkDir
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
	if _, err := os.Lstat(work); !os.IsNotExist(err) {
		t.Fatalf("workspace remains: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "sentinel")); err != nil || string(data) != "linked data" {
		t.Fatalf("target=%q err=%v", data, err)
	}
	remoteEmpty(t, locks, s.Lane, s.Domain)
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
