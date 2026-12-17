package wslock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"github.com/google/uuid"
)

// AnchorSpec describes a gated payload that the calling process starts inside
// a fresh per-job containment domain without launching a ws-mcp supervisor.
//
// Env is the complete environment the retired supervisor inherited; Argv[0]
// is resolved at admission against the PATH (and PATHEXT on Windows) found in
// Env, relative to Dir, with exec.LookPath semantics. Nil stdio files select
// the null device. Stdio must be *os.File so the payload inherits the
// descriptors directly and Wait never blocks on copy goroutines held open by
// surviving descendants.
type AnchorSpec struct {
	Argv   []string
	Dir    string
	Env    []string
	Stdin  *os.File
	Stdout *os.File
	Stderr *os.File
}

// Anchor is a per-job containment domain whose identity process stays
// observable to peers through the existing Identity/Probe/Empty/Fence
// contract while the payload is gated until lock admission.
//
// POSIX: the identity process is a /bin/sh gate (new session leader; Linux
// Pdeathsig bound to an OS thread that stays alive until the gate exits). It
// reads validated KEY=VALUE lines and a go line from a private admission pipe
// and execs the resolved payload in place, so the identity PID and start time
// carry over to the payload; EOF or invalid input exits 125.
//
// Windows: the identity process is a never-resumed suspended system-image
// process (%SystemRoot%\System32\cmd.exe) inside the per-job named Job. An
// unnamed kill-on-close sub-job nested in that Job is held only by the caller,
// so caller death terminates the domain. Admit creates the payload suspended,
// assigns it to the sub-job, applies the EcoQoS opt-out, then resumes it.
// Peer readers keep the existing contract: Probe follows the anchor process,
// Empty counts the named Job, and Fence terminates the named Job and waits for
// the anchor to exit.
type Anchor interface {
	Domain
	// Admit releases the payload with p's environment overlay and optional
	// niceness, matching the retired supervisor's handoff. It may be called
	// at most once and fails after Abort. When Argv[0] cannot be resolved,
	// Admit writes the exec.LookPath error to Stderr, the gate exits 127
	// without running anything, and Admit returns that lookup error.
	// Payload creation failures are diagnosed once on Stderr and return
	// PayloadStartError; Wait then reports exit 126.
	//
	// ctx bounds admission until the commitment point. If ctx is already done
	// on entry, Admit withdraws admission and returns ctx.Err() without running
	// the payload. Cancellation racing the final handoff is serialized against
	// commitment: cancellation winning first prevents execution, while once the
	// handoff commits (the final gate write on POSIX; successful payload resume
	// on Windows) Admit returns success, retains PayloadPID, and preserves normal
	// controller fencing even if ctx is cancelled concurrently.
	Admit(ctx context.Context, p StartGatePayload) error
	// PayloadPID is zero until successful admission. It retains the admitted
	// PID after exit, including a POSIX exec failure after the gate opened.
	PayloadPID() int
	// Abort withdraws admission before Admit: the identity process exits with
	// code 125 and the payload never runs. Idempotent; a no-op after Admit.
	Abort() error
	// Wait blocks until the payload exits (or the identity process exits when
	// never admitted) and has exactly one caller. Interpret its result with
	// AnchorExitCode.
	Wait() error
}

// PayloadStartError identifies a payload creation failure already diagnosed on
// payload stderr. Admit leaves the anchor to report exit 126 through Wait.
// Containment and admission failures never use this classification.
type PayloadStartError struct{ Err error }

func (e *PayloadStartError) Error() string { return e.Err.Error() }
func (e *PayloadStartError) Unwrap() error { return e.Err }

// AnchorExitError reports a non-zero exit that did not come from an admitted
// payload's own process state (for example an aborted or fenced Windows
// anchor).
type AnchorExitError struct{ Code int }

func (e *AnchorExitError) Error() string {
	return "wslock: anchor exited with code " + strconv.Itoa(e.Code)
}

// ExitCode returns the anchor exit code.
func (e *AnchorExitError) ExitCode() int { return e.Code }

// AnchorExitCode maps an Anchor.Wait result to the exit code the retired
// supervisor reported: 0 for nil, 128+N for a payload terminated by POSIX
// signal N, the process exit code for other exits, and ok=false for errors
// that carry no exit status.
func AnchorExitCode(err error) (code int, ok bool) {
	if err == nil {
		return 0, true
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return payloadExitCode(exited.ProcessState), true
	}
	var anchorExit *AnchorExitError
	if errors.As(err, &anchorExit) {
		return anchorExit.Code, true
	}
	return -1, false
}

// StartAnchor starts an anchor for a canonical UUID domain id with the same
// containment and QoS options as StartDomainWithOptions. The returned notice
// is non-empty when an optional QoS fallback or breakaway boundary notice
// applies; failure to establish core containment returns an error.
func StartAnchor(id string, spec AnchorSpec, opts StartDomainOptions) (Anchor, string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return nil, "", fmt.Errorf("wslock: domain ID must be a canonical UUID: %q", id)
	}
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return nil, "", errors.New("wslock: empty anchor payload")
	}
	return startAnchor(id, spec, opts)
}
