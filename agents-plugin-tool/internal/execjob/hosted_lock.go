package execjob

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// LockSpec requests a holder-owned lock controller around the payload.
// Notice is the target host's effective lane-profile notice.
type LockSpec struct {
	// CallReason is optional caller-supplied intent persisted on the hosted row
	// and forwarded into lock projections and lock history.
	CallReason                   string `json:"call_reason,omitempty"`
	FetchDest                    string `json:"fetch_dest,omitempty"`
	SyncMode                     string `json:"sync_mode,omitempty"`
	Mode                         string `json:"mode,omitempty"`
	Lane, Profile, ETA, Notice   string
	Sync, Fetch                  []string
	SyncExcludes                 []string
	Env                          map[string]string
	Project, Worktree, RemoteCwd string
	Shell, TimeoutSet            bool
	TimeoutSec                   int
	Exclusive                    bool
	Priority                     string
	JobBreakaway                 bool
	// RaceGroup joins this async run-mode attempt to a session-scoped
	// race_group: at most one sibling proceeds past its lock gate.
	// RaceGroupMax is the sibling cap (0 means
	// wsracegroup.DefaultMaxSiblings).
	RaceGroup    string `json:"race_group,omitempty"`
	RaceGroupMax int    `json:"race_group_max,omitempty"`
}

// LockMeta joins a hosted job with an independently owned lock attempt.
type LockMeta struct {
	CallReason                                string
	ExecID, Owner, Lane, Profile, ETA, Notice string
	Command, Cwd                              string
	StartedAt                                 int64
	TimeoutSec                                int
	Sync, Fetch                               []string
	Exclusive                                 bool
	Priority                                  string
	JobBreakaway                              bool
}

// LockProjector observes controllers; it never acquires a lease for a job.
// Track and Untrack refresh at lifecycle boundaries. Untrack may reap only
// an OS-proven dead supervisor. Status refreshes on demand and returns
// "queued", "syncing", "running" or "fetching" and the waiter's 1-based position (zero otherwise).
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
	if err := validateRaceGroup(req, &spec); err != nil {
		return "", err
	}
	if spec.SyncMode != "" {
		if spec.Profile == "" || (spec.SyncMode != "incremental" && spec.SyncMode != "ephemeral") {
			return "", errors.New("sync_mode requires a profile and must be incremental or ephemeral")
		}
	}
	if len(spec.SyncExcludes) > 0 && spec.Profile == "" {
		return "", errors.New("exec.locked: sync_excludes requires a remote profile")
	}
	if err := wslockremote.ValidateFetchDest(spec.Profile, spec.Fetch, spec.FetchDest); err != nil {
		return "", err
	}
	spec.FetchDest = wslockremote.NormalizeFetchDest(spec.FetchDest)
	switch spec.Mode {
	case "", wslockremote.ModeRun:
	case wslockremote.ModeHold:
		if spec.Profile == "" {
			return "", errors.New("exec.locked: hold requires a remote profile")
		}
		if len(spec.Sync) > 0 || len(spec.SyncExcludes) > 0 || (len(spec.Fetch) > 0 || spec.FetchDest != "") || spec.SyncMode != "" || spec.JobBreakaway {
			return "", errors.New("exec.locked: hold does not permit sync, fetch or job_breakaway")
		}
	default:
		return "", errors.New("exec.locked: mode must be run or hold")
	}
	if req.ReadOnly {
		if len(spec.Sync) > 0 {
			return "", refuse("remote sync_dirs is not permitted in read-only mode")
		}
		if len(spec.Fetch) > 0 || spec.FetchDest != "" {
			return "", refuse("remote fetch_paths is not permitted in read-only mode")
		}
		if spec.Profile != "" {
			return "", CheckRemoteReadOnly(&HostedLaunch{Env: req.Env, Lock: &spec}, Reach{})
		}
	}
	if err := wslock.ValidateTimeoutSec(int64(spec.TimeoutSec)); err != nil {
		return "", err
	}
	lane, err := wslock.NormalizeLane(spec.Lane)
	if err != nil {
		return "", fmt.Errorf("exec.locked: %w", err)
	}
	spec.Lane = lane
	switch spec.Priority {
	case "", wslock.PriorityNormal:
		spec.Priority = wslock.PriorityNormal
	case wslock.PriorityUser:
	default:
		return "", fmt.Errorf("exec.locked: invalid priority %q: must be %q or %q", spec.Priority, wslock.PriorityNormal, wslock.PriorityUser)
	}
	if spec.Profile != "" {
		if err := wslockremote.ValidateProfileName(spec.Profile); err != nil {
			return "", err
		}
		if err := prepareRemoteLock(req, &spec); err != nil {
			return "", err
		}
	}
	if spec.ETA != "" {
		if _, err := time.ParseDuration(spec.ETA); err != nil {
			return "", fmt.Errorf("exec.locked: invalid eta %q: expected a Go duration like \"15m\" or \"1h30m\" (%w)", spec.ETA, err)
		}
	}
	if spec.Profile != "" {
		// The remote worker alone reads its host's lane profile and relays notices.
		spec.Notice = ""
		if spec.Mode == "" || spec.Mode == wslockremote.ModeRun {
			notice, err := wslockremote.CheckSyncSelection(spec.SyncMode, spec.Sync)
			if err != nil {
				return "", fmt.Errorf("exec.locked: %w", err)
			}
			spec.Notice = notice
		}
		req.Lock = &spec
		return uuid.NewString(), nil
	}
	path := h.opts.LockProfileFile
	var notices []string
	if notice := thinSSHPayloadNotice(spec.Profile, spec.Mode, req.Argv, req.Command); notice != "" {
		notices = append(notices, notice)
	}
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
		if _, notice := profile.EffectiveLane(lane); notice != "" {
			notices = append(notices, notice)
		}
	}
	spec.Notice = strings.Join(notices, "; ")
	req.Lock = &spec
	return uuid.NewString(), nil
}

