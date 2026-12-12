package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

var errLaunchIdentity = errors.New("child executable identity was not verified")

func startLaunchDetached(ctx context.Context, exe string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*exec.Cmd, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultStartWait)
	defer cancel()
	for {
		cmd, err := startLaunchDetachedAttempt(ctx, exe, args, dir, stdin, stdout, mode)
		if !errors.Is(err, errLaunchIdentity) || ctx.Err() != nil {
			return cmd, err
		}
	}
}

func startLaunchDetachedAttempt(ctx context.Context, exe string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*exec.Cmd, error) {
	// Existing callers without a deadline use the existing daemon-start budget.
	ctx, cancel := context.WithTimeout(ctx, DefaultStartWait)
	defer cancel()
	// Candidate staging is intentionally outside publication: callers must select
	// immutable bytes before taking this lock, never rehash a mutable canonical
	// pathname as evidence of the requested build.
	candidate, err := LaunchCandidate(exe, dir)
	if err != nil {
		return nil, err
	}
	staged, sum, err := stageExecutable(candidate, filepath.Join(dir, stagedBinDir))
	if err != nil {
		return nil, err
	}
	release, err := AcquirePublisher(ctx, filepath.Join(dir, stagedBinDir))
	if err != nil {
		return nil, err
	}
	defer release()
	path, err := publishCanonical(staged, sum, dir, os.Stderr)
	if err != nil {
		return nil, err
	}
	ready, output, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer ready.Close()
	defer output.Close()
	env := []string{}
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		if !strings.EqualFold(k, wsexecidentity.ExpectedEnvironment) {
			env = append(env, e)
		}
	}
	env = append(env, wsexecidentity.ExpectedEnvironment+"="+sum)
	// Prepared starts need the remainder of this same pipe for the preflight
	// byte. Relay it only after identity, outside the publisher lock.
	cmd, err := startDetachedWithEnvironment(path, args, dir, stdin, output, mode, env)
	output.Close()
	if err != nil {
		return nil, err
	}
	if err = wsexecidentity.Await(ctx, ready, sum); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("%w: %v", errLaunchIdentity, err)
	}
	release()
	if stdout != nil {
		// Full readiness is outside publisher ownership and bounded by the
		// same preflight context. The caller still owns this writer during relay.
		stop := context.AfterFunc(ctx, func() { ready.Close() })
		defer stop()
		if err := relayPreflight(ready, stdout); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, err
		}
	}
	return cmd, nil
}

func relayPreflight(r *os.File, w *os.File) error {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return err
	}
	_, err := w.Write(b[:])
	return err
}
