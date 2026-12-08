//go:build !windows

package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func signalFixtureProcess(pid int, stamp string, signal os.Signal) error {
	if signal == os.Interrupt {
		signal = syscall.SIGTERM
	}
	return signalVerifiedFixture(pid, stamp, signal, dashboardProcessIdentity, func(pid int, signal os.Signal) error {
		return syscall.Kill(pid, signal.(syscall.Signal))
	})
}

// The shell refuses TERM and its different-image child outlives graceful
// shutdown. Both must remain in the independently verified fallback target set.
func TestFixtureCleanupDifferentExecutableDescendant(t *testing.T) {
	if _, err := dashboardProcessIdentity(os.Getpid()); errors.Is(err, errProcessIdentityUnsupported) {
		t.Skip(err)
	}
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip(err)
	}
	cmd := exec.Command(shell, "-c", "trap '' TERM; sleep 600 & echo $!; wait; read ignored")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := dashboardProcessIdentity(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	// Publication of the child PID proves the shell installed its TERM trap.
	if err = signalFixtureProcess(cmd.Process.Pid, stamp, os.Interrupt); err != nil {
		t.Fatal(err)
	}
	targets := fixtureProcessTargets(t, cmd.Process.Pid, stamp)
	defer func() {
		for pid, identity := range targets {
			_ = signalFixtureProcess(pid, identity, os.Kill)
		}
	}()
	childStamp := targets[child]
	if childStamp == "" {
		t.Fatalf("different executable child %d was not validated: %v", child, targets)
	}
	if err = signalFixtureProcess(child, childStamp, os.Kill); err != nil {
		t.Fatal(err)
	}
	// Let the shell reap its child before killing the uncooperative root.
	wstestutil.Wait(t, "different executable child reaped", func() (bool, string) {
		return !wsstate.ProcessAlive(child), fmt.Sprintf("pid=%d", child)
	})
	if err = signalFixtureProcess(cmd.Process.Pid, stamp, os.Kill); err != nil {
		t.Fatal(err)
	}
}
