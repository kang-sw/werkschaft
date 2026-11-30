package gitbatch

import (
	"bytes"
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
	for len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	name := "git"
	var fetchDiagnostics bytes.Buffer
	if len(args) != 0 {
		name += " " + args[0]
		if args[0] == "fetch" {
			// Fetch has no ledger parser input. Preserve its diagnostic stream
			// for callers that detect a remote ignoring partial-clone filters.
			cmd.Stderr = &fetchDiagnostics
		}
	}
	Bound(cmd)
	out, err := cmd.Output()
	if err == nil {
		return append(out, fetchDiagnostics.Bytes()...), nil
	}
	cause := err
	if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		cause = fmt.Errorf("%w (%w)", err, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		stderr := string(exit.Stderr)
		if fetchDiagnostics.Len() != 0 {
			stderr = fetchDiagnostics.String()
		}
		if stderr := strings.TrimSpace(stderr); stderr != "" {
			return out, fmt.Errorf("%s: %w: %s", name, cause, wsredact.URLCredentials(stderr))
		}
	}
	return out, fmt.Errorf("%s: %w", name, cause)
}
