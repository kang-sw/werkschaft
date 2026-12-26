package execjob

import (
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
)

// LockOutcomeSource is an optional memory-only projection capability. LockOutcome
// returns the daemon's attributed outcome for this attempt, or empty when none.
// Like LockProjector, implementations must not call back into Hosted.
type LockOutcomeSource interface {
	LockOutcome(domain string) string
}

// LockFinish is a persisted locked job's completion. Sync and Fetch retain the
// declared launch paths across daemon replacement.
type LockFinish struct {
	ExecID, Owner, Domain, Lane, Profile, Outcome string
	CallReason                                    string
	ExitCode                                      *int
	Signal, Command, Cwd                          string
	StartedAt, FinishedAt                         time.Time
	TimeoutSec                                    int
	Sync, Fetch                                   []string
	FetchStatus                                   *wslock.FetchStatus
	Exclusive                                     bool
	Priority                                      string
	JobBreakaway                                  bool
}

// captureLockStopLocked samples the projection before stopping or terminal
// state can hide whether this attempt ever acquired its lane. h.mu is held.
func (h *Hosted) captureLockStopLocked(j *hostedJob) {
	if j.row.LockDomain == "" || j.stopping {
		return
	}
	j.lockStopOutcome = wslock.OutcomeCancelled
	v := h.lockView(HostedView{HostedJobRow: j.row})
	if !j.starting && (v.LockState == "running" || v.LockState == "syncing" || v.LockState == "fetching") {
		j.lockStopOutcome = wslock.OutcomeStopped
	}
}

// settleLockOutcomeLocked is shared by every terminal settlement path. It runs
// before runningChanged untracks the attempt. h.mu is held.
func (h *Hosted) settleLockOutcomeLocked(j *hostedJob) {
	if j.row.LockDomain == "" {
		return
	}
	row := &j.row
	if row.LockProfile != "" {
		if p, ok := h.opts.Locks.(interface{ Notice(string) string }); ok {
			row.LockNotice = mergeLockNotice(row.LockNotice, p.Notice(row.LockDomain))
		}
	}
	outcome := row.LockOutcome
	if row.ExitCode != nil {
		if reported, fetch, ok := wslock.ParseResult(j.out.TailResident(StreamStderr, int(h.opts.JobBytes)).Data, row.LockDomain, *row.ExitCode); ok {
			outcome = wslock.MergeOutcome(outcome, reported)
			if fetch != nil {
				raw, err := json.Marshal(fetch)
				if err == nil {
					row.LockFetchStatus = string(raw)
				}
			}
		}
	}
	if row.State == HostedStopped && j.lockStopOutcome != "" {
		outcome = wslock.MergeOutcome(outcome, j.lockStopOutcome)
	}
	if row.ExitCode != nil {
		outcome = wslock.MergeOutcome(outcome, wslock.OutcomeFromExit(*row.ExitCode))
	} else {
		outcome = wslock.MergeOutcome(outcome, wslock.OutcomeFail)
	}
	row.LockOutcome = h.lockOutcome(row.LockDomain, outcome)
	h.settleRaceLocked(j)
}

func (h *Hosted) lockOutcome(domain, outcome string) string {
	if source, ok := h.opts.Locks.(LockOutcomeSource); ok {
		outcome = wslock.MergeOutcome(outcome, source.LockOutcome(domain))
	}
	return outcome
}

func lockFetchStatus(raw string) *wslock.FetchStatus {
	if raw == "" {
		return nil
	}
	var status wslock.FetchStatus
	if err := json.Unmarshal([]byte(raw), &status); err != nil || status.State == "" {
		return nil
	}
	return &status
}

// lockFinish is row's finish as the lock history records and shows it.
func (h *Hosted) lockFinish(row HostedJobRow) LockFinish {
	f := lockFinish(row, row.LockSync, row.LockFetch)
	f.Command = h.shownCommand(row)
	return f
}

func lockFinish(row HostedJobRow, syncPaths, fetchPaths []string) LockFinish {
	f := LockFinish{
		ExecID: row.ID, Owner: row.Owner, Domain: row.LockDomain, Lane: row.LockLane,
		Profile: row.LockProfile, Outcome: row.LockOutcome, CallReason: row.CallReason,
		Command: displayCommand(row), Cwd: row.Cwd, TimeoutSec: row.LockTimeoutSec,
		Sync: append([]string(nil), syncPaths...), Fetch: append([]string(nil), fetchPaths...),
		FetchStatus: lockFetchStatus(row.LockFetchStatus),
		Exclusive:   row.LockExclusive, Priority: row.LockPriority, JobBreakaway: row.LockJobBreakaway,
	}
	if row.ExitCode != nil {
		code := *row.ExitCode
		f.ExitCode = &code
	}
	if row.Signal != nil {
		f.Signal = strconv.Itoa(*row.Signal)
	}
	if row.StartedAt != 0 {
		f.StartedAt = time.UnixMilli(row.StartedAt)
	}
	if row.EndedAt != 0 {
		f.FinishedAt = time.UnixMilli(row.EndedAt)
	}
	return f
}

