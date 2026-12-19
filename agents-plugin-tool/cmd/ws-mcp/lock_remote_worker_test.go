package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// All helpers are native self-exec entry points: no shell, second transport,
// daemon or installed ws-mcp is needed by the controller fixture.
func init() {
	if len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "lock-remote-prune":
		// Incidental detached pruners must not race TempDir cleanup. Tests
		// opting in must own and join the subprocess before removing its stores.
		if os.Getenv("WS_TEST_ALLOW_LOCK_REMOTE_PRUNE") != "1" {
			os.Exit(0)
		}
		os.Exit(lockRemotePruneMain(os.Args[2:]))
	case "lock-remote-telemetry":
		os.Exit(telemetryCommandFixtureMain(os.Args[2:]))
	case "lock-remote-worker":
		installRemoteWorkerProofFault()
		os.Exit(lockRemoteWorkerMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	case "lock-remote-worker-timeout":
		os.Exit(lockRemoteWorkerWithClock(os.Args[2:], os.Stdin, os.Stdout, os.Stderr, nil, 2*time.Second))
	case "lock-supervisor":
		argv := os.Args[2:]
		if len(argv) > 0 && argv[0] == "--" {
			argv = argv[1:]
		}
		os.Exit(wslock.SupervisorMain(argv, os.Stdin, os.Stdout, os.Stderr))
	case "lock-remote-payload":
		os.Exit(lockRemotePayloadMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	case "remote-fixture":
		remoteFixture()
	}
}

func remoteFixture() {
	mode := os.Args[2]
	if mode == "child" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(91)
		}
		fmt.Fprintln(os.Stdout, "CHILD")
		_, _ = l.Accept()
		os.Exit(92)
	}
	if file := os.Getenv("REMOTE_FIXTURE_FILE"); file != "" {
		if os.WriteFile(file, []byte("ran"), 0600) != nil {
			os.Exit(93)
		}
	}
	if mode == "hold" || mode == "tree" {
		childPID := 0
		if mode == "tree" {
			child := exec.Command(os.Args[0], "remote-fixture", "child")
			pipe, err := child.StdoutPipe()
			if err != nil || child.Start() != nil {
				os.Exit(94)
			}
			if line, err := bufio.NewReader(pipe).ReadString('\n'); err != nil || line != "CHILD\n" {
				os.Exit(95)
			}
			_ = pipe.Close()
			childPID = child.Process.Pid
		}
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(96)
		}
		fmt.Fprintf(os.Stdout, "READY %d %d\n", os.Getpid(), childPID)
		_, _ = l.Accept() // Deliberately held until the domain is fenced.
		os.Exit(97)
	}
	cwd, err := os.Getwd()
	if err != nil {
		os.Exit(98)
	}
	info := map[string]string{"cwd": cwd}
	for _, k := range []string{"WS_SYS_LOCK_CACHE_PATH", "WS_SYS_LOCK_COMMON_DIR", "WS_SYS_LOCK_WORK_DIR", "REMOTE_OVERRIDE",
		wslockremote.HoldContextEnv, "WS_LOCK_SLOT", "WS_LOCK_SLOTS", "WS_LOCK_CAPACITY", "WS_LOCK_EXCLUSIVE", "WS_LOCK_PRIORITY"} {
		info[k] = os.Getenv(k)
	}
	body, _ := json.Marshal(info)
	fmt.Fprintln(os.Stdout, string(body))
	if mode == "hold-env" {
		code, _ := strconv.Atoi(os.Args[3])
		os.Exit(code)
	}
	input, _ := io.ReadAll(os.Stdin)
	fmt.Fprintf(os.Stdout, "INPUT:%s", input)
	fmt.Fprint(os.Stderr, "remote stderr")
	work := os.Getenv("WS_SYS_LOCK_WORK_DIR")
	if err := os.WriteFile(filepath.Join(work, "tree", "result"), []byte("artifact"), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	code, _ := strconv.Atoi(os.Args[3])
	os.Exit(code)
}

type remoteDropWriter struct {
	io.WriteCloser
	drop atomic.Bool
}

