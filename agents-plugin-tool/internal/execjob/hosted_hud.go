package execjob

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// The dashboard's job HUD reads and stops a conversation's own jobs through
// the methods here. Every one reads memory only: the summary list, the
// offset output read and the stop's marker never touch a file (the stop's one
// durable write is the row save stop already makes).

// Outcomes of a user stop's notice to the owner, as the HUD shows them.
const (
	// StopNoticeNone: no notice was admitted (yet): the job was not stopped
	// by the user, or ended inside its launch call, which reports it itself.
	StopNoticeNone = ""
	// StopNoticeSent: the owner has the notice, or will at its next turn
	// (accepted, deduplicated, or held for a handed-off session).
	StopNoticeSent = "sent"
	// StopNoticeClosed: the owning conversation was closed or reopened since
	// the job's admission, so the notice was dropped for good.
	StopNoticeClosed = "closed"
	// StopNoticeFailed: admission failed; a repeated stop of the job retries.
	StopNoticeFailed = "failed"
	// StopNoticePending: the owner's session was handed over at that moment
	// and held nothing yet (a deferred admission). It is tried again on its
	// own with the completion notices' retry, and a repeated stop tries it
	// at once.
	StopNoticePending = "pending"
)

// HostedOutputLimit bounds one output read: below textreader.MaxReadLimit,
// so a peek's poll stays small.
const HostedOutputLimit = 16 << 10

// HostedSummary is one job as the HUD's list shows it: the row's facts
// without the output tails a view copies, and the in-memory origin and
// stop marker.
type HostedSummary struct {
	ID      string
	Owner   string
	Tool    string
	Command string
	Cwd     string
	State   string
	Error   string
	// Origin is OriginUser for the composer's `!` command, else OriginAgent.
	Origin string
	// Async reports whether the job ran asynchronously (started with
	// async: true or converted past the sync execution window).
	Async    bool
	ExitCode *int
	Signal   *int
	// StartedAt and EndedAt are epoch milliseconds; EndedAt is zero while
	// running.
	StartedAt    int64
	EndedAt      int64
	LastOutputAt int64
	// Written is the combined output's total bytes.
	Written int64
	// StoppedByUser: the user's stop ended it (state stopped). StopNotice is
	// the notice's outcome (StopNotice*), meaningful for an agent's job.
	StoppedByUser bool
	StopNotice    string

	// Lock metadata is copied under h.mu; state and position are enriched
	// from cached projection memory after releasing it.
	LockOutcome                                string
	LockState                                  string
	QueuePosition                              int
	LockLane, LockProfile, LockETA, LockNotice string
	LockExclusive                              bool
	LockPriority                               string
	LockJobBreakaway                           bool
	// LockEnqueuedAt is the cached projection's queue-entry clock (epoch
	// ms) for a running locked job; zero when unknown.
	LockEnqueuedAt int64
	lockDomain     string
}

// Terminal reports whether the job ended.
func (s HostedSummary) Terminal() bool { return s.State != HostedRunning }

// summaryLocked is j's wire summary. h.mu is held.
func (h *Hosted) summaryLocked(j *hostedJob) HostedSummary {
	s := h.hudSummaryLocked(j)
	s.Command = h.shownCommand(j.row)
	s.Error = h.opts.LiveTokens.Mask(s.Error)
	return s
}

// hudSummaryLocked copies comparison fields without joining immutable argv.
// Wire reads add the display command only when they need it. h.mu is held.
func (h *Hosted) hudSummaryLocked(j *hostedJob) HostedSummary {
	row := &j.row
	errorText := row.Error
	switch row.State {
	case HostedTimedOut:
		if errorText == "" {
			errorText = endText(*row)
		}
	}
	origin := OriginAgent
	if j.origin == OriginUser {
		origin = OriginUser
	}
	return HostedSummary{
		ID: row.ID, Owner: row.Owner, Tool: row.Tool, Command: row.Command, Cwd: row.Cwd, State: row.State, Error: errorText,
		Origin: origin, Async: row.Notify, ExitCode: row.ExitCode, Signal: row.Signal, StartedAt: row.StartedAt, EndedAt: row.EndedAt,
		LastOutputAt:  max(j.lastOutputAt, row.StartedAt),
		Written:       j.out.Written(StreamCombined),
		StoppedByUser: j.userStopped && row.State == HostedStopped,
		StopNotice:    j.stopNotice,
		LockOutcome:   row.LockOutcome,
		lockDomain:    row.LockDomain, LockLane: row.LockLane, LockProfile: row.LockProfile, LockETA: row.LockETA, LockNotice: row.LockNotice,
		LockExclusive: row.LockExclusive, LockPriority: row.LockPriority, LockJobBreakaway: row.LockJobBreakaway,
	}
}

