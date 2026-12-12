package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHostedExecTimeoutReloadRealHolder(t *testing.T) {
	if testing.Short() {
		t.Skip("real holder subprocess fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	state, root := t.TempDir(), t.TempDir()
	first := openHostedExecDaemon(t, state, 100*time.Millisecond)
	t.Cleanup(first.close)
	// Deliberately block until the persisted deadline cancels this real payload.
	v, err := first.hosted.Launch(context.Background(), make(chan struct{}), execjob.HostedLaunch{
		Owner: "lead", Tool: "exec.run", Root: root, Cwd: root, Argv: []string{python, "-c", "import time; print('ready',flush=True); time.sleep(30)"},
		Environ: os.Environ(), Timeout: 3 * time.Second,
	})
	if err != nil || v.Outcome != execjob.OutcomeConverted || v.DeadlineAt == 0 {
		t.Fatalf("launch %+v %v", v, err)
	}
	if v.PID <= 0 || !timeoutReloadPIDAlive(v.PID) {
		t.Fatalf("payload not alive before reload: %+v", v)
	}
	first.close() // Detach without stopping the holder.
	second := openHostedExecDaemon(t, state, 100*time.Millisecond)
	t.Cleanup(func() { second.stopAll(); second.close() })
	wstestutil.WaitFor(t, 15*time.Second, "reopened deadline expiry", func() (bool, string) {
		got, e := second.hosted.Get("lead", v.ID)
		return e == nil && got.State == execjob.HostedTimedOut && got.Notice == execjob.NoticeDelivered, got.State
	})
	if n := waitNotice(t, second, "reloaded timeout"); !strings.Contains(n, "timed out after timeout_sec=3") {
		t.Fatal(n)
	}
	waitFor(t, "reloaded timeout payload gone", func() bool { return !timeoutReloadPIDAlive(v.PID) })
	// Holder removal follows the joined whole-tree stop, including payload reaping.
	waitFor(t, "timed out holder gone", func() bool {
		for _, h := range second.holders.List().Holders {
			if h.ID == v.HolderID {
				return false
			}
		}
		return true
	})
}
