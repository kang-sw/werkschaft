// cron_seams.go holds what the daemon's scheduled prompts need from the
// runner: the target's identity, once-per-fire delivery of one prompt to a
// lead's inbox, the cron entries still held after a daemon start, and the
// notice that a conversation is gone for good.
package wsagent

import (
	"errors"
	"slices"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// CronSink is told when the runner dropped a conversation permanently.
type CronSink interface {
	ConversationGone(id string)
}

type cronLink struct{ sink CronSink }

// BindCron binds the daemon's scheduler (nil unbinds). Run it once the
// scheduler exists; a conversation forgotten before that has its schedules
// reaped at the scheduler's start.
func (r *Runner) BindCron(sink CronSink) {
	if sink == nil {
		r.cron.Store(nil)
		return
	}
	r.cron.Store(&cronLink{sink: sink})
}

func (r *Runner) cronGone(id string) {
	if l := r.cron.Load(); l != nil {
		l.sink.ConversationGone(id)
	}
}

// CronIsLead reports whether the open conversation id is a lead the daemon
// can deliver to. A closed, handed-off or unknown conversation is an error.
func (r *Runner) CronIsLead(id string) (bool, error) {
	c, err := r.open(id)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false, endedError(c.rec)
	}
	return c.rec.Lead, nil
}

// CronKnown reports whether the runner still knows conversation id, open or
// in its closed set (including handed off). It is the test a startup
// reconciliation and an index-forget handler use before deleting schedules.
func (r *Runner) CronKnown(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, open := r.convs[id]
	_, closed := r.closedIndex[id]
	return open || closed
}

// CronHeld returns the schedule ids whose cron entries are still held,
// undrained, in conversation id's inbox.
func (r *Runner) CronHeld(id string) []string {
	c := r.resident(id)
	if c == nil {
		return nil
	}
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		return nil
	}
	var out []string
	for _, rec := range held {
		if rec.Entry.Cron != nil {
			out = append(out, rec.Entry.Cron.ID)
		}
	}
	return out
}

// DeliverCron holds one scheduled prompt as a steered, never-merged entry in
// lead conversation id's inbox. An interactive ChatGPT plan turn holds it
// while background consent is off. Other running turns use the harness's
// steer rules, including waiting for in-flight MCP calls on a replacesTurn
// harness. It reports false with nothing written when the conversation is
// closed, handed off, not a lead or unknown. Its send counters and record
// write are Runner.send's, as AdmitCompletion keeps them.
func (r *Runner) DeliverCron(id string, mark wsinbox.Cron, prompt string) (accepted bool, err error) {
	c, err := r.open(id)
	if err != nil {
		return false, r.migrationAdmissionError(id)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := r.migrationAdmissionError(id); err != nil {
		return false, err
	}
	c.mu.Lock()
	if c.closed || !c.rec.Lead {
		c.mu.Unlock()
		return false, nil
	}
	if err := r.checkStoredHarness(c.rec.Backend); err != nil {
		c.mu.Unlock()
		return false, err
	}
	cronName, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{prompt}, Steer: true, Cron: &mark}, r.opts.Now())
	if err != nil {
		c.mu.Unlock()
		return false, err
	}
	c.sends++
	c.held++
	c.rec.Sends = c.sends
	c.syncStateLocked()
	// A scheduled prompt firing now is a genuine fresh delivery: under
	// a tree-stop barrier it is marked fresh for the release wake,
	// never dropped behind the latch.
	freshBefore := c.treeFreshSeq.Load()
	c.noteTreeFreshInputLocked()
	if c.treeFreshSeq.Load() > freshBefore && r.durableProcess(c.rec.Backend) {
		// This admission sealed fresh: mark the entry so a later
		// partial durable claim that excludes it (consent refused)
		// keeps its seal owed instead of consuming it for the
		// delivered input. Only durable drains consult the marks.
		c.recordTreeFreshCronLocked(cronName, mark)
	}
	c.cancelModelWaitBackoffForInput()
	c.mu.Unlock()
	c.inboxMutated(1)
	_ = c.persistRecord()
	c.signalInbox()
	return true, nil
}

// recordTreeFreshCronLocked marks a cron entry DeliverCron admitted
// under a tree barrier as fresh-sealed work. Caller holds c.mu.
func (c *conv) recordTreeFreshCronLocked(name string, mark wsinbox.Cron) {
	if c.treeFreshCronNames == nil {
		c.treeFreshCronNames = map[string]bool{}
	}
	c.treeFreshCronNames[name] = true
	if mark.ID != "" {
		if c.treeFreshCronIDs == nil {
			c.treeFreshCronIDs = map[string]int{}
		}
		c.treeFreshCronIDs[mark.ID]++
	}
}

// treeFreshCronOwedLocked reports whether rec is a cron entry admitted
// fresh under a tree barrier and not yet claimed by a durable drain.
// Caller holds c.mu.
func (c *conv) treeFreshCronOwedLocked(rec wsinbox.Record) bool {
	if c.treeFreshCronNames[rec.Name] {
		return true
	}
	return rec.Entry.Cron != nil && rec.Entry.Cron.ID != "" && c.treeFreshCronIDs[rec.Entry.Cron.ID] > 0
}

