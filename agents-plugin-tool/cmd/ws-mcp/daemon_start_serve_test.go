package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDaemonServeEnvironment(t *testing.T) {
	for _, value := range []string{"", "0", "true", "1"} {
		t.Setenv(daemonStartServeEnvironment, value)
		if got := consumeDaemonServeEnvironment(); got != (value == "1") {
			t.Fatalf("value %q = %v", value, got)
		}
		if _, ok := os.LookupEnv(daemonStartServeEnvironment); ok {
			t.Fatal("opt-in leaked")
		}
	}
}

func TestDaemonServeLifetimePredicate(t *testing.T) {
	for _, platform := range []string{"windows", "linux", "darwin"} {
		for _, permission := range []bool{false, true} {
			for _, member := range []bool{false, true} {
				for _, err := range []error{nil, errors.New("query denied")} {
					got := daemonServeLifetimeAllowed(platform, permission, func() (bool, error) { return member, err })
					want := platform != "windows" || permission || (!member && err == nil)
					if got != want {
						t.Fatalf("%s permission=%v member=%v err=%v: %v", platform, permission, member, err, got)
					}
				}
			}
		}
	}
}

// Run in isolation because OS standard handles and cwd belong to the process.
func TestDaemonServeRedirect(t *testing.T) {
	if dir := os.Getenv("WS_TEST_DAEMON_REDIRECT"); dir != "" {
		captured := os.Stderr
		outcome, err := daemonServeRedirect(dir)
		if err != nil {
			panic(err)
		}
		log.SetOutput(os.Stderr)
		fmt.Fprintln(outcome, "outcome")
		outcome.Close()
		fmt.Fprintln(os.Stdout, "discard stdout")
		fmt.Fprintln(os.Stderr, "redirected stderr")
		// POSIX keeps captured fd 2 valid; Windows closes the old pipe handle.
		fmt.Fprintln(captured, "captured stderr")
		log.Print("redirected log")
		os.Exit(0)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonServeRedirect$")
	cmd.Env = append(os.Environ(), "WS_TEST_DAEMON_REDIRECT="+dir)
	reader, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := trackStartedChild(t, cmd, reader, stderr)
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil || line != "outcome\n" {
		t.Fatalf("outcome %q %v", line, err)
	}
	reader.Close()
	stderr.Close()
	if err := child.waitExit(t); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "dashboard.stderr.log"))
	if err != nil || !strings.Contains(string(raw), "redirected stderr") || !strings.Contains(string(raw), "redirected log") {
		t.Fatalf("log %q: %v", raw, err)
	}
}

type daemonServeResult struct {
	Outcome wsdashboard.Outcome `json:"outcome"`
	Port    int                 `json:"port"`
	PID     int                 `json:"pid"`
	Version string              `json:"version"`
}

func readDaemonServeResult(t *testing.T, reader io.Reader, hash string) daemonServeResult {
	t.Helper()
	type answer struct {
		result daemonServeResult
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		var a answer
		if hash != "" {
			a.err = wsexecidentity.ReadLine(reader, hash)
		}
		if a.err == nil {
			a.err = json.NewDecoder(reader).Decode(&a.result)
		}
		done <- a
	}()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case a := <-done:
		if a.err != nil {
			t.Fatal(a.err)
		}
		return a.result
	case <-timer.C:
		t.Fatal("daemon outcome not received")
		return daemonServeResult{}
	}
}

func startDaemonServeFixture(t *testing.T, bin string, env []string, args []string, identity bool) (*ownedChildCmd, daemonServeResult) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"daemon-start"}, args...)...)
	cmd.Env = env
	var hash string
	if identity {
		var err error
		hash, err = wsexecidentity.Hash(bin)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, wsexecidentity.ExpectedEnvironment+"="+hash)
	}
	daemonServeTestDetach(cmd)
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := trackStartedChild(t, cmd, output, stderr)
	result := readDaemonServeResult(t, output, hash)
	// The caller closes both readers as soon as it gets the outcome.
	output.Close()
	stderr.Close()
	return child, result
}

