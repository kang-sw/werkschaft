package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Concurrent same-worktree incremental jobs would share one remote directory,
// <RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>, and race each other's
// rsync --delete and payload writes. After slot admission (BeforeRun) the
// worker claims that directory with two non-blocking locks kept in the
// project's .ws-prune sidecar (outside every sync root and prune candidate set):
//
//   - <key>__<lane>.inuse.lock: the worker-only claim (close-on-exec), held from
//     BeforeRun until the worker has joined fetch; the OS drops it on worker exit.
//   - <key>__<lane>.inuse.payload.lock: probed by the worker after it won the
//     claim and released just before the start gate opens; the unpromoted job's
//     lock-remote-payload adapter re-takes it without close-on-exec, so every
//     payload descendant inherits it (Unix flock) and an orphaned payload of a
//     dead worker keeps the directory contended until its last process exits.
//     This fencing only covers descendants that keep inherited fd 3 open: a
//     detached/daemonized grandchild that closes inherited descriptors (Python
//     subprocess defaults to close_fds=True) can outlive the primary worker and
//     continue writing after the worker releases the payload lock. Standard
//     build/test children are reaped by process-group teardown; detached or
//     escaped processes remain the accepted limitation (Owner Decision (3027)=a,
//     reaffirming Decision (3551)).
//     On Windows LockFileEx locks are not inherited; the domain Job object's
//     KILL_ON_JOB_CLOSE leaves no orphan instead, and job_breakaway jobs (which
//     escape that Job) never claim the shared directory.
//
// A job that cannot take both locks is promoted to a private .ws-ephemeral
// directory resolved through remoteLayout. Promotion is always safe, so claim
// I/O failures promote (with the error in the notice) instead of failing.
const (
	remoteClaimSuffix       = ".inuse.lock"
	remotePayloadLockSuffix = ".inuse.payload.lock"
)

// Private adapter overrides carried only in the start-gate environment
// (wslock.StartGatePayload.Env). remoteEnv strips caller-supplied copies and the
// adapter removes them before executing the payload.
const (
	// Promoted workdir root and absolute cwd; both or neither are set.
	remotePayloadRootEnv = "WS_LOCK_REMOTE_PAYLOAD_ROOT"
	remotePayloadCwdEnv  = "WS_LOCK_REMOTE_PAYLOAD_CWD"
	// Absolute payload lock path the adapter must take (inheritably) or fail.
	remotePayloadLockEnv = "WS_LOCK_REMOTE_PAYLOAD_LOCK"
)

var remotePayloadPrivateEnv = [...]string{remotePayloadRootEnv, remotePayloadCwdEnv, remotePayloadLockEnv, remotePayloadSharedCachesEnv}

// ControlNotice texts surfaced through lock_notice / stderr / wake notices.
const (
	remotePromotedConcurrent = "sync_mode promoted: incremental -> ephemeral (concurrent workspace job active)"
	remotePromotedBreakaway  = "sync_mode promoted: incremental -> ephemeral (job_breakaway on a Windows remote)"
	remotePromotedClaimError = "sync_mode promoted: incremental -> ephemeral (workspace claim unavailable: %v)"
)

// errRemoteClaimBusy reports lock contention from remoteClaimLock.
var errRemoteClaimBusy = errors.New("remote workspace claim busy")

// remoteClaimPaths returns the worker claim and payload lock paths for the
// incremental workspace of s.
func remoteClaimPaths(s wslockremote.Control) (claim, payload string) {
	dir := filepath.Join(s.RemoteRoot, "Projects", s.Project, ".ws-prune")
	name := s.WorktreeKey + "__" + s.Lane
	return filepath.Join(dir, name+remoteClaimSuffix), filepath.Join(dir, name+remotePayloadLockSuffix)
}

// remoteWorkspaceClaim is an uncontended incremental claim held by the worker.
// All methods are nil-safe so callers can release unconditionally.
type remoteWorkspaceClaim struct {
	claim, probe *os.File
	// payloadLock is the path handed to the adapter via remotePayloadLockEnv.
	payloadLock string
}

// acquireRemoteWorkspaceClaim takes the claim and then probes the payload lock.
// It returns the held claim and "" when the shared directory is uncontended, or
// nil and the promotion notice otherwise, having released anything it took.
// breakaway must be true only for an effective job_breakaway run on Windows.
func acquireRemoteWorkspaceClaim(s wslockremote.Control, breakaway bool) (*remoteWorkspaceClaim, string) {
	if breakaway {
		return nil, remotePromotedBreakaway
	}
	if _, err := remoteWorkspaceSidecar(s); err != nil {
		return nil, fmt.Sprintf(remotePromotedClaimError, err)
	}
	claimPath, payloadPath := remoteClaimPaths(s)
	claim, err := remoteClaimLock(claimPath, false)
	if err != nil {
		return nil, remoteClaimNotice(err)
	}
	// Probe only after winning the claim: a job that loses the claim never
	// touches the payload lock, so it cannot make a live holder's adapter fail
	// its non-blocking re-take.
	probe, err := remoteClaimLock(payloadPath, false)
	if err != nil {
		_ = claim.Close()
		return nil, remoteClaimNotice(err)
	}
	return &remoteWorkspaceClaim{claim: claim, probe: probe, payloadLock: payloadPath}, ""
}

func remoteClaimNotice(err error) string {
	if errors.Is(err, errRemoteClaimBusy) {
		return remotePromotedConcurrent
	}
	return fmt.Sprintf(remotePromotedClaimError, err)
}

// releaseProbe drops the worker's payload-lock probe so the job's own adapter
// can take it; call it after BeforeRun's last step, before the gate opens.
func (c *remoteWorkspaceClaim) releaseProbe() {
	if c != nil && c.probe != nil {
		_ = c.probe.Close()
		c.probe = nil
	}
}

// release drops the worker claim (and any remaining probe). Call it only after
// the payload is fenced and fetch has been joined.
func (c *remoteWorkspaceClaim) release() {
	if c == nil {
		return
	}
	c.releaseProbe()
	if c.claim != nil {
		_ = c.claim.Close()
		c.claim = nil
	}
}

// remoteWithoutPayloadPrivateEnv removes the adapter's private keys
// (case-insensitively) from an environment list.
func remoteWithoutPayloadPrivateEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, pair := range env {
		key, _, _ := strings.Cut(pair, "=")
		if !remotePayloadPrivateKey(key) {
			out = append(out, pair)
		}
	}
	return out
}

func remotePayloadPrivateKey(key string) bool {
	for _, private := range remotePayloadPrivateEnv {
		if strings.EqualFold(key, private) {
			return true
		}
	}
	return false
}
