//go:build darwin || linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type execLockedFixture struct {
	h          *execjob.Hosted
	holders    *wsholdertest.Host
	projection *wslockview.Projector
	root       string
	payload    string
	environ    []string
}

func newExecLockedFixture(t *testing.T, binary string) *execLockedFixture {
	t.Helper()
	root := t.TempDir()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	projection, err := wslockview.New(filepath.Join(root, "locks"))
	if err != nil {
		t.Fatal(err)
	}
	link := &hostedExecLink{}
	holders := wsholdertest.New(wsholder.Options{Dir: filepath.Join(root, wsholder.DirName), Python: python, OnExit: link.onExit(func(wsholder.Descriptor, wsholder.Exit) error { return nil })})
	holders.AddSink(link)
	store, err := execjob.OpenHostedStore(filepath.Join(root, hostedExecStoreName))
	if err != nil {
		t.Fatal(err)
	}
	h, err := execjob.NewHosted(execjob.HostedOptions{Holders: holders, Store: store, Sessions: allowSessions{}, ExitDir: filepath.Join(root, hostedExecExitsName), LockBinary: binary, LockRoot: filepath.Join(root, "locks"), LockProfileFile: filepath.Join(root, "absent-profile"), Locks: projection})
	if err != nil {
		t.Fatal(err)
	}
	link.hosted.Store(h)
	h.Start()
	f := &execLockedFixture{h: h, holders: holders, projection: projection, root: root, payload: payload, environ: lockTestEnv(t, os.Environ())}
	t.Cleanup(func() {
		// Stop joins the holder and its controller before temporary stores go away.
		for _, info := range holders.List().Holders {
			if err := holders.Stop(info.ID); err != nil {
				t.Error(err)
			}
		}
		_ = h.Close()
		holders.Close()
		_ = projection.Close()
	})
	return f
}

func (f *execLockedFixture) request(mode, sentinel string) execjob.HostedLaunch {
	return execjob.HostedLaunch{Owner: "lead", Tool: "exec.locked", Root: f.root, Cwd: f.root,
		Argv: []string{f.payload, "-test.run=^TestLockPayloadFixture$"}, Environ: append(append([]string(nil), f.environ...), "LOCK_TEST_MODE="+mode, "LOCK_TEST_SENTINEL="+sentinel),
		StdinOpen: true, Async: true, Lock: &execjob.LockSpec{Lane: "build", ETA: "1m", Notice: "fixture notice"}}
}
func (f *execLockedFixture) launch(t *testing.T, req execjob.HostedLaunch) execjob.HostedView {
	t.Helper()
	v, err := f.h.Launch(context.Background(), make(chan struct{}), req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.Argv, req.Argv) || v.LockDomain == "" || v.LockLane != "build" || v.LockETA != "1m" || !strings.Contains(v.LockNotice, "fixture notice") {
		t.Fatalf("payload metadata = %+v", v)
	}
	return v
}
func (f *execLockedFixture) wait(t *testing.T, id, state string) execjob.HostedView {
	t.Helper()
	var got execjob.HostedView
	wstestutil.Wait(t, "locked job "+state, func() (bool, string) {
		var err error
		got, err = f.h.Get("lead", id)
		return err == nil && got.LockState == state && (state != "queued" || got.QueuePosition == 1), fmt.Sprintf("%+v %v", got, err)
	})
	return got
}
func (f *execLockedFixture) output(t *testing.T, id, marker string) string {
	t.Helper()
	var output string
	wstestutil.Wait(t, "payload output "+marker, func() (bool, string) {
		_, tail, err := f.h.Tail("lead", id, 8192)
		output = string(tail.Data)
		return err == nil && strings.Contains(output, marker), fmt.Sprintf("%q %v", output, err)
	})
	return output
}
func (f *execLockedFixture) release(t *testing.T, id string) {
	t.Helper()
	if _, err := f.h.Write("lead", id, []byte("release\n"), true); err != nil {
		t.Fatal(err)
	}
	v := f.wait(t, id, "done")
	if v.ExitCode == nil || *v.ExitCode != 0 {
		t.Fatalf("payload failed: %+v", v)
	}
}
func (f *execLockedFixture) absent(t *testing.T, domain string) {
	t.Helper()
	wstestutil.Wait(t, "domain removed", func() (bool, string) {
		state, err := f.projection.State()
		if err != nil {
			return false, err.Error()
		}
		for _, lane := range state.Lanes {
			for _, a := range append(lane.Holders, lane.Waiters...) {
				if a.Domain == domain {
					return false, fmt.Sprint(a)
				}
			}
		}
		return true, fmt.Sprint(state)
	})
}
func execLockedNoSentinel(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("waiting payload entered: %s: %v", path, err)
	}
}

