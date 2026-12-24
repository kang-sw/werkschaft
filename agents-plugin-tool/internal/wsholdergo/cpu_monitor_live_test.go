//go:build timing && darwin

package wsholdergo

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// This helper is a subprocess only when selected with its private argument.
func TestCPULiveChild(t *testing.T) {
	mode := ""
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "--cpu-live-child=") {
			mode = strings.TrimPrefix(arg, "--cpu-live-child=")
		}
	}
	if mode == "" {
		return
	}
	if mode == "short" {
		fmt.Fprintln(os.Stdout, "short-ready")
		os.Exit(0)
	}
	if mode == "burn" {
		runtime.GOMAXPROCS(1)
		var start [1]byte
		if _, err := io.ReadFull(os.Stdin, start[:]); err != nil {
			os.Exit(2)
		}
		v := uint64(1)
		for {
			for i := 0; i < 4096; i++ {
				v = v*6364136223846793005 + 1
			}
			runtime.KeepAlive(v)
		}
	}
	if mode != "group" {
		os.Exit(3)
	}
	exe, err := os.Executable()
	if err != nil {
		os.Exit(4)
	}
	var children []*exec.Cmd
	var inputs []io.WriteCloser
	for i := 0; i < 2; i++ {
		cmd := exec.Command(exe, "-test.run=^TestCPULiveChild$", "--", "--cpu-live-child=burn")
		cmd.Env = []string{}
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			os.Exit(5)
		}
		if err := cmd.Start(); err != nil {
			for _, p := range children {
				p.Process.Kill()
				p.Wait()
			}
			os.Exit(6)
		}
		children = append(children, cmd)
		inputs = append(inputs, in)
	}
	fmt.Fprintf(os.Stdout, "group-ready:%d,%d\n", children[0].Process.Pid, children[1].Process.Pid)
	var start [1]byte
	if _, err := io.ReadFull(os.Stdin, start[:]); err == nil {
		for _, in := range inputs {
			in.Write(start[:])
			in.Close()
		}
	}
	io.Copy(io.Discard, os.Stdin)
	for _, cmd := range children {
		cmd.Process.Kill()
	}
	for _, cmd := range children {
		cmd.Wait()
	}
	os.Exit(0)
}

func TestCPULiveDarwinServicePrioritySmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("opt-in actual CPU measurement")
	}
	var mu sync.Mutex
	processes := map[string]*unixProcess{}
	s := testService(t, Options{Starter: StartFunc(func(ctx context.Context, spec SpawnSpec) (Process, error) {
		p, err := (nativeStarter{}).Start(ctx, spec)
		if err == nil {
			mu.Lock()
			processes[spec.ChildID] = p.(*unixProcess)
			mu.Unlock()
		}
		return p, err
	})})
	c := testClient(t, s)
	log := collect(t, c)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	spawn := func(mode string) (string, Status) {
		id, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec := nativeSpec(t, id, "exec", "wait")
		spec.Argv = []string{spec.Argv[0], "-test.run=^TestCPULiveChild$", "--", "--cpu-live-child=" + mode}
		spec.MonitorCPU = true
		st, err := c.Spawn(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		return id, st
	}
	short, _ := spawn("short")
	shortEvents := log.waitExit(t, short)
	for _, ev := range shortEvents {
		if ev.CPUAdvisory != nil {
			t.Fatalf("short command advisory: %+v", ev)
		}
	}
	st := waitState(t, s, short, "exited")
	if st.CPUAdvisory != nil {
		t.Fatal("short command retained advisory")
	}
	mu.Lock()
	shortCPU := processes[short].CPUTimeAfterWait()
	mu.Unlock()
	t.Logf("short command: CPU=%v, advisory absent", shortCPU)
	started := time.Now()
	id, initial := spawn("group")
	var pids []int
	wstestutil.Wait(t, "idle root published two child PIDs before CPU release", func() (bool, string) {
		var output strings.Builder
		for _, ev := range log.snapshot(id) {
			if ev.Op == "output" {
				output.Write(ev.Data)
			}
		}
		for _, line := range strings.Split(output.String(), "\n") {
			if strings.HasPrefix(line, "group-ready:") {
				for _, raw := range strings.Split(strings.TrimPrefix(line, "group-ready:"), ",") {
					pid, err := strconv.Atoi(raw)
					if err != nil {
						return false, line
					}
					pids = append(pids, pid)
				}
				return len(pids) == 2, line
			}
		}
		return false, output.String()
	})
	st, err := c.Status(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	pids = append([]int{st.PID}, pids...)
	nice := func(pid int) int {
		raw, err := unix.Getpriority(unix.PRIO_PROCESS, pid)
		if err != nil {
			t.Fatal(err)
		}
		return cpuSignedNice(raw)
	}
	baseline := make(map[int]int)
	for _, pid := range pids {
		baseline[pid] = nice(pid)
		if baseline[pid] >= 10 {
			t.Fatalf("smoke requires a normal-priority test parent; pid=%d nice=%d", pid, baseline[pid])
		}
	}
	if _, err := c.Stdin(ctx, id, initial.AttachmentEpoch, []byte{1}, false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "actual group CPU threshold advisory", func() (bool, string) {
		var err error
		st, err = c.Status(ctx, id)
		return err == nil && st.CPUAdvisory != nil, fmt.Sprintf("status=%+v err=%v", st, err)
	})
	if !st.CPUAdvisory.Demoted {
		t.Fatalf("actual demotion failed: %+v", st.CPUAdvisory)
	}
	for _, pid := range pids {
		after := nice(pid)
		t.Logf("pid=%d nice before=%d after=%d", pid, baseline[pid], after)
		if after < 10 || after <= baseline[pid] {
			t.Fatalf("pid=%d was not lowered", pid)
		}
	}
	t.Logf("group threshold: wall=%v CPU=%v demoted=%v", time.Since(started), st.CPUAdvisory.CPUTime, st.CPUAdvisory.Demoted)
	if _, err := c.Stdin(ctx, id, initial.AttachmentEpoch, nil, true); err != nil {
		t.Fatal(err)
	}
	for _, ev := range log.waitExit(t, id) {
		if ev.Op == "exit" && (ev.CPUAdvisory == nil || *ev.CPUAdvisory != *st.CPUAdvisory) {
			t.Fatalf("terminal lost advisory: %+v", ev)
		}
	}
}