func sortHostedSummaries(out []HostedSummary) {
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if x.Terminal() != y.Terminal() {
			return !x.Terminal()
		}
		if !x.Terminal() {
			if x.StartedAt != y.StartedAt {
				return x.StartedAt > y.StartedAt
			}
		} else if x.EndedAt != y.EndedAt {
			return x.EndedAt > y.EndedAt
		}
		return x.ID < y.ID
	})
}

// Jobs returns every job owner owns, for the HUD: the running ones first,
// newest first, then the finished ones, last ended first. Unlike List it is
// not cut at HostedListMax (resident history has a separate byte budget and count ceiling)
// and copies no output tail. A nil h returns none.
func (h *Hosted) Jobs(owner string) []HostedSummary {
	if h == nil || owner == "" {
		return nil
	}
	h.mu.Lock()
	var out []HostedSummary
	for _, j := range h.jobs {
		if j.row.Owner == owner {
			out = append(out, h.summaryLocked(j))
		}
	}
	h.mu.Unlock()
	for i := range out {
		out[i] = h.summaryLockView(out[i])
	}
	sortHostedSummaries(out)
	return out
}

// JobsForOwners returns every job owned by any conversation in owners,
// optionally restricted to originFilter (OriginAgent or OriginUser; empty
// returns both), sorted running-first (newest started first) then finished
// (newest ended first). Memory only; a nil h or empty owners returns none.
func (h *Hosted) JobsForOwners(owners map[string]bool, originFilter string) []HostedSummary {
	if h == nil || len(owners) == 0 {
		return nil
	}
	h.mu.Lock()
	var out []HostedSummary
	for _, j := range h.jobs {
		if !owners[j.row.Owner] {
			continue
		}
		if originFilter != "" {
			origin := OriginAgent
			if j.origin == OriginUser {
				origin = OriginUser
			}
			if origin != originFilter {
				continue
			}
		}
		out = append(out, h.summaryLocked(j))
	}
	h.mu.Unlock()
	for i := range out {
		out[i] = h.summaryLockView(out[i])
	}
	sortHostedSummaries(out)
	return out
}

func (h *Hosted) ownedByAny(owners map[string]bool, originFilter, id string) (*hostedJob, error) {
	if h == nil || len(owners) == 0 || id == "" {
		return nil, ErrExecNotFound
	}
	h.mu.Lock()
	j := h.jobs[id]
	ok := j != nil && owners[j.row.Owner]
	if ok && originFilter != "" {
		origin := OriginAgent
		if j.origin == OriginUser {
			origin = OriginUser
		}
		ok = origin == originFilter
	}
	h.mu.Unlock()
	if !ok {
		return nil, ErrExecNotFound
	}
	return j, nil
}

// HostedOutput is one offset read of a job's merged output.
type HostedOutput struct {
	Job HostedSummary
	// From is the offset the read started at (the one asked for, or Evicted
	// when output before it was dropped); Next is where the following read
	// starts.
	From, Next int64
	// Written and Evicted are the job's total and first retained combined
	// offsets: Gap says output before the asked offset was dropped.
	Written, Evicted int64
	Gap              bool
	Segments         []Segment
}

// ReadOutput reads owner's job id's combined output from offset from, at
// most limit bytes (HostedOutputLimit at most), as stream-attributed runs. An
// offset below Evicted reports a gap; one past Written clamps to it. It
// copies retained memory and does no I/O; another owner's job is not found.
func (h *Hosted) ReadOutput(owner, id string, from int64, limit int) (HostedOutput, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedOutput{}, err
	}
	return h.readJobOutput(j, from, limit), nil
}

// ReadOutputForOwners reads combined output for job id when owned by any
// conversation in owners and matching originFilter (if non-empty).
func (h *Hosted) ReadOutputForOwners(owners map[string]bool, originFilter, id string, from int64, limit int) (HostedOutput, error) {
	j, err := h.ownedByAny(owners, originFilter, id)
	if err != nil {
		return HostedOutput{}, err
	}
	return h.readJobOutput(j, from, limit), nil
}