func (w *remoteDropWriter) Write(p []byte) (int, error) {
	if w.drop.Load() {
		return len(p), nil
	}
	return w.WriteCloser.Write(p)
}

type remoteWorkerProcess struct {
	c              *wslockremote.Conn
	cmd            *exec.Cmd
	stdin          *remoteDropWriter
	done           chan struct{}
	err            error
	stderr         bytes.Buffer
	ctx            context.Context
	stdout, errors <-chan []byte
	stdoutJoined   chan struct{}
	stderrJoined   chan struct{}
	lines          <-chan string
}

func startRemoteWorker(t *testing.T, root, profile string, timeout bool) *remoteWorkerProcess {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	mode := "lock-remote-worker"
	if timeout {
		mode += "-timeout"
	}
	p := &remoteWorkerProcess{cmd: exec.Command(self, mode, "--nonce", nonce.String(), "--lock-root", root, "--profile-file", profile), done: make(chan struct{})}
	// Own the pipes rather than StdoutPipe: Cmd.Wait must not close the reader
	// before Conn consumes the final exit frame.
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		t.Fatal(err)
	}
	p.stdin = &remoteDropWriter{WriteCloser: inW}
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = inR, outW, &p.stderr
	p.cmd.Env = lockTestEnv(t, os.Environ())
	if err = p.cmd.Start(); err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		t.Fatal(err)
	}
	_ = inR.Close()
	_ = outW.Close()
	// Single waiter registered immediately on successful Start, before the
	// fallible Conn.Start. Wait cannot truncate final frames: Stdout is our
	// own *os.File, so Wait never closes outR and Conn still consumes any
	// buffered frames until EOF.
	go func() { p.err = p.cmd.Wait(); close(p.done) }()
	ctx, cancel := wstestutil.WaitContext(t)
	p.ctx = ctx
	budget := 60 * time.Second
	if timeout {
		budget = 2 * time.Second
	}
	linesDone := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		// Unblock a capture goroutine blocked sending to a full lines
		// channel before joining it.
		close(linesDone)
		if p.c != nil {
			_ = p.c.Close()
		}
		_ = outR.Close()
		_ = p.stdin.Close()
		// Join captures on their joined signals, not the result channels:
		// a test may already have received the single capture result.
		if p.stdoutJoined != nil {
			wstestutil.WaitSignal(t, "remote stdout capture joined", p.stdoutJoined)
		}
		if p.stderrJoined != nil {
			wstestutil.WaitSignal(t, "remote stderr capture joined", p.stderrJoined)
		}
		timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			_ = p.cmd.Process.Kill()
			<-p.done
			t.Error("worker did not stop")
		}
	})
	p.c = wslockremote.NewConn(outR, p.stdin, nonce, wslockremote.ConnOptions{Keepalive: budget})
	if err = p.c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	p.lines = lines
	capture := func(id uint32) (<-chan []byte, chan struct{}) {
		result := make(chan []byte, 1)
		joined := make(chan struct{})
		go func() {
			defer close(joined)
			var body []byte
			reader := bufio.NewReader(p.c.Channel(id))
		loop:
			for {
				line, err := reader.ReadString('\n')
				body = append(body, line...)
				if id == wslockremote.ChanStdout && line != "" {
					select {
					case lines <- line:
					case <-linesDone:
						break loop
					}
				}
				if err != nil {
					break
				}
			}
			result <- body
		}()
		return result, joined
	}
	p.stdout, p.stdoutJoined = capture(wslockremote.ChanStdout)
	p.errors, p.stderrJoined = capture(wslockremote.ChanStderr)
	hello := p.control(t, wslockremote.ControlHello)
	if hello.Version != 1 || hello.Release != version || hello.OS == "" || hello.Arch == "" || !slices.Contains(hello.Features, "wave2a_options") {
		t.Fatalf("hello=%+v", hello)
	}
	return p
}

