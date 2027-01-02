package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
)

// spawn.go is the runner's spawned conversations: a non-lead conversation
// another session opens with its first message (Spawn) and steers by its
// id, whose settled turns are mailed to its parent (Options.ChildMail),
// waited for (Wait), and watched (Watch).
//
// A turn settles once. Clean aborts and turns cut off by daemon exit are
// interrupted. Harness errors, process loss and failed launches or sends
// fail the turn. Closing the conversation settles nothing because the
// parent that closed it needs no report.

// Turn settle statuses (TurnResult.Status). TurnRunning and TurnClosed are
// Wait's alone: the wait ended before a settle, or the conversation is
// closed.
const (
	TurnDone        = "done"
	TurnFailed      = "failed"
	TurnInterrupted = "interrupted"
	TurnRunning     = "running"
	TurnClosed      = "closed"
)

// TurnResult is how a conversation's turn settled.
type TurnResult struct {
	// ID is the conversation's id (its reply-id).
	ID     string `json:"id"`
	Status string `json:"status"`
	// Message includes any final assistant blocks received before an
	// interruption. Error describes a failed or interrupted turn.
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	// ToolFailures is the harness-observed failed tool-call total of the
	// settled turn (wslive TurnTelemetry.ToolCallsFailed; 0 without live
	// state). Runtime-only: TurnResult is serialized into legacy child mail.
	ToolFailures int `json:"-"`
	// diagnostic carries parent-mail-only details (for example the bounded
	// degeneration sample). It is never persisted or shown in the ring.
	diagnostic string
	// n counts the conversation's settles so far (0: none yet), and mark
	// is the Runner.Send count the settled turn's messages covered.
	n, mark uint64
}

// SpawnSpec is a spawned conversation's launch: Runner.Spawn.
type SpawnSpec struct {
	silent          *silentReport
	WebResearchOnly bool
	// webResearchAccountSlotID pins the strict route checked during rendering.
	// Normalized default means inherited CLI-managed authentication.
	webResearchAccountSlotID string
	// Profile is a non-lead agent profile; Root anchors mail and config
	// (absolute), and the ws session key is bound to Root, never to Cwd.
	Profile string
	Root    string
	// Cwd is the directory its process runs in: absolute, an existing
	// directory; empty is Root.
	Cwd string
	// Model and Effort replace the profile's; empty keeps it.
	Model  string
	Effort string
	// provider is the credential provider from the selected tier binding.
	provider string
	// Prompt is the first user message; required.
	Prompt string
	// Label is the conversation's one-line name; empty is none.
	Label string
	// Parent is the session the settled turns are reported to; nil
	// reports none.
	Parent *ParentRef
	// Tier is the capability tier the model was chosen by (small, medium,
	// large, or xlarge): the cap of the tiers the conversation's own
	// spawns may ask for (children.go). Empty records none, and such a
	// conversation spawns nothing.
	Tier       string
	TierBundle string
	// TierBundleTier identifies an actual multi-tier slot, independent of Tier.
	TierBundleTier string
	// PermissionLevel is this worker's common permission input. A non-empty
	// value is stored as its explicit selection (permission.json); omission
	// keeps legacy derivation with no writeback. Every child is re-admitted
	// against its parent's current level at creation and process start.
	PermissionLevel PermissionLevel
	// PermissionFullAck accompanies a trusted user's explicit full choice.
	// It is not authority by itself; only the package's trusted control owner
	// may set permissionUser.
	PermissionFullAck bool
	permissionUser    bool
	// delegatedAuthority is set only by agent.spawn, whose authority is an
	// already-bounded delegation rather than a generic worker raise.
	delegatedAuthority bool
	// spawnerBackend is the spawning caller's verified backend
	// (AgentCaller.VerifiedBackend): the create gate admits the worker for
	// it (admitWorker), and the record keeps it (Record.SpawnerBackend).
	// Empty is none.
	spawnerBackend string
	// rootLeadHarness is the caller's resolved tree root, copied to every child.
	rootLeadHarness string
	// rootLeadTierBundle is the caller's resolved root-lead bundle, copied to
	// every child as its detached-ancestry fallback (Record.RootLeadTierBundle).
	rootLeadTierBundle string
	// parentWorkflowMode is the spawning caller's trusted deny-only
	// workflow restriction (AgentCaller.ParentWorkflowMode): only a mode
	// that hides software-workflow tools is recorded, on every launch and
	// rejoin of this child.
	parentWorkflowMode wsflowmode.ModeID
	// policyKey is the spawning caller's ws key (AgentCaller.PolicyKey): the
	// child's key inherits that session's config. Empty is none.
	policyKey      string
	inlinePlaybook *AgentPlaybook
	// SystemPrompt is appended to the harness's system prompt at every
	// process start; empty is none.
	SystemPrompt string
	// Playbook and Role are display-only launch metadata. They never choose
	// the key's scope or the worker's permissions and tools.
	Playbook string
	Role     string
	// claimWidth transfers an AgentSpawn width reservation when startConv
	// registers the conversation under r.mu.
	claimWidth       func()
	collectionMember *collectionMember
	owned            *OwnedTurn
}

// apply sets the spawn's choices on a new conversation's record.
func (spec *SpawnSpec) apply(rec *Record) {
	if spec.silent != nil {
		rec.silent, rec.Listed = spec.silent, false
	}
	if spec.Cwd != rec.Root {
		rec.Cwd = spec.Cwd
	}
	if spec.Model != "" {
		rec.Model = spec.Model
	}
	if spec.Effort != "" {
		rec.Effort = spec.Effort
	}
	if spec.provider != "" {
		rec.Provider = spec.provider
	}
	rec.RootLeadHarness = spec.rootLeadHarness
	rec.RootLeadTierBundle = spec.rootLeadTierBundle
	if _, ok := parentWorkflowModeSpec(spec.parentWorkflowMode); ok {
		rec.ParentWorkflowMode = spec.parentWorkflowMode
	}
	rec.Label = spec.Label
	rec.Tier = spec.Tier
	rec.TierBundle = spec.TierBundle
	if spec.TierBundle != "" {
		rec.TierBundleTier = spec.TierBundleTier
	}
	rec.Playbook, rec.Role = spec.Playbook, spec.Role
	rec.PlaybookVerified = spec.inlinePlaybook != nil && spec.Playbook != ""
	rec.SystemPrompt = spec.SystemPrompt != ""
	rec.WebResearchOnly = spec.WebResearchOnly
	rec.CloseAfterReport = spec.owned != nil && !spec.owned.isPersistent()
	if spec.owned.isPersistent() {
		// Do not make the first request a standing instruction on rotation.
		rec.InitialPrompt = boardSidecarDispatchNotice
	} else if spec.silent == nil {
		recordWorkerInstruction(rec, spec.Prompt)
	}
	if spec.Parent != nil {
		parent := *spec.Parent
		rec.Parent = &parent
	}
}

// labelRunes bounds SpawnSpec.Label.
const labelRunes = 120