// lockedArgv is used only at the spawn boundary, after payload approval,
// policy checks and, for local payloads, resolution and script spilling. Stored
// Argv, Command and approval previews continue to describe the payload.
// raceAddress and raceToken are the job's grant endpoint and secret; they are
// forwarded only for a race_group row, which without both is refused rather
// than started ungated (decision (8089)).
func (h *Hosted) lockedArgv(row HostedJobRow, payload []string, spec *LockSpec, raceAddress, raceToken string) ([]string, error) {
	if row.LockDomain == "" {
		return payload, nil
	}
	if row.RaceGroup != "" && (raceAddress == "" || raceToken == "") {
		return nil, errors.New("exec.locked: race_group sibling has no winner grant endpoint; refusing to start it ungated")
	}
	argv := []string{h.opts.LockBinary, "lock", "--domain", row.LockDomain, "--lane", row.LockLane}
	// finish closes the controller flags; a race_group sibling's grant
	// endpoint and secret are the last controller flags before "--".
	finish := func() ([]string, error) {
		if row.RaceGroup != "" {
			argv = append(argv, "--race-address", raceAddress, "--race-token", raceToken)
		}
		return append(append(argv, "--"), payload...), nil
	}
	if row.LockTimeoutSec > 0 && row.LockProfile == "" {
		argv = append(argv, "--timeout", fmt.Sprintf("%ds", row.LockTimeoutSec))
	}
	if row.LockETA != "" {
		argv = append(argv, "--eta", row.LockETA)
	}
	if row.LockExclusive {
		argv = append(argv, "--exclusive")
	}
	if row.LockPriority != "" && row.LockPriority != wslock.PriorityNormal {
		argv = append(argv, "--priority", row.LockPriority)
	}
	if row.Owner != "" {
		argv = append(argv, "--owner", row.Owner)
	}
	if row.LockJobBreakaway {
		argv = append(argv, "--job-breakaway")
	}
	if row.LockProfile != "" && spec != nil {
		if spec.Mode == wslockremote.ModeHold {
			argv = append(argv, "--hold")
		}
		if spec.SyncMode != "" {
			argv = append(argv, "--sync-mode", spec.SyncMode)
		}
		argv = append(argv, "--profile", row.LockProfile, "--project", spec.Project, "--worktree", spec.Worktree, "--cwd", spec.RemoteCwd)
		if spec.TimeoutSet {
			argv = append(argv, "--timeout-sec", strconv.Itoa(row.LockTimeoutSec))
		}
		if len(spec.Env) > 0 {
			if raw, err := json.Marshal(spec.Env); err == nil {
				argv = append(argv, "--env-json", string(raw))
			}
		}
		for _, path := range spec.Sync {
			argv = append(argv, "--sync", path)
		}
		for _, pat := range spec.SyncExcludes {
			argv = append(argv, "--sync-exclude", pat)
		}
		if spec.FetchDest != "" {
			argv = append(argv, "--fetch-dest", spec.FetchDest)
		}
		for _, path := range spec.Fetch {
			argv = append(argv, "--fetch", path)
		}
		if spec.Shell {
			argv = append(argv, "--shell")
		}
		if h.opts.LockSSHProgram != "" {
			argv = append(argv, "--ssh-program", h.opts.LockSSHProgram)
		}
		return finish()
	}
	if h.opts.LockRoot != "" {
		argv = append(argv, "--lock-root", h.opts.LockRoot)
	}
	if h.opts.LockProfileFile != "" {
		argv = append(argv, "--profile-file", h.opts.LockProfileFile)
	}
	return finish()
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
	h.syncRemoteCleanupProofs()
	next := map[string]LockMeta{}
	h.mu.Lock()
	for _, j := range h.hud.active {
		r := j.row
		if r.LockDomain != "" && !r.Terminal() {
			next[r.LockDomain] = LockMeta{ExecID: r.ID, Owner: r.Owner, Lane: r.LockLane, Profile: r.LockProfile, ETA: r.LockETA, Notice: r.LockNotice, CallReason: r.CallReason, Command: h.shownCommand(r), Cwd: r.Cwd, StartedAt: r.StartedAt, TimeoutSec: r.LockTimeoutSec, Sync: append([]string(nil), r.LockSync...), Fetch: append([]string(nil), r.LockFetch...), Exclusive: r.LockExclusive, Priority: r.LockPriority, JobBreakaway: r.LockJobBreakaway}
		}
	}
	h.mu.Unlock()
	for domain := range h.lockTracked {
		if _, ok := next[domain]; !ok {
			h.opts.Locks.Untrack(domain)
		}
	}
	for domain, meta := range next {
		if old, ok := h.lockTracked[domain]; !ok || !reflect.DeepEqual(old, meta) {
			h.opts.Locks.Track(domain, meta)
		}
	}
	h.lockTracked = next
}