func (p *remoteWorkerProcess) control(t *testing.T, kind string) wslockremote.Control {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	for {
		select {
		case m, ok := <-p.c.Controls():
			if !ok {
				wstestutil.WaitSignal(t, "worker exit", p.done)
				t.Fatalf("missing %s: %v stderr=%s conn=%v", kind, p.err, p.stderr.String(), p.c.Err())
			}
			if m.Type == kind {
				return m
			}
			if m.Type == wslockremote.ControlError {
				t.Fatalf("worker error awaiting %s: %+v", kind, m)
			}
		case <-timer.C:
			t.Fatalf("waiting for remote %s", kind)
		}
	}
}
func (p *remoteWorkerProcess) state(t *testing.T, state string) wslockremote.Control {
	t.Helper()
	for {
		m := p.control(t, wslockremote.ControlState)
		if m.State == state {
			return m
		}
	}
}
func (p *remoteWorkerProcess) send(t *testing.T, m wslockremote.Control) {
	t.Helper()
	if err := p.c.SendControl(m); err != nil {
		t.Fatal(err)
	}
}
func (p *remoteWorkerProcess) wait(t *testing.T, code int) {
	t.Helper()
	wstestutil.WaitSignal(t, "remote process exit", p.done)
	got := 0
	if p.err != nil {
		if e, ok := p.err.(*exec.ExitError); ok {
			got = e.ExitCode()
		} else {
			t.Fatal(p.err)
		}
	}
	if got != code {
		t.Fatalf("worker exit=%d want=%d stderr=%s", got, code, p.stderr.String())
	}
}
func remoteStart(t *testing.T, root, key, lane, mode string, code int) wslockremote.Control {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return wslockremote.Control{Type: wslockremote.ControlStart, Domain: uuid.NewString(), Lane: lane, Project: "project", WorktreeKey: key, RemoteRoot: root,
		Argv: []string{self, "remote-fixture", mode, strconv.Itoa(code)}, StdinOpen: true, Env: map[string]string{"REMOTE_OVERRIDE": "override"}}
}

type remoteProcessOpener struct {
	t *testing.T
	p *remoteWorkerProcess
}

func (o remoteProcessOpener) Open(ctx context.Context, kind string, argv []string, path string) (*wslockremote.Channel, error) {
	id := o.p.c.NextChannel()
	o.p.send(o.t, wslockremote.Control{Type: wslockremote.ControlOpen, Channel: id, Kind: kind, Argv: argv, Path: path})
	m := o.p.control(o.t, wslockremote.ControlOpened)
	if m.Channel != id {
		return nil, fmt.Errorf("opened channel=%d want=%d", m.Channel, id)
	}
	return o.p.c.Channel(id), nil
}
func remoteOutput(t *testing.T, p *remoteWorkerProcess) (string, string) {
	t.Helper()
	return string(spikeResult(t, "remote stdout", p.stdout)), string(spikeResult(t, "remote stderr", p.errors))
}
func remoteEmpty(t *testing.T, root, lane, domain string) {
	t.Helper()
	dir, err := wslock.LaneDir(root, lane)
	if err != nil {
		t.Fatal(err)
	}
	l, err := wslock.New(dir, wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	snapshot, err := l.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snapshot.Attempts {
		if a.ID == domain {
			t.Fatalf("attempt remains %+v", a)
		}
	}
}
func remoteHold(t *testing.T, p *remoteWorkerProcess, s wslockremote.Control) []int {
	t.Helper()
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "running")
	// Read the explicit payload boundary without racing the fixture's output
	// collector: use a separate channel from the normal bulk stdout reader.
	line := spikeResult(t, "remote payload ready", p.lines)
	fields := strings.Fields(line)
	if len(fields) != 3 || fields[0] != "READY" {
		t.Fatalf("ready=%q", line)
	}
	var pids []int
	for _, f := range fields[1:] {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, n)
	}
	return pids
}

func TestRemoteWorkerWakeIsolation(t *testing.T) {
	setupSentinelHomeEndpoint(t)
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "absent"), false)
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "hold-env", 0)
	s.StdinOpen = false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	fetching := p.state(t, "fetching")
	if fetching.Code != float64(0) {
		t.Fatal(fetching)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Code != float64(0) {
		t.Fatal(exit)
	}
	p.wait(t, 0)
}
