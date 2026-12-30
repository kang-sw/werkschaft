// runner_operations.go holds conversation queries and controls.
package wsagent

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func (r *Runner) Get(id string) (State, error) {
	r.mu.Lock()
	c := r.convs[id]
	rec, resident := r.closed[id]
	hydrated := resident && r.closedIndex[id].hydrated
	var st State
	if resident && hydrated && c == nil {
		st = r.memoryClosedState(rec)
	}
	r.mu.Unlock()
	if c != nil {
		c.refreshHeld()
		if c.record().Lead {
			r.revalidatePermissionSelection(id, c.dir)
		}
		return c.state(), nil
	}
	if resident && hydrated && st.Status != StatusHandedOff {
		return r.permissionState(st, rec, wsdashboard.SessionDir(r.opts.Dir, id)), nil
	}
	return r.hydrateClosedRecord(id)
}

// hydrateClosedRecord reads retained evidence outside mu and preserves newer
// policy mutations when publishing the presentation.
func (r *Runner) hydrateClosedRecord(id string) (State, error) {
	rec, loadRev, ok := r.loadClosedRecordWithRev(id)
	if !ok {
		return State{}, errUnknown
	}
	st, commands := r.closedStateWithCommands(rec)
	r.mu.Lock()
	publish := false
	if current, exists := r.closedIndex[id]; !r.closing && exists && current.openGen == rec.OpenGen &&
		current.state.ClosedAt == rec.ClosedAt && current.state.HandedOffAt == rec.HandedOffAt {
		if current.rev == loadRev {
			r.storeHydratedClosedLocked(rec, st)
		} else {
			st = r.mergeHydratedClosedLocked(id, current, st)
		}
		publish = true
		r.rememberClosedCommandsLocked(id, commands)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	if publish {
		r.wakeSpawnParents(st)
	}
	return st, nil
}

// List reads every visible conversation's state, oldest first.
// Companion-managed sessions (CompanionRole != "") are hidden from the roster.
func (r *Runner) List() []State {
	r.mu.Lock()
	out := make([]State, 0, len(r.convs)+len(r.closedIndex))
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	for _, summary := range r.closedIndex {
		rec := summary.record()
		if rec.CompanionRole != "" {
			continue
		}
		out = append(out, r.memoryClosedState(rec))
	}
	r.mu.Unlock()
	for _, c := range convs {
		if c.record().CompanionRole != "" {
			continue
		}
		out = append(out, c.memoryState())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// OpenLeadCatalogTarget identifies an open ordinary top-level lead's
// mini-assistant catalog warming key without reconstructing closed history.
type OpenLeadCatalogTarget struct {
	ID      string
	WSKey   string
	Backend string
}

func openLeadCatalogTarget(c *conv) (OpenLeadCatalogTarget, bool) {
	c.mu.Lock()
	rec := c.rec
	closed := c.closed
	c.mu.Unlock()
	if closed || !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" || rec.ClosedAt != "" || rec.HandedOffAt != "" {
		return OpenLeadCatalogTarget{}, false
	}
	return OpenLeadCatalogTarget{
		ID:      rec.ReplyID,
		WSKey:   rec.WSKey,
		Backend: rec.Backend,
	}, true
}

// OpenTopLevelLeads returns catalog targets for currently open ordinary
// top-level leads from resident open conversations without scanning closed history.
func (r *Runner) OpenTopLevelLeads() []OpenLeadCatalogTarget {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	out := make([]OpenLeadCatalogTarget, 0, len(convs))
	for _, c := range convs {
		if target, ok := openLeadCatalogTarget(c); ok {
			out = append(out, target)
		}
	}
	return out
}

// OpenTopLevelLead returns id's catalog target when id is currently an open
// ordinary top-level lead, without inspecting closed history.
func (r *Runner) OpenTopLevelLead(id string) (OpenLeadCatalogTarget, bool) {
	if r == nil || id == "" {
		return OpenLeadCatalogTarget{}, false
	}
	r.mu.Lock()
	c := r.convs[id]
	r.mu.Unlock()
	if c == nil {
		return OpenLeadCatalogTarget{}, false
	}
	return openLeadCatalogTarget(c)
}

// IsCompanion reports whether conversation id is a daemon-managed companion
// session (companion-body or companion-work).
func (r *Runner) IsCompanion(id string) bool {
	rec, ok := r.memoryRecordOf(id)
	return ok && rec.CompanionRole != ""
}

// CompanionRecord returns the persisted record snapshot for conversation id.
func (r *Runner) CompanionRecord(id string) (Record, bool) {
	return r.recordOf(id)
}

// IsConversationLive reports whether conversation id is currently open (not
// closed and not handed off).
func (r *Runner) IsConversationLive(id string) bool {
	r.mu.Lock()
	c, ok := r.convs[id]
	r.mu.Unlock()
	if !ok {
		return false
	}
	c.mu.Lock()
	live := !c.closed
	c.mu.Unlock()
	return live
}

// HasLiveChildren reports whether conversation parentID currently has any live
// spawned descendant conversation (running, starting, or holding queued work).
func (r *Runner) HasLiveChildren(parentID string) bool {
	if parentID == "" {
		return false
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	type convInfo struct {
		id       string
		parentID string
		active   bool
	}
	byID := make(map[string]convInfo, len(convs))
	for _, c := range convs {
		c.mu.Lock()
		pid := ""
		if c.rec.Parent != nil {
			pid = c.rec.Parent.ReplyID
		}
		info := convInfo{
			id:       c.rec.ReplyID,
			parentID: pid,
			active:   !c.closed && (c.turn || c.proc != nil || c.spawnPending || c.sends > max(c.settled.mark, c.voided)),
		}
		c.mu.Unlock()
		byID[info.id] = info
	}
	for _, info := range byID {
		if !info.active {
			continue
		}
		cur := info.parentID
		for depth := 0; cur != "" && depth < 8; depth++ {
			if cur == parentID {
				return true
			}
			p, ok := byID[cur]
			if !ok {
				break
			}
			cur = p.parentID
		}
	}
	return false
}

// CompactCompanionIdle requests a non-resuming compaction for a companion
// session at its idle boundary via the existing hosted-session compaction path.
func (r *Runner) CompactCompanionIdle(wsKey string) CompactResult {
	resume := false
	return r.Compact(wsKey, "", &resume)
}

// Send holds text as the conversation's next user message. It is submitted
// now when no turn runs and otherwise waits for the current turn to end.
// Ended conversations refuse sends.
// It reports whether the message is still held.
//
// Send accepts operator input and returns once it is in the conversation's inbox: it neither
// waits for the loop nor starts the process, which the loop does on its
// signal (inboxChanged), so a busy loop or a slow start never holds the
// caller. A start failure reaches the conversation's State.Error, not this
// answer. The inbox write is serialized against close under c.mu, so a send
// racing CloseConversation either lands before the close (which drops it
// as it drops every held message) or is refused, never written into a
// closed conversation's inbox that nothing reads.
func (r *Runner) Send(id, text string) (State, error) {
	return r.sendUser(id, text, true)
}

func (r *Runner) send(id, text string, operator bool) (State, error) {
	return r.sendWithSender(id, text, operator, false, "")
}

func (r *Runner) sendUser(id, text string, operator bool) (State, error) {
	return r.sendWithSender(id, text, operator, true, "")
}

// sendFrom serves Deliver, whose open already passed archive admission.
// systemNotice stores a daemon notice (Entry.Steer and Entry.SystemNotice):
// it reaches a running turn at its next steer, never as an instruction.
func (r *Runner) sendFrom(id, text string, operator bool, sender string, systemNotice bool) (State, error) {
	return r.sendAdmitted(id, text, operator, false, sender, true, systemNotice)
}

func (r *Runner) sendWithSender(id, text string, operator, user bool, sender string) (State, error) {
	return r.sendAdmitted(id, text, operator, user, sender, false, false)
}

// sendAdmitted asks for archive admission once per action: admitted callers
// and the parked-out retry reuse it, as the daemon's admission stamp keeps an
// admitted session hot.
func (r *Runner) sendAdmitted(id, text string, operator, user bool, sender string, admitted, systemNotice bool) (State, error) {
	if strings.TrimSpace(text) == "" {
		return State{}, badRequest("text is empty")
	}
	releaseInput, err := r.enterMigrationInput(id)
	if err != nil {
		return State{}, err
	}
	open := r.open
	if admitted {
		open = r.openAdmitted
	}
	c, err := open(id)
	if err != nil {
		releaseInput()
		return State{}, err
	}
	if r.opts.sendAdmitting != nil {
		r.opts.sendAdmitting(id)
	}
	c.wmu.Lock()
	c.mu.Lock()
	if c.parkedOut {
		// Parked after open returned (maybePark holds wmu while it parks):
		// open rehydrates it, and the send goes to the new conversation.
		c.mu.Unlock()
		c.wmu.Unlock()
		releaseInput()
		return r.sendAdmitted(id, text, operator, user, sender, true, systemNotice)
	}
	_, err = c.enqueueInputLocked(text, operator, user, sender, systemNotice)
	if err != nil {
		c.wmu.Unlock()
		releaseInput()
		return State{}, err
	}
	st := c.state()
	c.wmu.Unlock()
	releaseInput()
	return st, nil
}

// enqueueInputLocked shares Send's inbox write and coverage stamps with
// owned delivery. Caller holds wmu and mu. Returns with mu released.
func (c *conv) enqueueInputLocked(text string, operator, user bool, sender string, systemNotice bool) (string, error) {
	if err := c.enqueueRefusalLocked(); err != nil {
		c.mu.Unlock()
		return "", err
	}
	entry := wsinbox.Entry{Parts: []string{text}, Operator: operator && c.rec.Lead, User: user}
	if systemNotice {
		entry.Steer, entry.SystemNotice = true, true
	}
	name, _, err := wsinbox.Send(c.inbox, entry, c.r.opts.Now())
	if err == nil {
		c.noteEnqueuedLocked(name, sender, systemNotice)
	}
	c.mu.Unlock()
	if err != nil {
		return "", err
	}
	c.publishEnqueued()
	return name, nil
}

// enqueueRefusalLocked is the inbox write admission every enqueue shares.
// Caller holds wmu and mu; it neither writes nor releases them.
func (c *conv) enqueueRefusalLocked() error {
	r := c.r
	if err := r.migrationAdmissionError(c.id); err != nil {
		return err
	}
	if err := r.checkStoredHarness(c.rec.Backend); err != nil {
		return err
	}
	if c.closed {
		return endedError(c.rec)
	}
	if c.boardReplace.Load() != nil {
		// A replacement reservation holds the predecessor idle until
		// its binding CAS retires it: refuse here, under the write
		// locks, instead of queueing input a close would silently drop.
		return ErrConversationBusy
	}
	return nil
}

// noteEnqueuedLocked stamps one newly created inbox entry exactly once.
// Caller holds wmu and mu, right after the write succeeded.
func (c *conv) noteEnqueuedLocked(name, sender string, systemNotice bool) {
	r := c.r
	// After the write, under the lock kick drains with: a turn whose
	// drain counted this send holds its message (Wait). These rec
	// stamps come from outside the loop, so the loop copies the whole
	// record under mu (conv.record), never as a bare c.rec value.
	c.sends++
	if sender != "" {
		if c.deliverySenders == nil {
			c.deliverySenders = map[uint64]pendingDelivery{}
		}
		c.deliverySenders[c.sends] = pendingDelivery{name: name, sender: sender}
	}
	c.held++
	c.rec.Sends = c.sends
	if !systemNotice {
		// A fresh admitted message is the wake a tree stop waits
		// for. System notices never wake a latched conversation.
		// While a tree-stop barrier bars this conversation the
		// message is kept and marked fresh instead: no processless
		// start runs during the cascade, and the barrier release
		// wakes it (see stop_tree.go). Without a barrier it clears
		// the latch before signaling below.
		// A spawn's own first Send (spawnPending until spawned()
		// enqueues it) is pre-stop admitted work when its
		// reservation predates a tree fence: sealing it fresh
		// would resurrect the latched child at barrier release.
		if !c.spawnPending {
			c.noteTreeFreshInputLocked()
		}
	}
	c.syncStateLocked()
	c.cancelModelWaitBackoffForInput()
	c.cancelQuotaContinuationForInput()
	if c.rec.Parent != nil || c.rec.Lead {
		// Any message resets a spawned child's waiting expiry and tracks
		// a hosted lead's last activity in memory (riding recordDirty).
		c.rec.LastActiveAt = r.opts.Now().UTC().Format(time.RFC3339)
	}
}

// publishEnqueued follows noteEnqueuedLocked once mu is released (wmu
// may still be held) and signals the loop.
func (c *conv) publishEnqueued() {
	c.inboxMutated(1)
	// The inbox already owns the text durably. Coverage and the child's
	// activity stamp ride the next immediate record write or shutdown flush.
	c.recordDirty = true
	c.signalInbox()
}

// Interrupt stops the running turn, if any, and takes back the held
// messages, returning their text, as the session page's interrupt does.
// What a drain already took and queued behind a slash command (Record.Queued)
// is not held: the inbox shows it received, so it stays and is sent after
// the interrupted turn ends, as the page's interrupt leaves it too.
func (r *Runner) Interrupt(id string) (State, []string, error) {
	fencedGen := r.fenceWebResearchInterrupt(id, r.CurrentTurnGen(id))
	var returned []string
	st, err := r.act(id, func(c *conv) error {
		c.mu.Lock()
		held, _, err := wsinbox.Interrupt(c.inbox, r.opts.Now())
		if err == nil {
			c.held, c.heldExec, c.heldKinds = 0, 0, nil
		}
		c.mu.Unlock()
		if err != nil {
			return err
		}
		c.inboxMutated(len(held))
		c.cutoverInstructionLeft(held)
		for _, rec := range held {
			returned = append(returned, rec.Entry.Text())
		}
		c.cancelQuotaContinuation(false)
		fencedGen = r.fenceWebResearchInterrupt(id, c.turnGen.Load())
		c.checkInterrupt()
		if c.refreshHolding() {
			c.watched()
		}
		return nil
	})
	r.stopWebResearchUpTo(id, fencedGen)
	if err != nil {
		r.clearWebResearchInterruptIfUnmatched(id)
	}
	return st, returned, err
}

// Stop ends the conversation's process; held messages stay held, and the
// next send resumes the backend session.
func (r *Runner) Stop(id string) (State, error) {
	return r.stop(id, false)
}

func (r *Runner) stop(id string, safeOnly bool) (State, error) {
	return r.act(id, func(c *conv) error {
		if safeOnly && !r.admitsSafeStop(id, c) {
			return &requestError{status: http.StatusConflict, msg: "session no longer safe to stop"}
		}
		if c.leadRejoinDenied() && c.rec.HolderID != "" {
			return ErrConversationBusy
		}
		c.requestStop("")
		return nil
	})
}

// IdleLead is a lead session SleepIdle may stop: one JSON entry of the
// idle list.
type IdleLead struct {
	ID      string `json:"id"`
	Label   string `json:"label,omitempty"`
	Backend string `json:"backend"`
}

// sleepable reports a lead conversation whose process may be stopped for
// power saving: it runs, and no turn, replay, background task, active child
// or approval prompt keeps it busy (the idle timer's own test, idleNow).
// Run in the conversation's loop.
func (c *conv) sleepable() bool {
	return c.rec.Lead && !c.closedMirror.Load() && c.proc != nil && len(c.approvals) == 0 && c.idleNow()
}

// IdleLeads lists the lead sessions with a running process that SleepIdle
// would stop, and counts the other running ones (busy or waiting for an
// approval), which it keeps.
func (r *Runner) IdleLeads() (idle []IdleLead, kept int) {
	idle = []IdleLead{}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	created := map[string]string{}
	for _, c := range convs {
		c.do(func() {
			if !c.rec.Lead || c.rec.CompanionRole != "" || c.closedMirror.Load() || c.proc == nil {
				return
			}
			if !c.sleepable() {
				kept++
				return
			}
			idle = append(idle, IdleLead{ID: c.rec.ReplyID, Label: c.rec.Label, Backend: c.rec.Backend})
			created[c.rec.ReplyID] = c.rec.CreatedAt
		})
	}
	sort.Slice(idle, func(i, j int) bool {
		if a, b := created[idle[i].ID], created[idle[j].ID]; a != b {
			return a < b
		}
		return idle[i].ID < idle[j].ID
	})
	return idle, kept
}

// SleepIdle stops each named lead session as Stop does, but only when it is
// still idle in its own loop; one that became busy (or is no lead process
// any more) is skipped. Held messages stay held and the next send resumes
// a stopped session.
func (r *Runner) SleepIdle(ids []string) (slept, skipped []string) {
	slept, skipped = []string{}, []string{}
	for _, id := range ids {
		stopped := false
		_, err := r.act(id, func(c *conv) error {
			if c.sleepable() {
				c.stopProcess("")
				stopped = true
			}
			return nil
		})
		if err == nil && stopped {
			slept = append(slept, id)
		} else {
			skipped = append(skipped, id)
		}
	}
	return slept, skipped
}

// Restart ends a lead conversation's process and starts a new one on the
// same backend session at once: the way back from an MCP connection that
// did not recover in-stream. It ends the session's background work with
// the process, so the dashboard asks first.
func (r *Runner) Restart(id string) (State, error) {
	return r.act(id, func(c *conv) error {
		if !c.rec.Lead {
			return badRequest("restart applies to a lead session only")
		}
		if err := r.checkStoredHarness(c.rec.Backend); err != nil {
			return err
		}
		return c.restartProcess()
	})
}

// IsLead reports whether id is a lead conversation, open or closed: one
// whose control writes take the trusted gate.
func (r *Runner) IsLead(id string) bool {
	r.mu.Lock()
	c, open := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	r.mu.Unlock()
	if open {
		return c.record().Lead
	}
	return closed && rec.Lead
}

func (r *Runner) isChildRecord(rec Record) bool {
	if rec.Parent != nil {
		return true
	}
	return r != nil && r.opts.CardBound != nil && r.opts.CardBound(rec.ReplyID)
}

// IsChild reports whether id is a child conversation whose settings are fixed
// at spawn: either a spawned worker (Record.Parent != nil) or a card-bound
// subordinate lead reported by Options.CardBound.
func (r *Runner) IsChild(id string) bool {
	r.mu.Lock()
	c, open := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	r.mu.Unlock()
	if open {
		return r.isChildRecord(c.record())
	}
	if closed {
		return r.isChildRecord(rec)
	}
	return r.opts.CardBound != nil && r.opts.CardBound(id)
}

// isHolderBacked reports whether proc runs under a live holder process rather
// than directly under the daemon.
func isHolderBacked(p Process) bool {
	hp, ok := p.(holderProcess)
	if !ok {
		return false
	}
	_, _, held := hp.HolderInfo()
	return held
}

func safeStopParent(id string, lead bool) ParentRef {
	kind := ParentConversation
	if lead {
		kind = ParentLead
	}
	return ParentRef{Kind: kind, ReplyID: id}
}

// admitsSafeStop runs inside the root loop and checks only its own process.
// Release the registry lock before taking the conversation lock.
func (r *Runner) admitsSafeStop(rootID string, root *conv) bool {
	r.mu.Lock()
	current := r.convs[rootID] == root
	r.mu.Unlock()
	if !current {
		return false
	}
	root.mu.Lock()
	defer root.mu.Unlock()
	return root.safeStopSelfLocked()
}

// SessionMeta returns in-memory dashboard metadata for replyID without
// touching disk (wsdashboard.AgentSessionMetaHost).
func (r *Runner) SessionMeta(replyID string) (wsdashboard.AgentSessionMeta, bool) {
	redirectTo, hasRedirect := r.MailRedirect(replyID)
	r.mu.Lock()
	c, open := r.convs[replyID]
	rec, closed := r.closedRecordLocked(replyID)
	r.mu.Unlock()
	active := false
	compacting := false
	hasProcess := false
	selfSafe := false
	wbOnlyRev := int64(0)
	preRouterRev := int64(0)
	credentialStale := false
	authRefreshQueued := false
	var workflowMode workflowModeProjection
	workflowProjected := false
	var canSteer *bool
	if open {
		c.mu.Lock()
		rec = c.rec
		if c.caps != nil {
			allowed := c.caps.Allows(ItemSteer)
			canSteer = &allowed
		}
		closed = c.closed
		active = !closed && (c.turn || c.cmpActive || c.holding || len(c.approvals) != 0)
		compacting = !closed && c.cmpActive
		if control := c.companionFold.Load(); !closed && c.rec.CompanionHandoffHeld && control != nil && control.ctx.Err() == nil {
			compacting = true
		}
		hasProcess = !closed && c.proc != nil
		selfSafe = c.safeStopSelfLocked()
		wbOnlyRev = c.wbOnlyRev
		preRouterRev = c.userMessagePreRouterRev
		credentialStale = c.credentialStaleLocked()
		authRefreshQueued = hasProcess && c.authRefreshQueued && r.credSlotEligible(rec.Backend)
		workflowMode = c.workflowMode
		workflowProjected = workflowModeProjected(rec)
		if workflowProjected && workflowMode == (workflowModeProjection{}) {
			// Before the first cold-boundary refresh settles the cache,
			// present the agreed logical pair rather than blanks; the
			// refresh at registration replaces it without a config read
			// on this hot path.
			workflowMode = workflowModeProjectionOfAgreed(rec)
		}
		c.mu.Unlock()
	} else if !closed {
		if hasRedirect {
			return wsdashboard.AgentSessionMeta{
				Closed:                true,
				RetiredNonRecoverable: true,
				RedirectTo:            redirectTo,
			}, true
		}
		return wsdashboard.AgentSessionMeta{}, false
	}
	// Match Resolve's first applicable entry without allocating a complete
	// capability map for each dashboard rail row before initialization.
	if canSteer == nil {
		if profile := r.opts.Backends[rec.Backend].Catalog; profile != nil {
			role := RoleWorker
			if rec.Lead {
				role = RoleLead
			}
			allowed := false
			for _, entry := range profile.Entries {
				if entry.Item == ItemSteer && entry.applies(role, profile.Newest) {
					allowed = entry.Grade != GradeUnsupported
					break
				}
			}
			canSteer = &allowed
		}
	}
	retired := hasRedirect || rec.RetiredNonRecoverable
	if redirectTo == "" {
		redirectTo = rec.RedirectTo
	}
	isCompanion := rec.CompanionRole != ""
	isChild := r.isChildRecord(rec)
	wbCapable := rec.Lead && !isCompanion
	if !wbCapable {
		wbOnlyRev = 0
	}
	preRouterCapable := rec.topLevelInteractiveLead() && !isChild
	if !preRouterCapable {
		preRouterRev = 0
	}
	if !open && workflowModeProjected(rec) {
		workflowMode = workflowModeProjectionOfAgreed(rec)
		workflowProjected = true
	}
	var hiStatus *wsdashboard.AgentHarnessInstructionsStatus
	if hasProcess {
		if st := r.harnessInstructionsStatus(rec); st != nil {
			hiStatus = &wsdashboard.AgentHarnessInstructionsStatus{
				State:        st.State,
				Stale:        append([]string(nil), st.Stale...),
				AppliedModel: st.AppliedModel,
			}
		}
	}
	return wsdashboard.AgentSessionMeta{
		CanSteer:                canSteer,
		Hosted:                  rec.Lead,
		IsChild:                 isChild,
		IsCompanion:             isCompanion,
		Closed:                  closed,
		Active:                  active,
		Compacting:              compacting,
		HasProcess:              hasProcess,
		SafeStop:                selfSafe,
		HasLiveTree:             r.hasLiveTree(replyID),
		WhiteboardOnly:          wbCapable && rec.WhiteboardOnly,
		WhiteboardOnlyRev:       wbOnlyRev,
		UserMessagePreRouter:    preRouterCapable && rec.UserMessagePreRouter,
		UserMessagePreRouterRev: preRouterRev,
		Backend:                 rec.Backend,
		Model:                   rec.Model,
		Effort:                  rec.Effort,
		LastActiveAt:            rec.LastActiveAt,
		TierBundle:              rec.TierBundle,
		TierBundleTier:          rec.bundleTier(),
		HarnessInstructions:     hiStatus,
		WorkflowModeApplied:     workflowMode.applied,
		WorkflowModeEffective:   workflowMode.effective,
		WorkflowModeActive:      workflowMode.active,
		WorkflowModeOverride:    workflowProjected && !closed && workflowMode.override,
		WorkflowModeStale:       workflowModeStaleForMeta(workflowMode, workflowProjected, closed),
		WorkflowModeFallback:    workflowMode.fallback && workflowProjected,
		CredentialStale:         credentialStale,
		AuthRefreshQueued:       authRefreshQueued,
		RetiredNonRecoverable:   retired,
		RedirectTo:              redirectTo,
	}, true
}
