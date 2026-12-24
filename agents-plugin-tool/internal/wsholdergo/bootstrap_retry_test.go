package wsholdergo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// ERROR_ACCESS_DENIED is Win32 errno 5 on every host in these portable tests.
const windowsAccessDenied = syscall.Errno(5)

func isTestWindowsAccessDenied(err error) bool { return errors.Is(err, windowsAccessDenied) }

func TestWindowsServiceBreakawayRetry(t *testing.T) {
	other := errors.New("invalid binary")
	fallback := errors.New("fallback failed")
	for _, tc := range []struct {
		name          string
		first, second error
		flags         []uint32
		want          error
	}{
		{"breakaway", nil, nil, []uint32{0x09000200}, nil},
		{"denied", fmt.Errorf("CreateProcess: %w", windowsAccessDenied), nil, []uint32{0x09000200, 0x08000200}, nil},
		{"non-access-denied", other, nil, []uint32{0x09000200}, other},
		{"other-permission", os.ErrPermission, nil, []uint32{0x09000200}, os.ErrPermission},
		{"fallback-fails", windowsAccessDenied, fallback, []uint32{0x09000200, 0x08000200}, fallback},
		{"fallback-denied", windowsAccessDenied, windowsAccessDenied, []uint32{0x09000200, 0x08000200}, windowsAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands []*exec.Cmd
			var flags []uint32
			cmd, err := startWindowsServiceWith(func() *exec.Cmd {
				c := exec.Command("holder")
				commands = append(commands, c)
				return c
			}, func(c *exec.Cmd, f uint32) error {
				flags = append(flags, f)
				if c != commands[len(commands)-1] {
					t.Fatal("start did not receive fresh factory command")
				}
				if len(flags) == 1 {
					return tc.first
				}
				if c == commands[0] {
					t.Fatal("fallback reused consumed command")
				}
				return tc.second
			}, isTestWindowsAccessDenied)
			if !errors.Is(err, tc.want) || !reflect.DeepEqual(flags, tc.flags) || len(commands) != len(flags) {
				t.Fatalf("flags=%#v commands=%d err=%v", flags, len(commands), err)
			}
			if err == nil && cmd != commands[len(commands)-1] || err != nil && cmd != nil {
				t.Fatal("returned command does not match successful attempt")
			}
		})
	}
}

