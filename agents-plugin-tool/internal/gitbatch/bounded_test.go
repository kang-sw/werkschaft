package gitbatch

import (
	"bufio"
	"bytes"
	"context"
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
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBoundedOutput(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		hasStderr bool
	}{
		{"success", false},
		{"stderr", true},
		{"silent", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := context.Background()
			cmd := gitOutputChild(ctx, tc.mode)
			out, err := RunOutput(ctx, cmd, []string{"-c", "key=value", "log"})
			if string(out) != "history\n" {
				t.Fatalf("stdout = %q", out)
			}
			if tc.mode == "success" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(err.Error(), "git log: exit status 1") ||
				strings.Contains(err.Error(), "history") || strings.Contains(err.Error(), "password") ||
				strings.Contains(err.Error(), "cannot read") != tc.hasStderr {
				t.Fatalf("diagnostic = %v", err)
			}
		})
	}
}

func TestBoundedOutputContextCause(t *testing.T) {
	for _, tc := range []struct {
		name    string
		context func() (context.Context, context.CancelFunc)
		cause   error
	}{
		{"canceled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled},
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := tc.context()
			defer cancel()
			if _, err := RunOutput(ctx, gitOutputChild(ctx, "silent"), []string{"log"}); !errors.Is(err, tc.cause) {
				t.Fatalf("error = %v, want %v", err, tc.cause)
			}
		})
	}
}

func gitOutputChild(ctx context.Context, mode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitOutputChild$")
	cmd.Env = append(os.Environ(), "WS_TEST_GIT_OUTPUT="+mode)
	return cmd
}

func TestGitOutputChild(t *testing.T) {
	mode := os.Getenv("WS_TEST_GIT_OUTPUT")
	if mode == "" {
		return
	}
	fmt.Fprintln(os.Stdout, "history")
	if mode != "silent" {
		fmt.Fprintln(os.Stderr, "cannot read https://user:password@example.org/repo")
	}
	if mode == "success" {
		os.Exit(0)
	}
	os.Exit(1)
}

