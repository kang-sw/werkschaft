//go:build linux

package wsholdergo

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// Run in an isolated guardian so the test's init stand-in cannot change the
// main test process's orphan ownership. It reaps exact PIDs, never wait(-1).
func TestLinuxProcessOrphanLifecycle(t *testing.T) {
	if os.Getenv("WS_HOLDER_LINUX_FIXTURE") == "guardian" {
		linuxOrphanLifecycle(t, os.Getenv("WS_HOLDER_LINUX_SCENARIO"))
		return
	}
	for _, scenario := range []string{"escaped", "group"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 15*time.Second))
			defer cancel()
			cmd := linuxFixtureCommand(t, "guardian", scenario)
			cmd = exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
			cmd.Env = linuxFixtureEnv("guardian", scenario)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("guardian: %v\n%s", err, output)
			}
		})
	}
}

func linuxFixtureEnv(mode, scenario string) []string {
	env := []string{"WS_HOLDER_LINUX_FIXTURE=" + mode, "WS_HOLDER_LINUX_SCENARIO=" + scenario}
	if ci := os.Getenv("CI"); ci != "" {
		env = append(env, "CI="+ci)
	}
	return env
}

func linuxFixtureCommand(t *testing.T, mode, scenario string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	test := "TestLinuxProcessFixture"
	if mode == "guardian" {
		test = "TestLinuxProcessOrphanLifecycle"
	}
	cmd := exec.Command(exe, "-test.run=^"+test+"$")
	cmd.Env = linuxFixtureEnv(mode, scenario)
	return cmd
}

func linuxOrphanLifecycle(t *testing.T, scenario string) {
	// This guardian plays the OS reaper. The holder must not adopt its orphans.
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	cmd := linuxFixtureCommand(t, "holder", scenario)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var descendant int
	reaped := false
	waited := false
	t.Cleanup(func() {
		input.Close()
		if !reaped && descendant > 0 {
			syscall.Kill(descendant, syscall.SIGKILL)
		}
		if !waited {
			cmd.Process.Kill()
			cmd.Wait()
		}
		if !reaped && descendant > 0 {
			linuxWaitOrphan(t, descendant)
		}
	})
	reader := bufio.NewReader(output)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	descendant, err = strconv.Atoi(strings.TrimSpace(line))
	if err != nil || descendant <= 0 {
		t.Fatalf("descendant PID %q: %v", line, err)
	}
	if scenario == "escaped" {
		// Root Wait has completed, but the holder remains alive. Let the
		// escaped leaf exit: the guardian must reap it during that lifetime.
		if _, err = input.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
	}
	status := linuxWaitOrphan(t, descendant)
	reaped = true
	if scenario == "escaped" {
		if !status.Exited() || status.ExitStatus() != 23 {
			t.Fatalf("escaped exit status: %v", status)
		}
		// Adoption and reaping must happen during the holder's lifetime.
		if err = syscall.Kill(cmd.Process.Pid, 0); err != nil {
			t.Fatalf("holder exited before escaped descendant was reaped: %v", err)
		}
		if _, err = input.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
	} else if !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("group descendant was not killed: %v", status)
	}
	line, err = reader.ReadString('\n')
	if err != nil || line != "closed\n" {
		t.Fatalf("holder cleanup: %q %v", line, err)
	}
	err = cmd.Wait()
	waited = true
	if err != nil {
		t.Fatal(err)
	}
}

func linuxWaitOrphan(t *testing.T, pid int) syscall.WaitStatus {
	t.Helper()
	var status syscall.WaitStatus
	wstestutil.Wait(t, "orphan reaped by exact PID", func() (bool, string) {
		got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
		var state []byte
		if err == syscall.ECHILD {
			state, _ = os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		}
		return got == pid && err == nil, fmt.Sprintf("pid=%d wait=%d err=%v stat=%s", pid, got, err, state)
	})
	return status
}

func TestLinuxProcessFixture(t *testing.T) {
	mode := os.Getenv("WS_HOLDER_LINUX_FIXTURE")
	scenario := os.Getenv("WS_HOLDER_LINUX_SCENARIO")
	switch mode {
	case "":
		return
	case "leaf":
		fmt.Fprintln(os.Stdout, os.Getpid())
		var release [1]byte
		if _, err := io.ReadFull(os.Stdin, release[:]); err != nil {
			os.Exit(24)
		}
		os.Exit(23)
	case "root":
		cmd := linuxFixtureCommand(t, "leaf", scenario)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if scenario == "escaped" {
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		os.Exit(17)
	case "holder":
		linuxHolderFixture(t, scenario)
		os.Exit(0)
	default:
		t.Fatalf("unknown fixture mode %q", mode)
	}
}

func linuxHolderFixture(t *testing.T, scenario string) {
	root := linuxStartFixture(t, "root", scenario)
	line, err := bufio.NewReader(root.Stdout()).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if status := root.Wait(); status.Code != 17 || status.Reason != "" {
		t.Fatalf("root waiter lost status: %+v", status)
	}
	// Leave a sibling's exit status pending across orphan cleanup. A broad
	// wait(-1) must not consume the status owned by that sibling's cmd.Wait.
	sibling := linuxStartFixture(t, "leaf", scenario)
	if _, err = bufio.NewReader(sibling.Stdout()).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if _, err = sibling.Stdin().Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "sibling exit pending for its own waiter", func() (bool, string) {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", sibling.PID()))
		fields := strings.Fields(string(data))
		return err == nil && len(fields) > 2 && fields[2] == "Z", fmt.Sprintf("stat=%s err=%v", data, err)
	})
	fmt.Fprint(os.Stdout, line)
	if scenario == "escaped" {
		var release [1]byte
		if _, err = io.ReadFull(os.Stdin, release[:]); err != nil {
			t.Fatal(err)
		}
		if _, err = root.Stdin().Write(release[:]); err != nil {
			t.Fatal(err)
		}
		if _, err = io.ReadFull(os.Stdin, release[:]); err != nil {
			t.Fatal(err)
		}
	}
	if err = root.SignalTree("KILL"); err != nil {
		t.Fatal(err)
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	if status := sibling.Wait(); status.Code != 23 || status.Reason != "" {
		t.Fatalf("sibling waiter lost status: %+v", status)
	}
	if err = sibling.Close(); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stdout, "closed")
}

func linuxStartFixture(t *testing.T, mode, scenario string) Process {
	t.Helper()
	cmd := linuxFixtureCommand(t, mode, scenario)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	p, err := (nativeStarter{}).Start(context.Background(), SpawnSpec{Argv: cmd.Args, Env: cmd.Env, Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
