package wsagent

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// The logical turn can outlive its prompt and its holder. An interim child
// settlement, for example, closes the timing boundary and advances Voided.
// Save the corresponding record state alongside each ownership transition so
// progress made by a writer unaware of the journal is visible on reopen.
type unansweredProgress struct {
	OpenGen   uint64   `json:"open_gen,omitempty"`
	Open      bool     `json:"open,omitempty"`
	StartedAt int64    `json:"started_at,omitempty"`
	StartSeq  uint64   `json:"start_seq,omitempty"`
	Voided    uint64   `json:"voided,omitempty"`
	Last      lastTurn `json:"last"`
}

func (rec *Record) unansweredProgress() *unansweredProgress {
	p := &unansweredProgress{
		OpenGen: rec.OpenGen, Open: rec.TurnOpen, Voided: rec.Voided,
		StartedAt: rec.TurnStartedAt, StartSeq: rec.TurnStartSeq,
	}
	if rec.LastTurn != nil {
		p.Last = *rec.LastTurn
	}
	return p
}

func (rec *Record) checkpointUnanswered() {
	if j := rec.UnansweredInputs; j != nil {
		next := *j
		next.Progress = rec.unansweredProgress()
		rec.UnansweredInputs = &next
	}
}

func (rec *Record) currentUnanswered(durable bool) bool {
	j, pc := rec.UnansweredInputs, rec.PendingCompaction
	if j == nil || j.TurnID == "" || rec.ClosedAt != "" || j.Sends > rec.Sends || rec.TurnMark > j.Sends || rec.Drained > j.Sends {
		return false
	}
	if j.Progress != nil {
		if *j.Progress != *rec.unansweredProgress() {
			return false
		}
	} else if j.StartedAt != rec.TurnStartedAt || j.StartSeq != rec.TurnStartSeq ||
		rec.LastTurn != nil && !rec.TurnOpen && rec.LastTurn.Mark >= j.Sends {
		return false
	}
	if j.RequestID != "" {
		return rec.DurableTurn == nil && rec.matchesUnanswered() && j.pendingStart() > 0
	}
	if durable {
		return rec.DurableTurn != nil && rec.DurableTurn.ID == j.TurnID
	}
	if pc != nil && (pc.Stage != compactStageQueued || !pc.Resume) {
		return false
	}
	return j.IssuedFor == "" || pc != nil && j.IssuedFor == j.handoffFence(pc)
}

// Called before the actor is exposed. Only fresh plain mail has no other
// owner between staging and submission. A queued batch remains in Mail,
// and staged inbox input still has its claim. Never infer identity by text.
func (c *conv) recoverUnanswered() bool {
	rec := &c.rec
	j := rec.UnansweredInputs
	if j == nil {
		return false
	}
	durable := c.r.durableProcess(rec.Backend)
	current := !c.recoveringBoardSidecar && rec.currentUnanswered(durable)
	if !current {
		if c.cutoverProtected() && !c.recoveringBoardSidecar {
			// A protected candidate keeps its journal (and a claimed
			// handoff's PendingCompaction) verbatim through this
			// recovery instead of persisting its removal here and
			// restoring it later: an identityless crash restart (the
			// dead binding already cleared) re-derives the same
			// retention, associated transfers already persisted ride
			// Queued/Mail/Reports, and recovery performs no transfer
			// in this branch, so nothing replays twice. Ordinary
			// starts discard the stale journal exactly as before.
			return true
		}
		if rec.matchesUnanswered() && sessionRecoveryOf(*rec) == nil {
			rec.PendingCompaction = nil
		}
		rec.UnansweredInputs = nil
		return true
	}
	if durable {
		return false
	}
	if j.RequestID != "" {
		// A missing holder cannot retain a backend queue. A fresh process
		// must never receive a clear intended for the previous holder.
		if rec.HolderID == "" && !j.QueueRetired {
			next := *j
			next.QueueRetired = true
			rec.UnansweredInputs = &next
			return true
		}
		return false
	}
	var fresh []string
	first := j.pendingStart()
	for _, in := range j.Entries[first:] {
		if in.Seq == 0 && in.FreshMail {
			fresh = append(fresh, in.Mail)
		}
	}
	if len(fresh) > 0 {
		rec.Mail = slices.Concat(fresh, rec.Mail)
	}
	if rec.HolderID == "" {
		if c.cutoverProtected() {
			// Identityless protected restart: the fresh entries above
			// transferred to Mail in this same in-memory recovery, so
			// prune exactly those Seq-less unaccepted entries (the
			// holder branch below keeps the same prune) instead of
			// nil-ing the whole journal. The recovery persist writes
			// Mail and the pruned journal atomically; a crash before
			// it redoes the transfer once from the untouched disk
			// journal, and a crash after it cannot prepend twice.
			// Remaining (Seq-carrying) entries stay verbatim.
			next := *j
			next.Entries = slices.DeleteFunc(slices.Clone(j.Entries), func(in unansweredInput) bool { return in.Accepted == 0 && in.Seq == 0 })
			if len(next.Entries) == 0 {
				rec.UnansweredInputs = nil
			} else {
				rec.UnansweredInputs = &next
			}
			return true
		}
		rec.UnansweredInputs = nil
		return true
	}
	if !slices.ContainsFunc(j.Entries[first:], func(in unansweredInput) bool { return in.Seq == 0 }) {
		return false
	}
	next := *j
	next.Entries = slices.DeleteFunc(slices.Clone(j.Entries), func(in unansweredInput) bool { return in.Accepted == 0 && in.Seq == 0 })
	rec.UnansweredInputs = &next
	if len(next.Entries) == 0 {
		rec.UnansweredInputs = nil
	}
	return true
}

