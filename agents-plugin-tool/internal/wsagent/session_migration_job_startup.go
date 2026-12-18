package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// validateSessionMigrationJobIdentity checks the persisted row fields a
// recovery path relies on before any reservation, key use, or inference.
// requireKey enforces the pre-allocated destination key invariant for rows
// that still have to publish.
func validateSessionMigrationJobIdentity(row wsmeta.SessionMigrationJob, requireKey bool) error {
	if !wsdashboard.ValidReplyID(row.SourceReplyID) || !wsdashboard.ValidReplyID(row.TargetReplyID) ||
		row.SourceReplyID == row.TargetReplyID {
		return errors.New("session migration job recovery identity is invalid")
	}
	mode := wsdashboard.SessionMigrationMode(row.Mode)
	if mode != wsdashboard.MigrationClone && mode != wsdashboard.MigrationMove {
		return fmt.Errorf("unsupported session migration job mode %q", row.Mode)
	}
	if row.TargetRoot == "" || !filepathIsAbsClean(row.TargetRoot) {
		return fmt.Errorf("session migration job target root %q is invalid", row.TargetRoot)
	}
	if row.RestartResumeCount < 0 {
		return fmt.Errorf("session migration job restart count %d is invalid", row.RestartResumeCount)
	}
	if requireKey {
		if strings.TrimSpace(row.TargetKey) == "" || wsmailboxReplyID(row.TargetKey) != row.TargetReplyID {
			return errors.New("session migration job pre-allocated key is invalid")
		}
	}
	return nil
}

// reconcileSessionMigrationJobsAtStart loads a bounded active job metadata
// page and settles each row before any conversation is admitted. Resumable
// jobs install their source reservation here (and their Move hold when the
// source conversation starts); publishing rows use the record-level clone/Move
// recovery already performed by reconcileSessionMigrationsAtStart.
func (r *Runner) reconcileSessionMigrationJobsAtStart(all []Record, index map[string]*Record, tombs map[string]wsmeta.SessionRedirect, unknown map[string]bool) {
	if r == nil || r.meta == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
	rows, err := r.meta.ActiveSessionMigrationJobs(ctx, migrationJobLoadLimit)
	cancel()
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent: startup: read active session migration jobs: %v\n", err)
		return
	}
	for _, row := range rows {
		if r.stopping.Load() {
			return
		}
		if unknown[row.SourceReplyID] || unknown[row.TargetReplyID] {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: defer migration job %s for unresolved identity\n", row.SourceReplyID, row.JobID)
			continue
		}
		rowCtx, rowCancel := context.WithTimeout(context.Background(), migrationStartupTimeout)
		switch row.Phase {
		case wsmeta.SessionMigrationPhasePublishing:
			if err := validateSessionMigrationJobIdentity(row, false); err != nil {
				r.abortStartupMigrationJobRow(rowCtx, row, err)
				rowCancel()
				continue
			}
			r.recoverStartupPublishingJob(rowCtx, row, index, tombs, unknown)
		case wsmeta.SessionMigrationPhasePreparing, wsmeta.SessionMigrationPhaseSummarizing:
			if err := validateSessionMigrationJobIdentity(row, true); err != nil {
				r.abortStartupMigrationJobRow(rowCtx, row, err)
				rowCancel()
				continue
			}
			r.rehydrateStartupMigrationJob(rowCtx, row, index, tombs, unknown)
		default:
			r.abortStartupMigrationJobRow(rowCtx, row, fmt.Errorf("unsupported session migration job phase %q", row.Phase))
		}
		rowCancel()
	}
}

// abortStartupMigrationJobRow transitions one malformed or unsupported active
// row to failed so it can never be resumed or block future admission.
func (r *Runner) abortStartupMigrationJobRow(ctx context.Context, row wsmeta.SessionMigrationJob, cause error) {
	if r.stopping.Load() {
		return
	}
	if !r.transitionStartupJobRow(ctx, row, wsmeta.SessionMigrationPhaseFailed, false) {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: abort malformed migration job %s: %v\n", row.SourceReplyID, row.JobID, cause)
		return
	}
	fmt.Fprintf(r.opts.Log, "agent %s: startup: aborted malformed migration job %s: %v\n", row.SourceReplyID, row.JobID, cause)
}

func (r *Runner) transitionStartupJobRow(ctx context.Context, row wsmeta.SessionMigrationJob, to string, fallback bool) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	changed, err := r.meta.TransitionSessionMigrationJob(ctx, row.JobID, row.Phase, to, fallback)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: transition migration job %s to %s: %v\n", row.SourceReplyID, row.JobID, to, err)
		return false
	}
	if !changed {
		return false
	}
	r.markMigrationRowTerminalView(row, to, fallback)
	return true
}