func (h *Hosted) readJobOutput(j *hostedJob, from int64, limit int) HostedOutput {
	if limit <= 0 || limit > HostedOutputLimit {
		limit = HostedOutputLimit
	}
	from = max(from, 0)
	h.mu.Lock()
	sum := h.summaryLocked(j)
	h.mu.Unlock()
	sum = h.summaryLockView(sum)
	read := j.out.ReadSegments(from, int64(limit), !sum.Terminal())
	return HostedOutput{
		Job: sum, From: read.Start, Next: read.End, Written: read.Written, Evicted: read.Evicted,
		Gap: from < read.Evicted, Segments: read.Segments,
	}
}

// StopByUser is the user's stop of owner's job id (the HUD's Stop): the
// process group ends as exec.stop's does, and a job that this stop ended is
// marked stopped-by-user. The owner is told once, after the end:
//   - an agent's job that already converted to async gets a steered notice
//     (exec:<id>:stopped-by-user), waking an idle agent; a job still inside
//     its launch call gets none, since that call reports the stop itself;
//   - the user's own `!` job gets a receipt in the lead's pending input
//     instead, which wakes nothing.
//
// A job that ended before the stop is never marked and gets no notice (an
// idempotent notice operation). Local locked jobs still recheck containment.
// A job already marked whose notice failed
// is the Retry: the same event ID is admitted again, so it deduplicates if
// the first notice did land. The returned summary carries the outcome.
func (h *Hosted) StopByUser(owner, id string) (HostedSummary, error) {
	j, err := h.owned(owner, id)
	if err != nil {
		return HostedSummary{}, err
	}
	return h.stopJobByUser(j)
}

// StopByUserForOwners is the user's stop of job id when owned by any
// conversation in owners and matching originFilter (if non-empty).
func (h *Hosted) StopByUserForOwners(owners map[string]bool, originFilter, id string) (HostedSummary, error) {
	j, err := h.ownedByAny(owners, originFilter, id)
	if err != nil {
		return HostedSummary{}, err
	}
	return h.stopJobByUser(j)
}

func (h *Hosted) stopJobByUser(j *hostedJob) (HostedSummary, error) {
	h.mu.Lock()
	ended := j.row.Terminal()
	h.mu.Unlock()
	stopErr := h.stop(j, stopByUser)
	if ended {
		h.retryStopNotice(j)
	} else {
		h.noticeStopped(j)
	}
	h.mu.Lock()
	sum := h.summaryLocked(j)
	h.mu.Unlock()
	return h.summaryLockView(sum), stopErr
}

// noticeStopped admits the notice a marked stop owes its owner, once: the
// first call after the marked end admits and records the outcome, every
// later one (the ending goroutine and the stopping caller both call it) finds
// it recorded. A converted job whose id is not published yet is skipped
// here; convert calls it again once it is.
func (h *Hosted) noticeStopped(j *hostedJob) {
	j.noticeMu.Lock()
	defer j.noticeMu.Unlock()
	h.admitStopNoticeLocked(j, StopNoticeNone)
}

// stopNoticeOwedLocked reports whether j's user-stop notice is still owed: the
// stop marked the job and owes a notice, and the outcome is not recorded yet
// (none: its first admission is under way) or is pending (deferred, retried by
// the timer). Pruning keeps such a row. h.mu is held.
func stopNoticeOwedLocked(j *hostedJob) bool {
	return j.userStopped && j.stopOwed && (j.stopNotice == StopNoticeNone || j.stopNotice == StopNoticePending)
}

// retryStopNotice admits a failed or deferred user-stop notice again.
func (h *Hosted) retryStopNotice(j *hostedJob) {
	j.noticeMu.Lock()
	defer j.noticeMu.Unlock()
	h.mu.Lock()
	from := j.stopNotice
	h.mu.Unlock()
	if from != StopNoticeFailed && from != StopNoticePending {
		return
	}
	h.admitStopNoticeLocked(j, from)
}

