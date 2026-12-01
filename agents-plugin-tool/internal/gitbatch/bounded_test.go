package gitbatch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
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
