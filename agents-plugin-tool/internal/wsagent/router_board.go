package wsagent

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

const (
	boardPre    = "sidecar-pre"
	boardDirect = "sidecar-direct"
)

// A private worker borrows this exact Lead incarnation and reservation.
// It never replaces the ordinary executor, even when none has spawned yet.
type boardRoute struct {
	lead                 *conv
	gen                  uint64
	boardKey, sidecarKey string
	card                 wsdashboard.RouterCard
	execution            BoardRouteExecution
	bound                atomic.Bool
	done                 chan struct{}
}

func (b *boardRoute) matches(rec Record) bool {
	return rec.BoardSidecarEnabled && rec.OpenGen == b.gen && rec.WSKey == b.boardKey &&
		rec.BoardSidecarKey == b.sidecarKey && !rec.CloneIncomplete && !rec.RetiredNonRecoverable
}

func (b *boardRoute) owns(rec Record) bool {
	return b == nil || b.bound.Load() && b.matches(rec) && b.lead.boardRoute.Load() == b &&
		b.lead.r.resident(rec.ReplyID) == b.lead
}

// RouterBoardOwner only recognizes the live, connected private executor.
// RouterExploreRoot remains the common restricted identity check for both roles.
func (r *Runner) RouterBoardOwner(callerID, callerKey string) (string, bool) {
	c := r.resident(callerID)
	if c == nil || c.silent == nil || c.silent.board == nil || !r.RouterExploreActive(callerID, callerKey) {
		return "", false
	}
	return c.silent.board.boardKey, true
}

// The MCP adapter authenticates the connection (including stdio). A public
// executor must still own a running request, its private lineage and marker.
func (r *Runner) boardTranscriptOwns(c *conv, key, id string) bool {
	if r.opts.BoardRouter == nil || IsRouterExploreKey(key) {
		return false
	}
	lead, _, ok := r.routerLead(id)
	if !ok || !lead.BoardSidecarEnabled || lead.BoardSidecarKey != key || r.isChildRecord(lead) ||
		!r.opts.BoardRouter.BoundBoardSidecar(lead.WSKey, key) {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := c.rec
	return !c.closed && !c.parkedOut && !c.isForeign() && !c.hidden && !c.migrationHold.Load() &&
		c.turn && c.proc != nil && rec.TurnOpen && rec.BoardSidecarRequest != "" &&
		rec.ReplyID == c.id && rec.ClosedAt == "" && !rec.RetiredNonRecoverable &&
		rec.BoardSidecarFor(lead.WSKey, key) && c.workerPermissionLevel == PermissionReadOnly
}

func (r *Runner) boardWorkerSpec(lead Record) (SpawnSpec, error) {
	tier := "whiteboard-executor:medium"
	if r.opts.TierRoles == nil {
		tier = "@lead.medium"
	}
	spec, err := r.routerWorkerSpec(lead, tier, "Whiteboard executor")
	spec.Playbook, spec.Role = "whiteboard-executor", "worker"
	return spec, err
}

// Only complete formatting requests can opt into direct writes. A keyword
// embedded in a longer instruction must never grant write permission.
func boardHousekeeping(query string) bool {
	switch strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(query), " ")), ".") {
	case "tidy whiteboard formatting only", "clean up board formatting only",
		"clean up whiteboard formatting only", "format the whiteboard only",
		"화이트보드 서식만 정리해줘", "화이트보드 서식만 정리해 주세요", "보드 서식만 정리해줘":
		return true
	}
	return false
}

