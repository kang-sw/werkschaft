package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var _ wsdashboard.SessionMigrationBridge = (*Runner)(nil)
var _ wsdashboard.SessionMigrationJobs = (*Runner)(nil)

// migrationSweepTimeout bounds the post-close 6(d) mail sweep, which runs on
// a detached context so a dropped request cannot skip it.
const migrationSweepTimeout = 30 * time.Second

func filepathIsAbsClean(p string) bool {
	return filepath.IsAbs(p) && p == filepath.Clean(p)
}

func statMigrationDir(p string) (os.FileInfo, error) {
	return wsstate.Stat(p)
}

func wsmailboxReplyID(key string) string {
	return wsmailbox.ReplyID(key)
}

type migrationPublishInput struct {
	sourceID         string
	mode             wsdashboard.SessionMigrationMode
	targetRoot       string
	srcConv          *conv
	srcRec           Record
	checkpoint       string
	fallback         bool
	preallocatedKey  string
	turnSnap         migrationTurnSnap
	srcLabel         string
	job              *sessionMigrationJob
	continuity       migrationContinuity
	verifyContinuity bool
}

type migrationPublishOutcome struct {
	Result          wsdashboard.SessionMigrationResult
	Committed       bool
	RecoveryPending bool
	DestinationID   string
	SourceRetired   bool
}

// ExecuteSessionMigration clones or moves an open top-level hosted lead session
// to req.TargetRoot synchronously. It shares preflight validation and the
// destination copy/publication/retirement steps with AdmitSessionMigration.
func (r *Runner) ExecuteSessionMigration(ctx context.Context, req wsdashboard.SessionMigrationRequest) (wsdashboard.SessionMigrationResult, error) {
	sourceID, targetRoot, err := r.validateMigrationRequest(ctx, req)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	isMove := req.Mode == wsdashboard.MigrationMove
	heldSrc, reserved := r.beginSessionMigrationHolding(sourceID, isMove)
	if !reserved {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	committed, recoveryPending := false, false
	defer func() {
		if recoveryPending && !committed {
			return
		}
		if heldSrc != nil && !committed {
			heldSrc.releaseMigrationHold()
		}
		r.endSessionMigration(sourceID)
	}()

	var baseline migrationTurnSnap
	readiness, err := r.evaluateMigrationReadiness(ctx, sourceID, true, &baseline)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	if !readiness.Eligible {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Ineligible: readiness.Ineligible}
	}
	if isMove && r.sameMigrationRoot(readiness.SourceRoot, targetRoot) {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root %q must differ from source root", targetRoot)
	}
	switch req.Mode {
	case wsdashboard.MigrationClone:
		if !readiness.CloneReady {
			return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Blockers: readiness.CloneBlockers}
		}
	case wsdashboard.MigrationMove:
		if !readiness.MoveReady {
			return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Blockers: readiness.MoveBlockers}
		}
	}

	srcConv := r.resident(sourceID)
	if srcConv == nil {
		return wsdashboard.SessionMigrationResult{}, r.closedMigrationRefusal(sourceID)
	}
	if isMove && srcConv != heldSrc {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	srcRec := srcConv.record()
	if isMove && r.sameMigrationRoot(srcRec.Root, targetRoot) {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root %q must differ from source root", targetRoot)
	}
	frozen, turnSnap, err := srcConv.freezeMigration(ctx, &baseline)
	if err != nil {
		if errors.Is(err, errClosed) {
			return wsdashboard.SessionMigrationResult{}, r.closedMigrationRefusal(sourceID)
		}
		return wsdashboard.SessionMigrationResult{}, err
	}
	checkpoint, fallback, err := r.foldMigration(ctx, frozen, false)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	srcRec = cloneMigrationRecord(frozen.Source)
	frozen = nil
	if !isMove {
		if err := srcConv.recheckCloneSnapshot(turnSnap); err != nil {
			return wsdashboard.SessionMigrationResult{}, err
		}
	}
	srcLabel := readiness.Label
	if srcLabel == "" {
		srcLabel = r.leadLabelOf(srcRec)
	}
	outcome, err := r.publishSessionMigration(ctx, migrationPublishInput{
		sourceID: sourceID, mode: req.Mode, targetRoot: targetRoot,
		srcConv: srcConv, srcRec: srcRec, checkpoint: checkpoint, fallback: fallback,
		turnSnap: turnSnap, srcLabel: srcLabel,
	})
	committed, recoveryPending = outcome.Committed, outcome.RecoveryPending
	return outcome.Result, err
}