func TestDaemonServeLifecycle(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.55.6")
	for _, optin := range []bool{false, true} {
		t.Run(fmt.Sprint("optin=", optin), func(t *testing.T) {
			env, dir := dashboardTestEnv(t)
			env = append(env, "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
			if optin {
				env = append(env, daemonStartServeEnvironment+"=1")
			}
			image := bin
			if optin {
				image = daemonServeTestImage(t, bin, dir)
			}
			cmd, result := startDaemonServeFixture(t, image, env, nil, true)
			if result.Outcome != wsdashboard.OutcomeStarted {
				t.Fatalf("cold result %+v", result)
			}
			if (cmd.cmd.Process.Pid == result.PID) != optin {
				t.Fatalf("starter %d, daemon %+v", cmd.cmd.Process.Pid, result)
			}
			if !optin {
				if err := cmd.waitExit(t); err != nil {
					t.Fatal(err)
				}
			}
			ep, err := wsdashboard.ReadEndpoint(dir)
			if err != nil {
				t.Fatal(err)
			}
			trackDashboardTestDaemon(t, dir, ep)
			if _, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep); err != nil {
				t.Fatal(err)
			}
			lock := flock.New(filepath.Join(dir, "launcher-start.lock"))
			ok, err := lock.TryLock()
			if err != nil || !ok {
				t.Fatalf("serving daemon retained starter lock: %v %v", ok, err)
			}
			lock.Close()
			attached, again := startDaemonServeFixture(t, image, env, nil, true)
			if again.Outcome != wsdashboard.OutcomeRunning || again.PID != result.PID || again.Port != result.Port || again.Version != result.Version {
				t.Fatalf("attach %+v, cold %+v", again, result)
			}
			if err := attached.waitExit(t); err != nil {
				t.Fatal(err)
			}
			replacement, next := startDaemonServeFixture(t, image, env, []string{"--replace"}, true)
			if next.Outcome != wsdashboard.OutcomeReplaced || next.PID == result.PID || ((next.PID == replacement.cmd.Process.Pid) != optin) {
				t.Fatalf("replacement %+v, starter %d", next, replacement.cmd.Process.Pid)
			}
			if optin {
				if err := cmd.waitExit(t); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := replacement.waitExit(t); err != nil {
					t.Fatal(err)
				}
			}
			ep, err = wsdashboard.ReadEndpoint(dir)
			if err != nil {
				t.Fatal(err)
			}
			trackDashboardTestDaemon(t, dir, ep)
			if _, err := wsdashboard.Health(context.Background(), dashboardTestClient, ep); err != nil {
				t.Fatalf("closed caller pipes killed successor: %v", err)
			}
			ok, err = lock.TryLock()
			if err != nil || !ok {
				t.Fatalf("successor retained starter lock: %v %v", ok, err)
			}
			lock.Close()
			if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
				t.Fatal(err)
			}
			if optin {
				if err := replacement.waitExit(t); err != nil {
					t.Fatal(err)
				}
			}
			waitDaemonServeEndpointRemoval(t, dir)
		})
	}
}

