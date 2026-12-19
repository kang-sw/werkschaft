package wslock

import (
	"fmt"
	"os/exec"

	"github.com/google/uuid"
)

// StartDomainOptions configures optional platform containment and QoS settings
// for StartDomainWithOptions. Zero values select conservative defaults
// (CPUAffinityAuto, strict no-breakaway, unset MaxCPUCount).
type StartDomainOptions struct {
	CPUAffinity  string
	JobBreakaway bool
	MaxCPUCount  int
}

// StartDomain starts cmd as a contained supervisor with default options. The
// caller supplies a canonical UUID and gates payload execution until lock
// acquisition succeeds. See StartDomainWithOptions for cmd.Wait and pipe
// ownership.
func StartDomain(cmd *exec.Cmd, id string) (Domain, error) {
	d, _, err := StartDomainWithOptions(cmd, id, StartDomainOptions{})
	return d, err
}

// StartDomainWithOptions starts cmd as a contained supervisor using opts. The
// returned notice is non-empty when an optional QoS fallback or breakaway
// boundary notice applies; failure to establish core containment returns an
// error.
//
// cmd.Wait ownership differs by platform. On Unix (Linux and Darwin) a
// successful start transfers the sole cmd.Wait ownership to the domain: an
// internal waiter reaps the supervisor when it exits, so the caller must not
// call cmd.Wait (a second Wait fails) and must not call Process.Release on
// the supervisor. Public callers observe exit through Domain liveness
// (Probe/Empty/Fence) and, for anchors, Anchor.Wait; in-package callers
// join through the unexported waitSupervisor. On failure before that waiter
// starts, the Unix start paths kill the supervisor and reap it synchronously
// before returning the error, so the caller must not Wait a failed start
// either.
//
// On Windows the caller retains cmd.Wait ownership: the domain observes the
// process handle but never waits on the success path, so the caller must
// call cmd.Wait exactly once for a successfully started supervisor. (Only
// the Windows pre-identity error paths wait synchronously, after killing the
// suspended supervisor, before returning an error.)
//
// Pipe lifetime: because the Unix waiter may call cmd.Wait concurrently with
// the caller, do not hand a Unix supervisor exec-owned pipes from
// StdoutPipe/StdinPipe/StderrPipe (Wait closes those pipes once the process
// exits, racing caller reads and writes). Prefer caller-owned os.Pipe ends
// assigned directly to cmd.Stdout/cmd.Stdin/cmd.Stderr (or ExtraFiles): exec
// does not close caller-owned *os.File endpoints on Wait, so the caller
// keeps both ends' lifetimes and closes them itself.
func StartDomainWithOptions(cmd *exec.Cmd, id string, opts StartDomainOptions) (Domain, string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return nil, "", fmt.Errorf("wslock: domain ID must be a canonical UUID: %q", id)
	}
	return startDomainWithOptions(cmd, id, opts)
}

// OpenDomain opens the OS containment domain for an identity from a lock record.
// A peer domain owns no process and has no waiter: it never Waits, and the
// original starter retains ownership of the supervisor's cmd.Wait. See
// StartDomainWithOptions for the per-platform ownership contract.
func OpenDomain(identity Identity) (Domain, error) {
	d, err := openDomain(identity)
	return d, classifyAccessDenied(err)
}

// InitializeSupervisor establishes platform supervisor duties before payloads.
func InitializeSupervisor() error { return initializeSupervisor() }

type domainNotifier interface {
	Notices() <-chan string
}

// DomainNotices returns an optional buffered channel delivering asynchronous
// runtime notices from d (for example, Windows descendant EcoQoS fallback
// notices). Returns nil on platforms or domains that emit no async notices.
func DomainNotices(d Domain) <-chan string {
	if notifier, ok := d.(domainNotifier); ok {
		return notifier.Notices()
	}
	return nil
}
