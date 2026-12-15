package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemotePayloadPIDHold(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Remote.Hold = true
	opts.Payload = []string{f.self, "remote-fixture", "hold", "0"}
	var mu sync.Mutex
	var pids []int
	a := f.start(t, opts, lockRemoteControllerDeps{OnPayloadPID: func(pid int) { mu.Lock(); pids = append(pids, pid); mu.Unlock() }})
	var actual int
	wstestutil.Wait(t, "local hold payload READY", func() (bool, string) {
		text := a.out.String()
		n, _ := fmt.Sscanf(text, "READY %d", &actual)
		return n == 1 && actual > 0, text
	})
	a.cancel()
	wstestutil.WaitSignal(t, "hold controller joined", a.done)
	mu.Lock()
	defer mu.Unlock()
	if len(pids) != 1 || pids[0] != actual {
		t.Fatalf("notifications=%v actual local PID=%d", pids, actual)
	}
}

func TestRemotePayloadPIDAbsent(t *testing.T) {
	for _, mode := range []string{"run", "probe", "failed-hold"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Payload = []string{f.self, "remote-fixture", "hold-env", "0"}
			want := 0
			switch mode {
			case "probe":
				opts.Remote.Probe = true
				if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
					want = 3
				}
			case "failed-hold":
				opts.Remote.Hold = true
				opts.Payload = []string{filepath.Join(f.work, "missing-payload")}
				want = 127
			}
			var mu sync.Mutex
			var pids []int
			a := f.start(t, opts, lockRemoteControllerDeps{OnPayloadPID: func(pid int) { mu.Lock(); pids = append(pids, pid); mu.Unlock() }})
			a.wait(t, want)
			wstestutil.WaitSignal(t, "controller completed notifications", a.done)
			mu.Lock()
			defer mu.Unlock()
			if len(pids) != 0 {
				t.Fatalf("%s published local payload PID: %v", mode, pids)
			}
		})
	}
}
