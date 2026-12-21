// runner_cutover.go holds the consented cutover startup path: lifecycle
// settlement for dead-holder candidates completes before the caller may
// publish the daemon endpoint.
package wsagent

import (
	"errors"
	"fmt"
)

// StartForCutoverPublication is the pending-floor-recovery variant of
// StartForPublication. The caller invokes it instead of StartForPublication
// only after a committed minor-floor crossing, with ids naming the
// consented candidate conversations whose prior-minor holders are verified
// gone. Candidate kinds include closed records, missing/dead bindings,
// plain ordinary open turns, durable turns, records with a stale HostPID
// but no HolderID, and shard-held workers.
//
// Unlike StartForPublication it does not return until the holder scan —
// shard pass included — has run and every resident candidate has been
// settled on its own loop through the existing lifecycle:
// checkReattach/processGone (dead holder identity cleared only there or in
// the residual pass below), processEnded/interrupted settlement for
// ordinary open turns, requeueSteered for unconfirmed steers with the
// UnansweredInputs journal retained verbatim, and durable input retained
// for resumeDurableTurn. A shard pass that never completes does not
// block this call forever: see awaitCutoverBarriers.
// Fresh process launches stay deferred until serving closes, exactly as in
// StartForPublication; durable turns resume on the post-serving kick.
//
// IDs with no resident conversation are a no-op, not an error: closed and
// settled historical associations (including records whose registration was
// just marked stopped with settled history — historicalSettledAssociationBase
// keeps them historical when no work is pending), registration-only IDs
// with no agent record, and unknown IDs. Registration repairs themselves
// remain the dashboard startup code's job before this call; this method
// never writes a registration for a non-resident ID. A resident candidate
// whose settlement cannot persist (failed record write, pending settlement,
// or a still-replaying surviving process) makes the returned error non-nil
// so the caller keeps the recovery pending and retries on the next start;
// nothing is hand-zeroed and no completion/Ack is fabricated. Settlement is
// idempotent: a crash after the dead identity was cleared but before
// interrupted/processEnded ran leaves TurnOpen (ordinary) or the retained
// DurableTurn (durable) in the record, and the next cutover start settles
// or resumes it consistently.
//
// Retention protection is scoped to this call: while serving is still open,
// lifecycle settlement for a candidate ID retains its DurableTurn and
// UnansweredInputs (see cutoverProtects) instead of settling/discarding
// them as ordinary process loss does. The protection lapses when serving
// closes, and Start/StartForPublication install no protection, so
// same-minor startup keeps its existing behavior exactly. serving must be
// the non-nil publication gate, as for StartForPublication.
func (r *Runner) StartForCutoverPublication(notify func(replyID, project string), serving <-chan struct{}, ids []string) error {
	// Install the candidate set before startup loads any loop or holder
	// scan, so processGone/interrupted/processEnded settlement during
	// startWithServing already retains candidate payloads.
	r.setCutoverCandidates(ids)
	r.startWithServing(notify, serving)
	err := r.awaitCutoverBarriers(ids)
	if err == nil {
		err = r.settleCutoverCandidates(ids)
	}
	// Deferred kicks wake exactly as in StartForPublication, whether or not
	// settlement succeeded: the caller only closes serving after a nil
	// error, and until then fresh launches remain deferred.
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		select {
		case <-serving:
			r.kickAfterServing()
		case <-r.quit:
		}
	}()
	return err
}

// setCutoverCandidates replaces the consented candidate set (nil clears
// it). The map is replaced, never mutated, so readers that fetched it
// under startupMu may consult it after releasing the lock.
func (r *Runner) setCutoverCandidates(ids []string) {
	var set map[string]struct{}
	if len(ids) > 0 {
		set = make(map[string]struct{}, len(ids))
		for _, id := range ids {
			if id != "" {
				set[id] = struct{}{}
			}
		}
	}
	r.startupMu.Lock()
	r.cutoverCandidates = set
	r.startupMu.Unlock()
}

// cutoverProtects reports whether id is a consented candidate of the
// current cutover generation whose serving gate is still open. It is the
// single gate for every retention deviation from ordinary lifecycle
// settlement, so the deviation cannot outlive the cutover window or leak
// into a same-minor start (which installs no candidate set).
func (r *Runner) cutoverProtects(id string) bool {
	if r == nil || id == "" {
		return false
	}
	r.startupMu.RLock()
	set, serving := r.cutoverCandidates, r.serving
	r.startupMu.RUnlock()
	if serving == nil {
		return false
	}
	if _, ok := set[id]; !ok {
		return false
	}
	select {
	case <-serving:
		return false
	default:
		return true
	}
}