// migrationPreRouterRefusal refuses a Move whose live source pre-router mode
// differs from the frozen snapshot. The persisted continuity digest omits this
// mutable UI mode, so the final source-actor guard and pre-fold recovery guard
// compare it explicitly through the existing transition refusal.
func migrationPreRouterRefusal(frozen, live bool) error {
	if frozen == live {
		return nil
	}
	return &wsdashboard.SessionMigrationRefusal{
		Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
	}
}

func (in migrationPublishInput) abortError(ctx context.Context) error {
	if in.job != nil {
		if err := in.job.checkActive(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// publishSessionMigration performs steps 4-8 (create destination, staged store
// copies, commit/retire, rollback) for both direct and async execution.
func (r *Runner) publishSessionMigration(ctx context.Context, in migrationPublishInput) (migrationPublishOutcome, error) {
	var outcome migrationPublishOutcome
	if ctx == nil {
		ctx = context.Background()
	}
	sourceID, targetRoot, req := in.sourceID, in.targetRoot, wsdashboard.SessionMigrationRequest{SourceReplyID: in.sourceID, Mode: in.mode, TargetRoot: in.targetRoot}
	isMove := in.mode == wsdashboard.MigrationMove
	srcConv, srcRec, srcLabel := in.srcConv, in.srcRec, in.srcLabel
	checkpoint, turnSnap := in.checkpoint, in.turnSnap
	if err := in.abortError(ctx); err != nil {
		return outcome, err
	}

	var stage *CloneStage
	if !isMove {
		stage = new(CloneStage)
		ctx = context.WithValue(ctx, cloneStageKey{}, stage)
	}
	dstSt, err := r.createMigratedLead(srcRec, targetRoot, migrationSeed{
		stage:      stage,
		checkpoint: checkpoint,
		notice: MigrationNotice{
			Mode:          string(req.Mode),
			SourceReplyID: sourceID,
			SourceRoot:    srcRec.Root,
			TargetRoot:    targetRoot,
		},
		label:               srcLabel,
		holdDuringMigration: true,
		preallocatedKey:     in.preallocatedKey,
		ensureLead:          in.preallocatedKey != "",
	})
	if err != nil {
		return outcome, err
	}
	dstID := dstSt.ID
	outcome.DestinationID = dstID
	var routeSource string
	destCommitted, destRecoveryPending := false, false
	defer func() {
		r.finishMigrationRouting(routeSource, dstID, destCommitted)
		if !destRecoveryPending {
			r.endSessionMigration(dstID)
		}
	}()

	dstConv := r.resident(dstID)
	if dstConv == nil || stage != nil && stage.owner != dstConv {
		if stage != nil {
			return outcome, r.joinRollbackErrors(sourceID, dstID, errClosed, r.abortClone(stage))
		}
		rbErr := r.discardMigratedLead(dstID)
		return outcome, r.joinRollbackErrors(sourceID, dstID, errClosed, rbErr)
	}
	dstRec := dstConv.record()
	srcRef := MigrationSessionRef{ReplyID: sourceID, WSKey: srcRec.WSKey, Root: srcRec.Root}
	dstRef := MigrationSessionRef{ReplyID: dstID, WSKey: dstRec.WSKey, Root: dstRec.Root}

	rollbackDestination := func(cause error, extra ...error) error {
		if stage != nil {
			return r.joinRollbackErrors(sourceID, dstID, cause, r.abortClone(stage))
		}
		rbErrs := append([]error(nil), extra...)
		if err := r.discardMigratedLead(dstID); err != nil {
			rbErrs = append(rbErrs, fmt.Errorf("discard destination lead: %w", err))
		}
		if err := r.opts.SessionMigration.DiscardDestination(context.Background(), dstRef); err != nil {
			rbErrs = append(rbErrs, fmt.Errorf("discard destination stores: %w", err))
		}
		return r.joinRollbackErrors(sourceID, dstID, cause, rbErrs...)
	}

	if err := in.abortError(ctx); err != nil {
		return outcome, rollbackDestination(err)
	}
	if err := r.opts.SessionMigration.CopyAgenda(ctx, srcRec.WSKey, dstRec.WSKey); err != nil {
		return outcome, rollbackDestination(err)
	}
	if err := in.abortError(ctx); err != nil {
		return outcome, rollbackDestination(err)
	}
	if err := r.opts.SessionMigration.CopyWhiteboard(ctx, srcRef, dstRef); err != nil {
		return outcome, rollbackDestination(err)
	}
	if err := in.abortError(ctx); err != nil {
		return outcome, rollbackDestination(err)
	}
	if err := r.opts.SessionMigration.CopyAttachments(ctx, sourceID, dstID); err != nil {
		return outcome, rollbackDestination(err)
	}
	if err := in.abortError(ctx); err != nil {
		return outcome, rollbackDestination(err)
	}

	if in.mode == wsdashboard.MigrationClone {
		if err := srcConv.recheckCloneSnapshot(turnSnap); err != nil {
			return outcome, rollbackDestination(err)
		}
		releasePub := func() {}
		commitCtx := ctx
		if in.job != nil {
			var pubErr error
			releasePub, pubErr = r.beginJobPublishing(in.job, in.fallback)
			if pubErr != nil {
				return outcome, rollbackDestination(pubErr)
			}
			commitCtx = context.WithValue(context.Background(), cloneStageKey{}, stage)
		}
		if err := r.commitCloneDestination(commitCtx, stage, turnSnap); err != nil {
			rbErr := rollbackDestination(err)
			if in.job != nil {
				recovery := r.migrationRecoveryPending(dstID)
				r.finishJobPublishingLocked(in.job, false, in.fallback, recovery)
				outcome.RecoveryPending = recovery
				releasePub()
				return outcome, rbErr
			}
			return outcome, rbErr
		}
		destCommitted, outcome.Committed = true, true
		if in.job != nil {
			r.finishJobPublishingLocked(in.job, true, in.fallback, false)
			releasePub()
		}
		dstConv.releaseMigrationHold()
		outcome.Result = wsdashboard.SessionMigrationResult{
			ReplyID: dstID, Mode: in.mode, Root: dstRec.Root, SourceRetired: false,
		}
		return outcome, nil
	}

	// Step 6: Move only.
	if refusal, err := r.moveLeaseRefusal(ctx, srcRec, sourceID); err != nil {
		return outcome, rollbackDestination(err)
	} else if refusal != nil {
		return outcome, rollbackDestination(refusal)
	}
	if in.verifyContinuity && in.job != nil {
		// Full continuity verification uses filesystem metadata reads and
		// runs off the source actor before the final retirement transaction.
		if err := r.verifyMigrationContinuityValue(srcConv, in.continuity); err != nil {
			return outcome, rollbackDestination(err)
		}
	}
	releasePub := func() {}
	actorCtx := ctx
	if in.job != nil {
		var pubErr error
		releasePub, pubErr = r.beginJobPublishing(in.job, in.fallback)
		if pubErr != nil {
			return outcome, rollbackDestination(pubErr)
		}
		actorCtx = context.Background()
	}
	failMovePublication := func(cause error) (migrationPublishOutcome, error) {
		rbErr := rollbackDestination(cause)
		if in.job != nil {
			recovery := destRecoveryPending || r.migrationRecoveryPending(dstID)
			outcome.RecoveryPending = recovery
			r.finishJobPublishingLocked(in.job, false, in.fallback, recovery)
			releasePub()
		}
		return outcome, rbErr
	}

	r.resumeMu.Lock()
	fences := r.fenceExec([]string{sourceID})

	var (
		sourceClosed bool
		closedRec    Record
		commands     []wslive.SlashCommand
		stepErr      error
		actorRBErrs  []error
	)

	opID := migrationOperationID(sourceID, dstID)
	ran := srcConv.do(func() {
		if in.verifyContinuity && in.job != nil {
			// Minimal final guard: record digest only, no filesystem I/O on
			// the source actor.
			if err := r.verifyMigrationContinuityRecord(srcConv, in.continuity); err != nil {
				stepErr = err
				return
			}
		}
		if err := migrationPreRouterRefusal(srcRec.UserMessagePreRouter, srcConv.record().UserMessagePreRouter); err != nil {
			stepErr = err
			return
		}
		refusal := r.revalidateMoveInActor(srcConv, turnSnap)
		if refusal != nil {
			stepErr = refusal
			return
		}

		if err := r.checkMigrationDestination(dstConv, dstRef); err != nil {
			stepErr = err
			return
		}

		// 6(a): Reserve under the mailbox lock before publishing obligations.
		claimed := slices.Clone(srcConv.record().Mail)
		routeSource = sourceID
		r.fenceMigrationSource(sourceID)
		if err := r.opts.SessionMigration.ReserveMoveMail(actorCtx, opID, sourceID, dstID, len(claimed)); err != nil {
			stepErr = moveMailRefusal(err)
			return
		}
		deferRecovery := func(err error) {
			destRecoveryPending = true
			r.deferMigrationRecovery(sourceID, dstID)
			actorRBErrs = append(actorRBErrs, fmt.Errorf("move rollback requires restart for recovery: %w", err))
		}
		defer func() {
			if !sourceClosed && !destRecoveryPending {
				if err := r.opts.SessionMigration.ReleaseMoveMail(opID, dstID); err != nil {
					deferRecovery(fmt.Errorf("release aborted mailbox reservation: %w", err))
				}
			}
		}()
		retry, err := srcConv.beginMoveWithClaims(dstID, claimed)
		if err != nil {
			stepErr = fmt.Errorf("record session redirect: %w", err)
			return
		}

		mailTransferred := false
		rollbackOnActor := func() {
			if !mailTransferred {
				if err := srcConv.abortUntransferredMove(retry); err != nil {
					deferRecovery(fmt.Errorf("rollback migration claims: %w", err))
				}
				return
			}
			if err := r.opts.SessionMigration.TransferMail(context.Background(), "", dstID, sourceID, nil); err != nil {
				deferRecovery(fmt.Errorf("rollback mail transfer: %w", err))
				return
			}
			if err := srcConv.update(func(rec *Record) {
				rec.RetiredNonRecoverable = false
				rec.RedirectTo = ""
				rec.Mail = nil
			}); err != nil {
				deferRecovery(fmt.Errorf("rollback source record: %w", err))
				return
			}
			if err := r.forgetSessionRedirect(sourceID); err != nil {
				deferRecovery(fmt.Errorf("rollback redirect: %w", err))
				return
			}
			if err := r.opts.SessionMigration.ClearMailReceipt(context.Background(), retry.OpID); err != nil {
				deferRecovery(fmt.Errorf("rollback receipt: %w", err))
			}
		}

		if err := r.opts.SessionMigration.TransferMail(actorCtx, retry.OpID, sourceID, dstID, claimed); err != nil {
			stepErr = moveMailRefusal(fmt.Errorf("transfer mail: %w", err))
			rollbackOnActor()
			return
		}
		mailTransferred = true
		if err := r.checkMigrationDestination(dstConv, dstRef); err != nil {
			stepErr = err
			rollbackOnActor()
			return
		}
		if err := srcConv.update(func(rec *Record) {
			rec.Mail = nil
			rec.RetiredNonRecoverable = true
			rec.RedirectTo = dstID
		}); err != nil {
			stepErr = fmt.Errorf("retire source record: %w", err)
			rollbackOnActor()
			return
		}

		var closeBlockers []wsdashboard.SessionMigrationBlocker
		closed, closeErr := srcConv.closeIfPermitted(func() bool {
			if moveStillPermittedLocked(srcConv, turnSnap) {
				return true
			}
			closeBlockers = srcConv.migrationHarnessWorkLocked().appendBlockers(nil, nil, 0)
			return false
		})
		if closeErr != nil {
			stepErr = fmt.Errorf("close retired source: %w", closeErr)
			rollbackOnActor()
			return
		}
		if !closed {
			if len(closeBlockers) == 0 {
				closeBlockers = []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockMail, Count: 1}}
			}
			stepErr = &wsdashboard.SessionMigrationRefusal{Blockers: closeBlockers}
			rollbackOnActor()
			return
		}

		sourceClosed = true
		closedRec = srcConv.record()
		commands = srcConv.cachedCommands()
	})

	if !ran {
		r.rollbackExec(fences, sourceID)
		r.resumeMu.Unlock()
		return failMovePublication(r.closedMigrationRefusal(sourceID))
	}
	if !sourceClosed {
		r.rollbackExec(fences, sourceID)
		r.resumeMu.Unlock()
		if destRecoveryPending {
			outcome.RecoveryPending = true
			if in.job != nil {
				releasePub()
			}
			return outcome, r.joinRollbackErrors(sourceID, dstID, stepErr, actorRBErrs...)
		}
		return failMovePublication(errors.Join(append([]error{stepErr}, actorRBErrs...)...))
	}

	<-srcConv.done
	srcState := srcConv.state()
	r.mu.Lock()
	if r.removeResidentLocked(srcConv, closedRec) {
		if r.escalations != nil {
			r.escalations.forgetRoot(sourceID)
		}
		r.liveOwners.CompareAndDelete(sourceID, srcConv)
		r.storeHydratedClosedLocked(closedRec, srcState)
		r.setClosedCommandsLocked(sourceID, commands, len(commands) > 0)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	r.resumeMu.Unlock()

	if err := r.closeOwnedMini(sourceID); err != nil && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: migration close owned mini: %v\n", sourceID, err)
	}

	destCommitted, outcome.Committed, outcome.SourceRetired = true, true, true

	sweepCtx, cancelSweep := context.WithTimeout(context.Background(), migrationSweepTimeout)
	destRecoveryPending = true
	if err := r.opts.SessionMigration.TransferMail(sweepCtx, opID, sourceID, dstID, nil); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: post-close migration mail sweep to %s: %v\n", sourceID, dstID, err)
	} else if r.verifyMoveClose(sourceID, dstID) {
		destRecoveryPending = !r.completeMoveTransfer(sweepCtx, opID, dstID)
	}
	cancelSweep()
	if destRecoveryPending {
		r.holdMoveRecipient(opID, dstID)
	}

	if srcLabel != "" && dstSt.Label != srcLabel {
		r.renameMigratedLeadLabel(dstID, dstRec.Root, srcLabel)
	}

	if !destRecoveryPending {
		dstConv.releaseMigrationHold()
	}
	outcome.RecoveryPending = destRecoveryPending
	if in.job != nil {
		r.finishJobPublishingLocked(in.job, true, in.fallback, destRecoveryPending)
		releasePub()
	}
	outcome.Result = wsdashboard.SessionMigrationResult{
		ReplyID: dstID, Mode: in.mode, Root: dstRec.Root, SourceRetired: true,
	}
	return outcome, nil
}

