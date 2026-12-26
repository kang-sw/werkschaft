//go:build darwin || windows

package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

var errLaunchIdentity = errors.New("child executable identity was not verified")

// startLaunchDetached runs only after Ensure arbitration selected this build.
// Each attempt publishes the canonical path under the publisher lock and keeps
// that lock until the child proves the expected image identity.
func startLaunchDetached(ctx context.Context, exe string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*launchHandle, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultStartWait)
	defer cancel()
	staged, sum, err := prepareLaunchCandidate(exe, dir)
	if err != nil {
		return nil, err
	}
	for {
		cmd, err := startLaunchDetachedAttempt(ctx, staged, sum, args, dir, stdin, stdout, mode)
		if !errors.Is(err, errLaunchIdentity) || ctx.Err() != nil {
			return cmd, err
		}
	}
}

// Selection and hashing happen once, before publisher ownership and retries.
// Already selected twins need one digest read; direct running-image callers
// still use LaunchCandidate's captured identity rather than mutable path bytes.
func prepareLaunchCandidate(exe, dir string) (string, string, error) {
	own, sum := wsexecidentity.Current()
	if sum != "" && wsexecidentity.MatchesPath(own, exe) {
		candidate, err := LaunchCandidate(exe, dir)
		if err != nil {
			return "", "", err
		}
		return candidate, sum, nil
	}
	return stageExecutable(exe, filepath.Join(dir, stagedBinDir))
}

func startLaunchDetachedAttempt(ctx context.Context, staged, sum string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*launchHandle, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultStartWait)
	defer cancel()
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
	// Prepared starts need the remainder of this same pipe for the preflight
	// byte. Relay it only after identity, outside the publisher lock.
	cmd, err := launchCanonical(ctx, path, sum, args, dir, stdin, output, ready, mode)
	output.Close()
	if err != nil {
		return nil, err
	}
	if err = wsexecidentity.Await(ctx, ready, sum); err != nil {
		// Retry only once the unproven child's exit is proven, still under
		// the publisher lock.
		if aerr := abortLaunch(ctx, cmd); aerr != nil {
			return nil, fmt.Errorf("child executable identity: %v: %w", err, aerr)
		}
		return nil, fmt.Errorf("%w: %v", errLaunchIdentity, err)
	}
	release()
	if stdout != nil {
		// Full readiness is outside publisher ownership and bounded by the
		// same preflight context. The caller still owns this writer during relay.
		stop := context.AfterFunc(ctx, func() { ready.Close() })
		defer stop()
		if err := relayPreflight(ready, stdout); err != nil {
			return nil, errors.Join(err, abortLaunch(ctx, cmd))
		}
	}
	return cmd, nil
}

// launchCanonical prefers the macOS launchd relay for non-strict launches
// and otherwise starts the canonical image directly. A relay failure before
// its descriptor handoff falls back to exactly one direct start; after the
// handoff the relay outcome is final. identity is the read end of stdout,
// which a failed relay handoff closes so a late daemon cannot finish its
// identity handshake.
func launchCanonical(ctx context.Context, path, sum string, args []string, dir string, stdin, stdout, identity *os.File, mode detachMode) (*launchHandle, error) {
	if mode != detachStrict {
		h, fallback, err := relayLaunch(ctx, path, sum, args, dir, stdin, stdout, identity)
		if h != nil || err != nil {
			return h, err
		}
		if fallback != "" {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			defer appendLaunchDiagnostic(dir, "dashboard relay unavailable, started directly: "+fallback)
		}
	}
	return startCanonicalDetached(path, sum, args, dir, stdin, stdout, mode)
}

// appendLaunchDiagnostic appends one line to the current dashboard stderr
// generation without rotating it.
func appendLaunchDiagnostic(dir, msg string) {
	f, err := os.OpenFile(filepath.Join(dir, "dashboard.stderr.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, "ws-mcp: "+msg)
}

func relayPreflight(r *os.File, w *os.File) error {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return err
	}
	_, err := w.Write(b[:])
	return err
}