func (u *userRouter) boardTargets(c *conv, lead Record, entry wsinbox.Entry, targets routerTargets) error {
	r := c.r
	if len(entry.StagedActions) != 0 {
		// The executor must never take a staged action's turn from the Lead.
		u.skipf(c.id, routerStageBoard, routerSkipBoardIneligible)
		return nil
	}
	if !lead.WhiteboardOnly || !lead.BoardSidecarEnabled || r.isChildRecord(lead) {
		if boardStructuredInput(entry) {
			u.skipf(c.id, routerStageBoard, routerSkipBoardIneligible)
		}
		return nil
	}
	if c.boardRouteBusy() {
		u.skipf(c.id, routerStageBoard, routerSkipBoardBusy)
		return nil
	}
	if !r.startupReady() {
		u.skipf(c.id, routerStageBoard, routerSkipBoardNotReady)
		return nil
	}
	idle := false
	if !c.do(func() { idle = c.boardRouteIdle() }) {
		u.skipf(c.id, routerStageBoard, routerSkipBoardStale)
		return nil
	}
	if !idle {
		u.skipf(c.id, routerStageBoard, routerSkipBoardBusy)
		return nil
	}
	// The classifier records a genuine spec failure (guarded by its ctx);
	// recording it here would mark late returns after the caller fell back.
	if _, err := r.boardWorkerSpec(lead); err != nil {
		return err
	}
	request, _ := routerRequest(entry, true)
	query := request.Text
	// A board reader sees only the query text, so attachment-bearing input
	// is never answered directly; board-pre forwards the original record.
	plain := request.explore() && len(request.Attachments) == 0
	add := func(name, description string, readOnly bool) {
		targets[name] = routerTarget{description: description, board: name, admit: func(record wsinbox.Record, reason string) func() {
			current, _ := routerRequest(record.Entry, true)
			actual := current.Text
			if !current.equal(request) || !plain && name != boardPre {
				u.skipf(c.id, routerStageAdmission, routerSkipAdmissionInputChanged)
				return nil
			}
			b := &boardRoute{lead: c, gen: lead.OpenGen, boardKey: lead.WSKey, sidecarKey: lead.BoardSidecarKey,
				card: wsdashboard.RouterCard{ID: record.ID(), SentAt: record.Entry.SentAt, Query: actual, Route: name, RouteReason: reason,
					Attachments: routerEntryAttachments(record.Entry)},
				done: make(chan struct{})}
			return u.admitBoard(b, record, readOnly)
		}}
	}
	add(boardPre, "Record whiteboard answers, close requests or other mechanical board updates, then forward the original and committed changes to the Lead.", false)
	if plain {
		add(boardDirect, "Only pure read-only whiteboard questions or explicitly formatting-only board housekeeping. Never decisions, approvals or closure.", !boardHousekeeping(query))
	}
	return nil
}

// boardStructuredInput mirrors routerInput's structured-board condition, so
// the ineligible gate is only recorded where board routing was relevant.
func boardStructuredInput(entry wsinbox.Entry) bool {
	if len(entry.Chips)+len(entry.Topics)+len(entry.CloseRequests)+len(entry.Mentions) != 0 {
		return true
	}
	for _, part := range entry.Parts {
		if strings.Contains(strings.ToLower(part), "<wb:") {
			return true
		}
	}
	return false
}

// boardRouteIdle runs only on the loop. In particular it does not treat a
// processless Lead with pending input, compaction or quota retry as idle.
//
// The Lead's own bound exec jobs and descendants that cannot write the board
// may keep running. An active descendant that may write it refuses the route.
// This is an admission check only: a descendant that starts or wakes after the
// pin does not cancel the admitted write. The shared executor reservation
// still excludes every other executor until the route is released.
func (c *conv) boardRouteIdle() bool {
	return !c.routerRetry.Load() && c.canKick() && !c.hasPendingKick() && !c.boardRouteBusy() && !c.switchBusy(c.record()) &&
		c.summaryPending == nil && c.compactPending == nil && !c.compactResume && !c.deferRecordPersist &&
		!c.spawning && !c.hasQuotaContinuation() && c.modelWaitBackoffC == nil && !c.wrapHold &&
		len(c.rec.Reports)+len(c.rec.DurableSteers)+len(c.rec.Steered)+len(c.rec.DurableInboxClaims) == 0 &&
		len(c.inboxC)+len(c.mailC)+len(c.events) == 0 && !c.mailDebounce.armed.Load() && c.released() == "" &&
		!c.hasActiveBoardWriter()
}

