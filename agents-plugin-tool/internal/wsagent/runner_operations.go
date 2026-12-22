// runner_operations.go holds conversation queries and controls.
package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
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
	r := c.r
	if err := r.migrationAdmissionError(c.id); err != nil {
		c.mu.Unlock()
		return "", err
	}
	if err := r.checkStoredHarness(c.rec.Backend); err != nil {
		c.mu.Unlock()
		return "", err
	}
	if c.closed {
		err := endedError(c.rec)
		c.mu.Unlock()
		return "", err
	}
	if c.boardReplace.Load() != nil {
		// A replacement reservation holds the predecessor idle until
		// its binding CAS retires it: refuse here, under the write
		// locks, instead of queueing input a close would silently drop.
		c.mu.Unlock()
		return "", ErrConversationBusy
	}
	entry := wsinbox.Entry{Parts: []string{text}, Operator: operator && c.rec.Lead, User: user}
	if systemNotice {
		entry.Steer, entry.SystemNotice = true, true
	}
	name, _, err := wsinbox.Send(c.inbox, entry, r.opts.Now())
	if err == nil {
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
	c.mu.Unlock()
	if err != nil {
		return "", err
	}
	c.inboxMutated(1)
	// The inbox already owns the text durably. Coverage and the child's
	// activity stamp ride the next immediate record write or shutdown flush.
	c.recordDirty = true
	c.signalInbox()
	return name, nil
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
		WorkflowModeStale:       workflowModeStaleForMeta(workflowMode, workflowProjected, closed),
		WorkflowModeFallback:    workflowMode.fallback && workflowProjected,
		CredentialStale:         credentialStale,
		AuthRefreshQueued:       authRefreshQueued,
		RetiredNonRecoverable:   retired,
		RedirectTo:              redirectTo,
	}, true
}

// AnswerApproval answers the waiting tool permission prompt requestID of a
// lead conversation: allow runs the tool call as asked, deny refuses it
// with message for the model. A prompt is answered once: an id that is not
// waiting (answered from another tab, withdrawn, or of an ended process) is
// a conflict.
func (r *Runner) AnswerApproval(id, requestID string, allow bool, message string) (State, error) {
	return r.AnswerApprovalWithNonce(id, requestID, allow, message, "")
}

// AnswerApprovalWithNonce authorizes a root answer for exactly one child operation.
func (r *Runner) AnswerApprovalWithNonce(id, requestID string, allow bool, message, nonce string) (State, error) {
	return r.act(id, func(c *conv) error {
		if r.escalations != nil && (nonce != "" || r.escalations.Has(requestID)) {
			if c.proc == nil || c.closedMirror.Load() || c.parkedOut {
				r.escalations.OnRootExit(id)
				return &requestError{status: http.StatusConflict, msg: ErrEscalationNotFound.Error()}
			}
			_, err := r.escalations.Resolve(id, requestID, nonce, allow, message)
			if errors.Is(err, ErrEscalationUnauthorized) {
				return &requestError{status: http.StatusForbidden, msg: err.Error()}
			}
			if err != nil {
				return &requestError{status: http.StatusConflict, msg: err.Error()}
			}
			return nil
		}
		return c.answerApproval(requestID, allow, message)
	})
}

// SetPermissionMode changes an admitted lead conversation's permission mode.
// Like a model or effort change it applies at the next turn boundary,
// in-stream when the harness takes it; the mode the harness then reports is
// State.ActiveMode.
func (r *Runner) SetPermissionMode(id, mode string) (State, error) {
	return r.setPermissionMode(id, mode, false)
}

func (r *Runner) setPermissionMode(id, mode string, user bool) (State, error) {
	modes := LeadPermissionModes
	if rec, ok := r.memoryRecordOf(id); ok {
		modes = permissionModes(rec.Backend, []map[string]BackendRegistration{r.opts.Backends})
	}
	if !slices.Contains(modes, mode) {
		return State{}, categorized(ErrInvalidProfile, badRequest("permission_mode %q must be one of %s", mode, strings.Join(modes, ", ")))
	}
	return r.act(id, func(c *conv) error {
		return c.setNativePermissionMode(mode, user)
	})
}

// CloseConversation ends the conversation: its process stops, held
// messages are dropped, and its session directory stays readable. A spawned
// closed conversation refuses Send. Open descendants through conversation
// parents and a lead's hosted
// children (children.go), close first, deepest first. A conversation parent
// holding for this child refreshes its derived holding state. A
// conversation whose retiring holder could not be ended stays open and
// fails the close (errHolderNotEnded); a descendant that does stops the
// cascade before its ancestors close, so closing id again retries it.
func (r *Runner) CloseConversation(id string) (State, error) {
	st, _, err := r.closeConversation(id)
	return st, err
}