func TestDaemonServeAdmissionDenied(t *testing.T) {
	if os.Getenv("WS_TEST_DAEMON_ADMISSION") == "1" {
		dir, err := wsdashboard.Dir("")
		if err != nil {
			panic(err)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			panic(err)
		}
		s := &daemonStartServe{ctx: context.Background(), dir: dir}
		admit, err := s.prepare(wsdashboard.DaemonArgs(0, false, 123))
		if err != nil {
			panic(err)
		}
		// Readiness is before lock/endpoint ownership; denial must never publish.
		if _, err := wsdashboard.ReadEndpoint(dir); !os.IsNotExist(err) {
			panic("preflight published endpoint")
		}
		if err := admit(false); err != nil {
			panic(err)
		}
		if code := <-s.done; code != 0 {
			panic(fmt.Sprint(code))
		}
		if _, err := wsdashboard.ReadEndpoint(dir); !os.IsNotExist(err) {
			panic("denied successor published endpoint")
		}
		s.output.Close()
		os.Exit(0)
	}
	env, _ := dashboardTestEnv(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonServeAdmissionDenied$")
	cmd.Env = append(env, "WS_TEST_DAEMON_ADMISSION=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("denied preflight: %v %s", err, out)
	}
}

func TestDaemonServeInheritedStarterLock(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.55.6")
	env, dir := dashboardTestEnv(t)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	inherited := flock.New(filepath.Join(dir, "launcher-start.lock"))
	ok, err := inherited.TryLock()
	if err != nil || !ok {
		t.Fatalf("caller lock: %v %v", ok, err)
	}
	defer inherited.Close()
	env = append(env, daemonStartServeEnvironment+"=1", "WS_MCP_LAUNCHER_START_LOCK_HELD=1", "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
	image := daemonServeTestImage(t, bin, dir)
	cmd, result := startDaemonServeFixture(t, image, env, nil, true)
	if result.PID != cmd.cmd.Process.Pid {
		t.Fatalf("starter %d, daemon %+v", cmd.cmd.Process.Pid, result)
	}
	// Release caller ownership only after the handoff outcome, as L5b must.
	if err := inherited.Close(); err != nil {
		t.Fatal(err)
	}
	probe := flock.New(filepath.Join(dir, "launcher-start.lock"))
	defer probe.Close()
	ok, err = probe.TryLock()
	if err != nil || !ok {
		t.Fatalf("serving daemon kept starter ownership: %v %v", ok, err)
	}
	probe.Close()
	ep, err := wsdashboard.ReadEndpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	trackDashboardTestDaemon(t, dir, ep)
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
		t.Fatal(err)
	}
	if err := cmd.waitExit(t); err != nil {
		t.Fatal(err)
	}
}

// Shutdown stops HTTP before teardown removes the endpoint. Join that final
// publication event so dashboardTestEnv cleanup cannot send a second shutdown
// to a process whose HTTP server has already stopped.
func waitDaemonServeEndpointRemoval(t *testing.T, dir string) {
	t.Helper()
	wstestutil.Wait(t, "daemon endpoint removed after shutdown", func() (bool, string) {
		_, err := wsdashboard.ReadEndpoint(dir)
		return os.IsNotExist(err), fmt.Sprint(err)
	})
}

// Fixtures prepare the real launch image before starting the opt-in caller;
// production selection itself must never copy or publish to make it eligible.
func daemonServeTestImage(t *testing.T, source, dir string) string {
	t.Helper()
	target := source
	switch runtime.GOOS {
	case "windows":
		target = filepath.Join(dir, "bin", "ws-mcp-dashboard.exe")
	case "darwin":
		target = filepath.Join(dir, "bin", "ws-mcp-dashboard")
	default:
		return source
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, raw, 0700); err != nil {
		t.Fatal(err)
	}
	return target
}

func TestDaemonServeImagePredicate(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			dir := t.TempDir()
			other := filepath.Join(dir, "runtime.exe")
			if err := os.WriteFile(other, []byte("identical bytes"), 0700); err != nil {
				t.Fatal(err)
			}
			target := other
			if platform == "windows" {
				target = filepath.Join(dir, "bin", "ws-mcp-dashboard.exe")
			}
			if platform == "darwin" {
				target = filepath.Join(dir, "bin", "ws-mcp-dashboard")
			}
			if platform != "linux" {
				// Missing target must fall back without creating it.
				if daemonServeImageAllowed(platform, other, dir) {
					t.Fatal("missing launch path allowed")
				}
				if _, err := os.Stat(filepath.Dir(target)); !os.IsNotExist(err) {
					t.Fatalf("selection created launch directory: %v", err)
				}
				if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("identical bytes"), 0700); err != nil {
					t.Fatal(err)
				}
				if daemonServeImageAllowed(platform, other, dir) {
					t.Fatal("different file with same bytes allowed")
				}
			}
			if !daemonServeImageAllowed(platform, target, dir) {
				t.Fatal("own launch image refused")
			}
		})
	}
}

func TestDaemonServeImageFallback(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("Linux launch path is always own executable")
	}
	bin := buildDashboardTestBin(t, "0.55.6")
	env, dir := dashboardTestEnv(t)
	env = append(env, daemonStartServeEnvironment+"=1", "WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true))
	cmd, result := startDaemonServeFixture(t, bin, env, nil, true)
	if result.PID == cmd.cmd.Process.Pid || result.Outcome != wsdashboard.OutcomeStarted {
		t.Fatalf("runtime image did not use legacy canonical launch: %+v", result)
	}
	if err := cmd.waitExit(t); err != nil {
		t.Fatal(err)
	}
	ep, err := wsdashboard.ReadEndpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	trackDashboardTestDaemon(t, dir, ep)
	if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
		t.Fatal(err)
	}
	waitDaemonServeEndpointRemoval(t, dir)
}

func TestDaemonServeProgressEnvironment(t *testing.T) {
	for _, value := range []string{"", "0", "true", "1"} {
		t.Setenv(daemonStartProgressEnvironment, value)
		if got := consumeDaemonStartProgressEnvironment(); got != (value == "1") {
			t.Fatalf("value %q = %v, want %v", value, got, value == "1")
		}
		if _, ok := os.LookupEnv(daemonStartProgressEnvironment); ok {
			t.Fatalf("%s leaked after consume", daemonStartProgressEnvironment)
		}
	}
}

