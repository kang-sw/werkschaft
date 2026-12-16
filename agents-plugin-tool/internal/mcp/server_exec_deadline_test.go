package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/pythonresolve"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLocalExecDeadline(t *testing.T) {
	for _, name := range []string{"exec.shell", "exec.run"} {
		t.Run(name, func(t *testing.T) {
			fx := newHostedExecFixture(t, 5*time.Second)
			for _, sec := range []any{nil, 0, 604801, 9223372036} {
				args := map[string]any{}
				if name == "exec.shell" {
					args["cmd"] = "echo deadline"
				} else {
					args["exe"] = "echo"
					args["args"] = []string{"deadline"}
				}
				if sec != nil {
					args["timeout_sec"] = sec
				}
				out, failed := fx.call(name, args)
				if failed {
					t.Fatal(out)
				}
				views, _ := fx.hosted.List("lead")
				id := lineValue(t, execIDLine, out)
				found := false
				for _, v := range views {
					if v.ID == id {
						found = true
						want := time.Duration(0)
						if sec != nil {
							want = time.Duration(sec.(int)) * time.Second
						}
						if v.Timeout() != want {
							t.Fatalf("timeout %v want %v", v.Timeout(), want)
						}
					}
				}
				if !found {
					t.Fatal("launched job missing")
				}
			}
			before, _ := fx.hosted.List("lead")
			for _, sec := range []any{-1, 9223372037, json.Number("1e30")} {
				args := map[string]any{"timeout_sec": sec}
				if name == "exec.shell" {
					args["cmd"] = "echo deadline"
				} else {
					args["exe"] = "echo"
				}
				out, failed := fx.call(name, args)
				if !failed || !strings.Contains(out, name+": timeout_sec") {
					t.Fatalf("%v %s", failed, out)
				}
			}
			after, _ := fx.hosted.List("lead")
			if len(after) != len(before) {
				t.Fatal("invalid call launched")
			}
		})
	}
}
func TestHostedDeadlineMeta(t *testing.T) {
	t.Parallel()

	v := execjob.HostedView{HostedJobRow: execjob.HostedJobRow{State: execjob.HostedTimedOut, StartedAt: 1000, DeadlineAt: 4000}}
	if got := hostedStatus(v); got != "timed out after 3s" {
		t.Fatal(got)
	}
	var b strings.Builder
	writeHostedMeta(&b, v, 0)
	if !strings.Contains(b.String(), "timeout_sec: 3\n") {
		t.Fatal(b.String())
	}
}

func TestLocalExecDeadlineReadOnly(t *testing.T) {
	for _, name := range []string{"exec.shell", "exec.run"} {
		t.Run(name, func(t *testing.T) {
			fx := newHostedExecFixture(t, 5*time.Second)
			fx.s.fileWrites = &FileWriteSession{Authority: wsfs.AuthorityReadOnly}
			args := map[string]any{"timeout_sec": 604801}
			if name == "exec.shell" {
				args["cmd"] = "echo deadline"
			} else {
				args["exe"] = "echo"
				args["args"] = []string{"deadline"}
			}
			out, bad := fx.call(name, args)
			if bad {
				t.Fatal(out)
			}
			views, _ := fx.hosted.List("lead")
			if len(views) != 1 || views[0].Timeout() != 604801*time.Second {
				t.Fatalf("%+v", views)
			}
		})
	}
}

func timeoutPython(t *testing.T) string {
	t.Helper()
	python, _, err := pythonresolve.ResolveWithDeadline(runtime.GOOS, os.Getenv, nil, wstestutil.WaitDeadline(t))
	if err != nil {
		t.Fatal(err)
	}
	return python
}

// The long child sleeps deliberately keep the tree alive until holder cancellation.
func TestLocalExecTimeoutSyncTree(t *testing.T) {
	for _, tool := range []string{"exec.run", "exec.shell"} {
		t.Run(tool, func(t *testing.T) {
			if tool == "exec.shell" && runtime.GOOS == "windows" {
				t.Skip("MSYS $! is not a Windows PID")
			}
			fx := newHostedExecFixture(t, 10*time.Second)
			args := map[string]any{"timeout_sec": 1}
			if tool == "exec.run" {
				args["exe"] = timeoutPython(t)
				args["args"] = []string{"-c", "import subprocess,sys,time; p=subprocess.Popen([sys.executable,'-c','import time; time.sleep(30)']); print('PID',p.pid,flush=True); time.sleep(30)"}
			} else {
				args["cmd"] = "sleep 30 & echo PID $!; wait"
			}
			out, bad := fx.call(tool, args)
			if bad || !strings.Contains(out, "status: timed out after 1s") {
				t.Fatalf("expiry: %v %s", bad, out)
			}
			pid, err := strconv.Atoi(lineValue(t, regexp.MustCompile(`(?m)^PID ([0-9]+)\r?$`), out))
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "timeout grandchild gone", func() (bool, string) { return !deadlinePIDAlive(pid), fmt.Sprintf("PID %d", pid) })
		})
	}
}

func TestLocalExecTimeoutAsyncConverted(t *testing.T) {
	testLocalExecTimeoutAsync(t, false)
}
func TestLocalExecTimeoutStdinOpen(t *testing.T) {
	testLocalExecTimeoutAsync(t, true)
}
func testLocalExecTimeoutAsync(t *testing.T, stdin bool) {
	t.Helper()
	fx := newHostedExecFixture(t, 250*time.Millisecond)
	sec, script := 2, "import time; time.sleep(30)"
	args := map[string]any{"exe": timeoutPython(t)}
	if stdin {
		sec, script = 1, "import sys; print('reading stdin',flush=True); sys.stdin.read()"
		args["async"] = true
		args["stdin_open"] = true
	}
	args["args"], args["timeout_sec"] = []string{"-c", script}, sec
	out, bad := fx.call("exec.run", args)
	prefix := "converted to async"
	if stdin {
		prefix = "started async"
	}
	if bad || !strings.HasPrefix(out, prefix) {
		t.Fatalf("launch: %v %s", bad, out)
	}
	id := lineValue(t, execIDLine, out)
	status := fmt.Sprintf("timed out after %ds", sec)
	wstestutil.Wait(t, "terminal timeout and notice", func() (bool, string) {
		v, err := fx.hosted.Get("lead", id)
		ns := fx.sessions.list()
		return err == nil && v.State == execjob.HostedTimedOut && v.Notice == execjob.NoticeDelivered && len(ns) > 0, fmt.Sprintf("%+v notices %q error %v", v, ns, err)
	})
	for _, tool := range []string{"exec.tail", "exec.list", "exec.stop"} {
		a := map[string]any{"exec_id": id}
		if tool == "exec.list" {
			a = nil
		}
		text, bad := fx.call(tool, a)
		if bad || !strings.Contains(text, status) {
			t.Fatalf("%s: %v %s", tool, bad, text)
		}
	}
	// Close joins background notice work; count after terminal delivery and stop.
	if err := fx.hosted.Close(); err != nil {
		t.Fatal(err)
	}
	ns := fx.sessions.list()
	if len(ns) != 1 || !strings.Contains(ns[0], fmt.Sprintf("timed out after timeout_sec=%d", sec)) {
		t.Fatalf("notices %q", ns)
	}
	v, err := fx.hosted.Get("lead", id)
	if err != nil || v.State != execjob.HostedTimedOut {
		t.Fatalf("stop changed terminal: %+v %v", v, err)
	}
}