// closeConversation returns the deepest-first order on success, or a nil
// order if the cascade fails.
func (r *Runner) closeConversation(id string) (State, []string, error) {
	if c := r.resident(id); c != nil && c.silent != nil {
		st, err := c.closeRouterWhen(nil)
		return st, []string{id}, err
	}
	// Refuse before closing a mini or waiting for the Move's resume lock.
	if err := r.migrationAdmissionError(id); err != nil {
		return State{}, nil, err
	}
	unfenceMini, err := r.closeOwnedMiniForClose(id)
	if err != nil {
		return State{}, nil, err
	}
	defer unfenceMini()
	if r.opts.beforeOwnerCloseCascade != nil {
		r.opts.beforeOwnerCloseCascade(id)
	}
	// The jobs a predecessor left are known only once bound: a close
	// before that would close over jobs it cannot stop. The wait holds no
	// lock.
	if err := r.awaitExecBound(); err != nil {
		return State{}, nil, fmt.Errorf("close %s: %w", id, err)
	}
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if _, err := r.open(id); err != nil {
		return State{}, nil, err
	}
	descendants := r.descendants(id)
	order := append(descendants, id)
	st, err := r.closeCascade(id, order)
	if err != nil {
		return st, nil, err
	}
	return st, order, nil
}

func (r *Runner) closeConversationExpiry(id string, checkAge bool) (State, []string, error) {
	if err := r.migrationAdmissionError(id); err != nil {
		return State{}, nil, err
	}
	if err := r.awaitExecBound(); err != nil {
		return State{}, nil, fmt.Errorf("close %s: %w", id, err)
	}
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if _, err := r.open(id); err != nil {
		return State{}, nil, err
	}
	return r.closeConversationExpiryLocked(id, checkAge)
}

func (r *Runner) closeConversationExpiryLocked(id string, checkAge bool) (State, []string, error) {
	// Close exactly the descendants whose ancestry, incarnation, and quiet
	// state allowed expiry, revalidated under an admission fence before
	// closing any node.
	plan, quiet := r.planExpiry(id, checkAge)
	if !quiet {
		return State{}, nil, nil
	}
	st, err := r.closeExpiryCascade(id, plan)
	if err != nil {
		if errors.Is(err, errExpiryAborted) {
			return State{}, nil, nil
		}
		return st, nil, err
	}
	return st, plan.order, nil
}