// Spawn opens a non-lead conversation of spec.Profile and sends it
// spec.Prompt, in one call: the conversation either exists with its first
// message held or is not opened at all. The process starts as for any
// first send; a launch failure settles the turn as failed.
func (r *Runner) Spawn(spec SpawnSpec) (_ State, retErr error) {
	if strings.TrimSpace(spec.Profile) == "" {
		return State{}, badRequest("profile is required")
	}
	if strings.TrimSpace(spec.Prompt) == "" {
		return State{}, badRequest("prompt is empty")
	}
	if spec.Model != "" && !modelPattern.MatchString(spec.Model) {
		return State{}, badRequest("model %q must match %s", spec.Model, modelPattern.String())
	}
	if spec.Effort != "" && !effortPattern.MatchString(spec.Effort) {
		return State{}, badRequest("effort %q must be a lowercase word", spec.Effort)
	}
	if p := spec.Parent; p != nil && (strings.TrimSpace(p.Kind) == "" || !wsdashboard.ValidReplyID(p.ReplyID)) {
		return State{}, badRequest("parent must name a kind and a valid reply-id")
	}
	if spec.PermissionLevel != "" && spec.PermissionLevel.rank() == 0 {
		return State{}, badRequest("permission_level must be read-only, workdir-write or full")
	}
	if isAgentWorkerProfile(strings.TrimSpace(spec.Profile)) && (spec.Parent == nil || spec.PermissionLevel.rank() == 0) {
		// Its ceiling is its authority (agent_tools.go): a spawn without
		// one would run the common loadout unchecked.
		return State{}, badRequest("profile %q is agent.spawn's internal profile: it needs a parent and an authority", spec.Profile)
	}
	if spec.Tier != "" && tierRank(spec.Tier) == 0 {
		return State{}, badRequest("tier must be small, medium, large, or xlarge; got %q", spec.Tier)
	}
	spec.Root = strings.TrimSpace(spec.Root)
	if !filepath.IsAbs(spec.Root) {
		return State{}, badRequest("root must be an absolute path; got %q", spec.Root)
	}
	spec.Root = filepath.Clean(spec.Root)
	var scratch string
	defer func() {
		if retErr != nil && scratch != "" {
			_ = removeOwnedWebResearchScratchDir(r.opts.Dir, scratch)
		}
	}()
	if spec.WebResearchOnly {
		spec.PermissionLevel = PermissionReadOnly
		var err error
		scratch, err = PrepareWebResearchScratchDir(r.opts.Dir, newReportID())
		if err != nil {
			return State{}, err
		}
		spec.Cwd = scratch
	}
	cwd := strings.TrimSpace(spec.Cwd)
	if cwd == "" {
		cwd = spec.Root
	}
	if !filepath.IsAbs(cwd) {
		return State{}, badRequest("cwd must be an absolute path; got %q", cwd)
	}
	cwd = filepath.Clean(cwd)
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return State{}, badRequest("cwd %s is not a directory", cwd)
	}
	spec.Cwd = cwd
	spec.Label = cleanLabel(spec.Label)
	return r.create(spec.Profile, spec.Root, nil, &spec)
}

// cleanLabel is label's first non-blank line, at most labelRunes runes.
func cleanLabel(label string) string {
	for _, line := range strings.Split(label, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if runes := []rune(line); len(runes) > labelRunes {
				line = string(runes[:labelRunes-1]) + "…"
			}
			return line
		}
	}
	return ""
}

// spawned sends a new spawned conversation its first message. A failed send
// closes the conversation again, so a spawn that fails leaves nothing
// open.
func (r *Runner) spawned(c *conv, prompt string, owner *OwnedTurn) (State, error) {
	var st State
	var err error
	if owner.isPersistent() {
		if !c.do(func() { err = c.sendPersistent(prompt, "", owner) }) {
			err = errClosed
		}
		st = c.state()
	} else {
		if owner != nil {
			c.do(func() { c.owned = owner })
			owner.bind(c.closeAfterReportLater)
		}
		st, err = r.send(c.rec.ReplyID, prompt, false)
	}
	c.mu.Lock()
	c.spawnPending = false
	c.syncStateLocked()
	c.mu.Unlock()
	// Tree-stop settlement waits for this handoff outside every lock.
	c.r.broadcastSpawnChange()
	if err != nil {
		_, _ = r.CloseConversation(c.rec.ReplyID)
		return State{}, err
	}
	c.watched()
	return st, nil
}

// sendCount is Runner.Send's count so far.
func (c *conv) sendCount() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sends
}

// lastError is State.Error.
func (c *conv) lastError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// A failed terminal checkpoint must keep its original classification. Work
// arriving while the caller retries belongs to the next turn.
type terminalSettlementError struct{ error }

func (e *terminalSettlementError) Unwrap() error { return e.error }

// A failed child checkpoint can belong to an already suppressed interim
// turn. Its retry must never convert it into a terminal delivery.
type interimSettlementError struct{ error }

func (e *interimSettlementError) Unwrap() error { return e.error }

type settlementDecision uint8

const (
	settlementUndecided settlementDecision = iota
	settlementTerminal
	settlementInterim
	settlementCoverage
)

// Loop-owned only until the current boundary commits. The sole pending
// reply remains in c.reply, and a confirmed interim needs no reply at all.
type settlementRetry struct {
	status, errText string
	mark            uint64
	taken           uint64 // additional receipts, never part of the admission key
	origin          *steerOrigin
	decision        settlementDecision
	// awaitExec marks an undecided child TurnDone deferred until exec
	// inventory binds. Only a bind wake (or a heartbeat after binding)
	// may classify it; a failed classification clears the mark so the
	// ordinary heartbeat solely retries that checkpoint.
	awaitExec bool
}

// settleOrRetry is the loop's entry point for every turn ending, including
// failed launches with no open turn. Cleanup may continue after an error;
// failed checkpoints retry on heartbeat, while an exec-bind wait retries on
// the bind wake.
func (c *conv) settleOrRetry(status, errText string, mark uint64) bool {
	if c.pendingSettlement != nil {
		return false
	}
	if status == TurnDone && c.silent == nil && !c.recoveringBoardSidecar && c.rec.Parent != nil && c.r != nil && c.r.execUnbound() {
		c.pendingSettlement = &settlementRetry{status: status, errText: errText, mark: mark, awaitExec: true}
		return false
	}
	return c.trySettlement(settlementRetry{status: status, errText: errText, mark: mark})
}