func parseDaemonServeProgressStream(reader io.Reader, hash string) ([]wssplash.Event, daemonServeResult, error) {
	var (
		events []wssplash.Event
		result daemonServeResult
	)
	if hash != "" {
		if err := wsexecidentity.ReadLine(reader, hash); err != nil {
			return nil, result, err
		}
	}
	scanner := bufio.NewScanner(reader)
	gotOutcome := false
	for scanner.Scan() {
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return nil, result, fmt.Errorf("invalid json line %q: %w", raw, err)
		}
		if gotOutcome {
			return nil, result, fmt.Errorf("unexpected line after outcome: %q", raw)
		}
		if progressRaw, hasProgress := obj["startup_progress"]; hasProgress {
			if _, hasOutcome := obj["outcome"]; hasOutcome {
				return nil, result, fmt.Errorf("progress line carries outcome key: %q", raw)
			}
			var ev wssplash.Event
			if err := json.Unmarshal(progressRaw, &ev); err != nil {
				return nil, result, fmt.Errorf("invalid startup_progress payload %q: %w", raw, err)
			}
			events = append(events, ev)
			continue
		}
		if _, hasOutcome := obj["outcome"]; hasOutcome {
			if err := json.Unmarshal([]byte(raw), &result); err != nil {
				return nil, result, fmt.Errorf("invalid outcome line %q: %w", raw, err)
			}
			gotOutcome = true
			continue
		}
		return nil, result, fmt.Errorf("unexpected stdout line: %q", raw)
	}
	if err := scanner.Err(); err != nil {
		return nil, result, err
	}
	if !gotOutcome {
		return nil, result, errors.New("stream ended without outcome line")
	}
	return events, result, nil
}

func readDaemonServeProgressStream(t *testing.T, reader io.Reader, hash string) ([]wssplash.Event, daemonServeResult) {
	t.Helper()
	var (
		events []wssplash.Event
		result daemonServeResult
		err    error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		events, result, err = parseDaemonServeProgressStream(reader, hash)
	}()
	wstestutil.WaitSignal(t, "daemon-start progress and outcome stream", done)
	if err != nil {
		t.Fatal(err)
	}
	return events, result
}

// ownedChildCmd is the single Wait owner for one ordinary child started
// with Start. The waiter goroutine is not launched at registration: callers
// read StdoutPipe output first, and Wait closes those pipes once the child
// exits, so starting Wait early could race in-flight reads. The first
// explicit wait (success path) or the registered cleanup (early-failure
// path) launches the one waiter; sync.Once keeps cmd.Wait exactly-once and
// every caller joins through the same done channel.
type ownedChildCmd struct {
	cmd       *exec.Cmd
	pipes     []io.Closer
	startOnce sync.Once
	done      chan struct{}
	err       error
}

// trackStartedChild registers cleanup for a child whose Start already
// succeeded. Cleanup kills any still-running child, closes the pipe read
// ends to release blocked readers, and joins the single waiter so no direct
// child is left as a zombie on early-failure paths.
func trackStartedChild(t *testing.T, cmd *exec.Cmd, pipes ...io.Closer) *ownedChildCmd {
	t.Helper()
	child := &ownedChildCmd{cmd: cmd, pipes: pipes, done: make(chan struct{})}
	t.Cleanup(child.cleanup)
	return child
}

func (c *ownedChildCmd) startWaiter() {
	c.startOnce.Do(func() {
		go func() {
			c.err = c.cmd.Wait()
			close(c.done)
		}()
	})
}

func (c *ownedChildCmd) kill() {
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
}

func (c *ownedChildCmd) cleanup() {
	c.kill()
	for _, pipe := range c.pipes {
		_ = pipe.Close()
	}
	_ = c.wait()
}

// wait joins the single waiter, launching it on first use. Callers invoke it
// only after their pipe reads are done (or the pipes are closed).
func (c *ownedChildCmd) wait() error {
	c.startWaiter()
	<-c.done
	return c.err
}

// waitExit mirrors the shared waitExit helper semantics for other files:
// join the child under the unified test-wait budget, then kill and join
// before failing on timeout.
func (c *ownedChildCmd) waitExit(t *testing.T) error {
	t.Helper()
	c.startWaiter()
	waitCtx, stopWait := wstestutil.WaitContext(t)
	defer stopWait()
	select {
	case <-c.done:
		return c.err
	case <-waitCtx.Done():
		c.kill()
		<-c.done
		t.Fatalf("%s did not exit before test wait deadline", c.cmd.Path)
		return nil
	}
}

func waitDaemonCmdExit(t *testing.T, child *ownedChildCmd) error {
	t.Helper()
	child.startWaiter()
	wstestutil.WaitSignal(t, "daemon process exited", child.done)
	return child.err
}

type blockingServeOutput struct {
	mu          sync.Mutex
	buf         bytes.Buffer
	blockOnCall int
	writes      int
	closed      bool
	entered     chan struct{}
	enteredOnce sync.Once
	release     chan struct{}
	releaseOnce sync.Once
	closeCh     chan struct{}
	closeOnce   sync.Once
}

