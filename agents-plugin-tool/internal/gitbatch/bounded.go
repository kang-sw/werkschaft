package gitbatch

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/kang-sw/devenv/internal/wsredact"
)

// RunOutput runs cmd with a process tree bound. Git push reports
// rejection details on stdout, even on failure.
func RunOutput(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
	Bound(cmd)
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	for len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	name := "git"
	if len(args) != 0 {
		name += " " + args[0]
	}
	cause := err
	if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		cause = fmt.Errorf("%w (%w)", err, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if stderr := strings.TrimSpace(string(exit.Stderr)); stderr != "" {
			return out, fmt.Errorf("%s: %w: %s", name, cause, wsredact.URLCredentials(stderr))
		}
	}
	return out, fmt.Errorf("%s: %w", name, cause)
}