// The provisional fence excludes lifecycle changes while the source actor
// commits. Verify the exact published owner again after off-actor work,
// without holding the runner lock over a conversation lock or store I/O.
func (r *Runner) checkMigrationDestination(c *conv, dst MigrationSessionRef) error {
	id := dst.ReplyID
	r.mu.Lock()
	_, reserved := r.migrating[id]
	live := reserved && !r.closing && r.convs[id] == c && r.expiring[id] == nil
	r.mu.Unlock()
	c.mu.Lock()
	owner, _ := r.liveOwners.Load(id)
	live = live && owner == c && c.migrationHold.Load() && !c.closed && !c.parkedOut && !c.isForeign() &&
		c.rec.ReplyID == id && c.rec.WSKey == dst.WSKey && c.rec.Root == dst.Root &&
		c.rec.Lead && c.rec.ClosedAt == "" && !c.rec.handedOff() && !c.rec.RetiredNonRecoverable
	c.mu.Unlock()
	if !live || r.stopping.Load() || !r.provisionalMigrationDestination(id) || r.migrationRecoveryPending(id) {
		return &wsdashboard.SessionMigrationRefusal{Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}}}
	}
	return nil
}

// moveLeaseRefusal re-queries pooled worktree leases held by the Move source
// and its descendants, answering a BlockWorktree refusal when any exists.
func (r *Runner) moveLeaseRefusal(ctx context.Context, srcRec Record, sourceID string) (*wsdashboard.SessionMigrationRefusal, error) {
	keys := r.migrationWorktreeKeys(srcRec, r.DescendantIDs(sourceID))
	leased, err := r.opts.SessionMigration.LeasedWorktrees(ctx, srcRec.Root, keys)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	if len(leased) == 0 {
		return nil, nil
	}
	items := slices.Clone(leased)
	slices.Sort(items)
	return &wsdashboard.SessionMigrationRefusal{
		Blockers: []wsdashboard.SessionMigrationBlocker{{
			Kind:  wsdashboard.BlockWorktree,
			Count: len(items),
			Items: items,
		}},
	}, nil
}