func (c *conv) trySettlement(s settlementRetry) bool {
	awaitingExec := s.awaitExec
	s.awaitExec = false
	var err error
	switch s.decision {
	case settlementCoverage:
		err = c.checkpointSteerCoverage(s.taken, s.origin)
	case settlementTerminal:
		err = c.retryTurnSettlement(s.status, s.errText, s.mark)
	case settlementInterim:
		err = c.finishTurnSettlement(s.status, s.errText, s.mark, settlementInterim)
	default:
		// A failed admission lookup left the reporting decision open.
		err = c.completeTurn(s.status, s.errText, s.mark)
	}
	if err == nil {
		c.pendingSettlement = nil
		return true
	}
	// A persistent call owns its terminal result through a failed write.
	// Replaying its durable input here would execute it a second time.
	if c.rec.Parent == nil || c.rec.DurableTurn != nil && !c.owned.isPersistent() && !c.recoveringBoardSidecar {
		if awaitingExec {
			// Durable-turn recovery now owns this boundary and replays it;
			// leaving the bind wait queued would gate inbox and event
			// wakeups behind a settlement nobody will retry.
			c.pendingSettlement = nil
		}
		c.durableTurnError("save turn settlement", err)
		c.retryDurableTurn()
		return false
	}
	var terminal *terminalSettlementError
	var interim *interimSettlementError
	switch {
	case errors.As(err, &terminal):
		s.decision = settlementTerminal
	case errors.As(err, &interim):
		s.decision = settlementInterim
		c.reply = ""
	}
	if c.pendingSettlement == nil {
		if c.r.opts.Log != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: retry turn settlement on heartbeat: %v\n", c.rec.ReplyID, err)
		}
		c.pendingSettlement = new(settlementRetry)
	}
	*c.pendingSettlement = s
	return false
}

// completeTurn runs on the conversation loop. Holding suppresses only interim
// success. Failures and interruptions still belong to the parent or inline owner.
func (c *conv) completeTurn(status, errText string, mark uint64) error {
	return c.finishTurnSettlement(status, errText, mark, settlementUndecided)
}

// retryTurnSettlement retries a terminalSettlementError with the same open
// boundary and reply. It must run before a successor can replace either one.
func (c *conv) retryTurnSettlement(status, errText string, mark uint64) error {
	return c.finishTurnSettlement(status, errText, mark, settlementTerminal)
}

func (c *conv) finishTurnSettlement(status, errText string, mark uint64, decision settlementDecision) (settlementErr error) {
	recovered := c.recoveringBoardSidecar
	if recovered {
		status, errText = TurnInterrupted, boardSidecarInterrupted
		mark = max(mark, c.rec.BoardSidecarMark)
	}
	res := TurnResult{ID: c.rec.ReplyID, Status: status, Error: errText, Message: c.reply, mark: mark}
	// The live counters reset only at turn start and TurnEnd already closed
	// unfinished calls, so this is the settled turn's total. Loop-owned read.
	if !recovered && c.live != nil && c.live.st != nil {
		res.ToolFailures = c.live.st.TurnTelemetry().ToolCallsFailed
	}
	if status == TurnFailed && errText == degenerationAbortedError {
		res.diagnostic = c.degenerationMailDiagnostic
	}
	// Keep the diagnostic through retryTurnSettlement, and clear it only
	// after this boundary commits. It cannot decorate a later settlement.
	defer func() {
		if settlementErr == nil {
			c.degenerationMailDiagnostic = ""
		}
	}()
	if c.silent != nil {
		c.settleRouterTurn(res)
		return nil
	}
	if recovered {
		res.Message = boardSidecarInterruption(c.record())
	}
	if rec := c.record(); rec.Parent != nil && rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageDeliver {
		// The older report goes first.
		c.deliverHeldWSToolLossMail()
		if wsToolLossHolds(c.rec.WSToolLoss) {
			return errors.New("the report held for lost ws tools is not delivered yet")
		}
	}
	c.refreshHolding()
	c.mu.Lock()
	if c.rec.Parent != nil {
		// Mail admission can wake the parent before the checkpoint. Each
		// retry gets its own outcome, even when it covers the same sends.
		c.settling = &settlementAttempt{mark: mark, done: make(chan struct{})}
		defer func() {
			if settlementErr != nil {
				c.mu.Lock()
				c.finishSettlementAttemptLocked(settlementErr)
				c.mu.Unlock()
			}
		}()
	}
	interim := decision == settlementInterim || (decision == settlementUndecided && status == TurnDone && c.holding && c.rec.Parent != nil)
	if g := c.boardReplace.Load(); g != nil && g.handoff && c.owned == nil {
		// The pending board call has no input on this holder. An unsolicited
		// old-holder boundary must not consume its record or report its result.
		interim = true
	}
	c.mu.Unlock()

	rec := c.record()
	var key string
	var admitted bool
	if rec.Parent != nil {
		key = c.r.childSettlementKey(rec, mark)
		if store := c.r.opts.ChildMailStore; decision == settlementUndecided && interim && store != nil {
			// After a crash the parent may already have answered this result.
			// Its new mail cannot turn an admitted completion into an interim.
			var err error
			admitted, err = store().HasAdmission(key)
			if err != nil {
				return err
			}
			interim = !admitted
		}
	}
	var lossBody string
	if rec.Parent != nil && !interim {
		mayHold := decision == settlementUndecided && !admitted
		if store := c.r.opts.ChildMailStore; mayHold && c.wsToolLoss.flag && c.wsToolLoss.qualified && store != nil {
			// As above: an admitted result is not held again.
			var err error
			if admitted, err = store().HasAdmission(key); err != nil {
				return err
			}
			mayHold = !admitted
		}
		interim, lossBody = c.stageWSToolLossSettlement(rec, &res, key, mayHold)
	}

	terminal := rec.Parent != nil && !interim
	var owner *OwnedTurn
	var claim int32
	if terminal && c.owned != nil {
		owner = c.owned
		if p := owner.persistent; p != nil {
			if status == TurnFailed && !rec.TurnOpen && p.result == nil {
				c.withdrawPersistentInput()
			}
			res = p.report(res)
			// Keep the timeout free to detach throughout preparation and
			// checkpoint I/O. An inline reservation here could block Done
			// indefinitely on a failed write. Callback-only transports also
			// publish after commit, without a durable admission witness.
			if p.checkpointKey != "" {
				key = p.checkpointKey
			} else if state := owner.state.Load(); state != ownedAsync || c.r.opts.ChildMailStore == nil {
				var pendingKey string
				if state == ownedWaiting && c.r.opts.ChildMailStore != nil && rec.BoardSidecarRequest != "" {
					pendingKey = key
				}
				if err := c.checkpointChildTurn(res, false, pendingKey); err != nil {
					return &terminalSettlementError{err}
				}
				p.checkpointKey = key
				owner.release()
			}
			if p.checkpointKey != "" {
				claim = owner.claim(res)
			} else {
				claim = owner.state.Load()
			}
			if p.admitted {
				// A cancellation cannot recall mail already in the store.
				claim, admitted = ownedAsync, true
			}
		} else {
			// Explorers reserve inline even across failed checkpoints.
			owner.state.CompareAndSwap(ownedWaiting, ownedInline)
			claim = owner.state.Load()
		}
	}
	send := terminal && (owner == nil || claim == ownedAsync)
	var mail childTurnMail
	if send && !admitted && (decision == settlementTerminal || recovered) && c.r.opts.ChildMailStore != nil {
		// Acceptance survives a failed child checkpoint, including a parent
		// claim. Retry only the checkpoint before retiring that witness.
		var err error
		admitted, err = c.r.opts.ChildMailStore().HasAdmission(key)
		if err != nil {
			return &terminalSettlementError{err}
		}
	}
	if send && admitted {
		mail = childTurnMail{target: *rec.Parent, admitted: true}
	} else if send {
		limited := c.usageLimitSettled
		note := c.noteExhaustion(res)
		c.usageLimitSettled = limited // consume only with a successful checkpoint
		mail = c.routeExhaustion(rec, note)
		mail.body = lossBody
		if err := mail.admit(c.r, rec, res, key); err != nil {
			return &terminalSettlementError{err}
		}
	}
	if mail.admitted {
		c.markReported(key)
	}
	if owner.isPersistent() {
		owner.persistent.admitted = mail.admitted
	}
	if owner.isPersistent() && owner.persistent.checkpointKey != "" {
		// An inline claim publishes Done immediately. Retire on this loop
		// before successor work or shutdown. A crash in this narrow interval
		// can produce a duplicate interruption notice with the same request
		// ID and board-check advice, never a replay of the board commands.
		if c.rec.BoardSidecarAdmissionKey != "" {
			if err := c.retireBoardSidecarDelivery(); err != nil {
				return &terminalSettlementError{err}
			}
		}
	} else {
		if err := c.commitTurnHolding(res, nil, interim); err != nil {
			if terminal {
				return &terminalSettlementError{err}
			}
			if interim {
				return &interimSettlementError{err}
			}
			return err
		}
		if owner.isPersistent() {
			owner.release()
		}
	}
	c.usageLimitSettled = false
	if mail.admitted {
		c.r.finalizeChildMail(key)
	}
	if rec.Parent != nil {
		c.wsToolLossSettled()
	}
	member := c.collectionTarget()
	member.terminalTurn()
	c.signalSettled()
	c.endRemoteTurn()
	c.reply = ""
	if rec.CompanionRole != "" && c.r.opts.OnCompanionTurnEnd != nil {
		c.r.opts.OnCompanionTurnEnd(rec.CompanionRole, rec.ReplyID, rec.WSKey, status, errText)
	}
	if rec.Parent == nil {
		return nil
	}
	if terminal {
		if owner != nil {
			c.owned = nil
			if claim == ownedInline && !owner.isPersistent() {
				owner.done <- res
			}
		}
		if !send || mail.target != *rec.Parent {
			member.noReport()
		}
		if mail.admitted {
			// An admission retry no longer knows whether quota routing skipped
			// the collecting parent. Its hold marks direct deliveries as mailed;
			// discharge only an unmailed member after the checkpoint succeeds.
			member.change(func() {
				if !member.mailed {
					member.skipped = true
				}
			})
		}
		if send && !mail.admitted {
			mail.afterCommit(c.r, rec, res, member)
		}
		if rec.CloseAfterReport || owner != nil && !owner.isPersistent() {
			defer c.closeAfterReportLater()
		}
	}
	kind := "completed"
	if status == TurnFailed || status == TurnInterrupted {
		kind = "failed"
	}
	st := c.state()
	if !c.replaying {
		st.Transition = c.transition(kind)
	}
	c.r.emit(st)
	return nil
}

