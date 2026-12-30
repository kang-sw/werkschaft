//go:build darwin || linux

package wsharnessupdate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func installStubCurl(t *testing.T, body string) (installerRunner, string) {
	t.Helper()
	dir := wstestutil.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := installTestRunner(runtime.GOOS, launchInstall)
	r.environ = func() []string { return []string{"PATH=" + dir, "HOME=" + dir, "TMPDIR=" + dir} }
	return r, dir
}

func TestHarnessInstallUnixDownloadFailure(t *testing.T) {
	for _, name := range []string{"claude", "codex", "agy"} {
		t.Run(name, func(t *testing.T) {
			// Only this stub can be resolved as curl; it neither contacts a host nor emits installer code.
			r, dir := installStubCurl(t, "printf '%s\\n' \"$@\" > \"$HOME/curl-args\"\nprintf 'offline download fixture\\n' >&2\nexit 22\n")
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			var log strings.Builder
			if reason := r.run(ctx, name, func(s string) { log.WriteString(s) }); reason != "network" {
				t.Fatalf("failed curl reported %q, output %q", reason, log.String())
			}
			if log.String() != "offline download fixture\n" {
				t.Errorf("stderr = %q", log.String())
			}
			args, err := os.ReadFile(filepath.Join(dir, "curl-args"))
			if err != nil {
				t.Fatal(err)
			}
			urls := map[string]string{
				"claude": "https://claude.ai/install.sh", "codex": "https://chatgpt.com/codex/install.sh", "agy": "https://antigravity.google/cli/install.sh",
			}
			if want := "-q\n-fsSL\n" + urls[name] + "\n"; string(args) != want {
				t.Errorf("curl arguments = %q, want %q", args, want)
			}
		})
	}
}

func TestHarnessInstallUnixVendorStatus(t *testing.T) {
	for _, name := range []string{"claude", "codex", "agy"} {
		for _, code := range []int{0, 7, 80} {
			t.Run(fmt.Sprintf("%s/exit-%d", name, code), func(t *testing.T) {
				// printf is a shell builtin, so this private PATH needs no other executables.
				script := "printf 'stdout fixture\\n'\nprintf 'stderr fixture\\n' >&2\n"
				if name == "codex" {
					script += "if [ \"$CODEX_NON_INTERACTIVE\" != 1 ]; then exit 8; fi\n"
				}
				script += fmt.Sprintf("exit %d\n", code)
				r, _ := installStubCurl(t, "printf '%s' '"+strings.ReplaceAll(script, "'", "'\"'\"'")+"'\n")
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				var log strings.Builder
				got := r.run(ctx, name, func(s string) { log.WriteString(s) })
				want := ""
				if code != 0 {
					want = "install_failed"
				}
				if got != want {
					t.Errorf("vendor exit %d reason = %q, want %q; output %q", code, got, want, log.String())
				}
				if text := log.String(); !strings.Contains(text, "stdout fixture\n") || !strings.Contains(text, "stderr fixture\n") {
					t.Errorf("combined output = %q", text)
				}
			})
		}
	}
}

func TestHarnessInstallUnixLauncherRefusal(t *testing.T) {
	for _, c := range []command{
		{Path: "bash", Args: []string{"bash"}, Dir: "/"},
		{Path: "/bin/bash", Dir: "/"},
		{Path: "/bin/bash", Args: []string{"other"}, Dir: "/"},
		{Path: "/bin/bash", Args: []string{"/bin/bash"}, Dir: "relative"},
	} {
		if code, err := launchInstall(context.Background(), c, io.Discard); code != -1 || !errors.Is(err, errNotAllowlisted) {
			t.Errorf("unsafe launch = %d, %v", code, err)
		}
	}
}