// admitStopNoticeLocked is noticeStopped with j.noticeMu held: it admits the
// notice while j's outcome is still from (none for the first admission, the
// failed or pending outcome for a retry), so an admission that does not run
// leaves the outcome, and its retry, as it was. The revision moves only when
// the recorded outcome differs from from: a deferred notice tried again and
// deferred again changes nothing the list shows.
func (h *Hosted) admitStopNoticeLocked(j *hostedJob, from string) {
	h.mu.Lock()
	if !j.userStopped || !j.stopOwed || j.stopNotice != from || !h.started || h.closed || j.publishing ||
		(j.origin != OriginUser && j.wakeSuppressed) {
		h.mu.Unlock()
		return
	}
	j.delivering = true
	j.deliveringC = make(chan struct{})
	row, origin := h.rowLocked(j), j.origin
	h.mu.Unlock()
	note := h.opts.Sessions.StopNote(row.Owner)
	var outcome string
	if origin == OriginUser {
		text := h.userStopReceipt(row, j, note)
		if err := h.opts.Sessions.Hand(row.Owner, row.Gen, row.ID, text); err != nil {
			h.logf("stop receipt of %s: %v", row.ID, err)
			outcome = StopNoticeFailed
		} else {
			outcome = StopNoticeSent
		}
	} else {
		text := h.stopNoticeText(row, j, note)
		out, err := h.opts.Sessions.Notify(row.Owner, row.Gen, "exec:"+row.ID+":stopped-by-user", text)
		switch {
		case err != nil:
			h.logf("stop notice of %s: %v", row.ID, err)
			outcome = StopNoticeFailed
		case out == NoticeDropped:
			outcome = StopNoticeClosed
		case out == NoticeDeferred:
			// Nothing was queued: the session was between owners. Tried
			// again on the completion notices' timer, not recorded as sent.
			outcome = StopNoticePending
		default:
			// Accepted, or a duplicate of one that landed: the agent has it.
			outcome = StopNoticeSent
		}
	}
	h.mu.Lock()
	h.finishDeliveringLocked(j)
	if j.origin != OriginUser && j.wakeSuppressed &&
		(outcome == StopNoticePending || outcome == StopNoticeFailed) {
		// A tree stop settled this job while its notice was in flight
		// and nothing was admitted: close the notice instead of
		// leaving the retry that would wake the stopped owner. Mail
		// an accepted admission already delivered stays sent.
		outcome = StopNoticeClosed
		j.stopOwed = false
	}
	j.stopNotice = outcome
	// The first outcome always changes StopNoticeNone, so the existing
	// HUD wake also publishes the release for either origin.
	h.releaseNoticeHoldLocked(j)
	h.hudTouchLocked(j)
	if outcome == StopNoticePending {
		h.scheduleRetryLocked()
	}
	h.mu.Unlock()
	// What the list shows changed; the revision moves once it is recorded.
	if outcome != from {
		h.hudChanged()
	}
	h.pruneBeforeAdmit()
}

// stopNoticeText is the notice of a job the user stopped: the completion
// notice's own format (head, command, output tail, exec.tail pointer) with
// a stopped-by-user line after the command carrying the working directory,
// runtime and output size, then note.
func (h *Hosted) stopNoticeText(row HostedJobRow, j *hostedJob, note string) string {
	return h.noticeBody(fmt.Sprintf("[ws exec] %s %s", row.ID, h.shownEnd(row)), row, j, note)
}

// userStopReceipt is the receipt of the user's own `!` job that the user
// stopped, for the lead's next turn.
func (h *Hosted) userStopReceipt(row HostedJobRow, j *hostedJob, note string) string {
	return h.noticeBody(fmt.Sprintf("[user ran from the dashboard] exec_id %s was stopped by the user", row.ID), row, j, note)
}

// noticeBody renders head, the runtime, the command, the stopped-by-user
// line, the output tail and the exec.tail pointer.
func (h *Hosted) noticeBody(head string, row HostedJobRow, j *hostedJob, note string) string {
	var b strings.Builder
	b.WriteString(head)
	var runtime string
	if row.StartedAt > 0 && row.EndedAt >= row.StartedAt {
		runtime = (time.Duration(row.EndedAt-row.StartedAt) * time.Millisecond).Round(100 * time.Millisecond).String()
		fmt.Fprintf(&b, " after %s", runtime)
	}
	b.WriteString(".\n")
	if cmd := h.shownCommand(row); cmd != "" {
		fmt.Fprintf(&b, "command: %s\n", cmd)
	}
	fmt.Fprintf(&b, "stopped by user: cwd %s", row.Cwd)
	if runtime != "" {
		fmt.Fprintf(&b, "; ran %s", runtime)
	}
	fmt.Fprintf(&b, "; %d bytes of output. %s\n", j.out.Written(StreamCombined), note)
	h.writeOutputTail(&b, j)
	fmt.Fprintf(&b, "Read more with exec.tail (exec_id %s).", row.ID)
	return b.String()
}
