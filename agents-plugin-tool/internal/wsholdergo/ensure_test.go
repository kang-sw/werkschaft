package wsholdergo

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

var holderBuild struct {
	sync.Once
	dir        string
	executable ExecutableIdentity
	err        error
}

var measureHolderFDs = func(string) func() { return func() {} }

func TestMain(m *testing.M) {
	// This pipe fixture reports the exact child environment and never discovers
	// holders. Dispatch before the suite adds its private HOME/cache variables.
	for _, arg := range os.Args {
		if arg == "--wsholder-child" {
			TestHolderChild(nil)
			os.Exit(0)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "holder" && os.Getenv(holderRetryFixtureEnv) != "" {
		os.Exit(holderRetryFixture())
	}
	// Windows Job fixtures (process_windows_job_test.go) re-exec this binary as
	// probe/root/leaf processes that only block on their owner and never touch a
	// cache, so they skip suite isolation. Its `go env` child is not part of the
	// contract under test and can fail to start inside a CREATE_BREAKAWAY_FROM_JOB
	// leaf (seen as 0xc0000142 under a nested session-0 Job), panicking the leaf
	// before the survival check observes it.
	if os.Getenv("WS_HOLDER_JOB_FIXTURE") != "" {
		os.Exit(m.Run())
	}

	if len(os.Args) > 1 && os.Args[1] == "holder" && os.Getenv("HOLDER_FORWARD_READY") != "" {
		conn, err := net.Dial("tcp4", os.Getenv("HOLDER_FORWARD_READY"))
		if err != nil {
			os.Exit(3)
		}
		var forwarded Record
		if err := json.NewDecoder(conn).Decode(&forwarded); err != nil {
			os.Exit(4)
		}
		identity, err := queryProcessIdentity(os.Getpid())
		if err != nil {
			os.Exit(5)
		}
		self := forwarded
		self.PID, self.StartedAt, self.StartTicks = os.Getpid(), identity.started.UTC().Format(time.RFC3339Nano), identity.ticks
		_ = json.NewEncoder(conn).Encode(self)
		_ = json.NewEncoder(os.Stdout).Encode(forwarded)
		_, _ = io.Copy(io.Discard, os.Stdin)
		_, _ = conn.Write([]byte{1}) // Control EOF reached; deliberately hold process exit.
		var release [1]byte
		_, _ = conn.Read(release[:])
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "holder" && os.Getenv("HOLDER_STARTUP_STALL") != "" {
		conn, err := net.Dial("tcp4", os.Getenv("HOLDER_STARTUP_STALL"))
		if err != nil {
			os.Exit(3)
		}
		fmt.Fprintln(conn, os.Getpid())
		if os.Getenv("HOLDER_STARTUP_STALL_GOTMP") != "" {
			fmt.Fprintln(conn, strconv.Quote(os.Getenv("GOTMPDIR")))
		}
		if os.Getenv("HOLDER_STARTUP_STALL_READY") == "closed" {
			os.Stdout.Close()
		}
		// Deliberately ignore control EOF until the launcher kills this image.
		_, _ = io.Copy(io.Discard, conn)
		os.Exit(0)
	}
	// A private fixture exercises startup cancellation through an actual child
	// Wait. Normal integration always uses a separately built real ws-mcp.
	if len(os.Args) > 1 && os.Args[1] == "holder" && os.Getenv("HOLDER_STARTUP_BARRIER") != "" {
		root := ""
		for _, arg := range os.Args {
			if strings.HasPrefix(arg, "--cache-dir=") {
				root = strings.TrimPrefix(arg, "--cache-dir=")
			}
		}
		bootstrap := BootstrapFromEnvironment()
		err := ServeCoreHolder(context.Background(), ServeOptions{CacheDir: root, Bootstrap: bootstrap, Hooks: Hooks{Ready: func(ctx context.Context, _ Endpoint) error {
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", os.Getenv("HOLDER_STARTUP_BARRIER"))
			if err != nil {
				return err
			}
			defer conn.Close()
			fmt.Fprintln(conn, os.Getpid())
			<-ctx.Done()
			return ctx.Err()
		}}})
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	finishFDs := measureHolderFDs("suite")
	code := runIsolatedTests(m.Run)
	finishFDs()
	if holderBuild.dir != "" {
		os.RemoveAll(holderBuild.dir)
	}
	os.Exit(code)
}
func holderBinary(t *testing.T) ExecutableIdentity {
	t.Helper()
	holderBuild.Do(func() {
		if supplied := os.Getenv("WS_HOLDER_TEST_BINARY"); supplied != "" {
			holderBuild.executable, holderBuild.err = HashExecutable(supplied, nil)
			return
		}
		holderBuild.dir, holderBuild.err = os.MkdirTemp("", "ws-holder-integration-")
		if holderBuild.err != nil {
			return
		}
		bin := filepath.Join(holderBuild.dir, "ws-mcp")
		if runtimeWindows() {
			bin += ".exe"
		}
		args := []string{"build", "-o", bin}
		if holderIntegrationRace {
			args = append(args, "-race")
		}
		args = append(args, "./cmd/ws-mcp")
		cmd := exec.CommandContext(integrationContext(t), "go", args...)
		cmd.Dir = filepath.Join("..", "..")
		var output []byte
		output, holderBuild.err = cmd.CombinedOutput()
		if holderBuild.err != nil {
			holderBuild.err = fmt.Errorf("build integration binary: %w\n%s", holderBuild.err, output)
			return
		}
		holderBuild.executable, holderBuild.err = HashExecutable(bin, nil)
	})
	if holderBuild.err != nil {
		t.Fatal(holderBuild.err)
	}
	return holderBuild.executable
}
func runtimeWindows() bool { return os.PathSeparator == '\\' }
func integrationContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
	t.Cleanup(cancel)
	return ctx
}
func cleanupCore(t *testing.T, root string) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	entries, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
	if err != nil {
		t.Error(err)
		return
	}
	dir, _ := discoveryDir(root)
	for _, entry := range entries {
		if !entry.Authenticated {
			continue
		}
		c, err := Attach(ctx, entry.Record)
		if err != nil {
			t.Error(err)
			continue
		}
		zero := int64(0)
		result, err := c.Shutdown(ctx, ShutdownOptions{GraceMS: &zero})
		c.Close()
		if err != nil || !result.ShuttingDown {
			t.Errorf("cleanup holder=%s result=%+v error=%v", entry.Record.ID, result, err)
			continue
		}
		owner, err := acquireLock(ctx, filepath.Join(dir, entry.Record.Generation()+".owner.lock"), true, nil)
		if err != nil {
			t.Error(err)
		} else {
			owner.Close()
			wstestutil.Wait(t, "holder process exited after owner release", func() (bool, string) {
				gone, err := processDeadOrReused(entry.Record, nil)
				return gone, fmt.Sprintf("pid=%d gone=%t err=%v", entry.Record.PID, gone, err)
			})
		}
	}
}

type ensureAnswer struct {
	ID, Address, Hash, Error string
	Starts                   int
}

func answerFor(c *Client, err error, starts int) ensureAnswer {
	v := ensureAnswer{Starts: starts}
	if err != nil {
		v.Error = err.Error()
	} else {
		e := c.Endpoint()
		v.ID = e.ID
		v.Address = e.Address
		v.Hash = e.BinaryHash
	}
	return v
}
func TestHolderEnsureLauncher(t *testing.T) {
	if os.Getenv("HOLDER_ENSURE_HELPER") != "1" {
		return
	}
	fmt.Fprintln(os.Stdout, "ready")
	var gate [1]byte
	if _, err := io.ReadFull(os.Stdin, gate[:]); err != nil {
		os.Exit(2)
	}
	starts := 0
	c, err := EnsureCoreHolder(integrationContext(t), EnsureOptions{CacheDir: os.Getenv("HOLDER_ENSURE_CACHE"), Executable: ExecutableIdentity{Path: os.Getenv("HOLDER_ENSURE_BINARY"), Hash: os.Getenv("HOLDER_ENSURE_HASH")}, Observe: func(op FileOperation) {
		if op.Operation == "start_service" {
			starts++
		}
	}})
	json.NewEncoder(os.Stdout).Encode(answerFor(c, err, starts))
	if c != nil {
		c.Close()
	}
	os.Exit(0)
}
func TestEnsureCoreHolderConcurrent(t *testing.T) {
	t.Cleanup(measureHolderFDs(t.Name()))
	identity := holderBinary(t)
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			root := t.TempDir()
			t.Cleanup(func() { cleanupCore(t, root) })
			ctx, cancel := context.WithCancel(integrationContext(t))
			defer cancel()
			if existing {
				c, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: identity})
				if err != nil {
					t.Fatal(err)
				}
				c.Close()
			}
			type launcher struct {
				cmd    *exec.Cmd
				in     io.WriteCloser
				reader *bufio.Reader
				stderr bytes.Buffer
				ended  chan struct{}
				err    error
			}
			launchers := make([]*launcher, 16)
			answers := make(chan ensureAnswer, 48)
			exe, _ := os.Executable()
			for i := range launchers {
				p := &launcher{ended: make(chan struct{})}
				launchers[i] = p
				p.cmd = exec.CommandContext(ctx, exe, "-test.run=^TestHolderEnsureLauncher$")
				p.cmd.Env = append(os.Environ(), "HOLDER_ENSURE_HELPER=1", "HOLDER_ENSURE_CACHE="+root, "HOLDER_ENSURE_BINARY="+identity.Path, "HOLDER_ENSURE_HASH="+identity.Hash)
				var err error
				p.in, err = p.cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				out, err := p.cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				p.reader = bufio.NewReader(out)
				p.cmd.Stderr = &p.stderr
				if err = p.cmd.Start(); err != nil {
					t.Fatal(err)
				}
				ready := make(chan struct{})
				var line string
				var readyErr error
				t.Cleanup(func() {
					p.in.Close()
					_ = p.cmd.Process.Kill()
					wstestutil.WaitSignal(t, "launcher reader and process reaped", p.ended)
				})
				go func(p *launcher) {
					defer close(p.ended)
					line, readyErr = p.reader.ReadString('\n')
					close(ready)
					var v ensureAnswer
					if err := json.NewDecoder(p.reader).Decode(&v); err != nil {
						v.Error = err.Error()
					}
					p.err = p.cmd.Wait()
					answers <- v
				}(p)
				wstestutil.WaitSignal(t, "launcher startup barrier", ready)
				if readyErr != nil || line != "ready\n" {
					t.Fatalf("launcher barrier: %q %v", line, readyErr)
				}
			}
			barrier := make(chan struct{})
			var goroutinesReady sync.WaitGroup
			var goroutinesFinished sync.WaitGroup
			goroutinesFinished.Add(32)
			goroutinesReady.Add(32)
			for i := 0; i < 32; i++ {
				go func() {
					defer goroutinesFinished.Done()
					goroutinesReady.Done()
					<-barrier
					starts := 0
					c, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: identity, Observe: func(op FileOperation) {
						if op.Operation == "start_service" {
							starts++
						}
					}})
					answers <- answerFor(c, err, starts)
					if c != nil {
						c.Close()
					}
				}()
			}
			callersDone := make(chan struct{})
			go func() { goroutinesFinished.Wait(); close(callersDone) }()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "all ensure goroutines joined", callersDone) })
			goroutinesReady.Wait()
			// Both groups are at their fixture barrier before this single release.
			close(barrier)
			for _, p := range launchers {
				if _, err := p.in.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				p.in.Close()
			}
			var id, address string
			totalStarts := 0
			for i := 0; i < 48; i++ {
				select {
				case v := <-answers:
					if v.Error != "" {
						t.Fatal(v.Error)
					}
					if id == "" {
						id, address = v.ID, v.Address
					}
					if v.ID != id || v.Address != address || v.Hash != identity.Hash {
						t.Fatal("callers did not converge")
					}
					totalStarts += v.Starts
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			wantStarts := 1
			if existing {
				wantStarts = 0
			}
			if totalStarts != wantStarts {
				t.Fatalf("service starts=%d want=%d", totalStarts, wantStarts)
			}
			for _, p := range launchers {
				wstestutil.WaitSignal(t, "independent launcher returned", p.ended)
				if p.err != nil {
					t.Fatalf("launcher %v: %s", p.err, p.stderr.String())
				}
			}
			entries, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
			if err != nil || len(entries) != 1 || !entries[0].Authenticated || entries[0].Record.ID != id {
				t.Fatalf("one authenticated record required, entries=%d error=%v", len(entries), err)
			}
			before, err := os.ReadFile(filepath.Join(root, "holders-go", identity.Generation()+".json"))
			if err != nil {
				t.Fatal(err)
			}
			contender := exec.CommandContext(integrationContext(t), identity.Path, "holder", "serve", "--kind=core", "--cache-dir="+root)
			if output, err := contender.CombinedOutput(); err == nil {
				t.Fatalf("direct contender served: %s", output)
			}
			after, err := os.ReadFile(filepath.Join(root, "holders-go", identity.Generation()+".json"))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("contender replaced immutable record")
			}
		})
	}
}
func TestManagerLazyAndConnectedReuse(t *testing.T) {
	root := t.TempDir()
	var operations atomic.Int32
	m, err := NewManager(EnsureOptions{CacheDir: root, Observe: func(FileOperation) { operations.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if operations.Load() != 0 {
		t.Fatal("constructor performed I/O")
	}
	if _, err = os.Stat(filepath.Join(root, "holders-go")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("constructor created cache")
	}
	identity := holderBinary(t)
	m.opts.Executable = identity
	t.Cleanup(func() { cleanupCore(t, root) })
	c, err := m.Ensure(integrationContext(t))
	if err != nil {
		t.Fatal(err)
	}
	operations.Store(0)
	if reused, err := m.Ensure(integrationContext(t)); err != nil || reused != c {
		t.Fatalf("warm reuse=%v", err)
	}
	c.Close()
	if redial, err := m.Ensure(integrationContext(t)); err != nil || redial.Endpoint().ID != c.Endpoint().ID {
		t.Fatalf("cached redial=%v", err)
	}
	if operations.Load() != 0 {
		t.Fatalf("connected reuse/redial touched state: %d", operations.Load())
	}
	if len(m.Index()) != 1 {
		t.Fatal("manager omitted startup census")
	}
}
func TestDrainOnlyRefusesEnsureWithoutTouchingNamespace(t *testing.T) {
	root := t.TempDir()
	opts := EnsureOptions{CacheDir: root, DrainOnly: true, Executable: ExecutableIdentity{Path: filepath.Join(root, "ws-mcp"), Hash: strings.Repeat("a", 64)}}
	m, err := NewManager(opts)
	if err != nil {
		t.Fatal(err)
	}
	for name, ensure := range map[string]func() (*Client, error){
		"Manager.Ensure": func() (*Client, error) { return m.Ensure(testContext(t)) },
		"EnsureHolder":   func() (*Client, error) { return EnsureHolder(testContext(t), opts) },
	} {
		var refused *Error
		if c, err := ensure(); c != nil || !errors.As(err, &refused) || refused.Code != "drain_only" {
			t.Fatalf("%s = %v, %v; want drain_only refusal", name, c, err)
		}
	}
	if entries, err := m.Discover(testContext(t)); err != nil || len(entries) != 0 {
		t.Fatalf("drain-only discovery of a missing namespace = %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(root, "holders-go")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("drain-only manager created its namespace: %v", err)
	}
}
func TestEmptyCacheRootFailsClosedAndExplicitRootStaysExact(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", root)
	if got, err := discoveryDir(""); err == nil || got != "" {
		t.Fatalf("empty cache root resolved %q, %v; want fail-closed refusal", got, err)
	}
	got, err := discoveryDir(root)
	if err != nil || got != filepath.Join(root, "holders-go") {
		t.Fatalf("explicit=%q %v", got, err)
	}
}
func TestEnsureStartupCancellationJoinsUnpublishedChild(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("HOLDER_STARTUP_BARRIER", listener.Addr().String())
	exe, _ := os.Executable()
	identity, err := HashExecutable(exe, nil)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ctx, cancel := context.WithCancel(integrationContext(t))
	defer cancel()
	ended := make(chan struct{})
	var ensureErr error
	go func() {
		_, ensureErr = EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: identity})
		close(ended)
	}()
	type acceptResult struct {
		conn net.Conn
		err  error
	}
	accepted := make(chan acceptResult, 1)
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		conn, err := listener.Accept()
		accepted <- acceptResult{conn, err}
	}()
	var conn net.Conn
	acceptReceived := false
	t.Cleanup(func() {
		cancel()
		listener.Close()
		wstestutil.WaitSignal(t, "startup barrier accept joined", acceptDone)
		if conn != nil {
			conn.Close()
		} else if !acceptReceived {
			result := <-accepted
			if result.conn != nil {
				result.conn.Close()
			}
		}
		wstestutil.WaitSignal(t, "startup ensure joined", ended)
	})
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer timer.Stop()
	select {
	case result := <-accepted:
		acceptReceived = true
		conn, err = result.conn, result.err
		if err != nil {
			t.Fatalf("startup barrier accept: %v", err)
		}
	case <-ended:
		t.Fatalf("ensure exited before startup barrier: %v", ensureErr)
	case <-timer.C:
		t.Fatal("timed out waiting for startup barrier")
	}
	if err := conn.SetReadDeadline(wstestutil.Deadline(t, 30*time.Second)); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	wstestutil.WaitSignal(t, "cancel reconciled readiness and reaped unpublished child", ended)
	if !errors.Is(ensureErr, context.Canceled) {
		t.Fatalf("cancel=%v", ensureErr)
	}
	if _, err = queryProcessIdentity(pid); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed startup child still alive: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, "holders-go", identity.Generation()+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unpublished startup left record")
	}
	for _, suffix := range []string{".start.lock", ".owner.lock"} {
		l, err := acquireLock(testContext(t), filepath.Join(root, "holders-go", identity.Generation()+suffix), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
	}
}

type daemonChild struct {
	ID  string
	PID int
	Seq uint64
}
type daemonAnswer struct {
	HolderID string
	Children []daemonChild
	Offline  string
}

func TestHolderDaemonHelper(t *testing.T) {
	if os.Getenv("HOLDER_DAEMON_HELPER") != "1" {
		return
	}
	root := os.Getenv("HOLDER_ENSURE_CACHE")
	ctx := integrationContext(t)
	c, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: ExecutableIdentity{Path: os.Getenv("HOLDER_ENSURE_BINARY"), Hash: os.Getenv("HOLDER_ENSURE_HASH")}})
	if err != nil {
		t.Fatal(err)
	}
	answer := daemonAnswer{HolderID: c.Endpoint().ID}
	exe, _ := os.Executable()
	for i := 0; i < 2; i++ {
		id, err := c.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v, err := c.Spawn(ctx, SpawnSpec{ChildID: id, Kind: []string{"lead", "worker"}[i], Session: json.RawMessage(fmt.Sprintf(`{"owner":%d}`, i)), Cwd: root, Argv: []string{exe, "-test.run=^TestHolderChild$", "--", "--wsholder-child", "echo"}, Env: []string{}, Input: []byte(fmt.Sprintf("before-%d\n", i))})
		if err != nil {
			t.Fatal(err)
		}
		answer.Children = append(answer.Children, daemonChild{ID: id, PID: v.PID})
	}
	for {
		complete := true
		for _, child := range answer.Children {
			complete = complete && child.Seq > 0
		}
		if complete {
			break
		}
		select {
		case event := <-c.Events():
			if event.Op == "output" && event.Stream == "stdout" {
				for i := range answer.Children {
					if answer.Children[i].ID == event.ChildID {
						answer.Children[i].Seq = event.Seq
					}
				}
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Winsock needs SystemRoot to load its provider DLL in an explicit
	// environment. Empty-environment behavior is covered separately.
	env := []string{}
	if runtimeWindows() {
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	_, err = c.Spawn(ctx, SpawnSpec{ChildID: id, Kind: "exec", Cwd: root, Argv: []string{exe, "-test.run=^TestHolderOfflineChild$", "--", os.Getenv("HOLDER_OFFLINE_BARRIER")}, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	answer.Offline = id
	json.NewEncoder(os.Stdout).Encode(answer)
	// Deliberately leave without Close, matching a daemon process disappearing.
	os.Exit(0)
}
func TestHolderOfflineChild(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	conn, err := (&net.Dialer{}).DialContext(testContext(t), "tcp4", os.Args[len(os.Args)-1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "offline barrier dial: %v\n", err)
		os.Exit(3)
	}
	defer conn.Close()
	if err := conn.SetDeadline(wstestutil.Deadline(t, 30*time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	_, err = io.ReadFull(conn, b[:])
	conn.Close()
	if err != nil {
		os.Exit(4)
	}
	fmt.Fprint(os.Stdout, "offline\n")
	os.Exit(0)
}
func TestReconnectSurvivesDaemonExit(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	t.Cleanup(func() { cleanupCore(t, root) })
	barrier, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer barrier.Close()
	exe, _ := os.Executable()
	helper := exec.CommandContext(integrationContext(t), exe, "-test.run=^TestHolderDaemonHelper$")
	helper.Env = append(os.Environ(), "HOLDER_DAEMON_HELPER=1", "HOLDER_ENSURE_CACHE="+root, "HOLDER_ENSURE_BINARY="+identity.Path, "HOLDER_ENSURE_HASH="+identity.Hash, "HOLDER_OFFLINE_BARRIER="+barrier.Addr().String())
	var stderr bytes.Buffer
	helper.Stderr = &stderr
	output, err := helper.Output()
	if err != nil {
		t.Fatalf("daemon helper %v: %s", err, stderr.String())
	}
	var answer daemonAnswer
	if err = json.Unmarshal(output, &answer); err != nil {
		t.Fatal(err)
	}
	if err := barrier.(*net.TCPListener).SetDeadline(wstestutil.Deadline(t, 0)); err != nil {
		t.Fatal(err)
	}
	conn, err := barrier.Accept()
	if err != nil {
		entries, discoveryErr := Discover(integrationContext(t), DiscoveryOptions{CacheDir: root})
		for _, entry := range entries {
			c, attachErr := Attach(integrationContext(t), entry.Record)
			if attachErr != nil {
				t.Logf("diagnostic attach: %v", attachErr)
				continue
			}
			log := collect(t, c)
			_, attachErr = c.Attach(integrationContext(t), answer.Offline, 0)
			for _, event := range log.waitExit(t, answer.Offline) {
				t.Logf("offline attach=%v op=%s stream=%s data=%q exit=%+v", attachErr, event.Op, event.Stream, event.Data, event.Exit)
			}
		}
		t.Fatalf("offline barrier accept after daemon exit: %v; discovery: %v; answer: %+v", err, discoveryErr, answer)
	}
	defer conn.Close()
	if err := conn.SetWriteDeadline(wstestutil.Deadline(t, 0)); err != nil {
		t.Fatal(err)
	}
	// The client helper has exited and been reaped before offline output/exit.
	if _, err = conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	ctx := integrationContext(t)
	manager, err := NewManager(EnsureOptions{CacheDir: root, Executable: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	entries, err := manager.Discover(ctx)
	if err != nil || len(entries) != 1 || entries[0].Record.ID != answer.HolderID {
		t.Fatalf("rediscovery entries=%d error=%v", len(entries), err)
	}
	c, err := Attach(ctx, entries[0].Record)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	log := collect(t, c)
	for i, child := range answer.Children {
		fence, err := c.Attach(ctx, child.ID, child.Seq+1)
		if err != nil || fence.Status.PID != child.PID || fence.Status.InputClosed {
			t.Fatalf("surviving pid/stdin=%+v %v", fence.Status, err)
		}
		if _, err = c.Stdin(ctx, child.ID, fence.AttachmentEpoch, []byte(fmt.Sprintf("after-%d\n", i)), true); err != nil {
			t.Fatal(err)
		}
		events := log.waitExit(t, child.ID)
		var stdout []byte
		exits := 0
		for _, event := range events {
			if event.Op == "output" && event.Stream == "stdout" {
				stdout = append(stdout, event.Data...)
			}
			if event.Op == "exit" {
				exits++
			}
			if event.Seq != 0 && event.Seq <= child.Seq {
				t.Fatal("resumed sequence replayed delivered output")
			}
		}
		if string(stdout) != fmt.Sprintf("after-%d\n", i) || exits != 1 {
			t.Fatalf("resume output=%q exits=%d", stdout, exits)
		}
	}
	fresh, err := Attach(ctx, entries[0].Record)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	freshLog := collect(t, fresh)
	for i, child := range answer.Children {
		if _, err = fresh.Attach(ctx, child.ID, 0); err != nil {
			t.Fatal(err)
		}
		events := freshLog.waitExit(t, child.ID)
		var stdout []byte
		exits := 0
		for _, event := range events {
			if event.Op == "output" && event.Stream == "stdout" {
				stdout = append(stdout, event.Data...)
			}
			if event.Op == "exit" {
				exits++
			}
		}
		if string(stdout) != fmt.Sprintf("before-%d\nafter-%d\n", i, i) || exits != 1 {
			t.Fatalf("fresh replay output=%q exits=%d", stdout, exits)
		}
	}
	if _, err = fresh.Attach(ctx, answer.Offline, 0); err != nil {
		t.Fatal(err)
	}
	events := freshLog.waitExit(t, answer.Offline)
	var offline []byte
	for _, event := range events {
		if event.Op == "output" {
			offline = append(offline, event.Data...)
		}
	}
	if string(offline) != "offline\n" {
		t.Fatalf("disconnected result lost: %q", offline)
	}
}

func TestEnsureBinaryGenerationsAndReplacement(t *testing.T) {
	a := holderBinary(t)
	bin := filepath.Join(t.TempDir(), "ws-mcp-second")
	if runtimeWindows() {
		bin += ".exe"
	}
	args := []string{"build", "-ldflags=-X main.sourceCommit=holder-second-build", "-o", bin}
	if holderIntegrationRace {
		args = append(args, "-race")
	}
	args = append(args, "./cmd/ws-mcp")
	build := exec.CommandContext(integrationContext(t), "go", args...)
	build.Dir = filepath.Join("..", "..")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("second real build: %v\n%s", err, output)
	}
	b, err := HashExecutable(bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash == b.Hash {
		t.Fatal("separate real builds have same hash")
	}

	for _, kind := range []string{"core", "pty"} {
		t.Run("ManagerSameHash/"+kind, func(t *testing.T) {
			root := t.TempDir()
			ctx := integrationContext(t)
			t.Cleanup(func() {
				records, err := Discover(ctx, DiscoveryOptions{CacheDir: root, Kind: kind})
				if err != nil {
					t.Error(err)
					return
				}
				dir, _ := discoveryDirForKind(root, holderKind(kind))
				for _, r := range records {
					c, err := Attach(ctx, r.Record)
					if err != nil {
						t.Error(err)
						continue
					}
					result, err := c.Shutdown(ctx, ShutdownOptions{})
					c.Close()
					if err != nil || !result.ShuttingDown || len(result.Remaining) != 0 {
						t.Errorf("shutdown: %+v %v", result, err)
					}
					lock, err := acquireLock(ctx, filepath.Join(dir, r.Record.Generation()+".owner.lock"), true, nil)
					if err != nil {
						t.Error(err)
					} else {
						lock.Close()
					}
				}
			})
			old, err := EnsureHolder(ctx, EnsureOptions{CacheDir: root, Kind: kind, Executable: a})
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			m, err := NewManager(EnsureOptions{CacheDir: root, Kind: kind, Executable: b})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			identity, err := m.ExpectedExecutable()
			if err != nil || identity != b {
				t.Fatalf("expected identity=%+v %v", identity, err)
			}
			if records, err := m.Discover(ctx); err != nil || len(records) != 1 {
				t.Fatalf("discover older=%d %v", len(records), err)
			}
			c, err := m.Ensure(ctx)
			if err != nil {
				t.Fatal(err)
			}
			currentID := c.Endpoint().ID
			for _, phase := range []string{"cached", "redial", "after-discovery", "cold"} {
				if phase == "redial" {
					c.Close()
				}
				if phase == "after-discovery" {
					if _, err := m.Discover(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if phase == "cold" {
					m.Close()
					m, err = NewManager(EnsureOptions{CacheDir: root, Kind: kind, Executable: b})
					if err != nil {
						t.Fatal(err)
					}
					defer m.Close()
				}
				c, err = m.Ensure(ctx)
				if err != nil || c.Endpoint().ID != currentID || c.Endpoint().BinaryHash != b.Hash || c.Endpoint().Kind != kind || currentID == old.Endpoint().ID {
					t.Fatalf("%s selected wrong generation: %v", phase, err)
				}
			}
		})
	}
	root := t.TempDir()
	t.Cleanup(func() { cleanupCore(t, root) })
	ctx := integrationContext(t)
	old, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: a})
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	oldLog := collect(t, old)
	id, err := old.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := nativeSpec(t, id, "worker", "echo")
	running, err := old.Spawn(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	newer, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: b})
	if err != nil {
		t.Fatal(err)
	}
	defer newer.Close()
	if old.Endpoint().ID == newer.Endpoint().ID {
		t.Fatal("binary generations replaced each other")
	}
	if live, err := old.Status(ctx, id); err != nil || live.PID != running.PID || live.State != "running" {
		t.Fatal("new generation killed old child")
	}
	newID, err := newer.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = newer.Spawn(ctx, nativeSpec(t, newID, "exec", "emit")); err != nil {
		t.Fatal(err)
	}
	entries, err := Discover(ctx, DiscoveryOptions{CacheDir: root})
	if err != nil || len(entries) != 2 || !entries[0].Authenticated || !entries[1].Authenticated {
		t.Fatalf("generation coexistence=%d %v", len(entries), err)
	}
	for _, entry := range entries {
		c, err := Attach(ctx, entry.Record)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	if _, err = old.Stdin(ctx, id, running.AttachmentEpoch, []byte("old generation survives\n"), true); err != nil {
		t.Fatal(err)
	}
	oldLog.waitExit(t, id)
	if err = old.Ack(ctx, id); err != nil {
		t.Fatal(err)
	}
	// Capture A at one path, atomically replace that path with real build B,
	// then cold ensure with the captured A identity. Repeat with B already live.
	for _, alreadyNew := range []bool{false, true} {
		t.Run(fmt.Sprint(alreadyNew), func(t *testing.T) {
			replacementRoot := t.TempDir()
			t.Cleanup(func() { cleanupCore(t, replacementRoot) })
			mutable := filepath.Join(t.TempDir(), "ws-mcp")
			if runtimeWindows() {
				mutable += ".exe"
			}
			copyExecutable(t, a.Path, mutable)
			expected, err := HashExecutable(mutable, nil)
			if err != nil {
				t.Fatal(err)
			}
			copyExecutable(t, b.Path, mutable)
			if alreadyNew {
				c, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: replacementRoot, Executable: b})
				if err != nil {
					t.Fatal(err)
				}
				c.Close()
			}
			_, err = EnsureCoreHolder(ctx, EnsureOptions{CacheDir: replacementRoot, Executable: expected})
			var replaced *ErrBinaryReplaced
			if !errors.As(err, &replaced) || replaced.ExpectedHash != a.Hash || replaced.ObservedHash != b.Hash || replaced.ExpectedGeneration != a.Generation() || replaced.ObservedGeneration != b.Generation() {
				t.Fatalf("replacement=%v", err)
			}
			observed, err := Discover(ctx, DiscoveryOptions{CacheDir: replacementRoot})
			if err != nil || len(observed) != 1 || observed[0].Record.BinaryHash != b.Hash || !observed[0].Authenticated {
				t.Fatalf("replacement service lost: entries=%d %v", len(observed), err)
			}
		})
	}
}
func copyExecutable(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(to), "binary-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err = out.Chmod(0755); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(out.Name(), to); err != nil {
		t.Fatal(err)
	}
}
func TestEnsureDrainingReportsAllPages(t *testing.T) {
	root := t.TempDir()
	dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	identity := ExecutableIdentity{Path: exe, Hash: endpoint().BinaryHash}
	owner, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".owner.lock"), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	process, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	s := testService(t, Options{Hooks: Hooks{Ready: func(_ context.Context, e Endpoint) error {
		_, port, _ := net.SplitHostPort(e.Address)
		n, _ := strconv.Atoi(port)
		return publishRecord(dir, Record{Schema: 1, ID: e.ID, PID: os.Getpid(), Port: n, Token: e.Token, Kind: e.Kind, ProtocolVersion: e.ProtocolVersion, BinaryHash: e.BinaryHash, StartedAt: process.started.UTC().Format(time.RFC3339Nano), StartTicks: process.ticks}, nil)
	}}})
	for i := 0; i < 129; i++ {
		if _, err = s.reserve(); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	s.state = "draining"
	s.mu.Unlock()
	_, err = EnsureCoreHolder(testContext(t), EnsureOptions{CacheDir: root, Executable: identity})
	var draining *ErrHolderDraining
	if !errors.As(err, &draining) || len(draining.RemainingChildIDs) != 129 {
		t.Fatalf("draining=%v", err)
	}
}

func TestEnsureOwnerStallCancellation(t *testing.T) {
	root := t.TempDir()
	dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	identity := ExecutableIdentity{Path: exe, Hash: strings.Repeat("4", 64)}
	owner, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".owner.lock"), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	ctx, cancel := context.WithCancel(testContext(t))
	defer cancel()
	ended := make(chan struct{})
	var ensureErr error
	go func() {
		_, ensureErr = EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: identity})
		close(ended)
	}()
	wstestutil.Wait(t, "unpublished owner waiter registered", func() (bool, string) {
		localLocks.Lock()
		defer localLocks.Unlock()
		e := localLocks.entries[filepath.Join(dir, identity.Generation()+".owner.lock")]
		return e != nil && e.refs == 2, "owner waiter not registered"
	})
	start, err := acquireLock(testContext(t), filepath.Join(dir, identity.Generation()+".start.lock"), false, nil)
	if err != nil {
		t.Fatal("owner wait retained startup")
	}
	start.Close()
	cancel()
	wstestutil.WaitSignal(t, "unpublished owner wait canceled", ended)
	if !errors.Is(ensureErr, context.Canceled) {
		t.Fatalf("cancel=%v", ensureErr)
	}
}
func TestEnsureStaleRecordReclamation(t *testing.T) {
	identity := holderBinary(t)
	root := t.TempDir()
	t.Cleanup(func() { cleanupCore(t, root) })
	exe, _ := os.Executable()
	dead := exec.CommandContext(integrationContext(t), exe, "-test.run=^$")
	if output, err := dead.CombinedOutput(); err != nil {
		t.Fatalf("dead PID fixture: %v %s", err, output)
	}
	dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := recordFixture(t)
	r.PID = dead.Process.Pid
	r.BinaryHash = identity.Hash
	if err = publishRecord(dir, r, nil); err != nil {
		t.Fatal(err)
	}
	abandoned := filepath.Join(dir, identity.Generation()+".abandoned.tmp")
	other := filepath.Join(dir, "core-v2-future.abandoned.tmp")
	for _, p := range []string{abandoned, other} {
		if err = os.WriteFile(p, []byte("abandoned"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := EnsureCoreHolder(integrationContext(t), EnsureOptions{CacheDir: root, Executable: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Endpoint().ID == r.ID {
		t.Fatal("stale incarnation reused")
	}
	if _, err = os.Stat(abandoned); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned generation temp retained")
	}
	if _, err = os.Stat(other); err != nil {
		t.Fatal("unrelated generation temp removed")
	}
}
func TestEnsureHelloReportsBinaryReplacement(t *testing.T) {
	root := t.TempDir()
	dir, err := initializeDir(filepath.Join(root, "holders-go"), nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := strings.Repeat("7", 64)
	var record Record
	process, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	s := testService(t, Options{Hooks: Hooks{Ready: func(_ context.Context, e Endpoint) error {
		_, port, _ := net.SplitHostPort(e.Address)
		n, _ := strconv.Atoi(port)
		record = Record{Schema: 1, ID: e.ID, PID: os.Getpid(), Port: n, Token: e.Token, Kind: e.Kind, ProtocolVersion: e.ProtocolVersion, BinaryHash: expected, StartedAt: process.started.UTC().Format(time.RFC3339Nano), StartTicks: process.ticks}
		return publishRecord(dir, record, nil)
	}}})
	exe, _ := os.Executable()
	_, err = EnsureCoreHolder(testContext(t), EnsureOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: expected}})
	var replaced *ErrBinaryReplaced
	if !errors.As(err, &replaced) || replaced.ExpectedHash != expected || replaced.ObservedHash != s.Endpoint().BinaryHash {
		t.Fatalf("hello replacement=%v", err)
	}
	got, err := readRecord(filepath.Join(dir, record.Generation()+".json"), nil)
	if err != nil || got != record {
		t.Fatal("hello mismatch mutated record")
	}
}
func TestHolderEnvironmentScrubHelper(t *testing.T) {
	if os.Getenv("HOLDER_SCRUB_HELPER") != "1" {
		return
	}
	for key, value := range map[string]string{"WS_MCP_NAMESPACE": "stale", "WS_MCP_PROJECT_ROOT": "stale", "WS_DAEMON_ENDPOINT_TOKEN": "stale", "WS_HOLDER_GO_BOOTSTRAP": "stdio-v1", bootstrapExpectedHash: "stale", "WS_CACHE_HOME": "keep-cache-root"} {
		t.Setenv(key, value)
	}
	bootstrap := BootstrapFromEnvironment()
	ScrubServiceEnvironment()
	for _, key := range []string{"WS_MCP_NAMESPACE", "WS_MCP_PROJECT_ROOT", "WS_DAEMON_ENDPOINT_TOKEN", "WS_HOLDER_GO_BOOTSTRAP", bootstrapExpectedHash} {
		if _, ok := os.LookupEnv(key); ok {
			os.Exit(1)
		}
	}
	if bootstrap == nil || os.Getenv("WS_CACHE_HOME") != "keep-cache-root" {
		os.Exit(2)
	}
	os.Exit(0)
}
func TestServiceEnvironmentScrubsDaemonBindings(t *testing.T) {
	exe, _ := os.Executable()
	cmd := exec.CommandContext(testContext(t), exe, "-test.run=^TestHolderEnvironmentScrubHelper$")
	cmd.Env = append(os.Environ(), "HOLDER_SCRUB_HELPER=1", "WS_MCP_NAMESPACE=stale", "WS_MCP_PROJECT_ROOT=stale", "WS_DAEMON_ENDPOINT_TOKEN=stale", "WS_HOLDER_GO_BOOTSTRAP=stdio-v1", bootstrapExpectedHash+"=stale", "WS_CACHE_HOME=keep-cache-root")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("environment scrub: %v %s", err, output)
	}
}

func TestExitedProcessIdentityBeforeWait(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(testContext(t), exe, "-test.run=^$")
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill() // Also reap if the identity assertion fails.
		if err := cmd.Wait(); err != nil && !t.Failed() {
			t.Error(err)
		}
	})
	// Intentionally retain the parent's wait/process handle. Unix may still
	// expose a zombie and Windows an exited process object with creation time.
	wstestutil.Wait(t, "OS proves exited identity before parent Wait", func() (bool, string) {
		_, err := queryProcessIdentity(cmd.Process.Pid)
		return errors.Is(err, os.ErrNotExist), fmt.Sprintf("identity query=%v", err)
	})
}

func TestHolderGoTmpScrubHelper(t *testing.T) {
	want, ok := os.LookupEnv("HOLDER_GOTMP_HELPER")
	if !ok {
		return
	}
	ScrubServiceEnvironment()
	if value, set := os.LookupEnv("GOTMPDIR"); value != want || set != (want != "") {
		t.Fatalf("GOTMPDIR = %q, set %t, want %q", value, set, want)
	}
}

func TestServiceEnvironmentDropsInheritedGoTmp(t *testing.T) {
	const user = "/tmp/user-gotmp"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for inherited, want := range map[string]string{"/tmp/ws-gotmp-0123456789ab/exec_a": "", user: user} {
		cmd := exec.CommandContext(testContext(t), exe, "-test.run=^TestHolderGoTmpScrubHelper$")
		cmd.Env = append(os.Environ(), "GOTMPDIR="+inherited, "HOLDER_GOTMP_HELPER="+want)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("service scrub of %q: %v %s", inherited, err, output)
		}
	}
}

// launchCore hands the holder image its environment before that image runs any
// scrub of its own; the stalled fixture reports what it received.
func TestServiceEnvironmentLaunchDropsInheritedGoTmp(t *testing.T) {
	const user = "/tmp/user-gotmp"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := HashExecutable(exe, nil)
	if err != nil {
		t.Fatal(err)
	}
	for inherited, want := range map[string]string{"/tmp/ws-gotmp-0123456789ab/exec_a": "", user: user} {
		t.Run(filepath.Base(inherited), func(t *testing.T) {
			// Temporary paths precede the synthetic GOTMPDIR.
			dir := t.TempDir()
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			t.Setenv("HOLDER_STARTUP_STALL", listener.Addr().String())
			t.Setenv("HOLDER_STARTUP_STALL_GOTMP", "1")
			t.Setenv("GOTMPDIR", inherited)
			ctx, cancel := context.WithCancel(integrationContext(t))
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = launchCore(ctx, dir, EnsureOptions{Executable: identity})
			}()
			defer func() {
				cancel()
				wstestutil.WaitSignal(t, "stalled bootstrap killed and joined", done)
			}()
			if tcp, ok := listener.(*net.TCPListener); ok {
				_ = tcp.SetDeadline(wstestutil.Deadline(t, DefaultStartupTimeout))
			}
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(wstestutil.Deadline(t, DefaultStartupTimeout))
			reader := bufio.NewReader(conn)
			if _, err = reader.ReadString('\n'); err != nil {
				t.Fatal(err)
			}
			got, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if got != strconv.Quote(want)+"\n" {
				t.Fatalf("holder image GOTMPDIR = %s, want %q", strings.TrimSpace(got), want)
			}
		})
	}
}