// TestHarnessInstallUnixHelper is entered only by the offline launcher fixtures.
// Its child holds a private pipe open forever so killing just the shell cannot
// make the child exit through an inherited EOF or stdout-pipe closure.
func TestHarnessInstallUnixHelper(t *testing.T) {
	mode := ""
	code := 0
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) {
			mode = os.Args[i+1]
			if i+2 < len(os.Args) {
				code, _ = strconv.Atoi(os.Args[i+2])
			}
			break
		}
	}
	if mode == "" {
		return
	}
	if mode == "stdio" {
		input, err := io.ReadAll(os.Stdin)
		if err != nil || len(input) != 0 {
			os.Exit(19)
		}
		fmt.Fprintln(os.Stdout, "closed stdin")
		fmt.Fprint(os.Stderr, "stderr partial")
		os.Exit(0)
	}
	pgid, err := syscall.Getpgid(0)
	if err != nil {
		os.Exit(20)
	}
	if mode == "child" {
		// Readiness is independent of stdout/stderr so the exit regression can
		// exercise both inherited output and output already closed by the child.
		ready := os.NewFile(3, "ready")
		if release, err := os.Open(filepath.Join(os.Getenv("HOME"), "release")); err == nil {
			go func() {
				var b [1]byte
				_, _ = release.Read(b[:])
				os.Exit(0)
			}()
		}
		installUnixHold(func() {
			fmt.Fprintf(ready, "child %d %d\n", os.Getpid(), pgid)
			_ = ready.Close()
		})
		os.Exit(21)
	}
	if mode != "root" && mode != "exit-output" && mode != "exit-closed" {
		os.Exit(22)
	}
	self, err := os.Executable()
	if err != nil {
		os.Exit(23)
	}
	child := exec.Command(self, "-test.run=^TestHarnessInstallUnixHelper$", "--", "child")
	child.Env = os.Environ()
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if mode == "exit-closed" {
		child.Stdout, child.Stderr = nil, nil
	}
	pipe, ready, err := os.Pipe()
	if err != nil {
		os.Exit(24)
	}
	child.ExtraFiles = []*os.File{ready}
	if child.Start() != nil {
		os.Exit(24)
	}
	_ = ready.Close()
	line, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil {
		_ = child.Process.Kill()
		_ = child.Wait()
		os.Exit(25)
	}
	fmt.Printf("root %d %d\n%s", os.Getpid(), pgid, line)
	if mode != "root" {
		os.Exit(code)
	}
	installUnixHold(nil)
	os.Exit(26)
}