// dropTreeFreshCronLocked clears a claimed cron entry's fresh marks.
// Caller holds c.mu.
func (c *conv) dropTreeFreshCronLocked(rec wsinbox.Record) {
	if rec.Entry.Cron == nil {
		return
	}
	delete(c.treeFreshCronNames, rec.Name)
	if id := rec.Entry.Cron.ID; id != "" && c.treeFreshCronIDs[id] > 0 {
		c.treeFreshCronIDs[id]--
		if c.treeFreshCronIDs[id] == 0 {
			delete(c.treeFreshCronIDs, id)
		}
	}
}

func (c *conv) withCronClaimConsent(pending, held []wsinbox.Record, claim func(wsinbox.CronClaimDisposition)) {
	if !c.rec.Lead || c.rec.Provider != string(wscred.ProviderOpenAI) ||
		(!slices.ContainsFunc(pending, unclassifiedCron) && !slices.ContainsFunc(held, unclassifiedCron)) {
		claim("")
		return
	}
	backend, ok := c.r.opts.Backends[c.rec.Backend].Backend.(interface {
		withPlanBackgroundConsent(func(bool))
	})
	if !ok {
		claim("")
		return
	}
	backend.withPlanBackgroundConsent(func(allowed bool) {
		if allowed {
			claim(wsinbox.CronClaimAuthorized)
		} else {
			claim(wsinbox.CronClaimRefused)
		}
	})
}

func isCronInput(rec wsinbox.Record) bool { return rec.Entry.Cron != nil }

func unclassifiedCron(rec wsinbox.Record) bool { return isCronInput(rec) && rec.CronClaim == "" }

func refusedCron(rec wsinbox.Record) bool { return rec.CronClaim == wsinbox.CronClaimRefused }

// classifyCronClaims keeps recovered decisions and writes evidence for any
// legacy unclassified claim. Held entries acquire evidence only if claimed.
func classifyCronClaims(inbox string, pending, held []wsinbox.Record, disposition wsinbox.CronClaimDisposition) error {
	if disposition == "" {
		return nil
	}
	for i, rec := range pending {
		if unclassifiedCron(rec) {
			rec.CronClaim = disposition
			if err := wsinbox.RecordCronClaim(inbox, rec); err != nil {
				return err
			}
			pending[i] = rec
		}
	}
	for i, rec := range held {
		if unclassifiedCron(rec) {
			held[i].CronClaim = disposition
		}
	}
	return nil
}

// planInputClaims selects the next batch when a schedule needs a refusal.
// Operator input can proceed while the refused schedule waits. Otherwise
// preserve inbox order and settle one refused entry at a time.
func planInputClaims(queue []QueuedInput, pending, held []wsinbox.Record) (take func(wsinbox.Record) bool, cron bool) {
	if !slices.ContainsFunc(held, refusedCron) && !slices.ContainsFunc(pending, refusedCron) {
		return nil, false
	}
	operator := func(rec wsinbox.Record) bool { return rec.Entry.Operator }
	if len(queue) > 0 || slices.ContainsFunc(pending, operator) || slices.ContainsFunc(held, operator) {
		return func(rec wsinbox.Record) bool { return !refusedCron(rec) }, false
	}
	ordered := append(slices.Clone(pending), held...)
	orderInboxClaims(ordered)
	firstCron := slices.IndexFunc(ordered, refusedCron)
	if firstCron == 0 {
		name := ordered[0].Name
		return func(rec wsinbox.Record) bool { return rec.Name == name }, true
	}
	boundary := ordered[firstCron]
	return func(rec wsinbox.Record) bool { return compareInboxClaims(rec, boundary) < 0 }, false
}

// settlePlanCronRefusal keeps a denied prompt out of the model log, where
// a later interactive request would pick it up as conversation history.
func (c *conv) settlePlanCronRefusal(claim string, mark uint64) {
	requestPlanBackgroundConsent(c.r.opts.Backends[c.rec.Backend].Backend)
	message := (&wscred.ProviderError{Provider: wscred.ProviderOpenAI, Err: wscred.ErrConsentRequired}).Error()
	var err error
	refused := c.admitInput(func() {
		var release func()
		release, err = c.r.admitDurableTransition()
		if err != nil {
			return
		}
		defer release()
		err = c.commitTurn(TurnResult{ID: c.rec.ReplyID, Status: TurnFailed, Error: message, mark: mark}, func(rec *Record) {
			// The refusal owns the inbox entry once its settlement commits.
			rec.Drained, rec.TurnMark, rec.DurableInboxClaims = mark, mark, []string{claim}
		})
	})
	switch {
	case refused != "":
		c.refuseStart(checkoutReleasedRefusal(refused))
	case errors.Is(err, errDurableStopping):
		return
	case err != nil:
		c.durableTurnError("save scheduled input refusal", err)
	default:
		c.signalSettled()
		c.drained, c.inboxClaimsAcked = mark, false
		if err := c.ackInboxClaims(); err != nil {
			c.durableTurnError("acknowledge scheduled input", err)
			return
		}
		c.setStatus(func() { c.lastErr = message })
		c.live.writeSnapshot()
		c.changed(false)
		c.signalInbox()
	}
	c.armIdle()
}