// revalidateMoveInActor re-checks the Move eligibility and active-resource
// guards (all but worktree leases, re-queried just before) inside c's actor
// loop before recording the Move redirect tombstone, and refuses with
// BlockTurn when c admitted input or started a turn since snap (the
// checkpoint). Must run on c's loop without holding r.mu or c.mu.
func (r *Runner) revalidateMoveInActor(c *conv, snap migrationTurnSnap) (refusal *wsdashboard.SessionMigrationRefusal) {
	r.mu.Lock()
	transition := r.convs[c.id] != c || r.expiring[c.id] != nil || r.closing
	r.mu.Unlock()
	c.mu.Lock()
	rec := c.rec
	loopClosed := c.closed || c.parkedOut || rec.ClosedAt != "" || rec.handedOff()
	loopRetired := rec.RetiredNonRecoverable
	work := c.migrationHarnessWorkLocked()
	convHeld, convHeldExec := c.held, c.heldExec
	convApprovals := slices.Clone(c.approvals)
	blockers := c.snapshotBlockersLocked(&snap, transition)
	c.mu.Unlock()

	id := rec.ReplyID
	if loopRetired || r.RetiredByMove(id) {
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationRetired}
	}
	if loopClosed {
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationClosed}
	}
	if !rec.Lead || c.isForeign() {
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationNotHosted}
	}

	if len(convApprovals) > 0 {
		items := make([]string, 0, len(convApprovals))
		for _, a := range convApprovals {
			name := strings.TrimSpace(a.Tool)
			if name == "" {
				name = a.ID
			}
			items = append(items, name)
		}
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{
			Kind:  wsdashboard.BlockApprovals,
			Count: len(convApprovals),
			Items: items,
		})
	}

	untransferableMail := len(rec.Queued) +
		len(rec.DurableInboxClaims) +
		len(rec.DurableSteers) +
		len(rec.Reports) +
		max(len(rec.Steered), len(c.steered)) +
		convHeld +
		convHeldExec +
		len(c.inboxC) +
		r.activeCollectionHoldCount(id)
	if rec.DurableTurn != nil {
		untransferableMail++
	}
	if untransferableMail > 0 {
		blockers = append(blockers, wsdashboard.SessionMigrationBlocker{
			Kind:  wsdashboard.BlockMail,
			Count: untransferableMail,
		})
	}

	descendants := r.DescendantIDs(id)
	blockers = r.appendMigrationWorkBlockers(blockers, id, descendants, work)

	if len(blockers) > 0 {
		return &wsdashboard.SessionMigrationRefusal{Blockers: blockers}
	}
	return nil
}

