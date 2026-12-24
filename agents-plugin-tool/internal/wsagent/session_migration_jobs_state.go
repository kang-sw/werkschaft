package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// transitionJob persists one active phase transition and updates the RAM
// projection. The caller must hold job.opMu.
func (r *Runner) transitionJobPhaseLocked(job *sessionMigrationJob, to string, fallback bool) (bool, error) {
	job.mu.Lock()
	from := job.phase
	if job.canceled || job.terminal {
		job.mu.Unlock()
		return false, errMigrationJobCanceled
	}
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, to, fallback)
	if err != nil || !changed {
		return false, err
	}
	job.mu.Lock()
	job.phase = to
	if fallback {
		job.fallback = true
	}
	terminal := to == wsmeta.SessionMigrationPhaseCompleted || to == wsmeta.SessionMigrationPhaseFailed || to == wsmeta.SessionMigrationPhaseCanceled
	if terminal {
		job.terminal = true
		job.clearTerminalEvidenceLocked()
	}
	job.mu.Unlock()
	if terminal {
		r.recordJobView(job, true)
	} else {
		r.recordJobView(job, false)
	}
	return true, nil
}

func (r *Runner) beginJobSummarizing(job *sessionMigrationJob) error {
	job.opMu.Lock()
	defer job.opMu.Unlock()
	if job.isCanceled() {
		return errMigrationJobCanceled
	}
	if job.isTerminal() {
		return nil
	}
	if r.stopping.Load() || job.ctx.Err() != nil {
		return errMigrationJobShutdown
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	to := wsmeta.SessionMigrationPhaseSummarizing
	if from == to {
		return nil
	}
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, to, false)
	if err != nil {
		return err
	}
	if !changed {
		if job.isCanceled() {
			return errMigrationJobCanceled
		}
		return errors.New("session migration job could not enter summarizing")
	}
	job.mu.Lock()
	job.phase = to
	job.mu.Unlock()
	r.recordJobView(job, false)
	return nil
}

// beginJobPublishing durably fences the publishing phase and returns the held
// publication lock. Cancellation waits on this lock, so a late cancel can
// never interleave with the atomic retirement/publication.
func (r *Runner) beginJobPublishing(job *sessionMigrationJob, fallback bool) (func(), error) {
	job.opMu.Lock()
	if err := job.checkActive(); err != nil {
		job.opMu.Unlock()
		return nil, err
	}
	if job.isCanceled() {
		job.opMu.Unlock()
		return nil, errMigrationJobCanceled
	}
	if r.stopping.Load() || job.ctx.Err() != nil {
		job.opMu.Unlock()
		return nil, errMigrationJobShutdown
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, wsmeta.SessionMigrationPhasePublishing, fallback)
	if err != nil {
		job.opMu.Unlock()
		return nil, err
	}
	if !changed {
		job.opMu.Unlock()
		return nil, errMigrationJobCanceled
	}
	job.mu.Lock()
	job.phase = wsmeta.SessionMigrationPhasePublishing
	if fallback {
		job.fallback = true
	}
	job.mu.Unlock()
	r.recordJobView(job, false)
	return func() { job.opMu.Unlock() }, nil
}

// finishJobPublishingLocked records the terminal outcome while the publication
// lock is held. recovery leaves the row in publishing for startup recovery.
func (r *Runner) finishJobPublishingLocked(job *sessionMigrationJob, completed, fallback bool, recovery bool) {
	job.mu.Lock()
	skip := job.canceled || job.terminal
	job.mu.Unlock()
	if skip {
		return
	}
	if recovery {
		job.mu.Lock()
		if fallback {
			job.fallback = true
		}
		job.mu.Unlock()
		return
	}
	to := wsmeta.SessionMigrationPhaseFailed
	if completed {
		to = wsmeta.SessionMigrationPhaseCompleted
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, to, fallback)
	if err != nil {
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent: session migration job %s transition %s: %v\n", job.jobID, to, err)
		}
		return
	}
	if !changed {
		return
	}
	job.mu.Lock()
	job.phase = to
	job.terminal = true
	job.clearTerminalEvidenceLocked()
	if fallback {
		job.fallback = true
	}
	job.mu.Unlock()
	r.recordJobView(job, true)
}