func TestWindowsServiceRetryPipeHelper(t *testing.T) {
	if os.Getenv("HOLDER_RETRY_PIPE_HELPER") != "1" {
		return
	}
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// Exercise actual os/exec failed-Start cleanup, then send bootstrap data through
// the same caller-owned pipes on the fresh command. The injected errno models
// Windows' denial after native launch setup even when this test runs on Unix.
func TestWindowsServiceRetryKeepsBootstrapPipes(t *testing.T) {
	for _, failFallback := range []bool{false, true} {
		t.Run(fmt.Sprint(failFallback), func(t *testing.T) {
			readyR, readyW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			controlR, controlW, err := os.Pipe()
			if err != nil {
				readyR.Close()
				readyW.Close()
				t.Fatal(err)
			}
			var childCloses, parentCloses int
			closeChild := sync.OnceFunc(func() {
				childCloses++
				readyW.Close()
				controlR.Close()
			})
			closeAll := sync.OnceFunc(func() {
				closeChild()
				parentCloses++
				readyR.Close()
				controlW.Close()
			})
			t.Cleanup(closeAll)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			missingDir := filepath.Join(t.TempDir(), "absent")
			attempts := 0
			var commands []*exec.Cmd
			var cmd *exec.Cmd
			fallbackErr := errors.New("fallback launch failed")
			err = startBootstrapTransaction(func() error {
				var launchErr error
				cmd, launchErr = startWindowsServiceWith(func() *exec.Cmd {
					c := exec.CommandContext(ctx, exe, "-test.run=^TestWindowsServiceRetryPipeHelper$")
					c.Env = append(os.Environ(), "HOLDER_RETRY_PIPE_HELPER=1")
					c.Stdin, c.Stdout, c.Stderr = controlR, readyW, io.Discard
					commands = append(commands, c)
					return c
				}, func(c *exec.Cmd, _ uint32) error {
					attempts++
					for _, f := range []*os.File{readyR, readyW, controlR, controlW} {
						if _, err := f.Stat(); err != nil {
							t.Fatalf("bootstrap handle invalid before attempt %d: %v", attempts, err)
						}
					}
					if attempts == 1 || failFallback {
						c.Dir = missingDir
						if err := c.Start(); err == nil {
							c.Process.Kill()
							c.Wait()
							t.Fatal("invalid working directory unexpectedly started")
						}
						if attempts == 1 {
							return fmt.Errorf("CreateProcess: %w", windowsAccessDenied)
						}
						return fallbackErr
					}
					return c.Start()
				}, isTestWindowsAccessDenied)
				return launchErr
			}, closeChild, closeAll)
			if attempts != 2 || len(commands) != 2 || commands[0] == commands[1] || childCloses != 1 {
				t.Fatalf("attempts=%d commands=%d child closes=%d", attempts, len(commands), childCloses)
			}
			if failFallback {
				if !errors.Is(err, fallbackErr) || cmd != nil || parentCloses != 1 {
					t.Fatalf("failed fallback unwind: cmd=%v err=%v parent closes=%d", cmd, err, parentCloses)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				ended := make(chan struct{})
				var waitErr error
				go func() { waitErr = cmd.Wait(); close(ended) }()
				t.Cleanup(func() {
					cancel()
					closeAll()
					wstestutil.WaitSignal(t, "fallback child reaped", ended)
				})
				if _, err := controlW.Write([]byte("private bootstrap")); err != nil {
					t.Fatal(err)
				}
				controlW.Close()
				readDone := make(chan struct{})
				var data []byte
				var readErr error
				go func() { data, readErr = io.ReadAll(readyR); close(readDone) }()
				t.Cleanup(func() {
					closeAll()
					wstestutil.WaitSignal(t, "bootstrap reader joined", readDone)
				})
				wstestutil.WaitSignal(t, "fallback bootstrap delivered", readDone)
				wstestutil.WaitSignal(t, "fallback child exited", ended)
				if string(data) != "private bootstrap" || readErr != nil || waitErr != nil {
					t.Fatalf("data=%q read=%v wait=%v", data, readErr, waitErr)
				}
				closeAll()
			}
			for _, f := range []*os.File{readyR, readyW, controlR, controlW} {
				// A second Close must report Go's closed state on both platforms.
				// Windows Stat bypasses that state and returns ERROR_INVALID_HANDLE.
				if err := f.Close(); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("bootstrap handle leaked: %v", err)
				}
			}
			closeAll()
			if childCloses != 1 || parentCloses != 1 {
				t.Fatalf("duplicate closure: child=%d parent=%d", childCloses, parentCloses)
			}
		})
	}
}

// holderRetryFixtureEnv names a per-test plan directory. PrepareLaunch rewrites
// its "mode" file before each attempt (attempts are sequential), selecting how
// this re-exec'd test binary answers the launcher. Every child first appends
// "pid|identity-line env|expected hash env" to "children".
const holderRetryFixtureEnv = "HOLDER_RETRY_FIXTURE"

var holderRetryWrongHash = strings.Repeat("e", 64)

func holderRetryFixture() int {
	plan := os.Getenv(holderRetryFixtureEnv)
	mode, err := os.ReadFile(filepath.Join(plan, "mode"))
	if err != nil {
		return 3
	}
	children, err := os.OpenFile(filepath.Join(plan, "children"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 3
	}
	expected := os.Getenv(bootstrapExpectedHash)
	_, err = fmt.Fprintf(children, "%d|%s|%s\n", os.Getpid(), os.Getenv(bootstrapIdentityLine), expected)
	if closeErr := children.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 3
	}
	prove := func(hash string) { fmt.Fprintf(os.Stdout, "%s%s\n", wsexecidentity.LinePrefix, hash) }
	switch string(mode) {
	case "silent":
		// An unfixed image failing VerifyBootstrapIdentity exits with no output.
		return 1
	case "block":
		_, _ = io.Copy(io.Discard, os.Stdin)
		return 1
	case "wrongline":
		prove(holderRetryWrongHash)
		_, _ = io.Copy(io.Discard, os.Stdin)
		return 1
	case "forward":
		record, err := os.ReadFile(filepath.Join(plan, "forward.json"))
		if err != nil {
			return 4
		}
		prove(expected)
		_, _ = os.Stdout.Write(record)
		_, _ = io.Copy(io.Discard, os.Stdin)
		return 0
	case "wrongready":
		// A proven identity line followed by a fresh Ready record of another build.
		prove(expected)
		root := ""
		for _, arg := range os.Args {
			if strings.HasPrefix(arg, "--cache-dir=") {
				root = strings.TrimPrefix(arg, "--cache-dir=")
			}
		}
		exe, err := os.Executable()
		if err != nil {
			return 4
		}
		if err := ServeCoreHolder(context.Background(), ServeOptions{CacheDir: root, Executable: ExecutableIdentity{Path: exe, Hash: holderRetryWrongHash}, Bootstrap: &Bootstrap{Control: os.Stdin, Ready: os.Stdout}}); err != nil {
			return 1
		}
		return 0
	}
	return 2
}

type holderRetryAttempt struct {
	mode     string // fixture mode written before launch; empty launches identity as-is
	identity ExecutableIdentity
}

type holderRetryCounts struct{ prepared, released atomic.Int32 }

func newHolderRetryPlan(t *testing.T) string {
	t.Helper()
	plan := t.TempDir()
	t.Setenv(holderRetryFixtureEnv, plan)
	return plan
}

// holderRetryHook serves one planned attempt per call and asserts that every
// attempt re-enters PrepareLaunch only after the previous release.
func holderRetryHook(t *testing.T, plan string, attempts []holderRetryAttempt, counts *holderRetryCounts) func(context.Context) (ExecutableIdentity, func(), error) {
	return func(context.Context) (ExecutableIdentity, func(), error) {
		n := counts.prepared.Add(1)
		if released := counts.released.Load(); released != n-1 {
			t.Errorf("attempt %d prepared after %d releases", n, released)
		}
		if int(n) > len(attempts) {
			return ExecutableIdentity{}, nil, fmt.Errorf("unplanned launch attempt %d", n)
		}
		a := attempts[n-1]
		if a.mode != "" {
			if err := os.WriteFile(filepath.Join(plan, "mode"), []byte(a.mode), 0o600); err != nil {
				return ExecutableIdentity{}, nil, err
			}
		}
		return a.identity, func() { counts.released.Add(1) }, nil
	}
}

func holderRetryFixtureIdentity(t *testing.T, hash string) ExecutableIdentity {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return ExecutableIdentity{Path: exe, Hash: hash}
}

type holderRetryChild struct {
	pid                    int
	identityLine, expected string
}

func holderRetryChildren(t *testing.T, plan string) []holderRetryChild {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(plan, "children"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var children []holderRetryChild
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		fields := strings.Split(line, "|")
		if len(fields) != 3 {
			t.Fatalf("malformed child log line %q", line)
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			t.Fatal(err)
		}
		children = append(children, holderRetryChild{pid: pid, identityLine: fields[1], expected: fields[2]})
	}
	return children
}

func holderRetryChildrenReady(t *testing.T, plan string) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(plan, "children"))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(b) > 1 && b[len(b)-1] == '\n'
}