// compactionWillResume runs on the conversation loop. A summary can rotate
// an idle session without scheduling any turn. Even an advisory-originated
// resume, however, opens a normal reportable continuation.
func (c *conv) compactionWillResume() bool {
	return c.compactCutResume ||
		(c.compactPending != nil && c.compactPending.resume) ||
		(c.compactResume && (c.summaryPending != nil || c.compacting || c.compactCommand || c.compactNote != ""))
}

// refreshHolding reports changes to idle holding and holdingShell. During a
// turn without an open task, the loop still publishes independent work to
// resident parents. Never acquires r.mu while holding c.mu. It also drives
// the persisted active-time union segment (see active_time.go): a segment
// transition counts as a change even when both holding flags stay put, so
// callers that emit on refreshHolding see the parent's live row refresh.
func (c *conv) refreshHolding() bool {
	c.mu.Lock()
	c.cmpWillResume = c.compactionWillResume()
	if c.rec.Lead || c.closed || c.turn && c.rec.TurnOpen {
		turnOpen := c.rec.TurnOpen && !c.rec.Lead
		c.pendingDuringTurn = false
		c.holdingGenuine = false
		changed := c.holding || c.holdingShell
		c.holding, c.holdingShell = false, false
		if changed {
			c.syncStateLocked()
		}
		c.mu.Unlock()
		// Always reconcile: a closed child's segment must settle and an
		// open turn is itself the active source. No child scan needed here.
		unionChanged := c.reconcileActivityUnion(turnOpen, true)
		return changed || unionChanged
	}
	replyID := c.rec.ReplyID
	root, key := c.rec.Root, c.rec.WSKey
	wakeRefused := c.wakeRefused
	turnOpen := c.rec.TurnOpen
	bgTasks := c.bgTasks
	holderID := c.rec.HolderID
	replaying := c.replaying
	// During internal turns the parent checks the queue, jobs, reports and
	// resume intent directly. Caching those here could outlive cancellation.
	src := c.cheapHoldingSourcesLocked(wakeRefused, !c.turn, c.cmpWillResume)
	shellHold := src.grace
	otherHold := src.steer
	// Genuine counterparts for holdingGenuine: the grace timer and the
	// pre-bind exec sentinel are synthetic holding, never a real wait.
	// The loop-owned steers/cutover sampled here publish only through
	// holdingGenuine, so a parent scan never reads them off-loop.
	shellGenuine := false
	otherGenuine := otherHold
	// The real exec sample is taken with the other cheap sources, under
	// the same lock snapshot; the broad (sentinel-inclusive) ownsLiveExec
	// below stays holding-only and never opens a union segment.
	execReal := c.realOwnedExec()
	if !c.turn {
		shellGenuine = src.bgTasks || execReal
		shellHold = shellHold || src.bgTasks || c.ownsLiveExec()
		otherHold = otherHold || src.idleOther()
		otherGenuine = otherHold
	}
	c.mu.Unlock()

	// One resident-child scan serves both holding (broad, sentinel-
	// inclusive, as before) and the union segment (real sources only, so
	// the pre-bind exec sentinel cannot open an ancestor's segment). The
	// scan is skipped only when neither consumer needs it: holding is
	// already decided and a cheap union source is already active. It runs
	// outside c.mu, as the scan always has (r.mu, then each child's lock).
	unionActive := turnOpen || bgTasks > 0 || execReal
	var childReported bool
	if (!otherHold || !unionActive) && c.r != nil && replyID != "" {
		childReal, childBroad, excused := c.childActivity(ParentRef{Kind: ParentConversation, ReplyID: replyID})
		childReported = excused
		unionActive = unionActive || childReal
		otherHold = otherHold || childBroad
		otherGenuine = otherGenuine || childReal
	}
	// A child can enqueue mail and wake this loop while we scan. Check the
	// signal last, outside both locks.
	if !otherHold && c.mailSignalHolds(wakeRefused, root, key) {
		otherHold, otherGenuine = true, true
	}
	if childReported && !shellHold && !otherHold && !wakeRefused && c.unreadMail(root, key) {
		otherHold, otherGenuine = true, true
	}

	holding := shellHold || otherHold
	genuineHold := shellGenuine || otherGenuine
	shellOnly := shellHold && !otherHold

	c.mu.Lock()
	pending := c.turn && !c.rec.TurnOpen && !c.rec.Lead && !c.closed && holding
	pendingChanged := c.pendingDuringTurn != pending
	c.pendingDuringTurn = pending
	if c.rec.Lead || c.closed || c.turn {
		holding, shellOnly = false, false
	}
	// Publish the genuine mirror of the surviving cached flags: idle
	// holding, or the pending bridge that hides it during a turn.
	c.holdingGenuine = genuineHold && (holding || pending)
	changed := c.holding != holding || c.holdingShell != shellOnly
	c.holding, c.holdingShell = holding, shellOnly
	if changed {
		c.syncStateLocked()
	}
	c.mu.Unlock()
	known := true
	if !unionActive {
		known = c.activityInventoryKnown(holderID, replaying)
	}
	unionChanged := c.reconcileActivityUnion(unionActive, known)
	// A descendant's wake may already have reached the parent. Recheck
	// after publishing a change that doesn't trigger a holding event.
	if pendingChanged && !changed && c.r != nil {
		c.r.releaseParent(replyID)
	}
	return changed || unionChanged
}