// CommitLockFence durably attributes a successful operator fence, including
// jobs that settled while the OS/SSH action was pending. It never calls the
// completion sink twice; the daemon reconciles history separately.
func (h *Hosted) CommitLockFence(domain string) (*LockFinish, error) {
	h.mu.Lock()
	jobs := h.hud.domains[domain]
	if domain == "" {
		// Preserve legacy empty-domain matching; real lock wakes use the index.
		jobs = h.jobs
	}
	for _, j := range jobs {
		if j.row.LockDomain != domain {
			continue
		}
		if j.row.LockOutcome == wslock.OutcomeFenced {
			var finish *LockFinish
			if j.row.Terminal() {
				f := h.lockFinish(j.row)
				finish = &f
			}
			h.mu.Unlock()
			return finish, nil
		}
		j.row.LockOutcome = wslock.OutcomeFenced
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		err := h.save(j, row, rev)
		h.runningChanged()
		var finish *LockFinish
		if row.Terminal() {
			f := h.lockFinish(row)
			finish = &f
		}
		return finish, err
	}
	h.mu.Unlock()
	return nil, nil
}

// errRemoteLockFenceMismatch is the generic error for a fence whose
// (profile, lane) does not match the retained hosted row for its domain.
// It carries no profile or domain values; callers answer a sanitized
// failure and never attribute a fence to the mismatched row.
var errRemoteLockFenceMismatch = errors.New("remote lock fence does not match the retained hosted row")

// CommitRemoteLockFence durably attributes a proven remote operator fence
// (a successful fence or a confirmed remote not-found) to the single hosted
// row bound to the exact (profile, lane, domain) triple. The fenced outcome
// and the acked cleanup proof are committed in the same row snapshot.
//
// Running rows Put their proof transition through the same save revision
// gate before the caller may answer 204 (mirroring
// RecordRemoteCleanupDurable), so a later durable wake retry cannot dedup
// against proof that never reached the store. The proof stays pending —
// the projector sync publishes it blanked, never as durable evidence —
// until the row's own terminal Put succeeds. A failed running Put reverts
// the in-memory transition so an identical retry re-attempts the durable
// write. Rows with any other profile, lane, or domain — including local
// rows — are never marked.
func (h *Hosted) CommitRemoteLockFence(profile, lane, domain string) (*LockFinish, error) {
	if domain == "" {
		return nil, nil
	}
	h.remoteCleanupMu.Lock()
	defer h.remoteCleanupMu.Unlock()
	h.mu.Lock()
	sawDomain := false
	for _, j := range h.hud.domains[domain] {
		if j.row.LockDomain != domain {
			continue
		}
		sawDomain = true
		if j.row.LockLane != lane || j.row.LockProfile != profile {
			continue
		}
		terminal := j.row.Terminal()
		if j.row.LockOutcome == wslock.OutcomeFenced && j.row.RemoteCleanupState == RemoteCleanupAcked && !j.remoteCleanupPending {
			var finish *LockFinish
			if terminal {
				f := h.lockFinish(j.row)
				finish = &f
			}
			h.mu.Unlock()
			return finish, nil
		}
		previousOutcome := j.row.LockOutcome
		previousState := j.row.RemoteCleanupState
		previousPending := j.remoteCleanupPending
		j.row.LockOutcome = wslock.OutcomeFenced
		j.row.RemoteCleanupState = RemoteCleanupAcked
		j.remoteCleanupPending = true
		h.hudProofChangedLocked(j)
		h.hudAppendLocked(h.hudIdentityLocked(j))
		// Both terminal and running rows snapshot for the durable gate: the
		// running Put must land before the caller answers 204.
		row, rev := h.snapLocked(j)
		h.mu.Unlock()
		// Publish the pending row before a durable Put can succeed, so the
		// projector never exposes unproven ack as durable cleanup proof.
		h.runningChanged()
		if err := h.save(j, row, rev); err != nil {
			if !terminal {
				// Revert the running transition (mirroring
				// RecordRemoteCleanupDurable) so a durable wake retry cannot
				// dedup against state that never reached the store. Terminal
				// rows instead retain the pending candidate for retry.
				h.mu.Lock()
				if j.row.LockOutcome == wslock.OutcomeFenced && j.row.RemoteCleanupState == RemoteCleanupAcked && !j.row.Terminal() {
					j.row.LockOutcome = previousOutcome
					j.row.RemoteCleanupState = previousState
					j.remoteCleanupPending = previousPending
					h.hudProofChangedLocked(j)
					h.hudAppendLocked(h.hudIdentityLocked(j))
				}
				h.mu.Unlock()
				h.runningChanged()
			}
			return nil, err
		}
		if !terminal {
			return nil, nil
		}
		f := h.lockFinish(row)
		return &f, nil
	}
	h.mu.Unlock()
	if sawDomain {
		// A retained row owns this domain under another profile/lane: the
		// caller must not mistake the mismatch for a successful running-row
		// commit (nil finish, nil error) or attribute the fence to it. An
		// absent domain stays nil,nil (external/unknown domains).
		return nil, errRemoteLockFenceMismatch
	}
	return nil, nil
}
