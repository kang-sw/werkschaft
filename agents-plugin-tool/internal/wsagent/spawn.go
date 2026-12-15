package wsagent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// spawn.go is the runner's spawned conversations: a non-lead conversation
// another session opens with its first message (Spawn) and steers by its
// id, whose settled turns are mailed to its parent (Options.ChildMail),
// waited for (Wait), and watched (Watch).
//
// A turn settles once: when it ends (done, or failed with the harness's
// error), when its process ends under it (failed), when the process it
// needed could not start or take the message (failed), or, for a turn the
// daemon's exit cut off, when the next daemon loads the record
// (interrupted). Closing the conversation settles nothing: the parent that
// closed it needs no report.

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
	// Message is the turn's final assistant message; Error the failure of
	// a failed or interrupted turn.
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	// n counts the conversation's settles so far (0: none yet), and mark
	// is the Runner.Send count the settled turn's messages covered.
	n, mark uint64
}

// SpawnSpec is a spawned conversation's launch: Runner.Spawn.
type SpawnSpec struct {
	WebResearchOnly bool
	// Profile is a non-lead agent profile; Root anchors mail and config
	// (absolute). A Pi worker's ws session key is bound to Cwd instead.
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
	rec.Label = spec.Label
	rec.Tier = spec.Tier
	rec.TierBundle = spec.TierBundle
	if spec.TierBundle != "" {
		rec.TierBundleTier = spec.TierBundleTier
	}
	rec.Playbook, rec.Role = spec.Playbook, spec.Role
	rec.SystemPrompt = spec.SystemPrompt != ""
	rec.WebResearchOnly = spec.WebResearchOnly
	rec.CloseAfterReport = spec.owned != nil
	recordWorkerInstruction(rec, spec.Prompt)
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
func (r *Runner) spawned(c *conv, prompt string) (State, error) {
	st, err := r.send(c.rec.ReplyID, prompt, false)
	c.mu.Lock()
	c.spawnPending = false
	c.syncStateLocked()
	c.mu.Unlock()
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

// completeTurn records a settled turn covering mark sends, wakes synchronous
// waits, updates derived holding state, and notifies any parent. A done turn of
// an idle worker that still holds unfinished work (background jobs, queued
// inputs/mail/reports, cutover/compaction continuation, or open children)
// suppresses child mail without retaining the suppressed body, while terminal
// failures and interruptions always notify. The loop calls it.
func (c *conv) completeTurn(status, errText string, mark uint64) error {
	res := TurnResult{ID: c.rec.ReplyID, Status: status, Error: errText, mark: mark}
	if status == TurnDone || status == TurnFailed {
		res.Message = c.reply
	}
	c.refreshHolding()
	c.mu.Lock()
	holding := c.holding
	c.mu.Unlock()
	interim := status == TurnDone && holding && c.rec.Parent != nil
	if err := c.commitTurnHolding(res, nil, interim); err != nil {
		return err
	}
	c.collectionTarget().terminalTurn()
	c.signalSettled()
	c.endRemoteTurn()
	c.reply = ""
	if c.rec.CompanionRole != "" && c.r.opts.OnCompanionTurnEnd != nil {
		c.r.opts.OnCompanionTurnEnd(c.rec.CompanionRole, c.rec.ReplyID, c.rec.WSKey, status, errText)
	}
	note := c.noteExhaustion(res)
	parent := c.rec.Parent
	if parent == nil {
		return nil
	}
	emitState := func(kind string) {
		st := c.state()
		if !c.replaying {
			st.Transition = c.transition(kind)
		}
		c.r.emit(st)
	}
	kind := "completed"
	if res.Status == TurnFailed || res.Status == TurnInterrupted {
		kind = "failed"
	}
	if status == TurnDone && holding {
		emitState(kind)
		return nil
	}
	closeAsync := false
	if c.owned != nil {
		owned := c.owned
		c.owned = nil
		switch owned.claim(res) {
		case ownedInline, ownedCancelled:
			c.collectionTarget().noReport()
			emitState(kind)
			c.closeAfterReportLater()
			return nil
		case ownedAsync:
			closeAsync = true
		}
	}
	if c.rec.CloseAfterReport || closeAsync {
		defer c.closeAfterReportLater()
	}
	rec := c.record()
	if note == nil || !c.routeExhaustion(res, note) {
		text := childMailBody(res) + c.r.worktreeNudge(rec)
		if err := c.r.postChildMail(rec, *parent, text); err != nil {
			c.collectionTarget().noReport()
		}
	}
	emitState(kind)
	return nil
}

// finishActiveTurn closes a child turn once, including on interruption. Clearing
// its start in the same record update prevents a replay from counting it twice.
func finishActiveTurn(rec *Record, now int64) {
	if rec.Parent == nil || !rec.TurnOpen || rec.TurnStartedAt == 0 {
		return
	}
	rec.ActiveMs += max(now-rec.TurnStartedAt, 0)
	rec.TurnStartedAt = 0
}

// refreshHolding recomputes the derived holding and holdingShell flags for an
// idle non-lead conversation and reports whether either changed. Never acquires
// r.mu while holding c.mu. The loop calls it.
func (c *conv) refreshHolding() bool {
	c.mu.Lock()
	if c.rec.Lead || c.closed || c.turn {
		changed := c.holding || c.holdingShell
		c.holding, c.holdingShell = false, false
		if changed {
			c.syncStateLocked()
		}
		c.mu.Unlock()
		return changed
	}
	replyID := c.rec.ReplyID
	root, key := c.rec.Root, c.rec.WSKey
	wakeRefused := c.wakeRefused
	heldExec := c.heldExec
	queuedExec := slices.ContainsFunc(c.rec.Queued, func(q QueuedInput) bool { return q.Exec })
	hasRecMail := len(c.rec.Mail) > 0
	armedMail := c.mailDebounce.armed.Load()
	signalMail := len(c.mailC) != 0
	mailWaiting := !wakeRefused && (armedMail || hasRecMail || signalMail)
	peekStaleSignal := !wakeRefused && !armedMail && !hasRecMail && signalMail
	// A cap-abort fence retains reports solely for genuine future recovery
	// (kickInput sets reportsWake=false); do not treat them as runnable work.
	hasReports := len(c.rec.Reports) > 0 && c.compactCapAborted == nil
	bgTasks := c.bgTasks
	c.mu.Unlock()

	if peekStaleSignal && c.r != nil {
		if peeker, ok := c.r.opts.Mail.(MailPeeker); ok {
			// Revalidate outside c.mu so a stale watch signal after Drain does
			// not suppress completion forever; keep holding on peek errors or
			// non-empty queues.
			if senders, err := peeker.PeekMailSenders(root, key); err == nil && len(senders) == 0 {
				mailWaiting = false
			}
		}
	}

	shellHold := bgTasks > 0 || c.bgGraceTimer != nil || c.ownsLiveExec()
	otherHold := (!wakeRefused && (heldExec > 0 || queuedExec)) ||
		mailWaiting ||
		len(c.steered) > 0 ||
		len(c.rec.DurableSteers) > 0 ||
		c.compactCutResume ||
		hasReports ||
		c.cutoverNudge != "" ||
		c.cutoverInstructing ||
		c.summaryPending != nil ||
		(c.compactPending != nil && c.compactPending.resume) ||
		((c.compacting || c.compactCommand || c.compactNote != "") && c.compactResume)

	openChild := false
	if c.r != nil {
		ref := ParentRef{Kind: ParentConversation, ReplyID: replyID}
		c.r.mu.Lock()
		var kids []*conv
		if c.r.childrenIndex != nil {
			for id := range c.r.childrenIndex[ref] {
				if k := c.r.convs[id]; k != nil && k != c {
					kids = append(kids, k)
				}
			}
		} else {
			for _, k := range c.r.convs {
				if k != c {
					kids = append(kids, k)
				}
			}
		}
		c.r.mu.Unlock()
		for _, k := range kids {
			k.mu.Lock()
			isChild := !k.closed && !k.parkedOut && k.rec.Parent != nil && *k.rec.Parent == ref
			// A cap-fenced child retains Reports only for genuine future recovery
			// (kickInput sets reportsWake=false); do not keep its parent holding for it.
			hasReports := len(k.rec.Reports) > 0 && k.compactCapAborted == nil
			active := isChild && (k.rec.TurnOpen || k.turn || k.bgTasks > 0 || k.holding || k.spawnPending ||
				(!k.wakeRefused && (len(k.rec.Queued) > 0 || len(k.rec.Mail) > 0 || hasReports || k.sends > max(k.settled.mark, k.voided))))
			k.mu.Unlock()
			if isChild && !active && k.ownsLiveExec() {
				active = true
			}
			if active {
				openChild = true
				break
			}
		}
	}

	holding := shellHold || otherHold || openChild
	shellOnly := shellHold && !otherHold && !openChild

	c.mu.Lock()
	if c.rec.Lead || c.closed || c.turn {
		holding, shellOnly = false, false
	}
	changed := c.holding != holding || c.holdingShell != shellOnly
	c.holding, c.holdingShell = holding, shellOnly
	if changed {
		c.syncStateLocked()
	}
	c.mu.Unlock()
	return changed
}

// commitTurn records res as the conversation's live settled turn for Wait and
// closes the turn boundary in Record (with also applied in the same write).
func (c *conv) commitTurn(res TurnResult, also func(*Record)) error {
	return c.commitTurnHolding(res, also, false)
}

// interim is captured once with the reporting decision before settlement.
func (c *conv) commitTurnHolding(res TurnResult, also func(*Record), interim bool) error {
	if c.r.durableProcess(c.rec.Backend) {
		return c.commitDurableTurnHolding(res, also, interim)
	}
	if c.rec.Parent == nil && !c.rec.TurnOpen && also == nil {
		c.mu.Lock()
		res.n = c.settled.n + 1
		c.settled = res
		c.syncStateLocked()
		c.mu.Unlock()
		return nil
	}
	return c.update(func(rec *Record) {
		if also != nil {
			also(rec)
		}
		now := c.r.opts.Now()
		res.n = c.settled.n + 1
		c.settled = res
		finishActiveTurn(rec, now.UnixMilli())
		rec.TurnOpen = false
		if rec.Parent != nil {
			rec.LastTurn = turnStamp(res.mark, res.Status)
			if interim {
				// Preserve consumed coverage without advertising terminal completion.
				rec.LastTurn = nil
				rec.Voided = max(rec.Voided, res.mark)
				c.voided = max(c.voided, res.mark)
			}
			// A settled turn resets the waiting expiry (agent_tools.go).
			rec.LastActiveAt = now.UTC().Format(time.RFC3339)
		}
	})
}

// routeExhaustion posts or parks a usage-limit exhaustion report when note
// routes to a valid ancestor. Parks on an all-exhausted hosted lead with a
// scheduled continuation off the child's loop so the child never blocks on a
// parent loop.
func (c *conv) routeExhaustion(res TurnResult, note *wslive.Notice) bool {
	if note == nil {
		return false
	}
	rec := c.record()
	route := c.r.exhaustionRoute(rec)
	if !route.ok {
		return false
	}
	text := c.r.exhaustionText(rec, res, *note, route) + c.r.worktreeNudge(rec)
	if rec.Parent != nil && route.ref != *rec.Parent {
		c.collectionTarget().noReport()
	}
	if route.conv != nil && route.all && route.view.lead && route.view.qc != nil &&
		route.view.qc.Status == QuotaContinuationScheduled && route.view.qc.ResumeAt > c.r.opts.Now().UnixMilli() {
		// Resolve loop-owned record state before the asynchronous parent handoff.
		member := c.collectionTarget()
		c.r.grantWorkLater(func() {
			parked := false
			route.conv.do(func() {
				if !route.conv.closed && route.conv.parkable() {
					route.conv.parkReport(text)
					parked = true
				}
			})
			if parked {
				member.noReport()
				return
			}
			if err := c.r.postChildMail(rec, route.ref, text); err != nil && rec.Parent != nil && route.ref == *rec.Parent {
				member.noReport()
			}
		})
		return true
	}
	if err := c.r.postChildMail(rec, route.ref, text); err != nil && rec.Parent != nil && route.ref == *rec.Parent {
		c.collectionTarget().noReport()
	}
	return true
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
func (c *conv) interrupted() {
	if c.closed || !c.rec.TurnOpen {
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
	c.replaying, c.replayAsked, c.replayGap, c.replayBoundary, c.wrapHold = false, false, false, false, false
	c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	_ = c.completeTurn(status, reason, c.turnMark)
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
