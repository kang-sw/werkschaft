package wsagent

import (
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
)

// A request keeps its identity as its handoff advances. Compare the existing
// handoff fields on reopen: older writers rebuild PendingCompaction and lose
// new nested fields. Held sends and coalesced hints can change independently.
func (j *unansweredJournal) handoffFence(pc *PendingCompaction) string {
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q %q %d %t %t ", j.TurnID, j.RequestID, pc.Stage, pc.Origin, pc.AfterSeq, pc.ResumeInternal, pc.RestoreBundle)
	h.Write([]byte(pc.Note))
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (rec *Record) matchesUnanswered() bool {
	j, pc := rec.UnansweredInputs, rec.PendingCompaction
	return j != nil && j.TurnID != "" && j.RequestID != "" && pc != nil && pc.Resume &&
		j.Stage == pc.Stage && j.Fence == j.handoffFence(pc)
}

// Only an existing owner may advance to a new stage. A new request must
// acquire its own accepted prefix at a validated cut.
func (rec *Record) rebindUnanswered() {
	j, pc := rec.UnansweredInputs, rec.PendingCompaction
	if j == nil || j.RequestID == "" {
		return
	}
	if pc == nil || !pc.Resume {
		rec.UnansweredInputs = nil
		return
	}
	next := *j
	next.Progress = rec.unansweredProgress()
	next.Stage, next.Fence = pc.Stage, j.handoffFence(pc)
	if pc.Stage == compactStageRetired {
		next.QueueRetired = true
	}
	rec.UnansweredInputs = &next
}

func (rec *Record) cancelPendingCompaction() {
	rec.PendingCompaction = nil
	rec.rebindUnanswered()
}

func (rec *Record) freezeUnanswered() {
	j := rec.UnansweredInputs
	if j == nil || j.RequestID != "" {
		return
	}
	n := j.pendingStart()
	current := j.StartedAt == rec.TurnStartedAt && j.StartSeq == rec.TurnStartSeq
	if rec.DurableTurn != nil {
		// A child checkpoint may already have closed the timing boundary.
		current = rec.DurableTurn.ID == j.TurnID
	}
	if n == 0 || j.TurnID == "" || !current || j.Sends > rec.Sends ||
		rec.PendingCompaction == nil || !rec.PendingCompaction.Resume {
		rec.UnansweredInputs = nil
		return
	}
	next := *j
	next.Entries = slices.Clone(j.Entries[:n])
	next.RequestID, next.IssuedFor = newReportID(), ""
	next.Progress = rec.unansweredProgress()
	next.Stage, next.Fence = rec.PendingCompaction.Stage, next.handoffFence(rec.PendingCompaction)
	rec.UnansweredInputs = &next
}

// Only a fresh response to a request containing these exact receipts can
// retire accepted entries early. Candidates and later receipts stay ordered.
func (c *conv) answerDurableSteers(turnID string, ids []string) {
	j := c.rec.UnansweredInputs
	if j == nil || j.RequestID != "" || j.TurnID != turnID || c.rec.DurableTurn == nil || c.rec.DurableTurn.ID != turnID {
		return
	}
	answered := make(map[string]bool, len(ids))
	for _, id := range ids {
		answered[id] = true
	}
	remove := func(in unansweredInput) bool { return in.Accepted != 0 && answered[in.ID] }
	if !slices.ContainsFunc(j.Entries, remove) {
		return
	}
	next := *j
	next.Entries = slices.DeleteFunc(slices.Clone(j.Entries), remove)
	if err := c.commitDurableRecord(func(rec *Record) {
		rec.UnansweredInputs = &next
		if len(next.Entries) == 0 {
			rec.UnansweredInputs = nil
		}
	}, nil); err != nil {
		c.durableTurnError("save answered steering", err)
	}
}

// A hard-cap or reconciliation cut may have no persisted manual request.
// Give it the same recovery boundary as an explicit queued continuation.
func (c *conv) unansweredHandoff(sends uint64) *PendingCompaction {
	req := c.compactPending
	origin := wslive.TriggerManual
	if req.auto {
		origin = wslive.TriggerAuto
	}
	return &PendingCompaction{
		Stage: compactStageQueued, Resume: true, ResumeInternal: req.internal, Origin: origin,
		AfterSeq: c.seq, RotatedAfterSends: &sends, Hint: req.hint,
	}
}

// Native RPC success can precede UserTaken. Retire exactly those accepted
// queue copies with the normal claim, coverage, passive and board receipts.
// The unaccepted suffix still belongs to unsteer and process recovery.
func (c *conv) settleCutSteers() {
	j := c.rec.UnansweredInputs
	if j == nil || j.RequestID == "" || len(c.steered) == 0 {
		return
	}
	accepted := make(map[int]bool)
	for _, in := range j.Entries {
		if in.Seq > 0 && in.Accepted != 0 {
			accepted[in.Seq] = true
		}
	}
	for i := 0; i < len(c.steered); {
		s := c.steered[i]
		if s.origin == nil && accepted[s.Seq] {
			c.steerTakenAt(i, false)
			continue
		}
		i++
	}
}

// The loop has already attributed the abort. Freeze before unsteer, parent
// settlement and holder retirement. A durable turn instead does this inside
// the transaction retiring its input.
//
// Inside the consented cutover window (cutoverProtected) neither form
// runs: the journal is retained verbatim for the post-serving lifecycle
// instead of being cleared (uncut) or frozen/discarded (cut). Every
// caller — processEnded, reattach failure, replay — passes through this
// one gate, so no startup or reattach path can discard a candidate's
// unanswered inputs during cutover.
func (c *conv) settleNativeUnanswered(cut bool) {
	j := c.rec.UnansweredInputs
	if j == nil || j.RequestID != "" || c.rec.DurableTurn != nil {
		return
	}
	if c.cutoverProtected() {
		return
	}
	if !cut {
		c.update(func(rec *Record) { rec.UnansweredInputs = nil })
		return
	}
	// Batch all receipt mutations into the cut checkpoint. Even a failed
	// write must keep deferred claims and bubbles behind that checkpoint.
	c.wmu.Lock()
	deferred := c.deferRecordPersist
	c.deferRecordPersist = true
	c.wmu.Unlock()
	c.update(func(rec *Record) {
		if j.pendingStart() > 0 && rec.PendingCompaction == nil && c.compactPending != nil && c.compactPending.resume {
			rec.PendingCompaction = c.unansweredHandoff(rec.Sends)
		}
		rec.freezeUnanswered()
	})
	c.settleCutSteers()
	c.wmu.Lock()
	c.deferRecordPersist = deferred
	if c.recordDirty {
		c.persistRecord()
	}
	c.unansweredSavePending = c.recordDirty
	c.wmu.Unlock()
	c.retrySteerClaims()
}

func (c *conv) unansweredSaved() bool {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return !c.recordDirty && !c.deferRecordPersist
}

// Leads lack the open worker settlement used by replayDone. Persist the
// successful interrupt with its queued request, without accepting a single
// outstanding candidate or treating the interrupt as a completed cut.
func (c *conv) recordLeadCut(req *compactRequest) {
	if !c.rec.Lead || !req.resume || c.rec.DurableTurn != nil || c.rec.UnansweredInputs == nil || c.rec.UnansweredInputs.RequestID != "" {
		return
	}
	c.update(func(rec *Record) {
		if rec.PendingCompaction == nil {
			rec.PendingCompaction = c.unansweredHandoff(rec.Sends)
		}
		next := *rec.UnansweredInputs
		next.IssuedFor = next.handoffFence(rec.PendingCompaction)
		rec.UnansweredInputs = &next
	})
}

func (c *conv) reconcileLeadUnanswered(boundary bool) {
	j, pc := c.rec.UnansweredInputs, c.rec.PendingCompaction
	if j == nil || j.RequestID != "" {
		return
	}
	issued := c.hasQueuedTaskResume() && j.IssuedFor != "" && j.IssuedFor == j.handoffFence(pc)
	if c.turn {
		if issued {
			c.compactCut.recovered = c.compactPending
		}
		return
	}
	if boundary {
		cut := issued && c.replayTurnReason == wslive.TurnAborted && c.replayTurnError == ""
		c.settleNativeUnanswered(cut)
	}
}