// PageInput owns wmu. Never queue behind a loop step that may need wmu
// or page locks. An idle loop can grant the pin in a single select step.
// The callback must not run inboxChanged, write a record or call the store.
func (b *boardRoute) pin() bool {
	c := b.lead
	granted := make(chan bool, 1)
	select {
	case c.boardAdmission <- func() {
		granted <- b.matches(c.record()) && c.boardRouteIdle() && c.boardRoute.CompareAndSwap(nil, b)
	}:
		return <-granted
	default:
		return false
	}
}

// The pin masks the Lead's inbox and refuses its kicks, so a report appended
// meanwhile has no wake left of its own. Every release owes one, including a
// declined admission. Queue it before done wakes the loop.
func (b *boardRoute) unpin() {
	b.lead.boardRoute.CompareAndSwap(b, nil)
	b.lead.signalInbox()
	close(b.done)
}

func (c *conv) hasActiveBoardWriter() bool {
	return slices.ContainsFunc(c.residentDescendants(), (*conv).activeBoardWriter)
}

// activeBoardWriter reports whether a descendant may write its top-level
// Lead's board now. Playbook and Role are display metadata: they only narrow
// this refusal and never grant board access. A recorded playbook with another
// role is a known non-writer, while a missing one stays unknown and refuses.
//
// It reads memory only, because the pin callback runs while PageInput owns
// wmu. Mail that no drain has checked yet therefore counts as work.
func (c *conv) activeBoardWriter() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.parkedOut {
		return false
	}
	if c.rec.BoardSidecarRequest != "" {
		return true
	}
	if strings.TrimSpace(c.rec.Playbook) != "" && !strings.EqualFold(strings.TrimSpace(c.rec.Role), "sublead") {
		return false
	}
	// A turn can outlive its report, so check it apart from resident work.
	return c.turn || c.starting || c.residentWorkLocked() || c.ownsLiveExec() || c.live.hasRunningNativeAgents() ||
		c.rec.ActivityStartedAt != 0 ||
		!c.wakeRefused && (c.held > 0 || len(c.inboxC) > 0 || c.mailSignal.Load() != c.mailChecked)
}