func TestHarnessInstallUnixClosedInput(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := wstestutil.CanonicalTempDir(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var log strings.Builder
	out := &installerOutput{emit: func(s string) { log.WriteString(s) }}
	c := command{Path: self, Args: []string{self, "-test.run=^TestHarnessInstallUnixHelper$", "--", "stdio"}, Dir: dir,
		Env: []string{"HOME=" + dir, "TMPDIR=" + dir}}
	code, err := launchInstall(ctx, c, out)
	out.flush()
	if code != 0 || err != nil || !strings.Contains(log.String(), "closed stdin") || !strings.Contains(log.String(), "stderr partial") {
		t.Errorf("stdio launch = %d, %v, output %q", code, err, log.String())
	}
}

func installUnixHold(ready func()) {
	r, w, err := os.Pipe()
	if err != nil {
		os.Exit(27)
	}
	defer r.Close()
	defer w.Close()
	if ready != nil {
		ready()
	}
	var b [1]byte
	_, _ = r.Read(b[:])
}

func TestHarnessInstallUnixRootExitKillsTree(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"exit-output", "exit-closed"} {
		for _, wantCode := range []int{0, 7, 80} {
			t.Run(fmt.Sprintf("%s/%d", mode, wantCode), func(t *testing.T) {
				dir := wstestutil.CanonicalTempDir(t)
				fifo := filepath.Join(dir, "release")
				if err := syscall.Mkfifo(fifo, 0o600); err != nil {
					t.Fatal(err)
				}
				// The child is blocked on its own anonymous pipe. This separate
				// release FIFO lets cleanup stop it causally if the launcher fails,
				// without ever signalling a PID that may already have been reused.
				release, err := os.OpenFile(fifo, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				ready, done := make(chan struct{}), make(chan struct{})
				var rootPID, childPID, rootGroup, childGroup int
				out := &installerOutput{emit: func(s string) {
					if strings.HasPrefix(s, "root ") {
						_, _ = fmt.Sscanf(s, "root %d %d", &rootPID, &rootGroup)
					}
					if strings.HasPrefix(s, "child ") {
						_, _ = fmt.Sscanf(s, "child %d %d", &childPID, &childGroup)
						close(ready)
					}
				}}
				c := command{Path: self, Args: []string{self, "-test.run=^TestHarnessInstallUnixHelper$", "--", mode, strconv.Itoa(wantCode)},
					Dir: dir, Env: []string{"HOME=" + dir, "TMPDIR=" + dir}}
				var code int
				var launchErr error
				go func() {
					defer close(done)
					code, launchErr = launchInstall(ctx, c, out)
					out.flush()
				}()
				t.Cleanup(func() {
					defer release.Close()
					_, _ = release.Write([]byte{1})
					cancel()
					wstestutil.WaitSignal(t, "exit fixture launcher cleanup", done)
					if childPID > 0 {
						installUnixWaitStopped(t, childPID)
					}
				})
				wstestutil.WaitSignal(t, "descendant blocked independently of output", ready)
				wstestutil.WaitSignal(t, "exited installer group cleaned up", done)
				if code != wantCode || launchErr != nil {
					t.Errorf("launcher = %d, %v; want %d, nil", code, launchErr, wantCode)
				}
				if rootPID <= 0 || childPID <= 0 || rootGroup <= 0 || rootGroup != childGroup || rootGroup == syscall.Getpgrp() {
					t.Fatalf("invalid fixture group: root %d/%d, child %d/%d", rootPID, rootGroup, childPID, childGroup)
				}
				for _, pid := range []int{rootPID, childPID} {
					installUnixWaitStopped(t, pid)
				}
			})
		}
	}
}

func TestHarnessInstallUnixCancellationKillsTree(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The stub supplies only fixture code to the actual allowlisted Unix wrapper.
	quotedSelf := "'" + strings.ReplaceAll(self, "'", "'\"'\"'") + "'"
	script := "exec " + quotedSelf + " -test.run=^TestHarnessInstallUnixHelper$ -- root\n"
	r, _ := installStubCurl(t, "printf '%s' '"+strings.ReplaceAll(script, "'", "'\"'\"'")+"'\n")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	ready, done := make(chan struct{}), make(chan struct{})
	var rootPID, childPID, rootGroup, childGroup int
	var output strings.Builder
	var reason string
	go func() {
		defer close(done)
		reason = r.run(ctx, "codex", func(s string) {
			output.WriteString(s)
			if strings.HasPrefix(s, "root ") {
				_, _ = fmt.Sscanf(s, "root %d %d", &rootPID, &rootGroup)
			}
			if strings.HasPrefix(s, "child ") {
				_, _ = fmt.Sscanf(s, "child %d %d", &childPID, &childGroup)
				close(ready)
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "installer cleanup", done)
		if childPID > 0 {
			_ = syscall.Kill(childPID, syscall.SIGKILL)
		}
	})
	wstestutil.WaitSignal(t, "descendant created and blocked", ready)
	if rootPID <= 0 || childPID <= 0 || rootGroup <= 0 || rootGroup != childGroup || rootGroup == syscall.Getpgrp() {
		t.Fatalf("fixture did not enter a separate shared group: %s", output.String())
	}
	cancel()
	wstestutil.WaitSignal(t, "cancelled installer reaped", done)
	if reason != "cancelled" {
		t.Errorf("cancel reason = %q", reason)
	}
	for _, pid := range []int{rootPID, childPID} {
		installUnixWaitStopped(t, pid)
	}
}

func installUnixWaitStopped(t *testing.T, pid int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("fixture process %d stopped", pid), func() (bool, string) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true, "reaped"
		}
		// Linux PID 1 may defer reaping an orphan. A zombie is dead and cannot
		// retain files or execute installer code; do not require init scheduling.
		if runtime.GOOS == "linux" {
			b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
			if err == nil {
				if _, suffix, ok := strings.Cut(string(b), ") "); ok && strings.HasPrefix(suffix, "Z ") {
					return true, "exited, awaiting init reap"
				}
			}
		}
		return false, "still alive"
	})
}
