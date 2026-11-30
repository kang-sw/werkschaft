package gitbatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