// recoverStartupPublishingJob uses existing record/tombstone recovery rather
// than re-running LLM inference. A committed destination completes the row;
// any partial or abandoned destination fails it cleanly.
func (r *Runner) recoverStartupPublishingJob(ctx context.Context, row wsmeta.SessionMigrationJob, index map[string]*Record, tombs map[string]wsmeta.SessionRedirect, unknown map[string]bool) {
	committed, err := r.startupPublishingJobCommitted(ctx, row, index, tombs)
	if err != nil {
		unknown[row.SourceReplyID], unknown[row.TargetReplyID] = true, true
		fmt.Fprintf(r.opts.Log, "agent %s: startup: verify publishing migration job %s: %v\n", row.SourceReplyID, row.JobID, err)
		return
	}
	if committed {
		if !r.transitionStartupJobRow(ctx, row, wsmeta.SessionMigrationPhaseCompleted, row.Fallback) {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: could not complete committed migration job %s\n", row.SourceReplyID, row.JobID)
		}
		return
	}
	if !r.transitionStartupJobRow(ctx, row, wsmeta.SessionMigrationPhaseFailed, row.Fallback) {
		fmt.Fprintf(r.opts.Log, "agent %s: startup: could not fail uncommitted publishing migration job %s\n", row.SourceReplyID, row.JobID)
	}
}

// rehydrateStartupMigrationJob restores the frozen snapshot job for a row
// that never reached publication. A destination that already exists is a
// partial pre-copy crash: existing startup reconciliation has closed any
// abandoned Move destination, so the job is settled instead of resumed.
func (r *Runner) rehydrateStartupMigrationJob(ctx context.Context, row wsmeta.SessionMigrationJob, index map[string]*Record, tombs map[string]wsmeta.SessionRedirect, unknown map[string]bool) {
	present, err := r.startupMigrationDestinationPresent(ctx, row, index)
	if err != nil {
		unknown[row.SourceReplyID] = true
		fmt.Fprintf(r.opts.Log, "agent %s: startup: inspect migration destination %s: %v\n", row.SourceReplyID, row.TargetReplyID, err)
		return
	}
	if present {
		committed, err := r.startupPublishingJobCommitted(ctx, row, index, tombs)
		if err != nil {
			unknown[row.SourceReplyID], unknown[row.TargetReplyID] = true, true
			fmt.Fprintf(r.opts.Log, "agent %s: startup: verify migration destination %s: %v\n", row.SourceReplyID, row.TargetReplyID, err)
			return
		}
		to := wsmeta.SessionMigrationPhaseFailed
		if committed {
			to = wsmeta.SessionMigrationPhaseCompleted
		}
		if !r.transitionStartupJobRow(ctx, row, to, row.Fallback) {
			fmt.Fprintf(r.opts.Log, "agent %s: startup: settle migration job %s with existing destination %s\n", row.SourceReplyID, row.JobID, row.TargetReplyID)
		}
		return
	}
	job, found, err := r.RehydrateSessionMigrationJob(ctx, row.JobID, nil)
	if err != nil {
		if !found {
			unknown[row.SourceReplyID] = true
		}
		fmt.Fprintf(r.opts.Log, "agent %s: startup: rehydrate migration job %s: %v\n", row.SourceReplyID, row.JobID, err)
		return
	}
	if job == nil {
		return
	}
}

func (r *Runner) startupMigrationDestinationPresent(ctx context.Context, row wsmeta.SessionMigrationJob, index map[string]*Record) (bool, error) {
	if index[row.TargetReplyID] != nil {
		return true, nil
	}
	stored, err := r.storedMigrationRecord(row.TargetReplyID)
	if err != nil {
		return false, err
	}
	if stored != nil {
		return true, nil
	}
	_, err = os.Lstat(wsdashboard.SessionDir(r.opts.Dir, row.TargetReplyID))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// startupPublishingJobCommitted reports whether the destination record and,
// for Move, source retirement prove the migration committed before the crash.
func (r *Runner) startupPublishingJobCommitted(ctx context.Context, row wsmeta.SessionMigrationJob, index map[string]*Record, tombs map[string]wsmeta.SessionRedirect) (bool, error) {
	dst := index[row.TargetReplyID]
	if dst == nil {
		var err error
		dst, err = r.storedMigrationRecord(row.TargetReplyID)
		if err != nil {
			return false, err
		}
	}
	if dst == nil || dst.cloneStaged || dst.ClosedAt != "" || dst.handedOff() {
		return false, nil
	}
	if row.TargetKey != "" && dst.WSKey != row.TargetKey {
		return false, nil
	}
	notice := dst.MigrationNotice
	if notice != nil && (notice.SourceReplyID != row.SourceReplyID || notice.Mode != row.Mode) {
		return false, nil
	}
	if notice == nil && row.TargetKey == "" {
		return false, nil
	}
	if row.Mode == string(wsdashboard.MigrationClone) {
		return true, nil
	}
	src := index[row.SourceReplyID]
	if src == nil {
		var err error
		src, err = r.storedMigrationRecord(row.SourceReplyID)
		if err != nil {
			return false, err
		}
	}
	tomb, hasTomb := tombs[row.SourceReplyID]
	retired := hasTomb && tomb.TargetReplyID == row.TargetReplyID
	if src != nil && src.RetiredNonRecoverable && src.RedirectTo == row.TargetReplyID {
		retired = true
	}
	return retired, nil
}

// migrationJobSourceLifecycle rechecks the source's open, top-level hosted
// lead identity before resumed inference or retirement. Ordinary source turns
// and compactions remain allowed, matching Clone's frozen-boundary contract.
func (r *Runner) migrationJobSourceLifecycle(c *conv) error {
	if c == nil {
		return errors.New("source conversation unavailable during migration recovery")
	}
	var err error
	if !c.do(func() { err = c.migrationCloneLifecycle(nil) }) {
		if r.RetiredByMove(c.id) {
			return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationRetired}
		}
		return errClosed
	}
	return err
}