func newBlockingServeOutput(blockOnCall int) *blockingServeOutput {
	return &blockingServeOutput{
		blockOnCall: blockOnCall,
		entered:     make(chan struct{}),
		release:     make(chan struct{}),
		closeCh:     make(chan struct{}),
	}
}

func (b *blockingServeOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	b.writes++
	shouldBlock := b.blockOnCall > 0 && b.writes == b.blockOnCall
	b.mu.Unlock()

	if shouldBlock {
		b.enteredOnce.Do(func() { close(b.entered) })
		select {
		case <-b.release:
		case <-b.closeCh:
			return 0, io.ErrClosedPipe
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	return b.buf.Write(p)
}

func (b *blockingServeOutput) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.closeOnce.Do(func() { close(b.closeCh) })
	return nil
}

func (b *blockingServeOutput) unblock() {
	b.releaseOnce.Do(func() { close(b.release) })
}

func (b *blockingServeOutput) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *blockingServeOutput) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

type serveFakeTimer struct {
	ch      chan time.Time
	mu      sync.Mutex
	stopped bool
	fired   bool
}

func newServeFakeTimer() *serveFakeTimer {
	return &serveFakeTimer{ch: make(chan time.Time, 1)}
}

func (f *serveFakeTimer) C() <-chan time.Time { return f.ch }

func (f *serveFakeTimer) Stop() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped || f.fired {
		return false
	}
	f.stopped = true
	return true
}

func (f *serveFakeTimer) fire() {
	f.mu.Lock()
	if f.stopped || f.fired {
		f.mu.Unlock()
		return
	}
	f.fired = true
	f.mu.Unlock()
	f.ch <- time.Unix(0, 0)
}