func TestBoundStopsGitDescendantHoldingPipes(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	child := ShellQuote(filepath.ToSlash(os.Args[0]))
	cmd := exec.CommandContext(ctx, git, "-c", "alias.hold=!"+child+" -test.run=^TestGitPipeChild$", "hold")
	cmd.Env = append(os.Environ(), "WS_TEST_GIT_PIPE_CHILD=1")
	input, hold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer hold.Close()
	output, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	defer writer.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, writer, writer
	Bound(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	ready := make(chan string, 1)
	closed := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(output)
		initial, _ := reader.ReadString('\n')
		ready <- initial
		_, err := io.Copy(io.Discard, reader)
		closed <- err
	}()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var pid int
	select {
	case first := <-ready:
		pid, err = strconv.Atoi(strings.TrimSpace(first))
		if err != nil || pid <= 0 {
			t.Fatalf("Git descendant did not report a PID: %q", first)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Git descendant did not start")
	}
	cancel()
	select {
	case err := <-waited:
		if err == nil {
			t.Fatal("canceled Git succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Git was still running after cancellation")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("read inherited pipes: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Git descendant still held inherited pipes after cancellation")
	}
}

func TestGitPipeChild(t *testing.T) {
	if os.Getenv("WS_TEST_GIT_PIPE_CHILD") != "1" {
		return
	}
	fmt.Fprintln(os.Stdout, os.Getpid())
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func gitStreamChild(ctx context.Context, mode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitStreamChild$")
	cmd.Env = append(os.Environ(), "WS_TEST_GIT_STREAM="+mode)
	return cmd
}

func TestGitStreamChild(t *testing.T) {
	mode := os.Getenv("WS_TEST_GIT_STREAM")
	if mode == "" {
		return
	}
	switch mode {
	case "normal":
		fmt.Fprint(os.Stdout, "chunk-1\n")
		fmt.Fprint(os.Stdout, "chunk-2\n")
		os.Exit(0)
	case "payload-block":
		fmt.Fprint(os.Stdout, "STREAM_PAYLOAD_MARKER\n")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case "oversized-stderr":
		fmt.Fprint(os.Stderr, "cannot read https://user:secret@example.org/repo\n"+strings.Repeat("e", 33<<10)+"\n")
		os.Exit(1)
	case "hold-conn":
		conn, err := net.Dial("tcp", os.Getenv("WS_TEST_HOLD_ADDR"))
		if err != nil {
			os.Exit(3)
		}
		defer conn.Close()
		fmt.Fprintln(os.Stdout, os.Getpid())
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	default:
		os.Exit(2)
	}
}

func TestRunStreamNormal(t *testing.T) {
	ctx := context.Background()
	cmd := gitStreamChild(ctx, "normal")
	var buf bytes.Buffer
	err := RunStream(ctx, nil, cmd, []string{"log"}, func(rd io.Reader) error {
		_, copyErr := io.Copy(&buf, rd)
		return copyErr
	})
	if err != nil {
		t.Fatalf("RunStream error = %v", err)
	}
	if got := buf.String(); got != "chunk-1\nchunk-2\n" {
		t.Fatalf("stdout = %q, want %q", got, "chunk-1\nchunk-2\n")
	}
}

func TestRunStreamEarlyStopKillsGitDescendantHoldingPipes(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	runCtx, cancel := context.WithCancel(waitCtx)
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		connMu       sync.Mutex
		acceptedConn net.Conn
		acceptErr    error
	)
	accepted := make(chan struct{})
	connClosed := make(chan struct{})
	t.Cleanup(func() {
		_ = ln.Close()
		connMu.Lock()
		c := acceptedConn
		connMu.Unlock()
		if c != nil {
			_ = c.Close()
		}
		<-connClosed
	})

	go func() {
		defer close(connClosed)
		conn, err := ln.Accept()
		if err != nil {
			connMu.Lock()
			acceptErr = err
			connMu.Unlock()
			close(accepted)
			return
		}
		connMu.Lock()
		acceptedConn = conn
		connMu.Unlock()
		close(accepted)
		_, _ = io.Copy(io.Discard, conn)
		_ = conn.Close()
	}()

	child := ShellQuote(filepath.ToSlash(os.Args[0]))
	cmd := exec.CommandContext(runCtx, git, "-c", "alias.hold=!"+child+" -test.run=^TestGitStreamChild$", "hold")
	cmd.Env = append(os.Environ(),
		"WS_TEST_GIT_STREAM=hold-conn",
		"WS_TEST_HOLD_ADDR="+ln.Addr().String(),
	)
	input, hold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer hold.Close()
	cmd.Stdin = input

	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		errCh <- RunStream(waitCtx, cancel, cmd, []string{"log"}, func(rd io.Reader) error {
			first, readErr := bufio.NewReader(rd).ReadString('\n')
			if readErr != nil {
				return readErr
			}
			pid, parseErr := strconv.Atoi(strings.TrimSpace(first))
			if parseErr != nil || pid <= 0 {
				return fmt.Errorf("git descendant did not report a PID: %q", first)
			}
			select {
			case <-accepted:
				return wsgit.ErrStopStream
			case <-waitCtx.Done():
				return waitCtx.Err()
			}
		})
	}()

	wstestutil.WaitSignal(t, "RunStream early stop", done)
	if err := <-errCh; err != nil {
		t.Fatalf("RunStream early stop err = %v, want nil", err)
	}
	connMu.Lock()
	aErr := acceptErr
	connMu.Unlock()
	if aErr != nil {
		t.Fatalf("accept hold-conn: %v", aErr)
	}
	wstestutil.WaitSignal(t, "git descendant exited and closed socket before stdin closed", connClosed)
}

func TestRunStreamCancelAndDeadline(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	child := ShellQuote(filepath.ToSlash(os.Args[0]))

	t.Run("canceled", func(t *testing.T) {
		waitCtx, waitCancel := wstestutil.WaitContext(t)
		defer waitCancel()
		ctx, cancel := context.WithCancel(waitCtx)
		defer cancel()

		input, hold, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer input.Close()
		defer hold.Close()

		cmd := exec.CommandContext(ctx, git, "-c", "alias.stream=!"+child+" -test.run=^TestGitStreamChild$", "stream")
		cmd.Env = append(os.Environ(), "WS_TEST_GIT_STREAM=payload-block")
		cmd.Stdin = input

		err = RunStream(ctx, cancel, cmd, []string{"log"}, func(rd io.Reader) error {
			br := bufio.NewReader(rd)
			line, readErr := br.ReadString('\n')
			if readErr != nil {
				return readErr
			}
			if line != "STREAM_PAYLOAD_MARKER\n" {
				return fmt.Errorf("unexpected line %q", line)
			}
			cancel()
			_, copyErr := io.Copy(io.Discard, br)
			return copyErr
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if strings.Contains(err.Error(), "STREAM_PAYLOAD_MARKER") {
			t.Fatalf("canceled RunStream leaked stdout payload: %v", err)
		}
		if !strings.Contains(err.Error(), "git log:") {
			t.Fatalf("err = %v, want git log prefix", err)
		}
	})

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := wstestutil.ShortTimeoutContext(t, 200*time.Millisecond)
		defer cancel()

		input, hold, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer input.Close()
		defer hold.Close()

		cmd := exec.CommandContext(ctx, git, "-c", "alias.stream=!"+child+" -test.run=^TestGitStreamChild$", "stream")
		cmd.Env = append(os.Environ(), "WS_TEST_GIT_STREAM=payload-block")
		cmd.Stdin = input

		err = RunStream(ctx, cancel, cmd, []string{"log"}, func(rd io.Reader) error {
			br := bufio.NewReader(rd)
			line, readErr := br.ReadString('\n')
			if readErr != nil {
				return readErr
			}
			if line != "STREAM_PAYLOAD_MARKER\n" {
				return fmt.Errorf("unexpected line %q", line)
			}
			_, copyErr := io.Copy(io.Discard, br)
			return copyErr
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want context.DeadlineExceeded", err)
		}
		if strings.Contains(err.Error(), "STREAM_PAYLOAD_MARKER") {
			t.Fatalf("deadline RunStream leaked stdout payload: %v", err)
		}
		if !strings.Contains(err.Error(), "git log:") {
			t.Fatalf("err = %v, want git log prefix", err)
		}
	})
}

func TestRunStreamOversizedStderrCappedAndRedacted(t *testing.T) {
	ctx := context.Background()
	cmd := gitStreamChild(ctx, "oversized-stderr")
	err := RunStream(ctx, nil, cmd, []string{"log"}, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if len(err.Error()) >= 10<<10 {
		t.Fatalf("error length = %d, want < %d", len(err.Error()), 10<<10)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("credential not redacted: %v", err)
	}
	if !strings.Contains(err.Error(), "git log:") || !strings.Contains(err.Error(), "example.org/repo") {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
}