// launchCore joins every fixture child before returning, so each must already
// be reaped (not merely signalled) when Ensure returns.
func requireHolderRetryChildrenReaped(t *testing.T, children []holderRetryChild) {
	t.Helper()
	for _, child := range children {
		if _, err := queryProcessIdentity(child.pid); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("fixture child %d not reaped: %v", child.pid, err)
		}
	}
}

func requireHolderRetryCounts(t *testing.T, counts *holderRetryCounts, want int32) {
	t.Helper()
	if prepared, released := counts.prepared.Load(), counts.released.Load(); prepared != want || released != want {
		t.Fatalf("prepared=%d released=%d, want %d each", prepared, released, want)
	}
}

func TestHolderBootstrapRetryCapsUnprovenImages(t *testing.T) {
	plan := newHolderRetryPlan(t)
	root := t.TempDir()
	expected := holderRetryFixtureIdentity(t, strings.Repeat("a", 64))
	var counts holderRetryCounts
	attempts := []holderRetryAttempt{{"wrongline", expected}, {"silent", expected}, {"wrongready", expected}, {"silent", expected}}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	_, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: expected, PrepareLaunch: holderRetryHook(t, plan, attempts, &counts)})
	var replaced *ErrBinaryReplaced
	if !errors.As(err, &replaced) || replaced.ExpectedHash != expected.Hash || replaced.ObservedHash != holderRetryWrongHash {
		t.Fatalf("third unproven attempt error = %v", err)
	}
	requireHolderRetryCounts(t, &counts, 3)
	children := holderRetryChildren(t, plan)
	if len(children) != 3 {
		t.Fatalf("children = %+v, want 3", children)
	}
	for _, child := range children {
		if child.identityLine != "1" || child.expected != expected.Hash {
			t.Errorf("child %d launched without identity line: %+v", child.pid, child)
		}
	}
	requireHolderRetryChildrenReaped(t, children)
	dir, err := discoveryDir(root)
	if err != nil {
		t.Fatal(err)
	}
	// The killed fresh child's record is reclaimed; nothing publishes for the
	// expected generation.
	for _, gen := range []string{expected.Generation(), ExecutableIdentity{Hash: holderRetryWrongHash}.Generation()} {
		if _, err := os.Stat(filepath.Join(dir, gen+".json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("record %s retained: %v", gen, err)
		}
	}
}

