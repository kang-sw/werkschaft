package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsholder"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWindowsScriptSpill(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scripts", "job.sh")
	for _, n := range []int{0, 4095, 4096, 4097, 12000} {
		script := strings.Repeat("#", n) + "\n"
		argv := []string{"C:/Git/bin/bash.exe", "--noprofile", "--norc", "-c", script}
		got, err := spillWindowsScript(argv, true, path)
		if err != nil {
			t.Fatal(err)
		}
		if len(script) <= 4096 {
			if !reflect.DeepEqual(got, argv) {
				t.Fatal(got)
			}
			if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
				t.Fatalf("short command touched script directory: %v", err)
			}
			continue
		}
		want := []string{argv[0], "--noprofile", "--norc", "--", filepath.ToSlash(path)}
		if !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != script {
			t.Fatalf("script: %v", err)
		}
		_ = os.Remove(path)
	}
	argv := []string{"bash.exe", "-c", strings.Repeat("x", 12000)}
	if got, err := spillWindowsScript(argv, false, path); err != nil || !reflect.DeepEqual(got, argv) {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsScriptStdinAndParameters(t *testing.T) {
	shellArgv, err := ShellArgv("true", os.Environ())
	if err != nil {
		t.Skip(err)
	}
	bash := shellArgv[0]
	if isWindowsWSLFallback(bash) || (runtime.GOOS != "windows" && !strings.Contains(strings.ToLower(filepath.Base(bash)), "bash")) {
		t.Skipf("skipping non-Git-Bash shell fallback %s", bash)
	}
	script := strings.Repeat("# padding\n", 1200) + `printf '%s|' "$#" "$@"; cat; exit 7`
	argv, err := spillWindowsScript([]string{"bash.exe", "--noprofile", "--norc", "-c", script}, true, filepath.Join(t.TempDir(), "script.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, argv[1:]...)
	cmd.Stdin = strings.NewReader("input")
	out, err := cmd.CombinedOutput()
	if string(out) != "0|input" || err == nil || cmd.ProcessState.ExitCode() != 7 {
		t.Fatalf("%q %v", out, err)
	}
}

func isWindowsWSLFallback(shell string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	clean := filepath.Clean(shell)
	for _, envVar := range []string{"SystemRoot", "WINDIR"} {
		if root := os.Getenv(envVar); root != "" {
			for _, sub := range []string{"System32", "SysWOW64"} {
				if strings.EqualFold(clean, filepath.Join(root, sub, "bash.exe")) {
					return true
				}
			}
		}
	}
	return false
}

func TestWindowsPythonEnv(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{nil, []string{"PYTHONUTF8=1", "PYTHONIOENCODING=utf-8"}},
		{[]string{"pythonutf8=0"}, []string{"pythonutf8=0"}},
		{[]string{"PythonIOEncoding=cp949"}, []string{"PythonIOEncoding=cp949", "PYTHONUTF8=1"}},
		{[]string{"PYTHONUTF8=", "PYTHONIOENCODING="}, []string{"PYTHONUTF8=", "PYTHONIOENCODING="}},
	} {
		if got := windowsPythonEnv(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%v want %v", got, tc.want)
		}
	}
}

func TestWindowsScriptSweep(t *testing.T) {
	h := &Hosted{opts: HostedOptions{ExitDir: t.TempDir()}, jobs: map[string]*hostedJob{"live": {row: HostedJobRow{State: HostedRunning}}}}
	for _, id := range []string{"live", "stale"} {
		_, err := spillWindowsScript([]string{"bash.exe", "-c", strings.Repeat("x", 5000)}, true, h.scriptPath(id))
		if err != nil {
			t.Fatal(err)
		}
	}
	h.sweepScripts()
	if h.jobs["live"].scriptPath != h.scriptPath("live") {
		t.Fatal("running script ownership not restored")
	}
	if _, err := os.Stat(h.scriptPath("live")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.scriptPath("stale")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestWindowsOverlayMerge(t *testing.T) {
	for _, tc := range []struct {
		base    []string
		overlay map[string]string
		want    []string
	}{
		{[]string{"pythonutf8=1"}, map[string]string{"PYTHONUTF8": "0"}, []string{"PYTHONUTF8=0"}},
		{[]string{"PythonIOEncoding=cp1252"}, map[string]string{"PYTHONIOENCODING": "cp949"}, []string{"PYTHONIOENCODING=cp949", "PYTHONUTF8=1"}},
		{[]string{"PYTHONUTF8=0", "PYTHONIOENCODING=cp949"}, nil, []string{"PYTHONUTF8=0", "PYTHONIOENCODING=cp949"}},
	} {
		before := append([]string(nil), tc.base...)
		got := mergeLaunchEnv(tc.base, tc.overlay, true)
		if !reflect.DeepEqual(got, tc.want) || !reflect.DeepEqual(tc.base, before) {
			t.Fatalf("merge = %v base=%v", got, tc.base)
		}
	}
	if got := mergeLaunchEnv([]string{"A=b"}, nil, false); !reflect.DeepEqual(got, []string{"A=b"}) {
		t.Fatal(got)
	}
}

func TestWindowsScriptLifecycle(t *testing.T) {
	for _, end := range []string{"failStart", "endLocked", "HolderGone", "endFromExitCopy"} {
		t.Run(end, func(t *testing.T) {
			fx := newHostedFixture(t, time.Hour)
			t.Cleanup(func() { _ = fx.h.Close() })
			view, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
			if err != nil {
				t.Fatal(err)
			}
			j := fx.h.jobs[view.ID]
			path := fx.h.scriptPath(view.ID)
			_, err = spillWindowsScript([]string{"bash.exe", "-c", strings.Repeat("#", 5000)}, true, path)
			if err != nil {
				t.Fatal(err)
			}
			fx.h.mu.Lock()
			j.scriptPath = path
			fx.h.mu.Unlock()
			switch end {
			case "failStart":
				_, _ = fx.h.failStart(j, view.HolderID, errors.New("fixture failure"))
			case "endLocked":
				fx.h.mu.Lock()
				j.row.State = HostedExited
				cleanup := fx.h.endLocked(j)
				fx.h.mu.Unlock()
				fx.h.finishScriptCleanup(cleanup)
			case "HolderGone":
				session, _ := json.Marshal(hostedHolderSession{Kind: HolderKindExec, ExecID: view.ID, Owner: "lead"})
				code := 0
				fx.h.HolderGone(wsholder.Descriptor{ID: view.HolderID, Session: session}, wsholder.Exit{ExitCode: &code, Reason: "exit"})
			case "endFromExitCopy":
				fx.h.endFromExitCopy(j, true)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("script survived %s: %v", end, err)
			}
		})
	}
}