// cutoverProtected reports whether this conversation's payloads are
// retention-protected for the current cutover generation.
func (c *conv) cutoverProtected() bool {
	return c != nil && c.r != nil && c.r.cutoverProtects(c.rec.ReplyID)
}

// retainCutoverUnanswered restores a journal snapshot taken before a
// lifecycle settlement step when that step retired the journal as an
// ordinary process-loss disposition (terminal settlement checkpoint,
// steered-candidate discard) while this conversation is retention-
// protected. It is a no-op outside the cutover window, when no snapshot
// was taken, when the journal survived on its own, or after close.
// Payloads the step requeued (steered reports) stay requeued; the
// restored journal is cleared again by the ordinary lifecycle once the
// protection lapses at serving.
func (c *conv) retainCutoverUnanswered(journal *unansweredJournal) {
	if journal == nil || c.closed || c.rec.UnansweredInputs != nil || !c.cutoverProtected() {
		return
	}
	c.update(func(rec *Record) {
		if rec.UnansweredInputs == nil {
			rec.UnansweredInputs = journal
		}
	})
}

// awaitCutoverBarriers waits for the non-shard rejoin barrier and, when a
// candidate actually needs the shard pass, for that pass. The shard pass
// retries incomplete inventories indefinitely in the background (ordinary
// StartForPublication never waits on it); a cutover wait must not block
// forever behind it. So the wait ends on the first incomplete-inventory
// signal: with no shard candidate it proceeds (the non-shard pass already
// settled every candidate), and with a shard candidate it returns a
// retryable error and leaves that candidate untouched for the next start
// rather than settling it from incomplete absence evidence.
func (r *Runner) awaitCutoverBarriers(ids []string) error {
	select {
	case <-r.rejoined:
	case <-r.quit:
		return errors.New("agent: cutover startup stopped before holder rejoin completed")
	}
	r.startupMu.RLock()
	shardDone, shardIncomplete := r.shardStartupDone, r.shardStartupIncomplete
	r.startupMu.RUnlock()
	if shardDone == nil {
		return nil
	}
	select {
	case <-shardDone:
		return nil
	case <-shardIncomplete:
		// A completing pass may have finished concurrently; prefer its
		// evidence over the earlier incomplete signal.
		select {
		case <-shardDone:
			return nil
		default:
		}
		if !r.cutoverHasShardCandidate(ids) {
			return nil
		}
		return errors.New("agent: cutover startup shard holder scan incomplete: retry cutover recovery on the next start")
	case <-r.quit:
		return errors.New("agent: cutover startup stopped before shard holder scan completed")
	}
}

// cutoverHasShardCandidate reports whether any candidate still carries a
// shard-namespace holder binding, i.e. only the shard startup pass can
// prove its holder gone. A candidate whose binding a crash already
// cleared needs no shard evidence and does not count.
func (r *Runner) cutoverHasShardCandidate(ids []string) bool {
	for _, id := range ids {
		if id == "" {
			continue
		}
		if rec, ok := r.memoryRecordOf(id); ok && shardStartup.covers(rec.HolderID) {
			return true
		}
	}
	return false
}