func TestDaemonServeProgressPipe(t *testing.T) {
	t.Run("ordered_progress_and_terminal_outcome", func(t *testing.T) {
		var nilServe *daemonStartServe
		if nilServe.hasOutput() {
			t.Fatal("nil daemonStartServe reported hasOutput=true")
		}

		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer pr.Close()

		s := &daemonStartServe{progressEnabled: true, output: pw}
		if !s.hasOutput() {
			t.Fatal("expected hasOutput=true with open pipe")
		}

		readDone := make(chan struct{})
		var (
			events  []wssplash.Event
			result  daemonServeResult
			readErr error
		)
		go func() {
			defer close(readDone)
			events, result, readErr = parseDaemonServeProgressStream(pr, "")
		}()

		stages := []string{
			wssplash.StageLock,
			wssplash.StageMetadata,
			"unknown_stage_ignored",
			wssplash.StageSubsystems,
			wssplash.StageAgents,
			wssplash.StageServer,
		}
		for _, stage := range stages {
			s.writeProgress(stage)
		}
		s.writeOutcome(map[string]any{
			"outcome": wsdashboard.OutcomeStarted,
			"port":    4321,
			"pid":     99,
			"version": "0.55.8-dev",
		})
		// Progress writes after writeOutcome must be ignored cleanly.
		s.writeProgress(wssplash.StageIndex)
		s.writeProgress(wssplash.StageReady)
		// Second writeOutcome must be a safe no-op.
		s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeRunning})

		wstestutil.WaitSignal(t, "pipe reader completed", readDone)
		if readErr != nil {
			t.Fatal(readErr)
		}
		wantEvents := []wssplash.Event{
			{Stage: wssplash.StageLock, Seq: 1, Total: wssplash.TotalStages},
			{Stage: wssplash.StageMetadata, Seq: 2, Total: wssplash.TotalStages},
			{Stage: wssplash.StageSubsystems, Seq: 3, Total: wssplash.TotalStages},
			{Stage: wssplash.StageAgents, Seq: 4, Total: wssplash.TotalStages},
			{Stage: wssplash.StageServer, Seq: 5, Total: wssplash.TotalStages},
		}
		if !reflect.DeepEqual(events, wantEvents) {
			t.Fatalf("events = %+v, want %+v", events, wantEvents)
		}
		if result.Outcome != wsdashboard.OutcomeStarted || result.Port != 4321 || result.PID != 99 || result.Version != "0.55.8-dev" {
			t.Fatalf("outcome = %+v", result)
		}
	})

	t.Run("concurrent_progress_and_outcome_race_free", func(t *testing.T) {
		out := newBlockingServeOutput(1)
		s := &daemonStartServe{
			progressEnabled: true,
			output:          out,
			outcomeTimeout:  time.Minute,
		}

		// Synchronize entry into the first progress write so the writer is
		// guaranteed active before concurrent producers and writeOutcome run.
		s.writeProgress(wssplash.StageLock)
		wstestutil.WaitSignal(t, "writer entered first progress write", out.entered)
		s.writeProgress(wssplash.StageMetadata)

		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			for _, st := range []string{wssplash.StageSubsystems, wssplash.StageAgents, wssplash.StageServer} {
				s.writeProgress(st)
			}
		}()
		go func() {
			defer wg.Done()
			if !s.hasOutput() {
				t.Error("hasOutput returned false while output open")
			}
		}()
		go func() {
			defer wg.Done()
			s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeStarted, "port": 1, "pid": 2, "version": "0.55.8"})
			// A duplicate outcome call must stay a safe no-op.
			s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeRunning})
		}()

		wstestutil.Wait(t, "writeOutcome marked outputClosed while writer blocked", func() (bool, string) {
			s.outputMu.Lock()
			closed := s.outputClosed
			s.outputMu.Unlock()
			return closed, "outputClosed=false"
		})
		out.unblock()

		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		wstestutil.WaitSignal(t, "concurrent writers and outcome finished", done)
		wstestutil.WaitSignal(t, "serve output writer exited", s.writerDone)

		events, result, err := parseDaemonServeProgressStream(bytes.NewReader(out.bytes()), "")
		if err != nil {
			t.Fatal(err)
		}
		if len(events) < 2 {
			t.Fatalf("expected non-empty progress stream (>=2 events), got %+v", events)
		}
		if events[0].Stage != wssplash.StageLock || events[1].Stage != wssplash.StageMetadata {
			t.Fatalf("events prefix = %+v, want lock then metadata", events)
		}
		prevSeq := 0
		for i, ev := range events {
			canonical, ok := wssplash.EventForStage(ev.Stage)
			if !ok || ev != canonical {
				t.Fatalf("event[%d] = %+v, want canonical %+v (ok=%v)", i, ev, canonical, ok)
			}
			if ev.Seq <= prevSeq {
				t.Fatalf("event[%d] seq %d not strictly increasing after %d (events=%+v)", i, ev.Seq, prevSeq, events)
			}
			prevSeq = ev.Seq
		}
		if result.Outcome != wsdashboard.OutcomeStarted || result.Port != 1 || result.PID != 2 || result.Version != "0.55.8" {
			t.Fatalf("outcome = %+v", result)
		}
		if !out.isClosed() {
			t.Fatal("expected output writer to be closed after outcome")
		}
	})

	t.Run("blocked_writer_resumes_ordered_stream_and_single_outcome", func(t *testing.T) {
		out := newBlockingServeOutput(1)
		timer := newServeFakeTimer()
		timerArmed := make(chan time.Duration, 1)
		s := &daemonStartServe{
			progressEnabled: true,
			output:          out,
			outcomeTimeout:  250 * time.Millisecond,
			newTimer: func(d time.Duration) wssplash.Timer {
				timerArmed <- d
				return timer
			},
		}

		s.writeProgress(wssplash.StageLock)
		wstestutil.WaitSignal(t, "writer blocked in first write", out.entered)

		// While the writer is stalled on the pipe, hasOutput and additional
		// writeProgress calls must return immediately without blocking.
		if !s.hasOutput() {
			t.Fatal("hasOutput returned false while writer blocked")
		}
		for _, st := range []string{wssplash.StageMetadata, wssplash.StageSubsystems, wssplash.StageAgents, wssplash.StageServer} {
			s.writeProgress(st)
		}

		outcomeDone := make(chan struct{})
		go func() {
			defer close(outcomeDone)
			s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeStarted, "port": 7777, "pid": 88, "version": "0.55.8"})
		}()

		var gotTimeout time.Duration
		gotTimer := make(chan struct{})
		go func() {
			gotTimeout = <-timerArmed
			close(gotTimer)
		}()
		wstestutil.WaitSignal(t, "writeOutcome armed bounded drain timer", gotTimer)
		if gotTimeout != 250*time.Millisecond {
			t.Fatalf("outcome timer duration = %v, want 250ms", gotTimeout)
		}

		// Resume the blocked reader before the timer fires: all queued stages
		// must drain in order followed by exactly one outcome line.
		out.unblock()
		wstestutil.WaitSignal(t, "writeOutcome completed after reader resumed", outcomeDone)
		wstestutil.WaitSignal(t, "writer goroutine exited", s.writerDone)

		events, result, err := parseDaemonServeProgressStream(bytes.NewReader(out.bytes()), "")
		if err != nil {
			t.Fatal(err)
		}
		wantEvents := []wssplash.Event{
			{Stage: wssplash.StageLock, Seq: 1, Total: wssplash.TotalStages},
			{Stage: wssplash.StageMetadata, Seq: 2, Total: wssplash.TotalStages},
			{Stage: wssplash.StageSubsystems, Seq: 3, Total: wssplash.TotalStages},
			{Stage: wssplash.StageAgents, Seq: 4, Total: wssplash.TotalStages},
			{Stage: wssplash.StageServer, Seq: 5, Total: wssplash.TotalStages},
		}
		if !reflect.DeepEqual(events, wantEvents) {
			t.Fatalf("events = %+v, want %+v", events, wantEvents)
		}
		if result.Outcome != wsdashboard.OutcomeStarted || result.Port != 7777 || result.PID != 88 || result.Version != "0.55.8" {
			t.Fatalf("outcome = %+v", result)
		}
		if !out.isClosed() {
			t.Fatal("expected output closed after outcome delivery")
		}
	})

	t.Run("blocked_writer_abandoned_on_outcome_timeout", func(t *testing.T) {
		out := newBlockingServeOutput(1)
		timer := newServeFakeTimer()
		timerArmed := make(chan time.Duration, 1)
		s := &daemonStartServe{
			progressEnabled: true,
			output:          out,
			outcomeTimeout:  250 * time.Millisecond,
			newTimer: func(d time.Duration) wssplash.Timer {
				timerArmed <- d
				return timer
			},
		}

		s.writeProgress(wssplash.StageLock)
		wstestutil.WaitSignal(t, "writer blocked in first write", out.entered)

		// Overflow the bounded progress queue while blocked: must remain
		// non-blocking and bounded at daemonServeProgressQueueCap.
		for i := 0; i < daemonServeProgressQueueCap+8; i++ {
			s.writeProgress(wssplash.StageMetadata)
		}
		s.outputMu.Lock()
		qLen := len(s.progressQueue)
		s.outputMu.Unlock()
		if qLen > daemonServeProgressQueueCap {
			t.Fatalf("progressQueue len = %d, exceeds cap %d", qLen, daemonServeProgressQueueCap)
		}

		outcomeDone := make(chan struct{})
		go func() {
			defer close(outcomeDone)
			s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeStarted, "port": 9999, "pid": 42, "version": "0.55.8"})
		}()

		armed := make(chan struct{})
		go func() {
			<-timerArmed
			close(armed)
		}()
		wstestutil.WaitSignal(t, "writeOutcome armed abandon timer", armed)

		// Fire timeout without unblocking the stalled writer: writeOutcome
		// must close/abandon the output and return cleanly.
		timer.fire()
		wstestutil.WaitSignal(t, "writeOutcome returned after abandoning stalled writer", outcomeDone)
		wstestutil.WaitSignal(t, "abandoned writer goroutine exited", s.writerDone)

		if !out.isClosed() {
			t.Fatal("expected stalled output to be closed on abandon")
		}
		s.outputMu.Lock()
		broken := s.progressBroken
		s.outputMu.Unlock()
		if !broken {
			t.Fatal("expected progressBroken=true after abandon")
		}
		// Subsequent calls remain fail-open no-ops.
		s.writeProgress(wssplash.StageServer)
		s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeRunning})
	})

	t.Run("fail_open_on_write_error", func(t *testing.T) {
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		// Close read end first so the next write hits EPIPE / broken pipe.
		if err := pr.Close(); err != nil {
			_ = pw.Close()
			t.Fatal(err)
		}

		s := &daemonStartServe{progressEnabled: true, output: pw}
		s.writeProgress(wssplash.StageLock)

		wstestutil.Wait(t, "async writer marked progressBroken on closed pipe", func() (bool, string) {
			s.outputMu.Lock()
			broken := s.progressBroken
			s.outputMu.Unlock()
			return broken, "progressBroken=false"
		})
		// Further progress and outcome calls must stay safe and fail-open.
		s.writeProgress(wssplash.StageMetadata)
		s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeStarted})
		wstestutil.WaitSignal(t, "broken writer exited", s.writerDone)
	})

	t.Run("disabled_progress_writes_only_outcome", func(t *testing.T) {
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer pr.Close()

		s := &daemonStartServe{progressEnabled: false, output: pw}
		readDone := make(chan struct{})
		var (
			events  []wssplash.Event
			result  daemonServeResult
			readErr error
		)
		go func() {
			defer close(readDone)
			events, result, readErr = parseDaemonServeProgressStream(pr, "")
		}()

		s.writeProgress(wssplash.StageLock)
		s.writeProgress(wssplash.StageServer)
		s.writeOutcome(map[string]any{"outcome": wsdashboard.OutcomeStarted, "port": 10, "pid": 20, "version": "0.55.8"})

		wstestutil.WaitSignal(t, "disabled progress reader finished", readDone)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(events) != 0 {
			t.Fatalf("expected 0 progress events when disabled, got %+v", events)
		}
		if result.Outcome != wsdashboard.OutcomeStarted {
			t.Fatalf("outcome = %+v", result)
		}
	})
}