func TestHostedLockedFIFO(t *testing.T) {
	binary := buildDashboardTestBin(t, "")
	for _, syncCaller := range []bool{false, true} {
		t.Run(fmt.Sprintf("sync-conversion-%t", syncCaller), func(t *testing.T) {
			f := newExecLockedFixture(t, binary)
			sentinel := filepath.Join(f.root, "exclusive")
			first := f.launch(t, f.request("stdin", sentinel))
			f.output(t, first.ID, "ENTER ")
			f.wait(t, first.ID, "running")
			req := f.request("stdin", sentinel)
			if syncCaller {
				req.Async = false
				// This is only the synchronous scheduling budget. Fixture publication,
				// rather than elapsed time, proves the competing lock is waiting.
				req.Window = time.Second
			}
			second := f.launch(t, req)
			queued := f.wait(t, second.ID, "queued")
			if queued.QueuePosition != 1 {
				t.Fatalf("queued = %+v", queued)
			}
			if syncCaller && (second.Outcome != execjob.OutcomeConverted || second.LockState != "queued" || second.QueuePosition != 1) {
				t.Fatalf("converted reply = %+v", second)
			}
			if !syncCaller && second.Outcome != execjob.OutcomeAsync {
				t.Fatalf("async reply = %+v", second)
			}
			// A published waiter behind a live stdin-blocked holder cannot enter.
			f.wait(t, first.ID, "running")
			f.release(t, first.ID)
			f.output(t, second.ID, "ENTER ")
			f.wait(t, second.ID, "running")
			f.release(t, second.ID)
			f.absent(t, first.LockDomain)
			f.absent(t, second.LockDomain)
		})
	}
}

func TestHostedLockedStopQueued(t *testing.T) {
	f := newExecLockedFixture(t, buildDashboardTestBin(t, ""))
	first := f.launch(t, f.request("stdin", filepath.Join(f.root, "first")))
	f.output(t, first.ID, "ENTER ")
	f.wait(t, first.ID, "running")
	sentinel := filepath.Join(f.root, "second")
	second := f.launch(t, f.request("stdin", sentinel))
	queued := f.wait(t, second.ID, "queued")
	if queued.QueuePosition != 1 {
		t.Fatal(queued)
	}
	execLockedNoSentinel(t, sentinel)
	if _, err := f.h.Stop("lead", second.ID); err != nil {
		t.Fatal(err)
	}
	f.wait(t, second.ID, "stopped")
	f.absent(t, second.LockDomain)
	execLockedNoSentinel(t, sentinel)
	f.release(t, first.ID)
	f.absent(t, first.LockDomain)
	execLockedNoSentinel(t, sentinel)
}

func TestHostedLockedStopRunningTree(t *testing.T) {
	f := newExecLockedFixture(t, buildDashboardTestBin(t, ""))
	first := f.launch(t, f.request("tree", ""))
	output := f.output(t, first.ID, "PIDS ")
	fields := strings.Fields(output[strings.Index(output, "PIDS "):])
	if len(fields) < 3 {
		t.Fatal(output)
	}
	var pids []int
	for _, raw := range fields[1:3] {
		pid, err := strconv.Atoi(raw)
		if err != nil || !lockPIDAlive(pid) {
			t.Fatalf("fixture PID %q is not alive: %v", raw, err)
		}
		pids = append(pids, pid)
	}
	f.wait(t, first.ID, "running")
	sentinel := filepath.Join(f.root, "second")
	req := f.request("stdin", sentinel)
	req.Environ = append(req.Environ, fmt.Sprintf("LOCK_TEST_DEAD_PIDS=%d %d", pids[0], pids[1]))
	second := f.launch(t, req)
	queued := f.wait(t, second.ID, "queued")
	if queued.QueuePosition != 1 {
		t.Fatal(queued)
	}
	execLockedNoSentinel(t, sentinel)
	if _, err := f.h.Stop("lead", first.ID); err != nil {
		t.Fatal(err)
	}
	f.wait(t, first.ID, "stopped")
	f.absent(t, first.LockDomain)
	// The successor independently checks both prior PIDs before announcing entry.
	f.output(t, second.ID, "ENTER ")
	for _, pid := range pids {
		if lockPIDAlive(pid) {
			t.Fatalf("domain member %d survived stop", pid)
		}
	}
	f.wait(t, second.ID, "running")
	f.release(t, second.ID)
	f.absent(t, second.LockDomain)
}