func (r *Runner) cancelSessionMigrationJob(job *sessionMigrationJob, reason string) error {
	job.opMu.Lock()
	defer job.opMu.Unlock()
	if job.isCanceled() || job.isTerminal() {
		return nil
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, wsmeta.SessionMigrationPhaseCanceled, false)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	job.mu.Lock()
	job.phase = wsmeta.SessionMigrationPhaseCanceled
	job.canceled = true
	job.terminal = true
	job.clearTerminalEvidenceLocked()
	job.mu.Unlock()
	job.cancel()
	r.releaseJobSourceLocked(job)
	r.recordJobView(job, true)
	return nil
}

// releaseJobSourceLocked releases the source migration hold and reservation.
// Cancellation calls it only after the durable canceled CAS.
func (r *Runner) releaseJobSourceLocked(job *sessionMigrationJob) {
	r.releaseJobSourceOwned(job, true)
}

// CancelSessionMigration durably cancels an active job, releases its source
// hold/reservation, and wakes rail views. Explicit cancellation never leaves a
// late fold/copy/publication able to publish.
func (r *Runner) CancelSessionMigration(jobID string) error {
	if r == nil {
		return nil
	}
	r.migrationJobsMu.Lock()
	job := r.migrationJobs[jobID]
	r.migrationJobsMu.Unlock()
	if job == nil {
		return nil
	}
	job.mu.Lock()
	admitting := job.admitting
	ready := job.ready
	job.mu.Unlock()
	if admitting {
		<-ready
		return r.CancelSessionMigration(jobID)
	}
	return r.cancelSessionMigrationJob(job, "explicit cancel")
}

// CancelSessionMigrationForSource cancels the active job for sourceReplyID.
func (r *Runner) CancelSessionMigrationForSource(sourceReplyID string) error {
	if r == nil {
		return nil
	}
	r.migrationJobsMu.Lock()
	job := r.migrationJobsBySource[strings.TrimSpace(sourceReplyID)]
	r.migrationJobsMu.Unlock()
	if job == nil {
		return nil
	}
	job.mu.Lock()
	admitting := job.admitting
	ready := job.ready
	job.mu.Unlock()
	if admitting {
		<-ready
		return r.CancelSessionMigrationForSource(sourceReplyID)
	}
	return r.cancelSessionMigrationJob(job, "explicit cancel")
}

// cancelSessionMigrationJobsForShutdown stops active inference without writing
// a terminal cancellation fence; the durable rows remain resumable.
func (r *Runner) cancelSessionMigrationJobsForShutdown() {
	if r == nil {
		return
	}
	r.migrationJobsMu.Lock()
	r.migrationJobsShutdown = true
	jobs := make([]*sessionMigrationJob, 0, len(r.migrationJobs))
	for _, j := range r.migrationJobs {
		jobs = append(jobs, j)
	}
	r.migrationJobsMu.Unlock()
	for _, j := range jobs {
		j.cancel()
	}
}

func (r *Runner) shutdownSessionMigrationJobs() {
	r.cancelSessionMigrationJobsForShutdown()
	r.migrationJobWG.Wait()
}

func (r *Runner) failSessionMigrationJob(job *sessionMigrationJob, cause error, releaseSource bool) {
	job.opMu.Lock()
	if job.isTerminal() || job.isCanceled() {
		job.opMu.Unlock()
		return
	}
	job.mu.Lock()
	from := job.phase
	job.mu.Unlock()
	changed, err := r.meta.TransitionSessionMigrationJob(context.Background(), job.jobID, from, wsmeta.SessionMigrationPhaseFailed, false)
	if err == nil && changed {
		job.mu.Lock()
		job.phase = wsmeta.SessionMigrationPhaseFailed
		job.terminal = true
		job.clearTerminalEvidenceLocked()
		job.mu.Unlock()
		r.recordJobView(job, true)
	}
	job.opMu.Unlock()
	job.cancel()
	if releaseSource {
		r.releaseJobSourceLocked(job)
	}
	if r.opts.Log != nil && cause != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: session migration job %s failed: %v\n", job.sourceID, job.jobID, cause)
	}
}