func TestHolderBootstrapRetryPreservesForwardedRecord(t *testing.T) {
	own := holderBinary(t)
	plan := newHolderRetryPlan(t)
	root := t.TempDir()
	t.Cleanup(func() { cleanupCore(t, root) })
	dir, err := discoveryDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = initializeDir(dir, nil); err != nil {
		t.Fatal(err)
	}
	// Any accidental dial of the forwarded record reaches this idle listener.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	self, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	// A live preexisting generation of another build: signalling it would kill
	// this test process and unlinking it would fail the record comparison.
	forwarded := recordFixture(t)
	forwarded.PID, forwarded.StartedAt, forwarded.StartTicks = os.Getpid(), self.started.UTC().Format(time.RFC3339Nano), self.ticks
	forwarded.Port, forwarded.BinaryHash = listener.Addr().(*net.TCPAddr).Port, holderRetryWrongHash
	if err := publishRecord(dir, forwarded, nil); err != nil {
		t.Fatal(err)
	}
	forwardedPath := filepath.Join(dir, forwarded.Generation()+".json")
	t.Cleanup(func() { os.Remove(forwardedPath) }) // Before cleanupCore discovery.
	b, err := json.Marshal(forwarded)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plan, "forward.json"), append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	var counts holderRetryCounts
	attempts := []holderRetryAttempt{{"forward", holderRetryFixtureIdentity(t, own.Hash)}, {"", own}}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	c, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: own, PrepareLaunch: holderRetryHook(t, plan, attempts, &counts)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Endpoint().BinaryHash != own.Hash {
		t.Fatalf("attached %s, want %s", c.Endpoint().BinaryHash, own.Hash)
	}
	requireHolderRetryCounts(t, &counts, 2)
	children := holderRetryChildren(t, plan)
	if len(children) != 1 {
		t.Fatalf("children = %+v, want one forwarder", children)
	}
	requireHolderRetryChildrenReaped(t, children)
	if got, err := readRecord(forwardedPath, nil); err != nil || got != forwarded {
		t.Fatalf("forwarded record mutated: %+v err=%v", got, err)
	}
}

