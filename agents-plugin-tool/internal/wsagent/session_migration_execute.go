package wsagent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var _ wsdashboard.SessionMigrationBridge = (*Runner)(nil)

// migrationSweepTimeout bounds the post-close 6(d) mail sweep, which runs on
// a detached context so a dropped request cannot skip it.
const migrationSweepTimeout = 30 * time.Second

// ExecuteSessionMigration clones or moves an open top-level hosted lead session
// to req.TargetRoot. It enforces strict ordering:
//  1. Reserve source in r.migrating (409 BlockTransition on concurrent migrate).
//     For Move, the same r.mu step installs the source's migration hold, so
//     the source starts no turn and drains no mail until the Move commits or
//     aborts. Sends and page input are still admitted (held in its inbox);
//     they abort the Move at step 6 and run once the hold is released.
//  2. Evaluate readiness for req.Mode (and reject TargetRoot == source Root).
//  3. Snapshot the source Record and build a read-only checkpoint, capturing
//     the source's send/page-input/turn generation in the same actor step.
//  4. Create the idle destination lead with migrationHold + r.migrating set
//     atomically on publish so no turn/mail or re-migration can start early.
//  5. Copy external stores in strict order: agenda -> whiteboard -> attachments.
//  6. Move only. First re-query pooled worktree leases for the source and its
//     descendants (BlockWorktree refusal if any appeared). Then, atomically on
//     the source conversation actor, re-check every readiness Move guard
//     except worktree leases (turn, compaction, holding, transition,
//     approvals, untransferable mail, open children, exec jobs) and require
//     the step-3 generation unchanged. Reserve mail capacity and commit
//     the claims, retry and redirect together (6a), stage mail and mark
//     retirement (6b), close the source via the normal hosted close
//     path re-checking the same guards under wmu+mu (6c), wait for its loop to
//     stop, run a post-close mail sweep on a detached context (6d), and rename
//     the destination label if creation had to dedupe it.
//  7. Roll back on any failure before commit: before (6a) discard the partial
//     destination; after (6a) return transferred mail,
//     restore the source, forget the redirect and retry, and discard the
//     destination. Release the source hold only after a successful rollback.
//     Failed reversal keeps both identities fenced for startup recovery.
//  8. Release the destination only after durable settlement. A committed
//     Move with an outstanding sweep returns its held destination.
func (r *Runner) ExecuteSessionMigration(ctx context.Context, req wsdashboard.SessionMigrationRequest) (wsdashboard.SessionMigrationResult, error) {
	if r == nil || r.opts.SessionMigration == nil {
		return wsdashboard.SessionMigrationResult{}, errSessionMigrationDisabled
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	if req.Mode != wsdashboard.MigrationClone && req.Mode != wsdashboard.MigrationMove {
		return wsdashboard.SessionMigrationResult{}, badRequest("migration mode must be %q or %q; got %q", wsdashboard.MigrationClone, wsdashboard.MigrationMove, req.Mode)
	}
	targetRoot := req.TargetRoot
	if targetRoot == "" || !filepath.IsAbs(targetRoot) || targetRoot != filepath.Clean(targetRoot) {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root must be an absolute, clean path; got %q", req.TargetRoot)
	}
	if info, err := wsstate.Stat(targetRoot); err != nil || !info.IsDir() {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root %q must be an existing directory", targetRoot)
	}

	sourceID := strings.TrimSpace(req.SourceReplyID)
	if sourceID == "" {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Ineligible: wsdashboard.MigrationUnknown}
	}

	// Step 1: Reserve the source for an in-flight migration; a Move also holds
	// the source's turns and mail drain in the same step.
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
		// Release the hold before the reservation so a following migration's
		// hold is never cleared by this one.
		if heldSrc != nil && !committed {
			heldSrc.releaseMigrationHold()
		}
		r.endSessionMigration(sourceID)
	}()

	// Step 2: Readiness check for the requested mode (excluding our own in-flight
	// reservation) and same-root validation.
	// Capture the generation before the lease scan. Clone leaves the source
	// free to run and rejects any interference with the snapshot.
	var baseline migrationTurnSnap
	readiness, err := r.evaluateMigrationReadiness(ctx, sourceID, true, &baseline)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	if !readiness.Eligible {
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{Ineligible: readiness.Ineligible}
	}
	if r.sameMigrationRoot(readiness.SourceRoot, targetRoot) {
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

	// Step 3: Snapshot source Record and build checkpoint without mutating source.
	srcConv := r.resident(sourceID)
	if srcConv == nil {
		return wsdashboard.SessionMigrationResult{}, r.closedMigrationRefusal(sourceID)
	}
	if isMove && srcConv != heldSrc {
		// The conversation was replaced after step 1, so the hold is not on it.
		return wsdashboard.SessionMigrationResult{}, &wsdashboard.SessionMigrationRefusal{
			Blockers: []wsdashboard.SessionMigrationBlocker{{Kind: wsdashboard.BlockTransition}},
		}
	}
	srcRec := srcConv.record()
	if r.sameMigrationRoot(srcRec.Root, targetRoot) {
		return wsdashboard.SessionMigrationResult{}, badRequest("target_root %q must differ from source root", targetRoot)
	}
	frozen, turnSnap, err := srcConv.freezeMigration(ctx, &baseline)
	if err != nil {
		if errors.Is(err, errClosed) {
			return wsdashboard.SessionMigrationResult{}, r.closedMigrationRefusal(sourceID)
		}
		return wsdashboard.SessionMigrationResult{}, err
	}
	checkpoint, _, err := r.foldMigration(ctx, frozen, false)
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	// Destination publication uses the capture-time launch record; ordinary
	// source turns or compactions after the frozen snapshot do not change it.
	srcRec = frozen.Source
	if !isMove {
		if err := srcConv.recheckCloneSnapshot(turnSnap); err != nil {
			return wsdashboard.SessionMigrationResult{}, err
		}
	}
	srcLabel := readiness.Label
	if srcLabel == "" {
		srcLabel = r.leadLabelOf(srcRec)
	}

	// Step 4: Create the idle destination lead, atomically holding its mail/turns
	// and reserving it in r.migrating until this migration finishes.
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
	})
	if err != nil {
		return wsdashboard.SessionMigrationResult{}, err
	}
	dstID := dstSt.ID
	var routeSource string
	defer func() {
		r.finishMigrationRouting(routeSource, dstID, committed)
		if !recoveryPending {
			r.endSessionMigration(dstID)
		}
	}()

	dstConv := r.resident(dstID)
	if dstConv == nil || stage != nil && stage.owner != dstConv {
		if stage != nil {
			return wsdashboard.SessionMigrationResult{}, r.joinRollbackErrors(sourceID, dstID, errClosed, r.abortClone(stage))
		}
		// Runner started shutting down while publishing the destination.
		rbErr := r.discardMigratedLead(dstID)
		return wsdashboard.SessionMigrationResult{}, r.joinRollbackErrors(sourceID, dstID, errClosed, rbErr)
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

	// Step 5: Copy external stores. Agenda runs first before anything can trigger
	// the destination's first turn, followed by whiteboard and attachments.
	if err := r.opts.SessionMigration.CopyAgenda(ctx, srcRec.WSKey, dstRec.WSKey); err != nil {
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(err)
	}
	if err := r.opts.SessionMigration.CopyWhiteboard(ctx, srcRef, dstRef); err != nil {
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(err)
	}
	if err := r.opts.SessionMigration.CopyAttachments(ctx, sourceID, dstID); err != nil {
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(err)
	}

	if req.Mode == wsdashboard.MigrationClone {
		if err := srcConv.recheckCloneSnapshot(turnSnap); err != nil {
			return wsdashboard.SessionMigrationResult{}, rollbackDestination(err)
		}
		if err := r.commitCloneDestination(ctx, stage, turnSnap); err != nil {
			return wsdashboard.SessionMigrationResult{}, rollbackDestination(err)
		}
		committed = true
		dstConv.releaseMigrationHold()
		return wsdashboard.SessionMigrationResult{
			ReplyID:       dstID,
			Mode:          req.Mode,
			Root:          dstRec.Root,
			SourceRetired: false,
		}, nil
	}

	// Step 6: Move only. Leases are re-queried off the actor first: the source
	// is held (no turn can acquire one) and open children block the Move, so a
	// lease cannot appear between this check and the actor section below.
	if refusal, err := r.moveLeaseRefusal(ctx, srcRec, sourceID); err != nil {
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(err)
	} else if refusal != nil {
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(refusal)
	}

	// Atomically re-validate and retire the source on its actor.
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
		refusal := r.revalidateMoveInActor(srcConv, turnSnap)
		if refusal != nil {
			stepErr = refusal
			return
		}

		if err := r.checkMigrationDestination(dstConv, dstRef); err != nil {
			stepErr = err
			return
		}

		// 6(a): The preview is advisory. Reserve under the mailbox lock
		// before publishing any obligation that must roll forward on crash.
		claimed := slices.Clone(srcConv.record().Mail)
		routeSource = sourceID
		r.fenceMigrationSource(sourceID)
		if err := r.opts.SessionMigration.ReserveMoveMail(ctx, opID, sourceID, dstID, len(claimed)); err != nil {
			stepErr = moveMailRefusal(err)
			return
		}
		deferRecovery := func(err error) {
			// Neither identity may run or be discarded until startup
			// checks the durable outcome of the attempted reversal.
			recoveryPending = true
			r.deferMigrationRecovery(sourceID, dstID)
			actorRBErrs = append(actorRBErrs, fmt.Errorf("move rollback requires restart for recovery: %w", err))
		}
		defer func() {
			if !sourceClosed && !recoveryPending {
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
			// Keep the forward receipt through reversal. If we crash
			// with mail back on src, recovery sweeps it to dst without
			// also injecting the stale claimed texts.
			if err := r.opts.SessionMigration.TransferMail(context.Background(), "", dstID, sourceID, nil); err != nil {
				deferRecovery(fmt.Errorf("rollback mail transfer: %w", err))
				return
			}
			if err := srcConv.update(func(rec *Record) {
				rec.RetiredNonRecoverable = false
				rec.RedirectTo = ""
				rec.Mail = nil // now in the source queue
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

		// 6(b): Once the mailbox commits, its receipt guards the claims
		// through source close and the second sweep.
		if err := r.opts.SessionMigration.TransferMail(ctx, retry.OpID, sourceID, dstID, claimed); err != nil {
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

		// 6(c): Close the source through the normal hosted-lead close path,
		// atomically re-verifying under wmu+mu that no Send/PageInput raced in.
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
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(r.closedMigrationRefusal(sourceID))
	}
	if !sourceClosed {
		r.rollbackExec(fences, sourceID)
		r.resumeMu.Unlock()
		if recoveryPending {
			return wsdashboard.SessionMigrationResult{}, r.joinRollbackErrors(sourceID, dstID, stepErr, actorRBErrs...)
		}
		return wsdashboard.SessionMigrationResult{}, rollbackDestination(stepErr, actorRBErrs...)
	}

	// Wait for the source conversation loop to exit (stopping its mail watcher)
	// before moving it from r.convs into closed history and sweeping mail.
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

	committed = true

	// 6(d): Sweep any envelope a concurrent send enqueued before 6(a) took effect.
	// Source is already durably retired and closed; log sweep failures without
	// leaving a half-retired source. The sweep uses a detached, bounded context:
	// a dropped request or route timeout must not skip it.
	sweepCtx, cancelSweep := context.WithTimeout(context.Background(), migrationSweepTimeout)
	recoveryPending = true
	if err := r.opts.SessionMigration.TransferMail(sweepCtx, opID, sourceID, dstID, nil); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: post-close migration mail sweep to %s: %v\n", sourceID, dstID, err)
	} else if r.verifyMoveClose(sourceID, dstID) {
		recoveryPending = !r.completeMoveTransfer(sweepCtx, opID, dstID)
	}
	cancelSweep()
	if recoveryPending {
		r.holdMoveRecipient(opID, dstID)
	}

	// Move label continuity: once the source is closed, restore the source's
	// label on the destination if creation had to dedupe it.
	if srcLabel != "" && dstSt.Label != srcLabel {
		r.renameMigratedLeadLabel(dstID, dstRec.Root, srcLabel)
	}

	if !recoveryPending {
		dstConv.releaseMigrationHold()
	}
	return wsdashboard.SessionMigrationResult{
		ReplyID:       dstID,
		Mode:          req.Mode,
		Root:          dstRec.Root,
		SourceRetired: true,
	}, nil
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
	active := map[string]struct{}{}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for id, c := range r.convs {
		if id != dstID {
			convs = append(convs, c)
		}
	}
	r.mu.Unlock()
	for _, c := range convs {
		prev := c.record()
		if prev.ClosedAt == "" {
			active[prev.ReplyID] = struct{}{}
		}
	}
	var (
		assigned = targetLabel
		err      error
	)
	if r.initializeLeadLabel != nil {
		assigned, err = r.initializeLeadLabel(dstID, targetLabel, active)
	} else if r.meta != nil {
		err = r.meta.SetLabel(context.Background(), dstID, targetLabel)
	} else {
		err = wsdashboard.WriteSessionLabel(wsdashboard.SessionDir(r.opts.Dir, dstID), targetLabel)
	}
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