// Startup checks the full fence once. Live transitions rebind in the same
// transaction, so replay events need only inspect the immutable owner.
func (c *conv) frozenCut() bool {
	j, pc := c.rec.UnansweredInputs, c.rec.PendingCompaction
	return j != nil && j.RequestID != "" && pc != nil && pc.Resume && pc.Stage == j.Stage
}

// Workers already track native commands. A lead only needs this additional
// checkpoint when a cut is carrying accepted input.
func (c *conv) tracksNativeHandoff() bool {
	return !c.rec.Lead || c.frozenCut()
}

func (c *conv) canRecoverFrozenCut() bool {
	return c.frozenCut() && !c.closedMirror.Load() && !c.hiddenMirror.Load() && !c.crossHarnessRejoin &&
		c.released() == "" && c.r.admitWorkerRecord(c.record()) == nil
}

// A holder can disappear between dispatch and the retirement checkpoint.
// Convert a bound command to a processless rotation. A completed checkpoint
// already owns its exact note and only needs ordinary launch admission.
func (rec *Record) retireMissingCutHolder() bool {
	pc := rec.PendingCompaction
	if pc.Stage != compactStageQueued && pc.Stage != compactStageRunning {
		return false
	}
	pc = clonePendingCompaction(pc)
	pc.Stage, pc.AfterSeq, pc.RotatedAfterSends = compactStageRetired, 0, nil
	rec.PendingCompaction = pc
	rec.rebindUnanswered()
	return true
}

// The first kick may consume the handoff before it checks for orphan
// claims. Reserve accepted claim names before discarding even a stale
// journal. Queued and still-steered entries retain their existing owner.
func (c *conv) reserveUnansweredClaims(j *unansweredJournal) {
	if j == nil {
		return
	}
	accepted := make(map[string]bool)
	for _, in := range j.Entries[:j.pendingStart()] {
		for _, q := range in.Queued {
			for _, name := range q.InboxClaims {
				accepted[name] = true
			}
		}
	}
	if len(accepted) == 0 && len(c.rec.DurableInboxClaims) == 0 {
		return
	}
	for _, name := range c.committedClaims() {
		delete(accepted, name)
	}
	claims := &c.pendingSteerClaims
	if c.r.durableProcess(c.rec.Backend) {
		// Use the existing durable acknowledgement path, including its
		// retry gate before a continuation replaces the claim list.
		claims = &c.rec.DurableInboxClaims
		for _, name := range *claims {
			delete(accepted, name)
		}
		*claims = slices.Clone(*claims)
	}
	for name := range accepted {
		*claims = append(*claims, name)
	}
	c.recheckSteerClaims = len(*claims) > 0
}

// A move may also fail partway through a batch. Retry only files that
// still exist, never the identities from an earlier acknowledgement.
func (c *conv) filterSteerClaims() bool {
	pending, err := wsinbox.ClaimNames(c.inbox)
	if err != nil {
		return false
	}
	present := make(map[string]bool, len(pending))
	for _, name := range pending {
		present[name] = true
	}
	missing := func(name string) bool { return !present[name] }
	c.pendingSteerClaims = slices.DeleteFunc(c.pendingSteerClaims, missing)
	if c.r.durableProcess(c.rec.Backend) && !c.inboxClaimsAcked {
		c.mu.Lock()
		c.rec.DurableInboxClaims = slices.DeleteFunc(slices.Clone(c.rec.DurableInboxClaims), missing)
		c.mu.Unlock()
	}
	c.recheckSteerClaims = false
	return true
}