func (r *Runner) closeExpiryCascade(id string, plan expiryPlan) (State, error) {
	if r.opts.beforeExpiryCascade != nil {
		r.opts.beforeExpiryCascade(id)
	}
	fences := r.fenceExec(plan.order)
	var markedExpiring []*conv
	clearExpiring := func() {
		for _, c := range markedExpiring {
			c.mu.Lock()
			c.expiring = false
			c.mu.Unlock()
		}
	}
	abortErr := func(from int, err error) (State, error) {
		r.rollbackExec(fences, plan.order[from:]...)
		clearExpiring()
		return State{}, err
	}
	abort := func(from int) (State, error) {
		return abortErr(from, errExpiryAborted)
	}
	// Rehydrate parked descendants before closing any node so unread mailbox
	// or inbox entries are claimed and validated together under the admission
	// fence. Any descendant woken since snapshot fails the generation check.
	for _, d := range plan.order {
		snap := plan.incarnations[d]
		if !snap.parked {
			continue
		}
		r.mu.Lock()
		stillParked := r.parked[d] && r.convs[d] == nil && r.unparking[d] == nil && r.convGen[d] == snap.gen
		r.mu.Unlock()
		if !stillParked {
			return abort(0)
		}
		c := r.unpark(d)
		if c == nil {
			return abort(0)
		}
		r.mu.Lock()
		same := r.convs[d] == c && r.convGen[d] == snap.gen+1
		newGen := r.convGen[d]
		r.mu.Unlock()
		if !same {
			return abort(0)
		}
		c.mu.Lock()
		if !c.expiring {
			c.expiring = true
			markedExpiring = append(markedExpiring, c)
		}
		c.mu.Unlock()
		plan.incarnations[d] = expiryIncarnation{conv: c, parked: false, gen: newGen, sends: snap.sends, settledN: snap.settledN, lastTurnMark: snap.lastTurnMark}
		if !c.do(func() {
			// Consume startConvWith's initial mail signal before running
			// mailChanged so a resident mailC token does not trip admitsExpiryTree
			// when the mailbox is actually empty.
			select {
			case <-c.mailC:
			default:
			}
			c.refreshHeld()
			if c.hasHeldInbox() {
				c.inboxChanged()
			}
			// Past the debounce: held child mail makes the tree non-quiet.
			c.flushMail()
		}) {
			return abort(0)
		}
	}
	expiringDone, newlyMarked, ok, missingRoot := r.admitsAndFenceExpiryTree(plan)
	markedExpiring = append(markedExpiring, newlyMarked...)
	if !ok {
		if missingRoot {
			return abortErr(0, errUnknown)
		}
		return abort(0)
	}
	defer func() {
		r.mu.Lock()
		for nid := range plan.treeNodes {
			if r.expiring[nid] == expiringDone {
				delete(r.expiring, nid)
			}
		}
		r.mu.Unlock()
		close(expiringDone)
	}()
	for i, d := range plan.order {
		if ok, missingRoot := r.admitsExpiryTree(plan, plan.order[i:]); !ok {
			if missingRoot {
				return abortErr(i, errUnknown)
			}
			return abort(i)
		}
		if err := r.stopExec(d); err != nil {
			return abortErr(i, fmt.Errorf("close %s: an exec job did not stop, so it and the sessions above it stay open: %w", d, err))
		}
		if d == id {
			break
		}
		if r.opts.beforeExpiryNodeClose != nil {
			r.opts.beforeExpiryNodeClose(d)
		}
		if _, err := r.closeOneExpiry(d, false, plan.incarnations[d], false, time.Time{}); err != nil {
			if errors.Is(err, errExpiryAborted) {
				return abort(i)
			}
			if errors.Is(err, errHolderNotEnded) || errors.Is(err, errDurableClose) {
				return abortErr(i, err)
			}
			r.rollbackExec(fences, d)
		}
	}
	if r.opts.beforeExpiryNodeClose != nil {
		r.opts.beforeExpiryNodeClose(id)
	}
	st, err := r.closeOneExpiry(id, true, plan.incarnations[id], plan.checkAge, plan.rootLastActive)
	if err != nil {
		r.rollbackExec(fences, id)
		clearExpiring()
		return st, err
	}
	r.releaseParent(id)
	return st, nil
}

