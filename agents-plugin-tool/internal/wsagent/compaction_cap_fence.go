package wsagent

import (
	"fmt"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// compactCapAbort is a worker's cap-abort fence, recorded when a turn ends
// with "compaction rotation cap reached" (compactTurnRotationCap). While it
// is set (conv.compactCapAborted != nil, workers only), kickInput starts no
// turn for stale or system input: system notices (Entry.SystemNotice,
// Entry.EventID, Entry.Cron) and anything that arrived before the abort are
// drained through the normal drain bookkeeping and dropped, so neither the
// worker restarts on an uncompacted session nor its parent stays pinned
// awake (keepsAwakeLocked). Genuine post-abort owner/parent input, or an
// explicit parent ws/compact, clears the fence. Loop-written under conv.mu so
// cross-conv readers (such as parent refreshHolding scans) can inspect it
// safely under conv.mu; in-memory only.
type compactCapAbort struct {
	// at is the abort instant (Runner opts.Now); inbox entries whose SentAt
	// is not after it are pre-abort.
	at time.Time
	// sends is the conversation's send count at the abort: when no send
	// came after it, every held inbox entry is pre-abort.
	sends uint64
	// mail snapshots the claimed mail at the abort (fenceMail: Record.Mail).
	// Mail has no send counter, so its pre-abort set is these identities
	// (matched as a multiset).
	mail []string
}

// recordCapAbortFence fences a worker whose turn ended with the compaction
// rotation-cap abort. It runs in the loop, at the turn end, before the
// turn end's kick. Child mail the debounce still holds in the mailbox
// arrived before the abort: it is claimed (without a kick) into the
// snapshot first, so its later claim does not read as post-abort mail.
func (c *conv) recordCapAbortFence() {
	if c.rec.Lead {
		return
	}
	if c.mailDebounce.armed.Load() {
		c.claimMailNoKick()
	}
	// Compute the snapshot before locking c.mu because sendCount acquires c.mu.
	fence := &compactCapAbort{at: c.r.opts.Now(), sends: c.sendCount(), mail: slices.Clone(c.fenceMail())}
	// Write under c.mu so cross-conv readers (parent refreshHolding) never race.
	c.mu.Lock()
	c.compactCapAborted = fence
	c.mu.Unlock()
	fmt.Fprintf(c.r.opts.Log, "agent %s: compaction cap fence: rotation cap reached; stale and system input will not restart the worker until genuine parent input or ws/compact\n", c.rec.ReplyID)
}

// capFenceSystem reports whether e is a system entry under the fence: a
// daemon notice, an exec or other event notice, or a scheduled prompt.
func capFenceSystem(e wsinbox.Entry) bool {
	return e.SystemNotice || e.EventID != "" || e.Cron != nil
}

// capFenceKind names a dropped inbox entry's kind for the log and audit.
func capFenceKind(e wsinbox.Entry) string {
	switch {
	case e.SystemNotice:
		return "system_notice"
	case e.EventID != "":
		return "exec_notice"
	case e.Cron != nil:
		return "cron"
	}
	return "inbox"
}

// capFenceGenuineHeld reports the first held entry that is genuine recovery
// input: not a system entry, and sent after the abort (a send came after
// the fence's watermark and its SentAt is after the abort instant).
func capFenceGenuineHeld(fence *compactCapAbort, held []wsinbox.Record, sends uint64) (wsinbox.Record, bool) {
	if sends <= fence.sends {
		return wsinbox.Record{}, false
	}
	at := fence.at.UnixMilli()
	for _, rec := range held {
		if !capFenceSystem(rec.Entry) && rec.Entry.SentAt > at {
			return rec, true
		}
	}
	return wsinbox.Record{}, false
}

// capFenceNewMail reports whether mail holds an item that is not in the
// fence's abort-time snapshot (matched as a multiset): mail claimed after
// the abort is genuine recovery input.
func capFenceNewMail(snapshot, mail []string) bool {
	left := make(map[string]int, len(snapshot))
	for _, m := range snapshot {
		left[m]++
	}
	for _, m := range mail {
		if left[m] == 0 {
			return true
		}
		left[m]--
	}
	return false
}

// drainCapFenceInbox classifies the held inbox against fence and, when no
// held entry is genuine recovery input, drains every held entry. Holding
// wmu across the classification and the drain keeps a Send from landing
// between them, so a genuine message is never drained as stale. The
// drain goes through the normal bookkeeping (held/heldExec, the dashboard's
// drain transition); the caller ends the transition (endInboxDrain) when
// drained is true.
func (c *conv) drainCapFenceInbox(fence *compactCapAbort) (recs []wsinbox.Record, covered uint64, senders map[string]string, genuine string, drained bool) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	held, err := wsinbox.Held(c.inbox)
	if err == nil {
		c.syncHeldSnapshotLocked(held)
	}
	covered = c.sends
	c.mu.Unlock()
	if rec, ok := capFenceGenuineHeld(fence, held, covered); ok {
		return nil, covered, nil, "inbox " + rec.ID(), false
	}
	c.beginInboxDrain()
	recs, _ = wsinbox.Drain(c.inbox)
	c.mu.Lock()
	c.trackInboxRecordsLocked(recs)
	c.consumeHeldRecordsLocked(recs)
	for _, d := range c.deliverySenders {
		if senders == nil {
			senders = make(map[string]string)
		}
		senders[d.name] = d.sender
	}
	c.mu.Unlock()
	return recs, covered, senders, "", true
}

