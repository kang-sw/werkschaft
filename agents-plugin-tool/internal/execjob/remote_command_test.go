package execjob

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsholder"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRemoteCommandSpill(t *testing.T) {
	for _, windows := range []bool{false, true} {
		for _, size := range []int{100, 46 << 10} {
			cmd := strings.Repeat("x", size)
			argv := []string{"ws-mcp.exe", "lock", "probe", "--profile", "builder", "--shell", "--", cmd}
			path := filepath.Join(t.TempDir(), "scripts", "job.sh")
			got, err := spillRemoteCommand(argv, windows, path)
			if err != nil {
				t.Fatal(err)
			}
			if !windows || size == 100 {
				if !reflect.DeepEqual(got, argv) {
					t.Fatal("ordinary argv changed")
				}
				if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
					t.Fatalf("normal path touched scripts: %v", err)
				}
				continue
			}
			if !reflect.DeepEqual(got[len(got)-3:], []string{"--cmd-file", path, "--"}) {
				t.Fatalf("spill argv: %q", got)
			}
			raw, err := os.ReadFile(path)
			if err != nil || string(raw) != cmd {
				t.Fatalf("spill round trip: %v", err)
			}
			fx := newHostedFixture(t, time.Hour)
			j := &hostedJob{scriptPath: path, done: make(chan struct{}), out: fx.h.rings.NewJob("script-test")}
			fx.h.mu.Lock()
			cleanup := fx.h.endLocked(j)
			fx.h.mu.Unlock()
			fx.h.finishScriptCleanup(cleanup)
			fx.h.Close()
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("terminal spill remains: %v", err)
			}
		}
	}
}

func TestRemoteCommandPreflight(t *testing.T) {
	for _, probe := range []bool{false, true} {
		for _, cmd := range []string{strings.Repeat("x", 46<<10), strings.Repeat("x", 65<<10), strings.Repeat("\n", 33<<10)} {
			req := HostedLaunch{Argv: []string{cmd}, Lock: &LockSpec{Profile: "builder", Shell: true}}
			if probe {
				req.Lock = nil
				req.Probe = &ProbeSpec{Profile: "builder", Shell: true}
			}
			err := preflightRemotePayload(req)
			if len(cmd) == 46<<10 {
				if err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), "64 KiB") || !strings.Contains(err.Error(), "synced file") {
				t.Fatalf("preflight: %v", err)
			}
		}
	}
}

func TestRemoteCommandPreflightBeforeSpawn(t *testing.T) {
	for _, probe := range []bool{false, true} {
		fx := newHostedFixture(t, time.Hour)
		root := t.TempDir()
		fx.h.opts.LockBinary = "ws-mcp"
		req := HostedLaunch{Owner: "lead", Root: root, Cwd: root, Argv: []string{strings.Repeat("x", 65<<10)}, Lock: &LockSpec{Profile: "builder", Shell: true}}
		if probe {
			req.Lock = nil
			req.Probe = &ProbeSpec{Profile: "builder", Shell: true}
		}
		_, err := fx.h.Launch(context.Background(), make(chan struct{}), req)
		if err == nil || !strings.Contains(err.Error(), "synced file") {
			t.Fatalf("preflight: %v", err)
		}
		fx.holders.mu.Lock()
		n := len(fx.holders.launched)
		fx.holders.mu.Unlock()
		if n != 0 {
			t.Fatal("holder launched before payload preflight")
		}
		fx.h.Close()
	}
}

// A holder may return a terminal Spawn reply before its exit event arrives.
// Suppress the event entirely to prove the reply independently settles the job.
type launchFailedReplyHolders struct{ HostedHolders }

func (f launchFailedReplyHolders) Spawn(string, wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	code := -1
	return wsholder.ChildStatus{State: "exited", ExitCode: &code, Reason: "launch_failed", Detail: "CreateProcess: command line too long"}, nil
}
func TestHostedLaunchFailedSpawnReply(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	fx.h.opts.Holders = launchFailedReplyHolders{fx.holders}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Terminal() || v.Error != "launch failed: CreateProcess: command line too long" || v.ExitCode == nil || *v.ExitCode != -1 {
		t.Fatalf("spawn failure: %+v", v)
	}
	fx.h.Close()
	fx.holders.mu.Lock()
	stopped := len(fx.holders.stopped)
	fx.holders.mu.Unlock()
	if stopped == 0 {
		t.Fatal("failed child holder was not retired")
	}
}