func TestDaemonServeProgressSubprocess(t *testing.T) {
	bin := buildDashboardTestBin(t, "0.55.6")

	t.Run("in_process", func(t *testing.T) {
		env, dir := dashboardTestEnv(t)
		env = append(env,
			"WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true),
			daemonStartServeEnvironment+"=1",
			daemonStartProgressEnvironment+"=1",
		)
		image := daemonServeTestImage(t, bin, dir)
		hash, err := wsexecidentity.Hash(image)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(image, "daemon-start")
		cmd.Env = append(env, wsexecidentity.ExpectedEnvironment+"="+hash)
		daemonServeTestDetach(cmd)
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		child := trackStartedChild(t, cmd, output, stderr)

		events, result := readDaemonServeProgressStream(t, output, hash)
		_ = output.Close()
		_ = stderr.Close()

		if result.Outcome != wsdashboard.OutcomeStarted || result.PID != cmd.Process.Pid {
			t.Fatalf("in-process result = %+v, starter pid = %d", result, cmd.Process.Pid)
		}
		wantPrefix := []string{
			wssplash.StageLock,
			wssplash.StageMetadata,
			wssplash.StageSubsystems,
			wssplash.StageAgents,
			wssplash.StageServer,
		}
		if len(events) < len(wantPrefix) {
			t.Fatalf("got %d progress events (%+v), want at least %v", len(events), events, wantPrefix)
		}
		prevSeq := 0
		for i, ev := range events {
			canonical, ok := wssplash.EventForStage(ev.Stage)
			if !ok || ev != canonical {
				t.Fatalf("event[%d] = %+v, want canonical %+v (ok=%v)", i, ev, canonical, ok)
			}
			if ev.Seq <= prevSeq {
				t.Fatalf("event[%d] seq %d not strictly increasing after %d (events=%+v)", i, ev.Seq, prevSeq, events)
			}
			prevSeq = ev.Seq
		}
		for i, wantStage := range wantPrefix {
			if events[i].Stage != wantStage {
				t.Fatalf("event[%d].Stage = %q, want %q (all=%+v)", i, events[i].Stage, wantStage, events)
			}
		}

		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			t.Fatal(err)
		}
		trackDashboardTestDaemon(t, dir, ep)
		if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
			t.Fatal(err)
		}
		if err := waitDaemonCmdExit(t, child); err != nil {
			t.Fatal(err)
		}
		waitDaemonServeEndpointRemoval(t, dir)
	})

	t.Run("detached_fallback", func(t *testing.T) {
		if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
			t.Skip("Linux launch path is always own executable")
		}
		env, dir := dashboardTestEnv(t)
		env = append(env,
			"WS_MCP_CONFIG_MANIFESTS="+writeProxyTestManifest(t, true),
			daemonStartServeEnvironment+"=1",
			daemonStartProgressEnvironment+"=1",
		)
		hash, err := wsexecidentity.Hash(bin)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "daemon-start")
		cmd.Env = append(env, wsexecidentity.ExpectedEnvironment+"="+hash)
		daemonServeTestDetach(cmd)
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		child := trackStartedChild(t, cmd, output, stderr)

		events, result := readDaemonServeProgressStream(t, output, hash)
		_ = output.Close()
		_ = stderr.Close()

		if result.Outcome != wsdashboard.OutcomeStarted || result.PID == cmd.Process.Pid {
			t.Fatalf("detached fallback result = %+v, starter pid = %d", result, cmd.Process.Pid)
		}
		if len(events) != 0 {
			t.Fatalf("detached fallback emitted %d progress events (%+v), want 0", len(events), events)
		}
		if err := waitDaemonCmdExit(t, child); err != nil {
			t.Fatal(err)
		}
		ep, err := wsdashboard.ReadEndpoint(dir)
		if err != nil {
			t.Fatal(err)
		}
		identity, _ := dashboardProcessIdentity(ep.PID)
		trackDashboardTestDaemon(t, dir, ep)
		if err := wsdashboard.RequestShutdown(context.Background(), dashboardTestClient, ep, wsdashboard.ShutdownMetadata{}); err != nil {
			t.Fatal(err)
		}
		waitDaemonServeEndpointRemoval(t, dir)
		wstestutil.Wait(t, "detached daemon exited after shutdown", func() (bool, string) {
			if !wsstate.ProcessAlive(ep.PID) {
				return true, ""
			}
			if identity != "" {
				if current, err := dashboardProcessIdentity(ep.PID); err == nil && (current == "" || current != identity) {
					return true, ""
				}
			}
			return false, fmt.Sprintf("pid %d still alive", ep.PID)
		})
	})
}