// holdingSources are refreshHolding's cheap own holding sources, sampled
// under one c.mu snapshot: everything but live exec, the resident-child
// scan and the trailing mail-signal peek. refreshHolding and the
// superseded-Core holding view (supersededHolding) both read them, so the
// two cannot drift.
type holdingSources struct {
	// grace is the background-grace timer: synthetic shell holding.
	grace bool
	// steer is the steers, durable steers and cutover nudge, read even
	// during a turn.
	steer bool
	// bgTasks, cmpResume, wsToolLoss and waitInput are sampled only outside a
	// turn (idle): running background tasks, compaction resume intent, held
	// ws-tool-loss recovery, and waiting input (reports except a cap-abort
	// fence's, held or queued exec input, held mail and an armed mail debounce
	// — the last three gated on !wakeRefused).
	bgTasks    bool
	cmpResume  bool
	wsToolLoss bool
	waitInput  bool
}

func (s holdingSources) idleOther() bool {
	return s.cmpResume || s.wsToolLoss || s.waitInput
}

// cheapHoldingSourcesLocked samples holdingSources. Caller holds c.mu and
// passes its wakeRefused snapshot, idle (!c.turn) and cmpWillResume
// (compactionWillResume); idle is false during a turn, when the parent
// checks the queue, jobs, reports and resume intent directly. It writes
// nothing.
func (c *conv) cheapHoldingSourcesLocked(wakeRefused, idle, cmpWillResume bool) holdingSources {
	src := holdingSources{
		grace: c.bgGraceTimer != nil,
		steer: len(c.steered) > 0 || len(c.rec.DurableSteers) > 0 || c.cutoverNudge != "" || c.cutoverInstructing,
	}
	if !idle {
		return src
	}
	queuedExec := slices.ContainsFunc(c.rec.Queued, func(q QueuedInput) bool { return q.Exec })
	// A cap-abort fence retains reports solely for future recovery.
	hasReports := len(c.rec.Reports) > 0 && c.compactCapAborted == nil
	src.bgTasks = c.bgTasks > 0
	src.cmpResume = cmpWillResume
	src.wsToolLoss = wsToolLossHolds(c.rec.WSToolLoss)
	src.waitInput = hasReports ||
		(!wakeRefused && (c.heldExec > 0 || queuedExec || len(c.rec.Mail) > 0 || c.mailDebounce.armed.Load()))
	return src
}

// mailSignalHolds is holding's trailing mail-signal check: a pending mail
// watch signal holds unless wakes are refused or a successful empty peek
// proves it stale after Drain (a peek error holds). Call it with no lock
// held, last, after every other source came up empty.
func (c *conv) mailSignalHolds(wakeRefused bool, root, key string) bool {
	if wakeRefused || len(c.mailC) == 0 {
		return false
	}
	if c.r != nil {
		if peeker, ok := c.r.opts.Mail.(MailPeeker); ok {
			senders, err := c.peekMail(peeker, root, key)
			return err != nil || len(senders) > 0
		}
	}
	return true
}

// supersededHolding is the superseded-Core recycle's holder-scoped view of
// holding (decision 9200): refreshHolding's cheap sources and trailing
// mail-signal peek, with execPin (supersededExecPin) in place of
// ownsLiveExec and no resident-child scan, so neither a running daemon
// child nor exec on a current-hash Core keeps the process on a superseded
// one. Like refreshHolding's clamp it is false for a lead, a closed
// conversation or one in a turn. It caches nothing: ordinary holding,
// holdingShell, holdingGenuine and the active-time union stay
// refreshHolding's. Runs in the loop with no lock held.
func (c *conv) supersededHolding(execPin bool) bool {
	return c.supersededHoldingMode(execPin, false)
}

// supersededHoldingMode is supersededHolding with an optional mode for
// pre-dispatch shared-worker recycle (allowWaitingInput=true) that skips only
// waiting held-input, mail and child-report sources while keeping grace,
// steer, background tasks, live exec and compaction-resume guards active.
func (c *conv) supersededHoldingMode(execPin, allowWaitingInput bool) bool {
	c.mu.Lock()
	if c.rec.Lead || c.closed || c.turn {
		c.mu.Unlock()
		return false
	}
	wakeRefused := c.wakeRefused
	root, key := c.rec.Root, c.rec.WSKey
	// Fresh, not refreshHolding's cached c.cmpWillResume: this view
	// stores nothing, and the loop owns the compaction flags it reads.
	src := c.cheapHoldingSourcesLocked(wakeRefused, true, c.compactionWillResume())
	c.mu.Unlock()
	if src.grace || src.steer || src.bgTasks || execPin || src.cmpResume || src.wsToolLoss {
		return true
	}
	if allowWaitingInput {
		return false
	}
	if src.waitInput {
		return true
	}
	return c.mailSignalHolds(wakeRefused, root, key)
}

// residentWorkLocked checks work that can still wake the parent. TurnOpen
// includes promoted advisories and commands borrowing a task. A harness
// turn alone can end silently. Only the owning loop reads compaction flags.
func (c *conv) residentWorkLocked() bool {
	return c.residentWorkCachedLocked(c.pendingDuringTurn || c.holding)
}