func (u *userRouter) admitBoard(b *boardRoute, record wsinbox.Record, readOnly bool) func() {
	c, id := b.lead, b.card.ID
	r := c.r
	lead, _, live := r.routerLead(c.id)
	if !live || !b.matches(lead) {
		u.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
		return nil
	}
	if !r.userMessagePreRouterActive(lead) {
		u.skipf(c.id, routerStageAdmission, routerSkipRouterDisabled)
		return nil
	}
	if !lead.WhiteboardOnly {
		u.skipf(c.id, routerStageBoard, routerSkipBoardIneligible)
		return nil
	}
	if c.boardRouteBusy() || r.boundBoardSidecarBusy(lead) {
		u.skipf(c.id, routerStageBoard, routerSkipBoardBusy)
		return nil
	}
	spec, err := r.boardWorkerSpec(lead)
	if err != nil {
		u.skipPreCardFailure(nil, c, b.gen, routerStageBoard, routerSkipBoardSpecFailed, err)
		return nil
	}
	if !c.reserveRouter(b.gen, b.card) {
		u.skipf(c.id, routerStageAdmission, routerSkipCardUnavailable)
		return nil
	}
	req := BoardRouteRequest{BoardKey: b.boardKey, Input: record, ReadOnly: readOnly}
	if b.card.Route == boardPre {
		req.Checkpoint = func(report string) error { return wsinbox.CheckpointRouterForward(c.inbox, id, report) }
	}
	b.execution, err = r.opts.BoardRouter.ReserveBoardRoute(req)
	accepted, pinned, joined := false, false, false
	defer func() {
		if accepted {
			return
		}
		if b.execution != nil {
			_, _ = b.execution.Finish(TurnResult{Status: TurnInterrupted, Error: "admission declined"})
			b.execution.Release()
		}
		c.cancelRouter(b.gen, id)
		if pinned {
			b.unpin()
		}
		if joined {
			r.wg.Done()
		}
	}()
	if err != nil || b.execution == nil {
		switch {
		case routerContextErr(err):
			u.skipPreCardFailure(nil, c, b.gen, routerStageBoard, routerSkipBoardReserveFailed, err)
		case errors.Is(err, ErrRouterBoardBusy), errors.Is(err, ErrConversationBusy):
			u.skipf(c.id, routerStageBoard, routerSkipBoardBusy)
		default:
			u.skipPreCardFailure(nil, c, b.gen, routerStageBoard, routerSkipBoardReserveFailed, err)
		}
		return nil
	}
	pinned = b.pin()
	if !pinned {
		u.skipf(c.id, routerStageBoard, routerSkipBoardBusy)
		return nil
	}
	// Verify held and claimed names too. Signals can lag durable publication.
	if names, err := wsinbox.Names(c.inbox); err != nil {
		u.skipPreCardFailure(nil, c, b.gen, routerStageBoard, routerSkipBoardAdmissionFailed, err)
		return nil
	} else if len(names) != 0 {
		u.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
		return nil
	}
	if names, err := wsinbox.ClaimNames(c.inbox); err != nil {
		u.skipPreCardFailure(nil, c, b.gen, routerStageBoard, routerSkipBoardAdmissionFailed, err)
		return nil
	} else if len(names) != 0 {
		u.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
		return nil
	}
	lead, _, live = r.routerLead(c.id)
	if !live || !b.matches(lead) || r.userRouter.Load() != u {
		u.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
		return nil
	}
	if !r.userMessagePreRouterActive(lead) {
		u.skipf(c.id, routerStageAdmission, routerSkipRouterDisabled)
		return nil
	}
	if !lead.WhiteboardOnly {
		u.skipf(c.id, routerStageBoard, routerSkipBoardIneligible)
		return nil
	}
	if r.boundBoardSidecarBusy(lead) {
		u.skipf(c.id, routerStageBoard, routerSkipBoardBusy)
		return nil
	}
	r.mu.Lock()
	if r.closing || r.stopping.Load() || r.convs[c.id] != c {
		r.mu.Unlock()
		u.skipf(c.id, routerStageAdmission, routerSkipAdmissionStale)
		return nil
	}
	r.wg.Add(1)
	joined = true
	r.mu.Unlock()
	if b.card.Route == boardPre {
		if err := wsinbox.StageRouterForward(c.inbox, record); err != nil {
			r.logf("agent %s: stage board forward %s: %v", c.id, id, err)
			u.skipPreCardFailure(nil, c, b.gen, routerStageBoard, routerSkipBoardAdmissionFailed, err)
			return nil
		}
	}
	// From this point the original can never fall through, even if shutdown
	// wins the race with PageRoute.Start or the generation disappears.
	accepted = true
	c.startRouter(b.gen, id, "whiteboard-executor")
	start := make(chan struct{})
	go func() {
		defer r.wg.Done()
		defer b.unpin()
		defer b.execution.Release()
		result := TurnResult{Status: TurnInterrupted, Error: "whiteboard request interrupted"}
		select {
		case <-start:
			u.notify(c.id)
			result = b.run(spec)
		case <-r.quit:
		case <-c.done:
		}
		b.settle(result)
		u.notify(c.id)
	}()
	return func() { close(start) }
}

