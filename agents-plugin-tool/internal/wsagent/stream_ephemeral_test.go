package wsagent

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const ephemeralStreamRole = "WSAGENT_EPHEMERAL_STREAM_ROLE"

// TestStreamEphemeralHelper runs in two subprocesses. The root spawns the
// writer before receiving any input. Only the writer announces readiness,
// through the very stdout that would prevent the root waiter reaching EOF.
func TestStreamEphemeralHelper(t *testing.T) {
	switch os.Getenv(ephemeralStreamRole) {
	case "root":
		signal.Ignore(syscall.SIGTERM)
		t.Setenv(ephemeralStreamRole, "writer")
		writer, err := os.StartProcess(os.Args[0], os.Args, &os.ProcAttr{
			Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = writer.Release()
		var input [1]byte
		_, err = io.ReadFull(os.Stdin, input[:])
		fmt.Fprint(os.Stderr, "last diagnostic")
		fmt.Fprint(os.Stdout, "last line") // scanner must see EOF to publish it
		if err == nil {
			os.Exit(0)
		}
		if err != io.EOF {
			t.Fatal(err)
		}
		// Explicit stop must escalate past stdin EOF and SIGTERM.
	case "writer":
		checkEphemeralWriterContainment(t)
		fmt.Println(os.Getpid())
	default:
		return
	}

	// Failure cleanup releases even a writer that escaped containment
	// before the launcher learned its PID. A fixture timeout must never
	// masquerade as successful fencing.
	defer fmt.Fprint(os.Stderr, " helper escaped")
	wstestutil.Wait(t, "launcher cleanup", func() (bool, string) {
		_, err := os.Stat("hold")
		return os.IsNotExist(err), "still holding stdout"
	})
}

// Close drains events and may discard them once closing starts. Capture
// the mapper input itself and inspect it only after the readers have joined.
type ephemeralStreamMapper struct {
	lines []string
}

func (m *ephemeralStreamMapper) mapLine(line []byte, _ lineReplies) []Event {
	m.lines = append(m.lines, string(line))
	return []Event{{SessionID: string(line)}}
}

func testEphemeralStreamTree(t *testing.T, explicitStop bool) *exec.Cmd {
	t.Helper()
	dir := t.TempDir()
	hold := filepath.Join(dir, "hold")
	if err := os.Mkdir(hold, 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestStreamEphemeralHelper$")
	cmd.Dir = dir
	cmd.Env = []string{
		ephemeralStreamRole + "=root", "GORACE=atexit_sleep_ms=0",
		"TMPDIR=" + dir, "TEMP=" + dir, "TMP=" + dir, "HOME=" + dir, "USERPROFILE=" + dir,
		"CI=" + os.Getenv("CI"), "WS_TEST_WAIT_TIMEOUT=" + os.Getenv("WS_TEST_WAIT_TIMEOUT"),
	}
	var exit <-chan struct{}
	mapper := new(ephemeralStreamMapper)
	p, err := startChild(StartSpec{
		Ephemeral:             true,
		ephemeralChildStarted: func(ch <-chan struct{}) { exit = ch },
	}, cmd, mapper, nil)
	if err != nil {
		t.Fatal(err)
	}
	var writerPID int
	waitForWriterExit := func() {
		t.Helper()
		wstestutil.Wait(t, "grandchild terminated", func() (bool, string) {
			return !wsstate.ProcessAlive(writerPID), fmt.Sprintf("PID %d still alive", writerPID)
		})
	}
	t.Cleanup(func() {
		if err := os.Remove(hold); err != nil {
			t.Error(err)
		}
		select {
		case <-p.exited:
		default:
			p.child.kill()
			wstestutil.WaitSignal(t, "ephemeral root cleanup", p.exited)
		}
		if t.Failed() {
			t.Logf("helper output after cleanup: %q, stderr %q", mapper.lines, p.stderr.String())
			if writerPID != 0 {
				waitForWriterExit()
			}
		}
	})
	if exit != p.exited {
		t.Fatal("start did not register the stream exit barrier")
	}

	ready := waitValue(t, "grandchild holding stdout", p.Events())
	pid, err := strconv.Atoi(ready.SessionID)
	if err != nil || pid <= 1 || pid == cmd.Process.Pid || !wsstate.ProcessAlive(pid) {
		t.Fatalf("expected live grandchild PID, got %+v, stderr %q", ready, p.stderr.String())
	}
	writerPID = pid
	if explicitStop {
		done := make(chan error, 1)
		go func() { done <- p.Close() }()
		if err := waitValue(t, "forced stream close", done); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := p.child.write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	wstestutil.WaitSignal(t, "root reaped and inherited pipes drained", exit)
	if explicitStop {
		assertStreamKilled(t, p)
	} else {
		if !cmd.ProcessState.Success() {
			t.Fatalf("natural root exit = %v", cmd.ProcessState)
		}
		if ev := waitValue(t, "trailing event", p.Events()); ev.SessionID != "last line" {
			t.Fatalf("unexpected trailing event %+v", ev)
		}
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case ev, ok := <-p.Events():
		if ok {
			t.Fatalf("unexpected event after output drained: %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("stream events did not close")
	}
	if !slices.Equal(mapper.lines, []string{ready.SessionID, "last line"}) || p.stderr.String() != "last diagnostic" {
		t.Fatalf("stdout = %q, stderr = %q", mapper.lines, p.stderr.String())
	}
	waitForWriterExit()
	return cmd
}

type stalledEphemeralChild struct {
	testPipeChild
	input             *gate
	inputDone, killed chan struct{}
}

func (c *stalledEphemeralChild) stop(exited <-chan struct{}) {
	stopChild(&exec.Cmd{}, func() error {
		defer close(c.inputDone)
		c.input.wait()
		return nil
	}, exited, func() { close(c.killed) })
}

func TestStopChildBoundsBlockedInputAndMissingExit(t *testing.T) {
	t.Parallel()
	c := &stalledEphemeralChild{
		input: newGate(t, func() {}), inputDone: make(chan struct{}), killed: make(chan struct{}),
	}
	p := newStreamProcess(nil, nil)
	p.child = c
	done := make(chan error, 1)
	go func() { done <- p.Close() }()
	t.Cleanup(func() {
		c.input.release()
		p.finish(nil)
		wstestutil.WaitSignal(t, "input close returned", c.inputDone)
	})
	c.input.awaitEntered(t)
	wstestutil.WaitSignal(t, "forced kill despite blocked input", c.killed)
	if err := waitValue(t, "close without an exit signal", done); err == nil || !strings.Contains(err.Error(), "timed out waiting") {
		t.Fatalf("expected stream shutdown timeout, got %v", err)
	}
	select {
	case <-p.exited:
		t.Fatal("shutdown timeout published a false exit")
	case <-p.Events():
		t.Fatal("shutdown timeout ended the event stream")
	default:
	}
	p.finish(nil)
	if err := p.Close(); err != nil {
		t.Fatalf("close after real exit: %v", err)
	}
}