// migrationReplaySettledChan returns the one-shot signal for a restored Move
// source actor's replay completion, creating it if no startup binding did.
func (r *Runner) migrationReplaySettledChan(c *conv) <-chan struct{} {
	if r == nil || c == nil {
		return nil
	}
	r.migrationReplayMu.Lock()
	defer r.migrationReplayMu.Unlock()
	if r.migrationReplaySettled == nil {
		r.migrationReplaySettled = map[*conv]chan struct{}{}
	}
	ch := r.migrationReplaySettled[c]
	if ch == nil {
		ch = make(chan struct{})
		r.migrationReplaySettled[c] = ch
	}
	return ch
}

// signalMigrationReplaySettled closes the actor's replay signal once. A closed
// channel stays in the map so a reader that arrives after settlement sees it.
func (r *Runner) signalMigrationReplaySettled(c *conv) {
	if r == nil || c == nil {
		return
	}
	r.migrationReplayMu.Lock()
	if ch := r.migrationReplaySettled[c]; ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	r.migrationReplayMu.Unlock()
}

func (r *Runner) forgetMigrationReplaySettled(c *conv) {
	if r == nil || c == nil {
		return
	}
	r.migrationReplayMu.Lock()
	delete(r.migrationReplaySettled, c)
	r.migrationReplayMu.Unlock()
}

// bindStartupMigrationSource associates a started source conversation with its
// rehydrated job before resumed work is launched. The Move hold itself was
// installed when the conversation actor was constructed. Clone keeps the
// immediate actor baseline; Move defers its baseline and eligibility until the
// restored actor's replay settles so quiet historical turns cannot look like
// post-admission activity.
func (r *Runner) bindStartupMigrationSource(id string, c *conv) {
	if r == nil || c == nil {
		return
	}
	r.migrationJobsMu.Lock()
	job := r.migrationJobsBySource[id]
	r.migrationJobsMu.Unlock()
	if job == nil {
		return
	}
	// Publication needs the new actor identity and process-local counters.
	// Persisted continuity still fences work done before the restart.
	snap := c.migrationTurnSnapNow()
	job.mu.Lock()
	if job.sourceConv == nil {
		job.sourceConv = c
		if job.mode != wsdashboard.MigrationMove {
			job.turnSnap = snap
		}
	}
	mode := job.mode
	job.mu.Unlock()
	if mode == wsdashboard.MigrationMove {
		c.migrationHold.Store(true)
		r.migrationReplaySettledChan(c)
		var replaying bool
		ran := c.do(func() { replaying = c.replaying })
		if !ran || !replaying {
			r.signalMigrationReplaySettled(c)
		}
	}
}

// startStartupMigrationJobs launches every rehydrated job after all startup
// conversations exist. Preflight eligibility/continuity failures abort cleanly;
// inference itself runs asynchronously and never blocks startup.
func (r *Runner) startStartupMigrationJobs() {
	if r == nil || r.meta == nil {
		return
	}
	r.migrationJobsMu.Lock()
	jobs := make([]*sessionMigrationJob, 0, len(r.migrationJobs))
	for _, job := range r.migrationJobs {
		jobs = append(jobs, job)
	}
	r.migrationJobsMu.Unlock()
	slices.SortFunc(jobs, func(a, b *sessionMigrationJob) int {
		if a.jobID < b.jobID {
			return -1
		}
		if a.jobID > b.jobID {
			return 1
		}
		return 0
	})
	for _, job := range jobs {
		if r.stopping.Load() {
			return
		}
		job.mu.Lock()
		pending := job.rehydrated && !job.started
		if pending {
			job.rehydrated = false
		}
		job.mu.Unlock()
		if !pending {
			continue
		}
		r.launchStartupMigrationJob(job)
	}
}

