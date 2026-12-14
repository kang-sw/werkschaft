package gitbatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsredact"
)

const streamStderrCap = 8 << 10

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

func gitCommandName(args []string) (name, subcmd string) {
	for len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	if len(args) != 0 {
		return "git " + args[0], args[0]
	}
	return "git", ""
}

// RunOutput runs cmd with a process tree bound. Git push reports
// rejection details on stdout, even on failure.
func RunOutput(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
	name, subcmd := gitCommandName(args)
	var fetchDiagnostics bytes.Buffer
	if subcmd == "fetch" {
		// Fetch has no ledger parser input. Preserve its diagnostic stream
		// for callers that detect a remote ignoring partial-clone filters.
		cmd.Stderr = &fetchDiagnostics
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

// RunStream runs cmd with a process tree bound, streaming stdout to consume
// while capping captured stderr. Returning wsgit.ErrStopStream from consume
// cancels cmd's process tree and returns nil unless caller ctx was already done.
func RunStream(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, args []string, consume func(io.Reader) error) error {
	if consume == nil {
		consume = func(rd io.Reader) error {
			_, err := io.Copy(io.Discard, rd)
			return err
		}
	}
	name, _ := gitCommandName(args)
	Bound(cmd)
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()

	stderr := &limitedBuffer{limit: streamStderrCap}
	cmd.Stdout = pw
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		cause := err
		if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
			cause = fmt.Errorf("%w (%w)", err, ctxErr)
		}
		return fmt.Errorf("%s: %w", name, cause)
	}
	_ = pw.Close()

	consumeErr := consume(pr)
	earlyStop := errors.Is(consumeErr, wsgit.ErrStopStream) && ctx.Err() == nil
	if consumeErr != nil {
		if cancel != nil {
			cancel()
		} else if cmd.Cancel != nil {
			_ = cmd.Cancel()
		}
	}
	_ = pr.Close()
	waitErr := cmd.Wait()

	if earlyStop {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		cause := ctxErr
		if waitErr != nil {
			cause = waitErr
			if !errors.Is(waitErr, ctxErr) {
				cause = fmt.Errorf("%w (%w)", waitErr, ctxErr)
			}
		}
		return fmt.Errorf("%s: %w", name, cause)
	}
	if consumeErr != nil {
		return consumeErr
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%s: %w: %s", name, waitErr, wsredact.URLCredentials(msg))
		}
		return fmt.Errorf("%s: %w", name, waitErr)
	}
	return nil
}