// residentWorkCachedLocked is the one resident-work predicate, shared by
// the broad and real parent scans; cached selects which holding cache it
// trusts. Broad passes the raw holding/pending flags (the historical
// predicate, sentinel and grace included); real passes holdingGenuine
// gated on a surviving holding/pending flag, so sentinel-only or
// grace-only cached holding never opens an ancestor segment while an
// actual source published by refreshHolding does. Caller holds c.mu and
// must not read loop-owned fields itself. A reported turn is no longer work
// for the parent: only its checkpoint is pending, and that sends no mail.
func (c *conv) residentWorkCachedLocked(cached bool) bool {
	reportedMark, reported := c.reportedMarkLocked()
	if c.rec.TurnOpen && !reported || cached || c.cmpWillResume || c.bgTasks > 0 || c.spawnPending || wsToolLossHolds(c.rec.WSToolLoss) {
		return true
	}
	if c.wakeRefused {
		return false
	}
	// A cap-fenced child retains reports only for future recovery.
	hasReports := len(c.rec.Reports) > 0 && c.compactCapAborted == nil
	return c.heldExec > 0 || len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 || c.mailDebounce.armed.Load() ||
		c.mailClaimed || hasReports || c.sends > max(c.settled.mark, c.voided, reportedMark)
}

// activeForParent never waits for the child's loop. A watch signal can
// precede its next refresh, or already have been taken from mailC. Only
// peek while the mailbox still owns the delivery.
func (c *conv) activeForParent(ref ParentRef) bool {
	_, broad, _ := c.activeForParentBoth(ref)
	return broad
}

// activeForParentBoth reports one child's activity in a single scan,
// preserving real and broad independently: broad is exactly the
// historical predicate (residentWorkLocked or any ownsLiveExec,
// including the pre-bind sentinel, or a mail signal) for holding, so
// a stored segment alone never makes a child broad-active. Real is the
// same shared predicate trusting only holdingGenuine, plus a genuinely
// observed exec job, a nonzero persisted ActivityStartedAt, or a proven/unproven mail signal;
// sentinel-derived or grace-only cached holding counts for broad
// only. The stored segment counts for real unconditionally (never
// broad): it opens only from real sources, it is read under c.mu,
// and the child's own loop clears it once its inventory is known,
// so a background-only child still replaying (bgTasks not yet
// restored) keeps its parent's segment without the parent reading
// loop-owned replay state. The child's settlement refresh reports
// the union change, so watched() wakes the parent to rescan. The
// mail peek runs as before, and only a scan with both results
// already true skips it. excused reports a child that is not broad-active
// while its reported turn (reported_turn.go) still awaits its checkpoint.
func (c *conv) activeForParentBoth(ref ParentRef) (real, broad, excused bool) {
	var peeked uint64
	var empty bool
	for {
		c.mu.Lock()
		if c.closed || c.parkedOut || c.rec.Parent == nil || *c.rec.Parent != ref {
			c.mu.Unlock()
			return false, false, false
		}
		broad = c.residentWorkLocked() || c.ownsLiveExec()
		_, reported := c.reportedMarkLocked()
		excused = reported && !broad
		real = c.residentWorkCachedLocked(c.holdingGenuine && (c.holding || c.pendingDuringTurn)) ||
			c.rec.ActivityStartedAt != 0
		if c.realOwnedExec() {
			real = true
		}
		if real && broad {
			c.mu.Unlock()
			return true, true, false
		}
		signal := c.mailSignal.Load()
		if c.wakeRefused || signal == c.mailChecked {
			c.mu.Unlock()
			return real, broad, excused
		}
		// Drain may itself have emptied the mailbox. Otherwise the peek
		// proves only the generation captured before it began was stale.
		if !c.mailDraining && empty && peeked == signal {
			c.mailChecked = signal
			c.mu.Unlock()
			return real, broad, excused
		}
		peeker, ok := c.r.opts.Mail.(MailPeeker)
		if c.mailDraining || !ok || peeked != 0 {
			c.mailObserved = true
			c.mu.Unlock()
			return true, true, false
		}
		root, key := c.rec.Root, c.rec.WSKey
		c.mu.Unlock()

		// One peek per scan. Recheck for claim, queueing or promotion
		// under mu even when the mailbox now looks empty.
		senders, err := peeker.PeekMailSenders(root, key)
		peeked, empty = signal, err == nil && len(senders) == 0
	}
}

// residentKids snapshots resident pointers under r.mu, then callers
// inspect each child under its own lock. A child may have closed or
// parked since the snapshot.
func (c *conv) residentKids(ref ParentRef) []*conv {
	r := c.r
	if r == nil {
		return nil
	}
	r.mu.Lock()
	bucket := r.residentChildren[ref]
	if r.residentChildren == nil {
		// Literal runners in tests can bypass registration entirely.
		bucket = r.convs
	}
	kids := make([]*conv, 0, len(bucket))
	for _, k := range bucket {
		if k != c {
			kids = append(kids, k)
		}
	}
	r.mu.Unlock()
	return kids
}