// moveStillPermittedLocked runs inside closeIf / closeDurableIf under wmu+mu so
// no concurrent Send or PageInput can commit before c.closed becomes true, and
// requires the checkpoint's turn generation (snap) to be unchanged.
func moveStillPermittedLocked(c *conv, snap migrationTurnSnap) bool {
	if c.closed || c.parkedOut || c.rec.ClosedAt != "" || c.rec.handedOff() {
		return false
	}
	if c.bgTasks > 0 || c.live.hasRunningNativeAgents() || len(c.snapshotBlockersLocked(&snap, false)) != 0 {
		return false
	}
	if len(c.approvals) > 0 || len(c.rec.Queued) > 0 || len(c.rec.DurableInboxClaims) > 0 ||
		len(c.rec.DurableSteers) > 0 || len(c.rec.Reports) > 0 || len(c.rec.Steered) > 0 {
		return false
	}
	if c.held > 0 || c.heldExec > 0 || len(c.inboxC) > 0 {
		return false
	}
	return true
}

func (r *Runner) sameMigrationRoot(srcRoot, targetRoot string) bool {
	if srcRoot == "" || targetRoot == "" {
		return false
	}
	cleanSrc := filepath.Clean(srcRoot)
	if targetRoot == cleanSrc {
		return true
	}
	if r.opts.LeadKeys != nil {
		if canon, err := r.opts.LeadKeys.LeadRoot(targetRoot); err == nil && canon != "" && filepath.Clean(canon) == cleanSrc {
			return true
		}
	}
	return false
}