func (r *Runner) launchStartupMigrationJob(job *sessionMigrationJob) {
	if r.stopping.Load() {
		return
	}
	job.mu.Lock()
	srcConv := job.sourceConv
	mode := job.mode
	continuity := job.continuity
	job.mu.Unlock()
	if srcConv == nil {
		srcConv = r.resident(job.sourceID)
		if srcConv != nil {
			r.bindStartupMigrationSource(job.sourceID, srcConv)
		}
	}
	if srcConv == nil {
		if r.stopping.Load() {
			return
		}
		r.failStartupMigrationJob(job, errors.New("source conversation unavailable during migration recovery"))
		return
	}
	if mode == wsdashboard.MigrationMove {
		// Keep the pre-replay durable continuity guard, then defer the
		// restored baseline, lifecycle eligibility and post-replay continuity
		// check until the actor's replay has settled. The wait runs off the
		// startup path and never blocks inference or new input.
		if err := r.verifyMigrationContinuityValue(srcConv, continuity); err != nil {
			if r.stopping.Load() || job.isCanceled() {
				return
			}
			r.failStartupMigrationJob(job, err)
			return
		}
		r.startStartupMoveAfterReplay(job, srcConv)
		return
	}
	if err := r.migrationJobSourceLifecycle(srcConv); err != nil {
		if r.stopping.Load() || job.isCanceled() {
			return
		}
		r.failStartupMigrationJob(job, err)
		return
	}
	r.resumeStartupMigrationJob(job)
}

// startStartupMoveAfterReplay registers the replay wait on the migration
// waitgroup under migrationJobsMu, keeping Close's Wait free of Add races.
func (r *Runner) startStartupMoveAfterReplay(job *sessionMigrationJob, srcConv *conv) {
	r.migrationJobsMu.Lock()
	if r.migrationJobsShutdown || r.stopping.Load() || job.isCanceled() || job.isTerminal() {
		r.migrationJobsMu.Unlock()
		return
	}
	r.migrationJobWG.Add(1)
	r.migrationJobsMu.Unlock()
	go func() {
		defer r.migrationJobWG.Done()
		r.resumeStartupMoveAfterReplay(job, srcConv)
	}()
}

func (r *Runner) resumeStartupMoveAfterReplay(job *sessionMigrationJob, srcConv *conv) {
	if settled := r.migrationReplaySettledChan(srcConv); settled != nil {
		select {
		case <-settled:
		case <-job.ctx.Done():
			return
		case <-r.quit:
			return
		}
	}
	if r.stopping.Load() || job.isCanceled() || job.isTerminal() {
		return
	}
	var snap migrationTurnSnap
	if !srcConv.do(func() { snap = srcConv.migrationTurnSnapNow() }) {
		if r.stopping.Load() || job.isCanceled() || job.isTerminal() {
			return
		}
		r.failStartupMigrationJob(job, errors.New("source conversation unavailable during migration recovery"))
		return
	}
	if r.stopping.Load() || job.isCanceled() || job.isTerminal() {
		return
	}
	job.mu.Lock()
	if job.sourceConv == nil {
		job.sourceConv = srcConv
	}
	job.turnSnap = snap
	continuity := job.continuity
	job.mu.Unlock()
	if err := r.migrationJobSourceLifecycle(srcConv); err != nil {
		if r.stopping.Load() || job.isCanceled() {
			return
		}
		r.failStartupMigrationJob(job, err)
		return
	}
	if err := r.verifyMigrationContinuityValue(srcConv, continuity); err != nil {
		if r.stopping.Load() || job.isCanceled() {
			return
		}
		r.failStartupMigrationJob(job, err)
		return
	}
	r.resumeStartupMigrationJob(job)
}

func (r *Runner) resumeStartupMigrationJob(job *sessionMigrationJob) {
	if err := r.ResumeSessionMigrationJobWithSnapshot(context.Background(), job, migrationRestartResumeMaxAttempts); err != nil {
		if errors.Is(err, errMigrationJobShutdown) || r.stopping.Load() || job.isCanceled() || job.isTerminal() {
			return
		}
		job.mu.Lock()
		started := job.started
		job.mu.Unlock()
		if started {
			return
		}
		r.failStartupMigrationJob(job, err)
	}
}

func (r *Runner) failStartupMigrationJob(job *sessionMigrationJob, cause error) {
	if job == nil || job.isCanceled() || job.isTerminal() {
		return
	}
	r.failSessionMigrationJob(job, cause, true)
}