// residentDescendants snapshots the resident conversations below c at any
// depth and through both parent kinds. It walks resident edges, never the
// retained history in childrenIndex. A child can wake while its parent stays
// parked or closed, so one pass first links such gaps to the nearest resident
// ancestor. Callers inspect each result under its own lock, as with
// residentKids.
func (c *conv) residentDescendants() []*conv {
	r := c.r
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.residentChildren) == 0 {
		return nil
	}
	gaps := r.gapEdgesLocked()
	var out []*conv
	seen := map[string]bool{c.id: true}
	ids := []string{c.id}
	for i := 0; i < len(ids); i++ {
		for _, kind := range parentKinds {
			for id, k := range r.residentChildren[ParentRef{Kind: kind, ReplyID: ids[i]}] {
				if !seen[id] {
					seen[id] = true
					ids, out = append(ids, id), append(out, k)
				}
			}
		}
		for _, id := range gaps[ids[i]] {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return out
}

// gapEdgesLocked maps a parent ID to its children that have no loop but lead
// down to a resident one. It climbs from each resident parent bucket without a
// loop and reads each such ID's parent once, so shared ancestry and cycles end
// a climb. It returns nil without gaps. Caller holds r.mu.
func (r *Runner) gapEdgesLocked() map[string][]string {
	var edges map[string][]string
	var climbed map[string]bool
	for ref := range r.residentChildren {
		for id := ref.ReplyID; r.convs[id] == nil && !climbed[id]; {
			if climbed == nil {
				climbed = map[string]bool{}
			}
			climbed[id] = true
			parent := r.closedIndex[id].state.Parent
			if parent == nil {
				parent = r.closed[id].Parent
			}
			if parent == nil {
				break
			}
			if edges == nil {
				edges = map[string][]string{}
			}
			edges[parent.ReplyID] = append(edges[parent.ReplyID], id)
			id = parent.ReplyID
		}
	}
	return edges
}

func (c *conv) hasActiveResidentChild(ref ParentRef) bool {
	for _, k := range c.residentKids(ref) {
		if k.activeForParent(ref) {
			return true
		}
	}
	return false
}

// childActivity scans resident children once for both consumers: real
// (sentinel-free) activity for the union segment and broad activity for
// holding. Real and broad accumulate independently (a segment-only real
// child does not imply broad, and a sentinel-only broad child does not
// imply real), so the scan stops only once both are already true. A
// child's stored open segment counts for real until the child's own
// reconciliation clears it; it never counts for broad. excused is set when
// any scanned child was excused by its reported turn.
func (c *conv) childActivity(ref ParentRef) (real, broad, excused bool) {
	for _, k := range c.residentKids(ref) {
		kidReal, kidBroad, kidExcused := k.activeForParentBoth(ref)
		real = real || kidReal
		broad = broad || kidBroad
		excused = excused || kidExcused
		if real && broad {
			return true, true, excused
		}
	}
	return real, broad, excused
}

// commitTurn records res as the conversation's live settled turn for Wait and
// closes the turn boundary in Record (with also applied in the same write).
func (c *conv) commitTurn(res TurnResult, also func(*Record)) error {
	return c.commitTurnHolding(res, also, false)
}

// interim is captured once with the reporting decision before settlement.
func (c *conv) commitTurnHolding(res TurnResult, also func(*Record), interim bool) error {
	if c.rec.Parent != nil && also == nil {
		return c.checkpointChildTurn(res, interim, "")
	}
	if c.r.durableProcess(c.rec.Backend) {
		return c.commitDurableTurn(res, also)
	}
	liveSettlement := c.rec.Parent == nil && !c.rec.TurnOpen && also == nil
	if liveSettlement && c.rec.BoardSidecarActive == nil {
		c.mu.Lock()
		c.publishTurn(res, false)
		c.syncStateLocked()
		c.mu.Unlock()
		return nil
	}
	now := c.r.now()
	// Sample the wait sources before this write clears the own turn: when
	// none remain (and the exec inventory is known) the open union segment
	// settles in this same write; a still-running wait keeps its segment.
	waitsInactive := c.waitsInactive()
	err := c.update(func(rec *Record) {
		if also != nil {
			also(rec)
		}
		stageTurnSettlement(rec, res, now, interim)
		settleActivityIfWaitsInactive(rec, now.UnixMilli(), waitsInactive)
		c.publishTurn(res, interim)
	})
	if liveSettlement {
		// The root turn is already published and has no journal to replay.
		// update leaves a failed stamp retirement dirty for the next flush.
		return nil
	}
	return err
}

func stageTurnSettlement(rec *Record, res TurnResult, now time.Time, interim bool) {
	// Nonterminal own-turn settlement: clearActiveTurn clears only the turn
	// identity (promoting a legacy turn start into the segment first).
	// Callers reconcile the wait sources (sampled outside c.mu) and settle
	// the union segment in the same write only when no wait remains;
	// terminal paths force-settle via finishActiveTurn. See active_time.go.
	clearActiveTurn(rec)
	rec.BoardSidecarActive = nil
	rec.TurnOpen = false
	if rec.Parent == nil {
		return
	}
	if interim {
		// Preserve consumed coverage without advertising terminal completion.
		rec.LastTurn = nil
		rec.Voided = max(rec.Voided, res.mark)
	} else {
		rec.LastTurn = turnStamp(res.mark, res.Status)
	}
	rec.LastActiveAt = now.UTC().Format(time.RFC3339)
}

// publishTurn runs under mu after the child checkpoint succeeds.
func (c *conv) publishTurn(res TurnResult, interim bool) {
	if interim {
		c.voided = max(c.voided, res.mark)
	}
	res.n = c.settled.n + 1
	c.settled = res
	c.reported = reportedTurn{}
	c.steerDrainMark = 0
	c.finishSettlementAttemptLocked(nil)
}

// The conversation loop owns a single attempt through admission and publication.
func (c *conv) finishSettlementAttemptLocked(err error) {
	if attempt := c.settling; attempt != nil {
		c.settling = nil
		attempt.err = err
		close(attempt.done)
	}
}

func (r *Runner) childSettlementKey(rec Record, mark uint64) string {
	if rec.TurnOpen {
		return r.childTurnKey(rec)
	}
	if rec.BoardSidecarAdmissionKey != "" && rec.BoardSidecarRequest != "" && rec.isBoardSidecar() {
		return rec.BoardSidecarAdmissionKey
	}
	if rec.BoardSidecarRequest != "" && rec.isBoardSidecar() {
		return r.childAdmissionKey(rec, "board", rec.BoardSidecarRequest)
	}
	// A failed launch or abandoned standalone cut can follow an already
	// consumed boundary. Never reuse the open turn's witness.
	return r.childAdmissionKey(rec, "terminal", fmt.Sprintf("%d:%d:%d", rec.TurnStartSeq, rec.TurnStartedAt, mark))
}

// childTurnMail describes the recipient for this call only. A scheduled
// continuation owns a parked report. All other recipients use the mailbox.
type childTurnMail struct {
	target         ParentRef
	note           *wslive.Notice
	route          *exhaustRoute
	park, admitted bool
	// body replaces the result's text (stageWSToolLossSettlement).
	body string
}

func (c *conv) routeExhaustion(rec Record, note *wslive.Notice) childTurnMail {
	m := childTurnMail{target: *rec.Parent}
	// An executor already prepared the keyed completion for its owning lead.
	// Generic quota routing would replace it and lose any committed IDs.
	if note != nil && rec.BoardSidecarRequest == "" {
		if route := c.r.exhaustionRoute(rec); route.ok {
			m.target, m.note, m.route = route.ref, note, &route
			m.park = route.conv != nil && route.all && route.view.lead && route.view.qc != nil &&
				route.view.qc.Status == QuotaContinuationScheduled && route.view.qc.ResumeAt > c.r.now().UnixMilli()
		}
	}
	return m
}

func (m *childTurnMail) text(r *Runner, rec Record, res TurnResult) string {
	if m.note != nil {
		text := r.exhaustionText(rec, res, *m.note, *m.route) + r.worktreeNudge(rec)
		if m.body != "" {
			text += "\n\n" + m.body
		}
		return text
	}
	if m.body != "" {
		return m.body
	}
	return childMailBody(res) + r.worktreeNudge(rec)
}

func (m *childTurnMail) admit(r *Runner, rec Record, res TurnResult, key string) error {
	store := r.opts.ChildMailStore
	durable := r.durableProcess(rec.Backend)
	if store == nil && (durable || r.opts.ChildMail == nil) {
		// Callback-only durable runners observe a committed result after
		// waiters. Local runners may have no mail transport at all.
		return nil
	}
	if m.park {
		// A quota continuation may have been scheduled since an accepted
		// delivery failed to checkpoint. Do not also park that report.
		if store != nil {
			var err error
			m.admitted, err = store().HasAdmission(key)
			return err
		}
		return nil
	}
	err := r.admitTurnMail(rec, m.target, m.text(r, rec, res), key)
	m.admitted = err == nil
	return err
}

func (r *Runner) admitTurnMail(rec Record, target ParentRef, text, key string) error {
	err := r.admitChildMail(rec, target, text, key)
	if err != nil && !r.durableProcess(rec.Backend) {
		// Durable processes have their own replay owner. Give other callers
		// one immediate retry without rebuilding the message or the nudge.
		err = r.admitChildMail(rec, target, text, key)
	}
	return err
}

// afterCommit preserves the callback-only durable observer and the scheduled
// quota handoff. The child's loop must never block on the parent loop.
func (m *childTurnMail) afterCommit(r *Runner, rec Record, res TurnResult, member *collectionMember) {
	if !m.park {
		if r.opts.ChildMail == nil || r.postChildMail(rec, m.target, m.text(r, rec, res)) != nil {
			member.noReport()
		}
		return
	}
	text := m.text(r, rec, res)
	key := r.childSettlementKey(rec, res.mark)
	target, parent := m.target, m.route.conv
	r.grantWorkLater(func() {
		parked := false
		parent.do(func() {
			if !parent.closedMirror.Load() && parent.parkable() {
				parent.parkReport(text)
				parked = true
			}
		})
		// The schedule may have changed while this handoff was queued.
		// Fall back to the same mailbox and collection as direct routing.
		if parked || r.admitTurnMail(rec, target, text, key) != nil {
			member.noReport()
			return
		}
		r.finalizeChildMail(key)
	})
}

// worktreeNudge is the unreleased-worktree block for rec's turn report, ""
// without an Options.WorktreeNudge or a held worktree.
func (r *Runner) worktreeNudge(rec Record) string {
	if f := r.opts.WorktreeNudge; f != nil {
		return f(rec.WSKey, rec.ReplyID)
	}
	return ""
}

// interrupted settles the turn a daemon's exit cut off, which the record
// still marks open; the loop calls it once, when the record is loaded.
// The one deviation is scoped to cutover: for a consented candidate
// whose serving gate is still open (cutoverProtected), a retained
// DurableTurn is not settled here — process loss must not fabricate a
// terminal result or discard the journaled input, which resumes through
// resumeDurableTurn after serving instead (the processEnded TurnFailed
// guard makes the same distinction). Outside that window — same-minor
// starts and non-candidates — settlement is exactly as before. The
// settlement checkpoint itself (checkpointChildTurn /
// stageDurableSettlement) retains the journal in the same write while
// protected, so no snapshot-and-restore wraps this call.
func (c *conv) interrupted() {
	c.clearReplayTurn()
	if c.closedMirror.Load() || !c.rec.TurnOpen || (c.rec.DurableTurn != nil && c.cutoverProtected()) {
		return
	}
	status, reason := TurnInterrupted, "the dashboard daemon exited while the turn ran"
	if refusal := c.r.admitWorkerRecord(c.record()); refusal != nil {
		// A cross-harness worker whose holder a daemon ended just before it
		// died: the turn fails as the retirement would have settled it.
		status, reason = TurnFailed, refusal.Error()
	}
	// Reconcile the lost turn before any queued input can open its successor.
	// Settlement alone wakes waiters but leaves list/send's running flags stale.
	c.setStatus(func() { c.turn, c.proc, c.lastErr = false, nil, reason })
	c.events = nil
	c.clearReplay()
	c.wrapHold = false
	c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	c.settleOrRetry(status, reason, c.turnMark)
}

// signalSettled wakes every Wait.
func (c *conv) signalSettled() {
	c.mu.Lock()
	close(c.settleC)
	c.settleC = make(chan struct{})
	c.mu.Unlock()
}

// watched tells the watchers a conversation with a parent changed.
func (c *conv) watched() {
	if c.record().Parent != nil {
		c.r.emit(c.state())
	}
}

// Watch calls fn with a spawned conversation's state (one with a parent)
// whenever it opens, starts or settles a turn, or closes, until stop is
// called. fn runs on the conversation's loop or on the caller of Spawn or
// CloseConversation: it must return promptly. Only read-only Get, List, and
// Children calls are safe; it must never wait on a conversation's loop.
func (r *Runner) Watch(fn func(State)) (stop func()) {
	key := &fn
	r.watchMu.Lock()
	if r.watchers == nil {
		r.watchers = map[*func(State)]struct{}{}
	}
	r.watchers[key] = struct{}{}
	r.watchMu.Unlock()
	return func() {
		r.watchMu.Lock()
		delete(r.watchers, key)
		r.watchMu.Unlock()
	}
}

func (r *Runner) emit(st State) {
	r.wakeSpawnParents(st)
	r.watchMu.Lock()
	fns := make([]func(State), 0, len(r.watchers))
	for fn := range r.watchers {
		fns = append(fns, *fn)
	}
	r.watchMu.Unlock()
	for _, fn := range fns {
		fn(st)
	}
}

// Children lists the conversations, open or closed, that parent spawned,
// oldest first.
func (r *Runner) Children(parent ParentRef) []State {
	r.mu.Lock()
	var out []State
	var open []*conv
	for id := range r.childrenIndex[parent] {
		if c := r.convs[id]; c != nil {
			open = append(open, c)
		} else if rec, ok := r.closedRecordLocked(id); ok {
			st := r.memoryClosedState(rec)
			// A parked child can own a surviving job until BindExecJobs
			// rehydrates it.
			st.LiveExec = r.parked[id] && r.observedExecLive(id) > 0
			out = append(out, st)
		}
	}
	r.mu.Unlock()
	for _, c := range open {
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

func (r *Runner) indexChildEdgeLocked(parent *ParentRef, childID string) {
	if parent == nil || childID == "" {
		return
	}
	if r.childrenIndex == nil {
		r.childrenIndex = map[ParentRef]map[string]bool{}
	}
	ids := r.childrenIndex[*parent]
	if ids == nil {
		ids = map[string]bool{}
		r.childrenIndex[*parent] = ids
	}
	if !ids[childID] {
		ids[childID] = true
		r.descendantRev.Add(1)
		r.descendantCache = nil
		r.execPresentationChangedLocked()
	}
}

// indexChildLocked maintains immutable parent edges; closed children stay in
// the index so an already displayed running row can settle after close.
func (r *Runner) indexChildLocked(rec Record) {
	r.indexChildEdgeLocked(rec.Parent, rec.ReplyID)
}

// Wait blocks until a turn of conversation id that took every message
// Runner.Send had sent it when Wait was called settles, and returns how it
// settled; a turn that settled so before the call is returned at once. It
// returns TurnRunning when timeout passes or ctx ends first, and TurnClosed
// for a closed conversation whose last turn does not answer it
// (closedTurn). A turn the conversation's harness began on its
// own holds no new message, so it never answers a wait for a sent one.
func (r *Runner) Wait(ctx context.Context, id string, timeout time.Duration) (TurnResult, error) {
	return r.wait(ctx, id, timeout, false)
}

// Transcript reads conversation id's conversation ring, oldest first.
func (r *Runner) Transcript(id string) ([]wslive.RingRecord, error) {
	r.mu.Lock()
	_, open := r.convs[id]
	_, closed := r.closedRecordLocked(id)
	r.mu.Unlock()
	if !open && !closed {
		return nil, errUnknown
	}
	return wslive.ReadRing(wslive.RingDir(wsdashboard.SessionDir(r.opts.Dir, id)))
}