// closeOneExpiry closes the exact snapshotted incarnation snap only if its
// quiet/expiry predicate still holds atomically under wmu+mu.
func (r *Runner) closeOneExpiry(id string, isRoot bool, snap expiryIncarnation, checkAge bool, rootLastActive time.Time) (State, error) {
	expected := snap.conv
	if expected == nil {
		return State{}, errExpiryAborted
	}
	var closedRec Record
	var commands []wslive.SlashCommand
	var closeErr error
	ok := expected.do(func() {
		if expected.closedMirror.Load() || expected.parkedOut {
			closeErr = errExpiryAborted
			return
		}
		closed, err := expected.closeIfPermitted(func() bool {
			return expected.expiryPermittedLocked(isRoot, snap, checkAge, rootLastActive)
		})
		if err != nil {
			closeErr = err
			return
		}
		if !closed {
			closeErr = errExpiryAborted
			return
		}
		closedRec = expected.record()
		commands = expected.cachedCommands()
	})
	if !ok {
		return State{}, errExpiryAborted
	}
	if closeErr != nil {
		return State{}, closeErr
	}
	st := expected.state()
	r.mu.Lock()
	if r.removeResidentLocked(expected, closedRec) {
		if r.escalations != nil {
			r.escalations.forgetRoot(id)
		}
		r.liveOwners.CompareAndDelete(id, expected)
		r.storeHydratedClosedLocked(closedRec, st)
		r.setClosedCommandsLocked(id, commands, len(commands) > 0)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return st, nil
}

type closeCascadeRecorder interface {
	nodeClosed(id string)
	nodeFailed(id string)
}

func (r *Runner) closeCascade(id string, order []string) (State, error) {
	return r.closeCascadeTracked(id, order, nil)
}

func (r *Runner) closeCascadeTracked(id string, order []string, recorder closeCascadeRecorder) (State, error) {
	// Fence the whole tree first, then stop each conversation's jobs (whole
	// process groups, no notice) before closing it, deepest first. A job
	// that fails to stop keeps its conversation and ancestors open. Roll
	// back only this cascade's fences. Committed worktree deletion keeps
	// both fences even if its queued close has already retired the owner.
	fences := r.fenceExec(order)
	for i, d := range order {
		if err := r.stopExec(d); err != nil {
			if recorder != nil {
				recorder.nodeFailed(d)
			}
			r.rollbackExec(fences, order[i:]...)
			return State{}, fmt.Errorf("close %s: an exec job did not stop, so it and the sessions above it stay open: %w", d, err)
		}
		if d == id {
			break
		}
		if _, err := r.closeOne(d); err != nil {
			if recorder != nil {
				recorder.nodeFailed(d)
			}
			// A descendant whose failed retirement stop left its holder
			// running refuses the close of every conversation above it.
			if errors.Is(err, errHolderNotEnded) || errors.Is(err, errDurableClose) {
				r.rollbackExec(fences, order[i:]...)
				return State{}, err
			}
			r.rollbackExec(fences, d)
			continue
		}
		if recorder != nil {
			recorder.nodeClosed(d)
		}
	}
	st, err := r.closeOne(id)
	if err != nil {
		if recorder != nil {
			recorder.nodeFailed(id)
		}
		r.rollbackExec(fences, id)
		return st, err
	}
	if recorder != nil {
		recorder.nodeClosed(id)
	}
	r.releaseParent(id)
	return st, nil
}

// releaseParent signals conversation id's conversation parent to refresh its
// derived holding state once id closed.
func (r *Runner) releaseParent(id string) {
	if rec, ok := r.memoryRecordOf(id); ok && rec.Parent != nil && rec.Parent.Kind == ParentConversation {
		if parent := r.resident(rec.Parent.ReplyID); parent != nil {
			parent.signalSpawn()
		}
	}
}

// closeOne closes conversation id alone.
func (r *Runner) closeOne(id string) (State, error) {
	return r.closeOneWhen(id, nil)
}

func (r *Runner) closeOneWhen(id string, permitted func(*conv) bool) (State, error) {
	if c := r.resident(id); c != nil && c.silent != nil {
		return c.closeRouterWhen(permitted)
	}
	var closedConv *conv
	var closedRec Record
	var commands []wslive.SlashCommand
	st, err := r.act(id, func(c *conv) error {
		if permitted == nil {
			if err := c.close(); err != nil {
				return err
			}
		} else {
			closed, err := c.closeIfPermitted(func() bool { return permitted(c) })
			if err != nil {
				return err
			}
			if !closed {
				return errExpiryAborted
			}
		}
		closedConv = c
		closedRec = c.record()
		commands = c.cachedCommands()
		return nil
	})
	if err != nil {
		return st, err
	}
	r.mu.Lock()
	if r.removeResidentLocked(closedConv, closedRec) {
		if r.escalations != nil {
			r.escalations.forgetRoot(id)
		}
		r.liveOwners.CompareAndDelete(id, closedConv)
		r.storeHydratedClosedLocked(closedRec, st)
		r.setClosedCommandsLocked(id, commands, len(commands) > 0)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return st, nil
}

// SetDashboardControlAccess toggles a hosted lead conversation's persisted
// ws/daemon.* dashboard-control opt-in without stopping a running process.
// Revocation takes effect immediately on server-side MCP dispatch; newly
// enabling takes effect after the next process start.
func (r *Runner) SetDashboardControlAccess(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error {
		return c.setDashboardControlAccess(enabled)
	})
}

// SetSettings changes the conversation's model or effort (nil leaves one
// unchanged, "" returns it to the harness default). The change applies at
// the next turn boundary: in-stream when the backend has a control for it,
// else by restarting the process on the same backend session.
func (r *Runner) SetSettings(id string, model, effort *string) (State, error) {
	if model != nil && *model != "" && !modelPattern.MatchString(*model) {
		return State{}, badRequest("model %q must match %s", *model, modelPattern.String())
	}
	if effort != nil && *effort != "" && !effortPattern.MatchString(*effort) {
		return State{}, badRequest("effort %q must be a lowercase word", *effort)
	}
	return r.companionChoiceAct(context.Background(), id, model != nil || effort != nil, func(c *conv, save func(string, *wsconfig.CompanionModelChoice) error) error {
		commit, err := c.prepareCompanionSettings(model, effort, save)
		if err != nil {
			return err
		}
		return commit()
	})
}

// SetConvHistoryAccess updates a lead conversation's persisted
// conv_history_access flag immediately without stopping a running process.
func (r *Runner) SetConvHistoryAccess(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error {
		return c.setConvHistoryAccess(enabled)
	})
}