// QueuedNormalExclusive reports launch advice eligibility. A queued display
// default suffices here, while periodic notices require observed waiting.
func (v HostedView) QueuedNormalExclusive() bool {
	return v.LockDomain != "" && !v.Terminal() && v.LockState == "queued" && v.PayloadPID == 0 &&
		v.LockExclusive && v.LockPriority != wslock.PriorityUser
}

func (h *Hosted) lockView(v HostedView) HostedView {
	if v.LockDomain == "" {
		return v
	}
	v.FetchStatus = lockFetchStatus(v.LockFetchStatus)
	if v.Terminal() && v.LockOutcome == "" {
		// Called outside h.mu for terminal rows; older rows need their lazy preview.
		if len(v.Tails[StreamStderr]) == 0 {
			if j := h.job(v.ID); j != nil {
				v.Tails[StreamStderr] = h.previewTail(j, StreamStderr).Data
			}
		}
		// Older terminal rows retain stderr but have no outcome column.
		if v.ExitCode != nil {
			v.LockOutcome = wslock.OutcomeFromExit(*v.ExitCode)
			if outcome, fetch, ok := wslock.ParseResult(v.Tails[StreamStderr], v.LockDomain, *v.ExitCode); ok {
				v.LockOutcome, v.FetchStatus = outcome, fetch
			}
		} else {
			v.LockOutcome = wslock.OutcomeFail
		}
		if v.State == HostedStopped {
			v.LockOutcome = wslock.MergeOutcome(v.LockOutcome, wslock.OutcomeStopped)
		}
	}
	v.LockOutcome = h.lockOutcome(v.LockDomain, v.LockOutcome)
	switch {
	case !v.Terminal():
		if notices, ok := h.opts.Locks.(interface{ Notice(string) string }); ok && v.LockProfile != "" {
			v.LockNotice = mergeLockNotice(v.LockNotice, notices.Notice(v.LockDomain))
		}
		v.LockState = "queued"
		if h.opts.Locks != nil {
			state, position := h.opts.Locks.Status(v.LockLane, v.LockDomain)
			if state == "running" || state == "queued" || state == "syncing" || state == "fetching" || state == "done" || state == "stopped" {
				v.LockState, v.QueuePosition = state, position
			}
		}
		// A restored local payload or remote hold can precede its first wake.
		// Its durable PID proves admission even if projection is absent.
		if v.PayloadPID > 0 && (v.LockProfile == "" || v.LockMode == wslockremote.ModeHold) && v.LockState == "queued" {
			v.LockState, v.QueuePosition = "running", 0
		}
		// Only launches need a breakdown. Status already refreshed local
		// lanes, and a newer wake may have admitted the job since then.
		if (v.Outcome == OutcomeAsync || v.Outcome == OutcomeConverted) && v.QueuedNormalExclusive() {
			if source, ok := h.opts.Locks.(LockQueueSource); ok {
				queue := source.CachedLockQueue(v.LockProfile, v.LockLane, v.LockDomain)
				if queue.State != "" {
					v.LockState, v.QueuePosition = queue.State, queue.Position
				}
				v.LockQueue = queue.Counts
			}
		}
	case v.State == HostedTimedOut:
		v.LockState = "timed_out"
	case v.State == HostedStopped || v.State == HostedLost || v.Signal != nil:
		v.LockState = "stopped"
	default:
		v.LockState = "done"
	}
	return h.raceView(v)
}

// mergeLockNotice combines a stored launch or fence notice with a runtime
// worker notice without duplicating identical segments.
func mergeLockNotice(stored, runtime string) string {
	switch {
	case stored == "":
		return runtime
	case runtime == "":
		return stored
	case stored == runtime || strings.HasPrefix(stored, runtime+"; ") || strings.HasSuffix(stored, "; "+runtime) || strings.Contains(stored, "; "+runtime+"; "):
		// Match whole "; "-joined segments only; a bare substring of a longer
		// stored notice is a distinct notice.
		return stored
	default:
		return stored + "; " + runtime
	}
}

// Locks exposes the injected projection for dashboard integration. A nil
// result means lock projection was not configured.
func (h *Hosted) Locks() LockProjector {
	if h == nil {
		return nil
	}
	return h.opts.Locks
}