func (r *Runner) runSessionMigrationJob(job *sessionMigrationJob) {
	if err := r.beginJobSummarizing(job); err != nil {
		if errors.Is(err, errMigrationJobCanceled) || job.isCanceled() {
			return
		}
		if errors.Is(err, errMigrationJobShutdown) || r.stopping.Load() || job.ctx.Err() != nil {
			return
		}
		r.failSessionMigrationJob(job, err, true)
		return
	}
	if job.isCanceled() || job.isTerminal() {
		return
	}
	if job.mode == wsdashboard.MigrationMove {
		if err := r.verifyJobMoveContinuity(job); err != nil {
			if job.isCanceled() {
				return
			}
			if r.stopping.Load() || job.ctx.Err() != nil {
				return
			}
			r.failSessionMigrationJob(job, err, true)
			return
		}
	}
	job.mu.Lock()
	frozen := job.snapshot
	forced := job.forcedMechanical
	srcConv := job.sourceConv
	turnSnap := job.turnSnap
	srcLabel := job.label
	continuity := job.continuity
	preallocatedKey := job.preallocatedKey
	if preallocatedKey == "" {
		preallocatedKey = job.targetKey
	}
	job.mu.Unlock()
	if srcConv == nil {
		srcConv = r.resident(job.sourceID)
		if srcConv != nil {
			job.mu.Lock()
			job.sourceConv = srcConv
			if job.turnSnap.source == nil {
				job.turnSnap = srcConv.migrationTurnSnapNow()
			}
			turnSnap = job.turnSnap
			job.mu.Unlock()
		}
	}
	if frozen == nil {
		r.failSessionMigrationJob(job, errors.New("migration job snapshot is missing"), true)
		return
	}
	if err := r.migrationJobSourceLifecycle(srcConv); err != nil {
		if job.isCanceled() {
			return
		}
		if r.stopping.Load() || job.ctx.Err() != nil {
			return
		}
		r.failSessionMigrationJob(job, err, true)
		return
	}
	checkpoint, fallback, err := r.foldMigration(job.ctx, frozen, forced)
	job.releaseSnapshot()
	if err != nil {
		if job.isCanceled() {
			return
		}
		if r.stopping.Load() || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && job.ctx.Err() != nil {
			return // shutdown leaves the job resumable
		}
		r.failSessionMigrationJob(job, err, true)
		return
	}
	if job.isCanceled() {
		return
	}
	if r.stopping.Load() || job.ctx.Err() != nil {
		return
	}
	if srcConv == nil {
		r.failSessionMigrationJob(job, errors.New("migration job source conversation is missing"), true)
		return
	}
	// Keep only the cloned source record for publication; the full frozen
	// snapshot evidence is no longer retained through copy/publication.
	srcRec := cloneMigrationRecord(frozen.Source)
	frozen = nil
	outcome, err := r.publishSessionMigration(job.ctx, migrationPublishInput{
		sourceID: job.sourceID, mode: job.mode, targetRoot: job.targetRoot,
		srcConv: srcConv, srcRec: srcRec, checkpoint: checkpoint,
		fallback: fallback, preallocatedKey: preallocatedKey,
		turnSnap: turnSnap, srcLabel: srcLabel,
		job: job, continuity: continuity, verifyContinuity: job.mode == wsdashboard.MigrationMove,
	})
	if job.isCanceled() {
		return
	}
	if err != nil && (r.stopping.Load() || job.ctx.Err() != nil) && !outcome.Committed {
		// Shutdown before publication: destination rolled back, job row and
		// snapshot remain resumable; keep the source hold for restart.
		return
	}
	if err != nil && r.opts.Log != nil {
		var refusal *wsdashboard.SessionMigrationRefusal
		if errors.As(err, &refusal) {
			fmt.Fprintf(r.opts.Log, "agent %s: session migration job %s publish refusal: ineligible=%s blockers=%+v\n", job.sourceID, job.jobID, refusal.Ineligible, refusal.Blockers)
		} else {
			fmt.Fprintf(r.opts.Log, "agent %s: session migration job %s publish: %v\n", job.sourceID, job.jobID, err)
		}
	}
	recovery := outcome.RecoveryPending || (outcome.DestinationID != "" && r.migrationRecoveryPending(outcome.DestinationID))
	job.opMu.Lock()
	r.finishJobPublishingLocked(job, err == nil && outcome.Committed, fallback, recovery)
	job.opMu.Unlock()
	if recovery {
		if outcome.Committed && outcome.SourceRetired {
			r.releaseJobSourceOwned(job, false)
		}
		return
	}
	if outcome.Committed {
		r.releaseJobSourceOwned(job, !outcome.SourceRetired)
		return
	}
	r.releaseJobSourceLocked(job)
}

