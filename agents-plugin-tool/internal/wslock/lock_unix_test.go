//go:build darwin || linux

package wslock

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The grandchild creates a new process group, as a shell with job control does.
// It deliberately retains the supervisor's session; arbitrary setsid escape is
// outside a Unix session's containment guarantee and is not claimed by this test.
func TestUnixEscapeFixture(t *testing.T) {
	role := os.Getenv("WSLOCK_ESCAPE")
	if role == "" {
		return
	}
	if role == "child" {
		fmt.Println("READY")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(0)
	}
	if err := initializeSupervisor(); err != nil {
		os.Exit(2)
	}
	fmt.Println("READY")
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		os.Exit(3)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestUnixEscapeFixture$")
	child.Env = append(os.Environ(), "WSLOCK_ESCAPE=child")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	child.Stdin = os.NewFile(3, "child-lifetime")
	output, err := child.StdoutPipe()
	if err != nil {
		os.Exit(4)
	}
	if err = child.Start(); err != nil {
		os.Exit(5)
	}
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "READY" {
		os.Exit(6)
	}
	fmt.Printf("CHILD %d\n", child.Process.Pid)
	// The supervisor waits for a command or EOF. The grandchild waits on a
	// separate pipe held by the test, so killing this supervisor leaves it alive.
	_ = scanner.Scan()
	os.Exit(0)
}

func TestDeadSupervisorDrainsBackgroundProcessGroup(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnixEscapeFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_ESCAPE=supervisor")
	pipes, err := attachOwnedDomainPipes(cmd, true)
	if err != nil {
		t.Fatal(err)
	}
	// This pipe belongs to the test, so cmd.Wait cannot close its writer.
	childInput, childHold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer childInput.Close()
	defer childHold.Close()
	cmd.ExtraFiles = []*os.File{childInput}
	cmd.Stderr = os.Stderr
	d, err := startDomain(cmd, uuid.NewString())
	if err != nil {
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	s := &supervisor{domain: d, cmd: cmd, input: pipes.input, output: bufio.NewReader(pipes.output)}
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = pipes.input.Close()
		_ = waitOwnedDomain(d, cmd)
		_ = pipes.output.Close()
		_ = d.Close()
	})
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	holder := testLock(t, t.TempDir(), Options{Heartbeat: time.Hour})
	lease, err := holder.Acquire(testContext(t), d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Fence(context.Background()); _ = lease.Release() }()
	s.send(t, "SPAWN")
	line := s.line(t)
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "CHILD" {
		t.Fatal(line)
	}
	childPID, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = waitOwnedDomain(d, cmd)
	wstestutil.Wait(t, "supervisor exit notification", func() (bool, string) { state := d.Probe(); return state == Dead, fmt.Sprint(state) })
	empty, err := d.Empty()
	if err != nil {
		t.Fatal(err)
	}
	if empty {
		t.Fatal("domain empty while background child can execute")
	}
	reaped := 0
	observer := testLock(t, holder.dir, Options{Event: func(e Event) {
		if e.Kind == "Reaped" {
			reaped++
		}
	}})
	_, removed, err := observer.inspect(testContext(t), lease.entry)
	if err != nil || !removed || reaped != 1 {
		t.Fatalf("reap removed=%v events=%d err=%v", removed, reaped, err)
	}
	empty, err = d.Empty()
	if err != nil || !empty {
		t.Fatal("descendant survived domain fence", empty, err)
	}
	t.Logf("SIGKILL supervisor pid=%d; drained background process-group child pid=%d before G3", d.Identity().PID, childPID)
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
	// Verify a fresh domain can acquire after cleanup.
	next := newFake(observer)
	a, err := observer.Acquire(testContext(t), next)
	if err != nil {
		t.Fatal(err)
	}
	next.empty = true
	if err = a.Release(); err != nil {
		t.Fatal(err)
	}
}