// SetWhiteboardOnly updates a hosted lead session's sticky whiteboard_only flag
// immediately without stopping or restarting a running process.
func (r *Runner) SetWhiteboardOnly(id string, enabled bool) (State, error) {
	return r.act(id, func(c *conv) error {
		_, err := c.setWhiteboardOnlyOp(enabled)
		return err
	})
}

// SetWhiteboardOnlyState implements wsdashboard.AgentWhiteboardHost.
func (r *Runner) SetWhiteboardOnlyState(id string, enabled bool) (int64, error) {
	var rev int64
	_, err := r.act(id, func(c *conv) error {
		var opErr error
		rev, opErr = c.setWhiteboardOnlyOp(enabled)
		return opErr
	})
	return rev, err
}

// SetUserMessagePreRouter implements wsdashboard.AgentPreRouterHost.
func (r *Runner) SetUserMessagePreRouter(id string, enabled bool) (int64, error) {
	var rev int64
	_, err := r.actDuringBoardRoute(id, func(c *conv) error {
		var opErr error
		rev, opErr = c.setUserMessagePreRouterOp(enabled)
		return opErr
	})
	return rev, err
}

// ConvHistoryAccess reports the live persisted conv_history_access flag for
// replyID from memory (zero disk I/O). Non-leads and unknown IDs return false.
func (r *Runner) ConvHistoryAccess(id string) bool {
	rec, ok := r.memoryRecordOf(id)
	return ok && rec.Lead && rec.ConvHistoryAccess
}

// ReviveLead unhides an archived lead or reopens a closed lead. Live leads are
// a no-op; child/worker sessions and unknown/pruned IDs return a clear error.
func (r *Runner) ReviveLead(id string) error {
	if err := r.migrationAdmissionError(id); err != nil {
		return err
	}
	if err := r.retiredByMoveError(id, nil); err != nil {
		return err
	}
	if _, err := r.promoteUnknown(id); err != nil {
		return err
	}
	r.mu.Lock()
	c, open := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	parked := r.parked[id]
	historical := closed && rec.historicalAssociation
	r.mu.Unlock()
	if !open && parked {
		if c = r.unpark(id); c != nil {
			open = true
		}
	}
	if !open && historical {
		if c = r.wakeHistorical(id); c != nil {
			open = true
		}
	}
	switch {
	case open:
		rRec := c.record()
		if err := r.retiredByMoveError(id, &rRec); err != nil {
			return err
		}
		if !rRec.Lead {
			return badRequest("revive applies to lead sessions only")
		}
		if c.state().Hidden {
			_, err := r.SetHidden(id, false)
			return err
		}
		return nil
	case closed:
		if err := r.retiredByMoveError(id, &rec); err != nil {
			return err
		}
		if !rec.Lead {
			return badRequest("revive applies to lead sessions only")
		}
		_, err := r.Reopen(id)
		return err
	default:
		if err := r.retiredByMoveError(id, nil); err != nil {
			return err
		}
		return errUnknown
	}
}

// A held Move source still takes input until recovery owns it. The
// destination fence is installed before publication and remains through
// rollback or commit, including the transition out of migrationHold.
func (r *Runner) migrationAdmissionError(id string) error {
	if r.provisionalMigrationDestination(id) || r.migrationRecoveryPending(id) {
		return conflict("session is unavailable during migration or recovery")
	}
	return nil
}

// open returns the open conversation id: errClosed for a closed one,
// errUnknown for one the runner never had.
func (r *Runner) open(id string) (*conv, error) {
	if err := r.migrationAdmissionError(id); err != nil {
		return nil, err
	}
	if _, err := r.promoteUnknown(id); err != nil {
		return nil, err
	}
	return r.openAdmitted(id)
}

