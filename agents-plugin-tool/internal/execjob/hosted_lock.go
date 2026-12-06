package execjob

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

// LockSpec requests a holder-owned lock controller around the payload.
// Notice is the target host's effective lane-profile notice.
type LockSpec struct {
	Lane, Profile, ETA, Notice string
}

// LockMeta joins a hosted job with an independently owned lock attempt.
type LockMeta struct {
	ExecID, Owner, Lane, Profile, ETA, Notice string
}

// LockProjector observes controllers; it never acquires a lease for a job.
// Track and Untrack refresh at lifecycle boundaries. Untrack may reap only
// an OS-proven dead supervisor. Status refreshes on demand and returns
// "queued" or "running" and the waiter's 1-based position (zero otherwise).
// Implementations must be concurrent-safe and must not call back into Hosted.
type LockProjector interface {
	Track(domain string, meta LockMeta)
	Untrack(domain string)
	Status(lane, domain string) (state string, position int)
}

// prepareLock validates before approval and gives each invocation its own
// domain. Copy the spec: callers may reuse a launch concurrently.
func (h *Hosted) prepareLock(req *HostedLaunch) (string, error) {
	if req.Lock == nil {
		return "", nil
	}
	if h.opts.LockBinary == "" {
		return "", errors.New("exec.locked: no lock controller binary configured")
	}
	if req.Legacy {
		return "", errors.New("exec.locked: a legacy launch cannot request a lock")
	}
	spec := *req.Lock
	lane, err := wslock.NormalizeLane(spec.Lane)
	if err != nil {
		return "", fmt.Errorf("exec.locked: %w", err)
	}
	spec.Lane = lane
	if spec.Profile != "" {
		return "", fmt.Errorf("exec.locked: remote profiles are not enabled in this build (profile=%s)", spec.Profile)
	}
	if spec.ETA != "" {
		if _, err := time.ParseDuration(spec.ETA); err != nil {
			return "", fmt.Errorf("exec.locked: invalid eta: %w", err)
		}
	}
	path := h.opts.LockProfileFile
	var notices []string
	if spec.Notice != "" {
		notices = append(notices, spec.Notice)
	}
	if path == "" {
		path, err = wslock.ProfilePath()
		if err != nil {
			notices = append(notices, "wslock: cannot resolve lane profile; using exclusive defaults")
		}
	}
	if path != "" {
		profile, notice := wslock.LoadProfile(path)
		if notice != "" {
			notices = append(notices, notice)
		}
		if _, notice := profile.Effective(lane); notice != "" {
			notices = append(notices, notice)
		}
	}
	spec.Notice = strings.Join(notices, "; ")
	req.Lock = &spec
	return uuid.NewString(), nil
}

// lockedArgv is used only at the spawn boundary, after payload approval,
// policy checks, executable resolution and Windows script spilling. Stored
// Argv, Command and approval previews continue to describe the payload.
func (h *Hosted) lockedArgv(row HostedJobRow, payload []string) []string {
	if row.LockDomain == "" {
		return payload
	}
	argv := []string{h.opts.LockBinary, "lock", "--domain", row.LockDomain, "--lane", row.LockLane}
	if row.LockETA != "" {
		argv = append(argv, "--eta", row.LockETA)
	}
	if h.opts.LockRoot != "" {
		argv = append(argv, "--lock-root", h.opts.LockRoot)
	}
	if h.opts.LockProfileFile != "" {
		argv = append(argv, "--profile-file", h.opts.LockProfileFile)
	}
	return append(append(argv, "--"), payload...)
}

// syncLockJobs serializes lifecycle observations without holding h.mu over
// filesystem inspection. The row set is copied after taking lockMu, so a
// delayed launch notification cannot re-track an already-ended job.
func (h *Hosted) syncLockJobs() {
	if h.opts.Locks == nil {
		return
	}
	h.lockMu.Lock()
	defer h.lockMu.Unlock()
	next := map[string]LockMeta{}
	h.mu.Lock()
	for _, j := range h.jobs {
		r := j.row
		if r.LockDomain != "" && !r.Terminal() {
			next[r.LockDomain] = LockMeta{ExecID: r.ID, Owner: r.Owner, Lane: r.LockLane, Profile: r.LockProfile, ETA: r.LockETA, Notice: r.LockNotice}
		}
	}
	h.mu.Unlock()
	for domain := range h.lockTracked {
		if _, ok := next[domain]; !ok {
			h.opts.Locks.Untrack(domain)
		}
	}
	for domain, meta := range next {
		if old, ok := h.lockTracked[domain]; !ok || old != meta {
			h.opts.Locks.Track(domain, meta)
		}
	}
	h.lockTracked = next
}

func (h *Hosted) lockView(v HostedView) HostedView {
	if v.LockDomain == "" {
		return v
	}
	switch {
	case !v.Terminal():
		v.LockState = "queued"
		if h.opts.Locks != nil {
			state, position := h.opts.Locks.Status(v.LockLane, v.LockDomain)
			if state == "running" || state == "queued" {
				v.LockState, v.QueuePosition = state, position
			}
		}
	case v.State == HostedStopped || v.State == HostedLost || v.Signal != nil:
		v.LockState = "stopped"
	default:
		v.LockState = "done"
	}
	return v
}

// Locks exposes the injected projection for dashboard integration. A nil
// result means lock projection was not configured.
func (h *Hosted) Locks() LockProjector {
	if h == nil {
		return nil
	}
	return h.opts.Locks
}