func (r *Runner) closedMigrationRefusal(id string) *wsdashboard.SessionMigrationRefusal {
	if r.RetiredByMove(id) {
		return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationRetired}
	}
	return &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationClosed}
}

func (r *Runner) joinRollbackErrors(sourceID, dstID string, cause error, rbErrs ...error) error {
	rbErr := errors.Join(rbErrs...)
	if rbErr != nil {
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: session migration rollback (dst %s): %v\n", sourceID, dstID, rbErr)
		}
		return errors.Join(cause, rbErr)
	}
	return cause
}

// renameMigratedLeadLabel updates a Move destination's label to targetLabel
// after the source has been closed and removed from r.convs. Non-fatal on error.
func (r *Runner) renameMigratedLeadLabel(dstID, dstRoot, targetLabel string) {
	r.leadLabelMu.Lock()
	assigned, err := r.assignLeadLabelLocked(Record{ReplyID: dstID}, wsdashboard.SessionDir(r.opts.Dir, dstID), targetLabel)
	if err == nil && assigned != "" {
		if r.createdLeadLabels == nil {
			r.createdLeadLabels = map[string]string{}
		}
		r.createdLeadLabels[dstID] = assigned
	}
	r.leadLabelMu.Unlock()
	if err != nil {
		if r.opts.Log != nil {
			fmt.Fprintf(r.opts.Log, "agent %s: rename migrated destination label: %v\n", dstID, err)
		}
		return
	}
	r.notify(dstID, dstRoot)
}