func (c *conv) migrationTurnSnapNow() migrationTurnSnap {
	if c == nil {
		return migrationTurnSnap{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.migrationTurnSnapLocked()
}

func (r *Runner) verifyJobMoveContinuity(job *sessionMigrationJob) error {
	job.mu.Lock()
	c := job.sourceConv
	continuity := job.continuity
	var frozenPreRouter bool
	var haveSnapshot bool
	if job.snapshot != nil {
		frozenPreRouter = job.snapshot.Source.UserMessagePreRouter
		haveSnapshot = true
	}
	job.mu.Unlock()
	if c == nil || !haveSnapshot {
		return errors.New("source continuity evidence unavailable")
	}
	if err := migrationPreRouterRefusal(frozenPreRouter, c.record().UserMessagePreRouter); err != nil {
		return err
	}
	return r.verifyMigrationContinuityValue(c, continuity)
}

// RehydrateSessionMigrationJob is the reusable restart seam: it installs a
// persisted unfinished job and, for Move, the source hold before startup kicks
// conversations. It loads the persisted frozen snapshot/continuity without
// starting inference. The restart leaf calls this before starting source work,
// then compares continuity and invokes ResumeSessionMigrationJobWithSnapshot.
func (r *Runner) RehydrateSessionMigrationJob(ctx context.Context, jobID string, sourceConv *conv) (*sessionMigrationJob, bool, error) {
	if r == nil || r.meta == nil {
		return nil, false, errors.New("session migration jobs require the durable metadata store")
	}
	row, found, err := r.meta.SessionMigrationJob(ctx, jobID)
	if err != nil || !found {
		return nil, found, err
	}
	if migrationPhaseTerminal(row.Phase) {
		return nil, false, nil
	}
	if row.Phase == wsmeta.SessionMigrationPhasePublishing {
		// Publishing/committed recovery uses the existing clone/Move startup
		// fencing rather than a fresh LLM resume.
		return nil, true, nil
	}
	failRow := func(err error) (*sessionMigrationJob, bool, error) {
		if changed, terr := r.meta.TransitionSessionMigrationJob(ctx, row.JobID, row.Phase, wsmeta.SessionMigrationPhaseFailed, false); terr == nil && changed {
			r.markMigrationRowTerminalView(row, wsmeta.SessionMigrationPhaseFailed, false)
		}
		return nil, true, err
	}
	if row.Phase != wsmeta.SessionMigrationPhasePreparing && row.Phase != wsmeta.SessionMigrationPhaseSummarizing {
		return failRow(fmt.Errorf("unsupported session migration job phase %q", row.Phase))
	}
	if err := validateSessionMigrationJobIdentity(row, true); err != nil {
		return failRow(err)
	}
	mode := wsdashboard.SessionMigrationMode(row.Mode)
	frozen, err := decodeMigrationSnapshot(row.Snapshot)
	if err != nil {
		return failRow(err)
	}
	if frozen.Source.ReplyID != row.SourceReplyID {
		return failRow(errors.New("session migration snapshot source identity does not match job row"))
	}
	var continuity migrationContinuity
	if mode == wsdashboard.MigrationMove {
		continuity, err = decodeMigrationContinuity(row.Continuity)
		if err != nil {
			return failRow(err)
		}
		if continuity.SourceReplyID != row.SourceReplyID || continuity.SourceWSKey != frozen.Source.WSKey ||
			continuity.SourceRoot != frozen.Source.Root {
			return failRow(errors.New("session migration continuity identity does not match job row"))
		}
	}
	if sourceConv == nil {
		sourceConv = r.resident(row.SourceReplyID)
	}
	if sourceConv != nil {
		if sourceConv.id != row.SourceReplyID {
			return failRow(errors.New("source conversation identity changed during migration recovery"))
		}
		rec := sourceConv.record()
		if rec.ReplyID != row.SourceReplyID || rec.WSKey != frozen.Source.WSKey || rec.Root != frozen.Source.Root {
			return failRow(errors.New("source conversation identity changed during migration recovery"))
		}
	}
	job := newSessionMigrationJob(r, row.SourceReplyID, mode, row.TargetRoot)
	job.jobID = row.JobID
	job.targetID = row.TargetReplyID
	job.targetKey = row.TargetKey
	job.preallocatedKey = row.TargetKey
	job.label = row.Label
	job.phase = row.Phase
	job.restartResumeCount = row.RestartResumeCount
	job.fallback = row.Fallback
	job.continuity = continuity
	job.snapshot = frozen
	job.forcedMechanical = row.RestartResumeCount >= migrationRestartResumeMaxAttempts
	job.rehydrated = true
	if r.opts.LeadKeys != nil {
		if canonical, err := r.opts.LeadKeys.LeadRoot(row.TargetRoot); err == nil {
			job.canonicalRoot = canonical
		}
	}

	_, releaseAdmission := r.lockMigrationInputAdmission(row.SourceReplyID)
	gateHeld := true
	releaseGate := func() {
		if gateHeld {
			gateHeld = false
			releaseAdmission()
		}
	}
	defer releaseGate()
	if r.stopping.Load() {
		return nil, true, errMigrationJobShutdown
	}
	r.migrationJobsMu.Lock()
	shutting := r.migrationJobsShutdown
	r.migrationJobsMu.Unlock()
	if shutting {
		return nil, true, errors.New("session migration job manager is shutting down")
	}
	heldSrc, reserved := r.beginSessionMigrationOwned(row.SourceReplyID, mode == wsdashboard.MigrationMove, job)
	if !reserved {
		return nil, true, errors.New("source migration reservation is busy")
	}
	job.sourceConv = heldSrc
	cleanup := func(err error) (*sessionMigrationJob, bool, error) {
		r.releaseJobSourceOwned(job, true)
		job.mu.Lock()
		job.clearTerminalEvidenceLocked()
		job.mu.Unlock()
		return nil, true, err
	}
	if mode == wsdashboard.MigrationMove && sourceConv != nil && heldSrc != sourceConv {
		return cleanup(errors.New("source conversation changed during migration recovery"))
	}
	src := heldSrc
	if src == nil {
		src = sourceConv
	}
	// Startup rehydrates before source conversations exist: the reservation is
	// installed here and startStartupMigrationJobs binds the actor (and Move
	// hold) once the source has started.
	job.sourceConv = src
	if src != nil {
		job.turnSnap = src.migrationTurnSnapNow()
	}
	job.admitting = false
	r.migrationJobsMu.Lock()
	if existing := r.migrationJobs[job.jobID]; existing != nil {
		r.migrationJobsMu.Unlock()
		return cleanup(errors.New("session migration job already rehydrated"))
	}
	if existing := r.migrationJobsBySource[job.sourceID]; existing != nil {
		r.migrationJobsMu.Unlock()
		return cleanup(errors.New("source already has an active migration job"))
	}
	if r.migrationJobs == nil {
		r.migrationJobs = map[string]*sessionMigrationJob{}
	}
	if r.migrationJobsBySource == nil {
		r.migrationJobsBySource = map[string]*sessionMigrationJob{}
	}
	r.migrationJobs[job.jobID] = job
	r.migrationJobsBySource[job.sourceID] = job
	r.migrationJobsMu.Unlock()
	releaseGate()
	job.closeReady()
	r.recordJobView(job, false)
	return job, true, nil
}

// ResumeSessionMigrationJobWithSnapshot resumes an already rehydrated job using
// its existing pre-allocated key and frozen snapshot. maxAttempts caps durable
// restart resumes; once the cap is reached, forceMechanical runs the single
// deterministic fallback path without further LLM restart attempts.
func (r *Runner) ResumeSessionMigrationJobWithSnapshot(ctx context.Context, job *sessionMigrationJob, maxAttempts int) error {
	if job == nil {
		return errors.New("migration job is nil")
	}
	if r == nil || r.meta == nil {
		return errors.New("session migration jobs require the durable metadata store")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if maxAttempts <= 0 || maxAttempts > migrationRestartResumeMaxAttempts {
		maxAttempts = migrationRestartResumeMaxAttempts
	}
	job.opMu.Lock()
	if job.isCanceled() || job.isTerminal() {
		job.opMu.Unlock()
		return nil
	}
	job.mu.Lock()
	if job.started {
		job.mu.Unlock()
		job.opMu.Unlock()
		return errors.New("session migration job already started")
	}
	phase := job.phase
	mode := job.mode
	srcConv := job.sourceConv
	continuity := job.continuity
	job.mu.Unlock()
	if phase == wsmeta.SessionMigrationPhasePublishing || migrationPhaseTerminal(phase) {
		job.opMu.Unlock()
		return nil
	}
	job.opMu.Unlock()
	if mode == wsdashboard.MigrationMove {
		if srcConv == nil {
			err := errors.New("source conversation unavailable during migration recovery")
			r.failSessionMigrationJob(job, err, true)
			return err
		}
		// Continuity verification performs filesystem reads; keep it off
		// the publication lock so cancellation is never blocked behind I/O.
		if err := r.verifyMigrationContinuityValue(srcConv, continuity); err != nil {
			if job.isCanceled() {
				return nil
			}
			r.failSessionMigrationJob(job, err, true)
			return err
		}
	}
	job.opMu.Lock()
	if job.isCanceled() || job.isTerminal() {
		job.opMu.Unlock()
		return nil
	}
	job.mu.Lock()
	if job.started {
		job.mu.Unlock()
		job.opMu.Unlock()
		return errors.New("session migration job already started")
	}
	phase = job.phase
	count := job.restartResumeCount
	mode = job.mode
	srcConv = job.sourceConv
	job.mu.Unlock()
	if phase == wsmeta.SessionMigrationPhasePublishing || migrationPhaseTerminal(phase) {
		job.opMu.Unlock()
		return nil
	}
	if mode == wsdashboard.MigrationMove && srcConv == nil {
		job.opMu.Unlock()
		err := errors.New("source conversation unavailable during migration recovery")
		r.failSessionMigrationJob(job, err, true)
		return err
	}
	// Register the waitgroup work under migrationJobsMu before the durable
	// resume CAS, rejecting shutdown so Wait cannot race Add.
	r.migrationJobsMu.Lock()
	if r.migrationJobsShutdown || r.stopping.Load() {
		r.migrationJobsMu.Unlock()
		job.opMu.Unlock()
		return errMigrationJobShutdown
	}
	if r.migrationJobs[job.jobID] != job {
		r.migrationJobsMu.Unlock()
		job.opMu.Unlock()
		return errors.New("session migration job is not active")
	}
	r.migrationJobWG.Add(1)
	r.migrationJobsMu.Unlock()
	launched := false
	defer func() {
		if !launched {
			r.migrationJobWG.Done()
		}
	}()
	forceMechanical := false
	if count >= maxAttempts {
		forceMechanical = true
	} else {
		changed, err := r.meta.ResumeSessionMigrationJob(context.Background(), job.jobID, maxAttempts)
		if err != nil {
			job.opMu.Unlock()
			return err
		}
		if !changed {
			row, found, rerr := r.meta.SessionMigrationJob(context.Background(), job.jobID)
			if rerr != nil {
				job.opMu.Unlock()
				return rerr
			}
			if !found || row.Phase == wsmeta.SessionMigrationPhasePublishing || migrationPhaseTerminal(row.Phase) {
				job.opMu.Unlock()
				return nil
			}
			if row.RestartResumeCount >= maxAttempts {
				forceMechanical = true
				count = row.RestartResumeCount
				phase = row.Phase
			} else {
				job.opMu.Unlock()
				return errors.New("could not claim session migration restart resume")
			}
		} else {
			count++
			phase = wsmeta.SessionMigrationPhaseSummarizing
		}
	}
	job.mu.Lock()
	job.phase = phase
	job.restartResumeCount = count
	job.forcedMechanical = forceMechanical
	job.started = true
	job.mu.Unlock()
	job.opMu.Unlock()
	launched = true
	go func() {
		defer r.migrationJobWG.Done()
		r.runSessionMigrationJob(job)
	}()
	return nil
}

// migrationRestartResumeMaxAttempts is the persisted LLM restart cap.
const migrationRestartResumeMaxAttempts = 2
