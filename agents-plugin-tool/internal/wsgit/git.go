package wsgit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

const (
	DiffModeFull     = "full"
	DiffModeStat     = "stat"
	DiffModeNameOnly = "name_only"

	streamStderrCap = 8 << 10
	streamWaitDelay = 300 * time.Millisecond
)

// ErrStopStream is returned by a StreamRunner consumer to stop reading early
// without treating the intentional termination of git as an error.
var ErrStopStream = errors.New("wsgit: stop stream")

type Runner interface {
	RunGit(ctx context.Context, root string, args ...string) ([]byte, error)
}

// StreamRunner streams a git command's stdout to consume while keeping
// diagnostics bounded and stopping git promptly on cancellation or early stop.
type StreamRunner interface {
	Runner
	StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error
}

// StdinStreamRunner is a StreamRunner that can also feed stdin to git, so
// callers pass long revision lists (git log --stdin) without hitting the
// Windows ~32 KB command-line limit.
type StdinStreamRunner interface {
	StreamRunner
	StreamGitStdin(ctx context.Context, root string, stdin io.Reader, consume func(io.Reader) error, args ...string) error
}

// ExecRunner runs the user's git. Environ, when set, is the base
// environment of every run (the caller process's, for a server the
// dashboard daemon hosts for another process); nil means this process's.
// Env, when set, is appended to it (a caller that must pin a GIT_* variable,
// such as a ledger that forbids lazy fetches, sets it here).
type ExecRunner struct {
	Environ func() []string
	Env     []string
	// Output optionally controls command execution and output collection.
	Output func(context.Context, *exec.Cmd, []string) ([]byte, error)
	// Stream optionally controls streaming command execution. StreamGit builds
	// cmd with a child context whose cancel func is passed alongside cmd so the
	// hook can terminate git on ErrStopStream while distinguishing caller ctx
	// cancellation.
	Stream func(context.Context, context.CancelFunc, *exec.Cmd, []string, func(io.Reader) error) error
}

func (r ExecRunner) buildCmd(ctx context.Context, root string, args []string) *exec.Cmd {
	argv := append([]string{"-C", root}, args...)
	var cmd *exec.Cmd
	if r.Environ != nil {
		// The git binary comes from the caller's PATH too (see LookPathEnv);
		// a PATH without git fails the run rather than running this
		// process's git.
		base := r.Environ()
		bin, lookErr := LookPathEnv("git", base)
		cmd = wsexec.HideWindow(exec.CommandContext(ctx, bin, argv...))
		if lookErr != nil {
			cmd.Err = lookErr
		}
		cmd.Env = append(base, r.Env...)
	} else {
		cmd = wsexec.HideWindow(exec.CommandContext(ctx, Executable(), argv...))
		if len(r.Env) > 0 {
			cmd.Env = append(os.Environ(), r.Env...)
		}
	}
	return cmd
}

func (r ExecRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := r.buildCmd(ctx, root, args)
	if r.Output != nil {
		return r.Output(ctx, cmd, args)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			cause := err
			if !errors.Is(err, ctxErr) {
				cause = fmt.Errorf("%w (%w)", err, ctxErr)
			}
			// Omit partial stdout/stderr on cancellation or deadline so a
			// canceled large scan cannot embed megabytes of output in the error.
			return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), cause)
		}
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// StreamGit runs git with args, streaming stdout to consume. Returning
// ErrStopStream from consume stops git early and returns nil unless ctx was
// already canceled or expired.
func (r ExecRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	return r.StreamGitStdin(ctx, root, nil, consume, args...)
}

// StreamGitStdin is StreamGit with stdin fed to git; a nil stdin reads from
// the null device exactly as StreamGit does.
func (r ExecRunner) StreamGitStdin(ctx context.Context, root string, stdin io.Reader, consume func(io.Reader) error, args ...string) error {
	if consume == nil {
		consume = func(rd io.Reader) error {
			_, err := io.Copy(io.Discard, rd)
			return err
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := r.buildCmd(runCtx, root, args)
	cmd.Stdin = stdin
	if r.Stream != nil {
		return r.Stream(ctx, cancel, cmd, args, consume)
	}
	return runStreamDefault(ctx, cancel, cmd, args, consume)
}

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

func runStreamDefault(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, args []string, consume func(io.Reader) error) error {
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = streamWaitDelay
	}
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
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), cause)
	}
	_ = pw.Close()

	consumeErr := consume(pr)
	earlyStop := errors.Is(consumeErr, ErrStopStream) && ctx.Err() == nil
	if consumeErr != nil {
		cancel()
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
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), cause)
	}
	if consumeErr != nil {
		return consumeErr
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), waitErr, msg)
		}
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), waitErr)
	}
	return nil
}

// Verifier is an optional structural hook Client.Commit invokes after staging
// and status validation, before the commit lands, so a caller can veto a
// commit whose staged paths fail a domain-specific check (e.g. ticket-file
// well-formedness). wsgit intentionally stays free of an internal/wsdoc
// import here — the dependency runs wsdoc -> wsgit and must not cycle back;
// a caller that needs ticket
// verification wires wsdoc.TicketVerify in through an adapter that produces
// this two-return-value shape, mirroring how Runner keeps wsgit free of an
// os/exec-specific dependency at the type level. The first return value
// carries non-blocking advisory text lines (pre-formatted, text-mode,
// order-preserving, no path/guardrail attribution baked into the type) that
// Client.Commit threads into CommitResult.Advisories without affecting the
// commit outcome. The second return value is the veto: a non-nil error stops
// Client.Commit before the commit lands, and in that case the advisories
// returned alongside it are discarded — a veto has nothing to advise on.
type Verifier func(root string, paths []string) ([]string, error)

type Client struct {
	Runner   Runner
	Verifier Verifier
	// MintID mints a follow-up id; nil uses wskey.Generate. Tests inject a
	// deterministic generator.
	MintID func() (string, error)
}

func NewClient() Client { return Client{Runner: ExecRunner{}} }

// CurrentUserEmail returns the repository's configured git user.email with
// surrounding whitespace trimmed (original case preserved for display). It
// returns "" when git reports no identity — user.email unset, or a CI/bot with
// none — because any error is folded into "": an ownership gate that cannot
// read an identity must degrade to assign-any, never surface a git error to a
// caller that only asked to list tickets. A nil runner falls back to
// ExecRunner, matching Client.runner.
func CurrentUserEmail(ctx context.Context, runner Runner, root string) string {
	if runner == nil {
		runner = ExecRunner{}
	}
	out, err := runner.RunGit(ctx, root, "config", "user.email")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (c Client) runner() Runner {
	if c.Runner == nil {
		return ExecRunner{}
	}
	return c.Runner
}

func (c Client) verifier() Verifier {
	if c.Verifier == nil {
		return func(string, []string) ([]string, error) { return nil, nil }
	}
	return c.Verifier
}