func (r *Runner) settleCutoverCandidates(ids []string) error {
	seen := make(map[string]bool, len(ids))
	var errs []error
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if err := r.settleCutoverCandidate(id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// settleCutoverCandidate settles one candidate on its conversation loop.
// A missing or ended loop (closed, historical, handed-off, or
// registration-only ID) is a no-op success.
func (r *Runner) settleCutoverCandidate(id string) error {
	r.mu.Lock()
	c := r.convs[id]
	r.mu.Unlock()
	if c == nil {
		return nil
	}
	var settleErr error
	if !c.do(func() { settleErr = c.settleCutoverLocked() }) {
		// The loop ended (closed at startup or retired): settlement is
		// complete only if the durable record no longer shows an open
		// ordinary turn or a dead binding.
		rec := c.record()
		if rec.ClosedAt != "" || rec.handedOff() || rec.historicalAssociation {
			return nil
		}
		return fmt.Errorf("agent %s: cutover settlement incomplete: conversation loop ended", id)
	}
	return settleErr
}

// settleCutoverLocked runs on the conversation loop. It preserves the
// checkReattach -> processGone -> processEnded sequence the holder scan
// already ran (checkReattach here is idempotent after it) and settles the
// residual processless cases that sequence never reaches: a stale HostPID
// with no HolderID, an ordinary open turn whose identity a crash cleared
// before interrupted(), and unconfirmed steers on a processless candidate.
func (c *conv) settleCutoverLocked() error {
	if c.closed || c.rec.ClosedAt != "" || c.rec.handedOff() {
		return nil
	}
	if c.replaying && c.proc != nil {
		c.checkReattach()
		if c.closed || c.rec.ClosedAt != "" || c.rec.handedOff() {
			return nil
		}
	}
	if c.proc != nil {
		if c.replaying {
			// A surviving process the scan could not yet classify: the
			// caller verified no prior holder survives, so completing
			// settlement elsewhere (next start) is the safe outcome —
			// never force-clear a live binding here.
			return fmt.Errorf("agent %s: cutover settlement incomplete: holder %s still replaying", c.rec.ReplyID, c.rec.HolderID)
		}
		return nil
	}
	// No process: the scan barriers above already proved the holder gone,
	// so a replay left pending by a failed reattach (or by processGone,
	// which clears it the same way) is conclusively over. Clearing it
	// here lets the post-serving kick resume retained durable input
	// instead of waiting on a replay that can never arrive.
	c.replaying, c.replayAsked, c.rejoinErr = false, false, ""
	// A processless conversation is not running a turn, whatever a failed
	// reattach left marked: clear it so the post-serving kick can resume
	// retained durable input (submitDurableTurn re-marks it) instead of
	// waiting on a turn no process is running.
	c.setStatus(func() { c.turn = false })
	// Clear only the dead binding, mirroring processGone. This
	// is a no-op write when the scan's processGone already cleared it.
	if c.rec.HolderID != "" || c.rec.HostPID != 0 || c.rec.HolderSeq != 0 {
		if err := c.update(func(rec *Record) {
			rec.HolderID, rec.HostPID, rec.HolderSeq = "", 0, 0
			if !rec.Lead {
				rec.HandedOffAt = ""
			}
		}); err != nil {
			return fmt.Errorf("agent %s: clear dead holder binding: %w", c.rec.ReplyID, err)
		}
		c.writeRegistration()
	}
	durable := c.rec.DurableTurn != nil
	// Snapshot before settlement: interrupted()'s checkpoint and
	// requeueSteered's candidate discard retire the journal as ordinary
	// terminal dispositions (see retainCutoverUnanswered).
	retainedJournal := c.rec.UnansweredInputs
	if !durable && c.rec.TurnOpen {
		// Ordinary open turn: interrupted() settles it (child mail to a
		// surviving parent, or the startup orphan close already applied)
		// without fabricating completion. Durable turns skip this: the
		// journaled input resumes after serving.
		c.interrupted()
	}
	// Retained UnansweredInputs survive cutover settlement verbatim: the
	// ordinary processEnded settleNativeUnanswered(false) clearing is a
	// process-loss disposition, not a migration one, and discarding the
	// journal here would lose unconfirmed steers the lifecycle must
	// requeue or resume after serving. Queued/Mail/Reports likewise stay
	// in the record; only the dead binding above was cleared.
	if c.requeueSteered() && !c.closed && !c.quitting {
		c.signalInbox()
	}
	c.retainCutoverUnanswered(retainedJournal)
	if err := c.cutoverSettlementErr(); err != nil {
		return err
	}
	if !c.closed && !c.quitting && !c.crossHarnessRejoin {
		// Mirrors processGone's tail: unpublished kicks defer until
		// serving (durable turns resume then); a closed serving channel
		// resumes them now that settlement is complete.
		c.kick()
	}
	return nil
}

// cutoverSettlementErr reports why settlement is not yet durable: a pending
// settlement retry, an unflushed record write, or residual open state the
// lifecycle did not settle. The caller keeps cutover recovery pending on
// any of these instead of publishing over a half-settled record.
func (c *conv) cutoverSettlementErr() error {
	if c.pendingSettlement != nil {
		return fmt.Errorf("agent %s: cutover settlement incomplete: turn settlement pending persistence", c.rec.ReplyID)
	}
	c.flushRecord()
	c.wmu.Lock()
	dirty := c.recordDirty
	c.wmu.Unlock()
	if dirty {
		return fmt.Errorf("agent %s: cutover settlement incomplete: record write pending", c.rec.ReplyID)
	}
	if c.rec.DurableTurn == nil && c.rec.TurnOpen && !c.closed && c.rec.ClosedAt == "" && !c.rec.handedOff() {
		return fmt.Errorf("agent %s: cutover settlement incomplete: turn still open", c.rec.ReplyID)
	}
	if c.rec.HolderID != "" || c.rec.HostPID != 0 {
		return fmt.Errorf("agent %s: cutover settlement incomplete: dead holder binding retained", c.rec.ReplyID)
	}
	return nil
}