// openAdmitted is open for an action that already passed archive admission.
func (r *Runner) openAdmitted(id string) (*conv, error) {
	r.mu.Lock()
	c, open := r.convs[id]
	rec, closed := r.closedRecordLocked(id)
	parked := r.parked[id]
	historical := closed && rec.historicalAssociation
	r.mu.Unlock()
	if !open && parked {
		// A parked child is open: rehydrate it from its record.
		if c := r.unpark(id); c != nil {
			return c, nil
		}
		r.mu.Lock()
		c, open = r.convs[id]
		rec, closed = r.closedRecordLocked(id)
		historical = closed && rec.historicalAssociation
		r.mu.Unlock()
	}
	if !open && historical {
		// A historical association is open: real work wakes it fresh.
		if c := r.wakeHistorical(id); c != nil {
			return c, nil
		}
		r.mu.Lock()
		c, open = r.convs[id]
		rec, closed = r.closedRecordLocked(id)
		r.mu.Unlock()
	}
	// Recheck after resolving the owner, including callers that bypass
	// archive promotion and arrivals during publication.
	switch {
	case open && c.silent != nil:
		return nil, errClosed
	case open:
		if err := r.migrationAdmissionError(id); err != nil {
			return nil, err
		}
		return c, nil
	case closed:
		return nil, endedError(rec)
	}
	return nil, errUnknown
}

// act runs fn in the conversation's loop and returns its state after.
func (r *Runner) act(id string, fn func(c *conv) error) (State, error) {
	return r.actWith(id, false, fn)
}

// actDuringBoardRoute runs fn in the loop while a board route pins it. Only
// immediate mode controls that must take effect during board work use this.
func (r *Runner) actDuringBoardRoute(id string, fn func(c *conv) error) (State, error) {
	return r.actWith(id, true, fn)
}

func (r *Runner) actWith(id string, duringBoard bool, fn func(c *conv) error) (State, error) {
	c, err := r.open(id)
	if err != nil {
		return State{}, err
	}
	if !c.do(func() {
		if c.closedMirror.Load() {
			err = endedError(c.record())
			return
		}
		if !duringBoard && c.boardRoute.Load() != nil {
			err = ErrConversationBusy
			return
		}
		err = fn(c)
	}) {
		if c.isParkedOut() {
			return r.actWith(id, duringBoard, fn)
		}
		return State{}, endedError(c.record())
	}
	err = awaitRotation(err)
	if err != nil {
		return State{}, err
	}
	return c.state(), nil
}

// SetExtChatAccess updates live, closed, or parked lead settings. Desired
// access is small mutable state (type 2); an identical update never persists.
func (r *Runner) SetExtChatAccess(id string, plugins []string) (State, error) {
	plugins, err := normalizeExtChatAccess(plugins)
	if err != nil {
		return State{}, err
	}
	rec, ok := r.recordOf(id)
	if !ok {
		return State{}, errUnknown
	}
	if !rec.Lead || rec.Parent != nil {
		return State{}, &requestError{status: http.StatusForbidden, msg: "ext_chat_access applies to lead sessions only"}
	}
	r.mu.Lock()
	live := r.convs[id] != nil
	r.mu.Unlock()
	if live {
		return r.act(id, func(c *conv) error { return c.setExtChatAccess(plugins) })
	}
	if slices.Equal(rec.ExtChatAccess, plugins) {
		return closedState(rec), nil
	}
	// Serialize historical edits against reopen, without holding the runner's
	// global memory lock while persisting the changed record.
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return State{}, err
	}
	defer func() { unlock() }()
	r.mu.Lock()
	if r.convs[id] != nil {
		r.mu.Unlock()
		unlock()
		unlock = func() {}
		return r.act(id, func(c *conv) error { return c.setExtChatAccess(plugins) })
	}
	_, ok = r.closedIndex[id]
	r.mu.Unlock()
	if ok {
		rec, ok = r.loadClosedRecord(id)
	}
	if !ok {
		return State{}, errUnknown
	}
	if slices.Equal(rec.ExtChatAccess, plugins) {
		return closedState(rec), nil
	}
	rec.ExtChatAccess = slices.Clone(plugins)
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
		return State{}, err
	}
	r.mu.Lock()
	st := r.memoryClosedState(rec)
	st.ExtChatAccess = slices.Clone(plugins)
	st.ExtChatAccessEffective = slices.Clone(plugins)
	r.storeClosedLocked(rec, st)
	r.bumpClosedRevLocked(id)
	r.mu.Unlock()
	r.pruneClosedBase()
	unlock()
	unlock = func() {}
	r.notify(rec.ReplyID, rec.Root)
	return closedState(rec), nil
}

// ExtChatAccess reads only the runner's in-memory desired policy.
func (r *Runner) ExtChatAccess(id string) []string {
	rec, ok := r.memoryRecordOf(id)
	if !ok || !rec.Lead || rec.Parent != nil {
		return nil
	}
	return slices.Clone(rec.ExtChatAccess)
}

// Conversation statuses a State reports.