func TestHolderBootstrapRetryFailsClosed(t *testing.T) {
	expected := holderRetryFixtureIdentity(t, strings.Repeat("a", 64))
	t.Run("prepare error", func(t *testing.T) {
		newHolderRetryPlan(t)
		calls := 0
		// Even a wrapped replacement from PrepareLaunch (for example a corrupt
		// twin) is not a launch attempt and must not be retried.
		prepareErr := fmt.Errorf("restore canonical: %w", &ErrBinaryReplaced{ExpectedHash: expected.Hash, ObservedHash: holderRetryWrongHash})
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		_, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: t.TempDir(), Executable: expected, PrepareLaunch: func(context.Context) (ExecutableIdentity, func(), error) {
			calls++
			return ExecutableIdentity{}, nil, prepareErr
		}})
		if !errors.Is(err, prepareErr) || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
	t.Run("start error", func(t *testing.T) {
		plan := newHolderRetryPlan(t)
		var counts holderRetryCounts
		missing := ExecutableIdentity{Path: filepath.Join(t.TempDir(), "missing"), Hash: expected.Hash}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		_, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: t.TempDir(), Executable: expected, PrepareLaunch: holderRetryHook(t, plan, []holderRetryAttempt{{"", missing}, {"silent", expected}}, &counts)})
		if err == nil {
			t.Fatal("missing image started")
		}
		requireHolderRetryCounts(t, &counts, 1)
		if children := holderRetryChildren(t, plan); len(children) != 0 {
			t.Fatalf("start failure retried: %+v", children)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		plan := newHolderRetryPlan(t)
		root := t.TempDir()
		var counts holderRetryCounts
		waitCtx, cancelWait := wstestutil.WaitContext(t)
		ctx, cancel := context.WithCancel(waitCtx)
		var err error
		done := make(chan struct{})
		t.Cleanup(func() {
			cancel()
			wstestutil.WaitSignal(t, "canceled launch returned", done)
			cancelWait()
		})
		go func() {
			defer close(done)
			_, err = EnsureCoreHolder(ctx, EnsureOptions{CacheDir: root, Executable: expected, PrepareLaunch: holderRetryHook(t, plan, []holderRetryAttempt{{"block", expected}, {"silent", expected}}, &counts)})
		}()
		var children []holderRetryChild
		wstestutil.Wait(t, "blocked child awaiting identity", func() (bool, string) {
			ready := holderRetryChildrenReady(t, plan)
			if ready {
				children = holderRetryChildren(t, plan)
			}
			return ready && len(children) == 1, fmt.Sprintf("ready=%t children=%+v", ready, children)
		})
		cancel()
		wstestutil.WaitSignal(t, "canceled launch returned", done)
		if err == nil {
			t.Fatal("canceled launch succeeded")
		}
		requireHolderRetryCounts(t, &counts, 1)
		if got := holderRetryChildren(t, plan); len(got) != 1 {
			t.Fatalf("canceled identity wait retried: %+v", got)
		}
		requireHolderRetryChildrenReaped(t, children)
	})
	t.Run("no hook", func(t *testing.T) {
		plan := newHolderRetryPlan(t)
		if err := os.WriteFile(filepath.Join(plan, "mode"), []byte("silent"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		_, err := EnsureCoreHolder(ctx, EnsureOptions{CacheDir: t.TempDir(), Executable: expected})
		var replaced *ErrBinaryReplaced
		if err == nil || errors.As(err, &replaced) {
			t.Fatalf("hookless failed launch error = %v", err)
		}
		children := holderRetryChildren(t, plan)
		if len(children) != 1 || children[0].identityLine != "" {
			t.Fatalf("hookless launch children = %+v, want one without identity line", children)
		}
		requireHolderRetryChildrenReaped(t, children)
	})
}