// applyCapAbortFence runs in kickInput for a non-durable worker under a
// cap-abort fence, after compactIdle returned without holding the inbox
// and before any process start. Genuine post-abort input (a held entry
// sent after the abort that is no system notice, or mail claimed after it)
// lifts the fence, and kickInput delivers everything with it: stale items
// ride along with the recovery input, which compacts first
// (preTurnHardCompaction). Otherwise every held entry, queued input,
// orphaned claim and claimed mail is pre-abort or system input: it is
// drained and dropped, logged and audited one by one, with no process
// start and no change to the rotation budget. Queued Record.Reports are
// kept for the next genuine turn. Reports true when kickInput returns.
func (c *conv) applyCapAbortFence(pending []wsinbox.Record) bool {
	fence := c.compactCapAborted
	if capFenceNewMail(fence.mail, c.fenceMail()) {
		c.liftCapAbortFence("mail")
		return false
	}
	recs, covered, senders, genuine, drained := c.drainCapFenceInbox(fence)
	if !drained {
		c.liftCapAbortFence(genuine)
		return false
	}
	defer c.endInboxDrain()
	c.inboxMutated(len(recs))
	c.cutoverInstructionLeft(recs)
	c.drained = covered
	for _, rec := range recs {
		c.capFenceDropped(capFenceKind(rec.Entry), senders[rec.Name], rec.ID())
	}
	var claims []string
	for _, rec := range pending {
		claims = append(claims, rec.Name)
		c.capFenceDropped(capFenceKind(rec.Entry), "", rec.ID())
	}
	for _, input := range c.rec.Queued {
		claims = append(claims, input.InboxClaims...)
		c.capFenceDropped("queued", "", "")
	}
	if len(claims) > 0 {
		if err := wsinbox.AcknowledgeClaims(c.inbox, claims); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: compaction cap fence: acknowledge dropped claims: %v\n", c.rec.ReplyID, err)
		} else {
			c.inboxMutated(len(claims))
		}
	}
	c.checkedOrphanClaims = true
	// Dropped text never applies its actions. The entries drained above were
	// not prepared.
	c.discardStaged(append(stagedRecordIDs(pending), queuedStagedIDs(c.rec.Queued)...))
	mail := slices.Clone(c.rec.Mail)
	for range mail {
		c.capFenceDropped("mail", "", "")
	}
	if len(mail) > 0 {
		// A remote-chat sender's message is settled, not left pending; no
		// refusal is owed the dropped mail's senders.
		c.submittedRemoteMail(mail...)
		c.heldSenders = nil
	}
	// Void the dropped sends before the record write, so it persists them.
	c.voidCancelled()
	c.update(func(rec *Record) {
		rec.Queued = nil
		rec.Mail = nil
		rec.Drained, rec.Voided = c.drained, c.voided
	})
	if !c.turn {
		c.armCompactionSettledIdle()
	}
	return true
}

// liftCapAbortFence clears the fence on genuine recovery input (why names
// it). It runs in the loop and takes c.mu for cross-conv readers.
func (c *conv) liftCapAbortFence(why string) {
	c.mu.Lock()
	c.compactCapAborted = nil
	c.mu.Unlock()
	fmt.Fprintf(c.r.opts.Log, "agent %s: compaction cap fence lifted by genuine %s\n", c.rec.ReplyID, why)
}

// capFenceDropped logs and audits one input the fence dropped: its kind
// (system_notice, exec_notice, cron, inbox, queued, mail), its sender when
// known, and its inbox entry id when it has one. The audit envelope needs a
// process whose capture takes synthetic events; otherwise it is log-only.
func (c *conv) capFenceDropped(kind, sender, entry string) {
	line := fmt.Sprintf("agent %s: compaction cap fence dropped %s", c.rec.ReplyID, kind)
	if entry != "" {
		line += " " + entry
	}
	if sender != "" {
		line += " from " + sender
	}
	fmt.Fprintln(c.r.opts.Log, line)
	recorder, ok := c.proc.(auditSyntheticRecorder)
	if !ok {
		return
	}
	ev, err := wsaudit.NewEnvelope(c.rec.ReplyID, c.rec.Backend, c.r.opts.Now(), wsaudit.KindSystem)
	if err != nil {
		return
	}
	ev.Subkind = "compaction_cap_fence_dropped"
	ev.Meta = map[string]any{"kind": kind}
	if sender != "" {
		ev.Meta["sender"] = sender
	}
	if entry != "" {
		ev.Meta["entry"] = entry
	}
	recorder.recordAuditEvent("", ev)
}