func (b *boardRoute) run(spec SpawnSpec) TurnResult {
	c := b.lead
	r := c.r
	lead, proj, ok := r.routerLead(c.id)
	if !ok || !b.matches(lead) {
		return TurnResult{Status: TurnInterrupted, Error: "whiteboard request interrupted"}
	}
	prompt := b.execution.Prompt()
	if strings.TrimSpace(prompt) == "" {
		return TurnResult{Status: TurnFailed, Error: "missing whiteboard executor prompt"}
	}
	// The spec was built at admission; a lead rotation (or a first
	// launch stamping the mode a never-started lead's allocation
	// propagated from RAM) since then must stamp its mode onto this
	// launch, never the captured one. Rebuild so the private executor
	// launches under the lead's current settled restriction (profile,
	// env, and filtered tool list) — validated stamp, RAM effective
	// for a never-started lead, wsflow baseline for a legacy one.
	if !sameWorkflowRestriction(spec.parentWorkflowMode, routerLeadWorkflowMode(lead, proj)) {
		fresh, err := r.boardWorkerSpec(lead)
		if err != nil {
			return TurnResult{Status: TurnFailed, Error: "could not launch whiteboard executor"}
		}
		spec = fresh
	}
	spec.silent.board = b
	id, receipt, err := r.spawnRouterWorker(spec, prompt, make(chan TurnResult, 1))
	if err != nil {
		return TurnResult{Status: TurnFailed, Error: "could not launch whiteboard executor"}
	}
	defer r.closeRouterExplore(id)
	expired, stop := r.opts.Timer(time.Minute)
	defer stop()
	select {
	case res := <-receipt:
		if res.ID == id {
			return res
		}
	case <-expired:
		return TurnResult{ID: id, Status: TurnInterrupted, Error: "whiteboard request timed out"}
	case <-r.quit:
	case <-c.done:
	}
	return TurnResult{ID: id, Status: TurnInterrupted, Error: "whiteboard request interrupted"}
}

func (b *boardRoute) settle(result TurnResult) {
	c, id := b.lead, b.card.ID
	b.bound.Store(false)
	direct := b.card.Route == boardDirect
	if direct && result.Status == TurnDone && strings.TrimSpace(result.Message) == "" {
		result.Status, result.Error = TurnFailed, "whiteboard executor returned no answer"
	}
	report, clean := b.execution.Finish(result)
	answer := report
	var checkpointErr error
	if !direct {
		if checkpointErr = wsinbox.CheckpointRouterForward(c.inbox, id, report); checkpointErr != nil {
			c.r.logf("agent %s: checkpoint board forward %s: %v", c.id, id, checkpointErr)
		}
	} else if result.Status == TurnDone {
		answer = result.Message
	}
	refs := routerCitations(answer)
	answer, html := c.renderRouterAnswer(id, answer)
	settled := c.settleRouter(b.gen, id, result.Status, answer, html, refs)
	if direct {
		return
	}
	// A failed checkpoint leaves the latest verified interruption report.
	// Publish that same obligation, never a replacement user message.
	published, err := wsinbox.PublishRouterForward(c.inbox, id)
	if err != nil {
		c.routerRetry.Store(true)
		c.r.logf("agent %s: publish board forward %s: %v", c.id, id, err)
		return
	}
	if published {
		// A clean pre card has nothing left to act on once the Lead owns the
		// report. Dismiss before the caller notifies streams.
		if settled && b.card.Route == boardPre && result.Status == TurnDone && clean && checkpointErr == nil {
			c.dismissRouter(b.gen, id)
		}
		c.signalInbox()
	}
}

// Run only before actor registration or on its loop after a failed publish.
// The same loop grants board pins, so a live forward cannot be recovered.
func (c *conv) recoverBoardForwards() bool {
	n, err := wsinbox.RecoverRouterForwards(c.inbox)
	if err != nil && !c.routerRetry.Load() {
		c.r.logf("agent %s: recover whiteboard forwards: %v", c.id, err)
	}
	c.routerRetry.Store(err != nil)
	return n > 0
}
