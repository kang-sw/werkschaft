package wsagent

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"time"
)

// compactCommandTimeout bounds how long a dispatched native compact command
// may wait without a harness response before stopping the stalled process.
const compactCommandTimeout = 10 * time.Minute

// RestoreCause identifies why the same transient hosted-state bundle is being
// delivered. It is runtime-only and is never written to a conversation record.
type RestoreCause string

const (
	RestoreCompaction RestoreCause = "compaction"
	RestoreRestart    RestoreCause = "restart"

	compactionRestoreMarker = "\x00ws-restore:compaction\x00"
	restartRestoreMarker    = "\x00ws-restore:restart\x00"
	leadStartStateMarker    = "\x00ws-lead-start-state\x00"
)

func (r BackendRegistration) CompactionProtocol() CompactionProtocol {
	if r.NativeCompaction != nil {
		return *r.NativeCompaction
	}
	if r.Catalog != nil {
		return r.Catalog.Compaction
	}
	return CompactionProtocol{}
}

const (
	compactStageQueued    = "queued"
	compactStageRunning   = "running"
	compactStageCompleted = "completed"
	// compactStageRetired marks a compaction rotation whose holder was retired
	// before the separate summarizer finished. A restart re-runs the rotation
	// from the ring and audit evidence instead of resuming the old session.
	// It carries no RotatedAfterSends: input held during the summary window
	// must not void the handoff.
	compactStageRetired = "retired"

	retiredSummaryTriggerPath = "retired_summary_restart"
)

// PendingCompaction holds a carry-forward compaction handoff (queued lead or
// worker request, retired-holder summary, or in-flight/completed worker resume
// compaction) until dispatched or continued. Additive top-level member on
// Record; preserved as unknown by older daemons (T0). Non-durable queued leads
// persist Stage=queued with empty Note and RestoreBundle=false so older daemons
// do not inject a premature continuation on downgrade.
// RotatedAfterSends records Record.Sends when persisted (refreshed on held
// sends) so a downgrade-reopen where an older daemon ran newer turns drops the
// stale handoff instead of replaying it.
type PendingCompaction struct {
	Note              string  `json:"note"`
	RestoreBundle     bool    `json:"restore_bundle,omitempty"`
	Resume            bool    `json:"resume,omitempty"`
	ResumeInternal    bool    `json:"resume_internal,omitempty"`
	Origin            string  `json:"origin,omitempty"`
	RotatedAfterSends *uint64 `json:"rotated_after_sends,omitempty"`
	Stage             string  `json:"stage,omitempty"`
	AfterSeq          uint64  `json:"after_seq,omitempty"`
	// Hint is the queued/retired request's compactor hint, already scrubbed of
	// a hidden-target caller's key at accept time. Additive and omitempty: a
	// hint-less record keeps the pre-hint JSON shape byte-identical, and an
	// older daemon drops it on rewrite (restart then renders no <hint>).
	Hint string `json:"hint,omitempty"`
	// Recovery retains unacknowledged native/ACP input in memory. The Record
	// codec persists it once at the top level, where older writers preserve it.
	Recovery *sessionRecovery `json:"-"`
}

func clonePendingCompaction(pc *PendingCompaction) *PendingCompaction {
	if pc == nil {
		return nil
	}
	cp := *pc
	cp.Recovery = cloneSessionRecovery(pc.Recovery)
	if pc.RotatedAfterSends != nil {
		sends := *pc.RotatedAfterSends
		cp.RotatedAfterSends = &sends
	}
	return &cp
}

func pendingCompactionFromState(note string, resume, resumeInternal bool, origin string) *PendingCompaction {
	trimmed, hasRestore := strings.CutPrefix(note, compactionRestoreMarker)
	return &PendingCompaction{
		Note:           strings.TrimSpace(trimmed),
		RestoreBundle:  hasRestore,
		Resume:         resume,
		ResumeInternal: resume && resumeInternal,
		Origin:         origin,
	}
}

func (c *conv) restorePendingCompaction(pc *PendingCompaction) {
	if pc == nil {
		return
	}
	if pc.Recovery != nil {
		c.restoreSessionRecovery(pc)
		if pc.Stage != compactStageCompleted {
			return
		}
	}
	// A persisted apply intent rides whichever stage the mirror
	// reached, so a restart resurrects the accepted target instead of
	// an ordinary compaction. The intent is the durable carrier; the
	// mirror stage only selects how dispatch resumes.
	intent := workflowModeIntentOf(c.record())
	if pc.Stage == compactStageRetired {
		// The old holder is gone; rotate processless on the next kick.
		c.compactPending = &compactRequest{
			resume:      pc.Resume,
			internal:    pc.ResumeInternal,
			auto:        pc.Origin == wslive.TriggerAuto,
			forceRotate: true,
			rotate:      true,
			triggerPath: retiredSummaryTriggerPath,
			hint:        pc.Hint,
			// The retired-summary routes (loading, budgets) key off this
			// flag, so the workflow trigger below never loses them.
			retiredSummary: true,
		}
		if intent != nil {
			c.compactPending.workflowModeTarget = intent.Target
			// A workflow apply keeps its own trigger across the restore:
			// the audit cut must name the accepted rotation, not the
			// restart that happened to reclaim it.
			c.compactPending.triggerPath = workflowModeApplyTriggerPath
			c.compactPending.resume = false
		}
		if pc.Origin != "" {
			c.compactOrigin = pc.Origin
		}
		return
	}
	if pc.Stage == compactStageQueued && (!c.rec.Lead || c.compactCutResume || !c.r.durableProcess(c.rec.Backend) || intent != nil) {
		triggerPath := "manual"
		if pc.Origin == wslive.TriggerAuto {
			triggerPath = "auto_hard_cap"
		}
		c.compactPending = &compactRequest{
			resume:      pc.Resume,
			internal:    pc.ResumeInternal,
			auto:        pc.Origin == wslive.TriggerAuto,
			triggerPath: triggerPath,
			hint:        pc.Hint,
		}
		if intent != nil {
			// The durable mirror stores no rotation flags of its own;
			// the intent supplies them so a queued apply stays a
			// forced rotation after a restart on either backend kind.
			c.compactPending.workflowModeTarget = intent.Target
			c.compactPending.forceRotate = true
			c.compactPending.rotate = true
			c.compactPending.resume = false
			c.compactPending.triggerPath = workflowModeApplyTriggerPath
		}
		if pc.Origin != "" {
			c.compactOrigin = pc.Origin
		}
		return
	}
	if c.tracksNativeHandoff() && pc.Stage == compactStageRunning {
		c.compactResume = pc.Resume
		c.compactResumeInternal = pc.Resume && pc.ResumeInternal
		if pc.Origin != "" {
			c.compactOrigin = pc.Origin
		}
		c.compacting = true
		c.compactCommand = true
		return
	}
	if pc.RestoreBundle && c.r != nil && c.r.opts.RestoreBundle != nil {
		note := strings.TrimSpace(strings.TrimPrefix(pc.Note, compactionRestoreMarker))
		if note != "" {
			c.compactNote = compactionRestoreMarker + note
		} else {
			c.compactNote = compactionRestoreMarker
		}
	} else if pc.RestoreBundle && pc.Origin == migrationCompactionOrigin {
		fallback := strings.TrimSpace(c.compactionFallbackRestoreNote())
		note := strings.TrimSpace(strings.TrimPrefix(pc.Note, compactionRestoreMarker))
		if note != "" {
			c.compactNote = fallback + "\n\n" + note
		} else {
			c.compactNote = fallback
		}
	} else {
		c.compactNote = pc.Note
		if c.frozenCut() && c.compactNote == "" {
			// The handoff survived a reload, so it keeps its recorded identity.
			c.installRestoreNote(RestoreCompaction)
		}
	}
	// Persistence trims the combined note; reconstruct only an exclusion span
	// actually retained in this compaction handoff. This is a cold restore read.
	c.compactNoteStatic = ""
	if strings.HasPrefix(c.compactNote, compactionRestoreMarker) ||
		strings.HasPrefix(c.compactNote, "<ws-restore cause=\"compaction\"") {
		static := c.restoreInstructionsText()
		if span := strings.TrimSpace(static); span != "" && strings.Contains(c.compactNote, span) {
			c.compactNoteStatic = static
		}
	}
	c.compactResume = pc.Resume && pc.Recovery == nil
	c.compactResumeInternal = c.compactResume && pc.ResumeInternal
	if pc.Origin != "" {
		c.compactOrigin = pc.Origin
	}
	if intent != nil && pc.Stage == compactStageCompleted {
		// The checkpoint already landed before the restart; only the
		// rotation onto the accepted mode is still owed. Dispatch
		// decides between reusing the note above and summarizing
		// afresh. The note stays for the next genuine input.
		c.compactResume, c.compactResumeInternal = false, false
		c.compactPending = newWorkflowModeApplyRequest(intent.Target, workflowModeApplyTriggerPath)
	}
}

func (c *conv) clearPendingCompactionResume() {
	pc := c.rec.PendingCompaction
	if pc == nil || c.quitKeepsRetiredHandoff() {
		return
	}
	if pc.Recovery != nil {
		// A failed replacement or fold does not acknowledge the input. Close
		// explicitly withdraws it; interruption has its own settlement owner.
		if c.closedMirror.Load() {
			c.update(func(rec *Record) {
				next := clonePendingCompaction(rec.PendingCompaction)
				next.Recovery, next.Resume, next.ResumeInternal = nil, false, false
				rec.PendingCompaction = next
				rec.rebindUnanswered()
			})
		}
		return
	}
	if c.clearQueuedPendingCompaction() {
		if c.rec.PendingCompaction == nil {
			return
		}
	} else if !c.rec.Lead && pc.Stage != compactStageCompleted {
		c.update((*Record).cancelPendingCompaction)
		return
	}
	if !pc.Resume && !pc.ResumeInternal {
		return
	}
	c.update(func(rec *Record) {
		if rec.PendingCompaction == nil {
			return
		}
		cp := clonePendingCompaction(rec.PendingCompaction)
		cp.Resume, cp.ResumeInternal = false, false
		rec.PendingCompaction = cp
		rec.rebindUnanswered()
	})
}

// clearQueuedPendingCompaction reports whether PendingCompaction is a
// non-durable Stage==compactStageQueued record, clearing it once
// c.compactPending no longer holds the request.
func (c *conv) clearQueuedPendingCompaction() bool {
	pc := c.rec.PendingCompaction
	if pc == nil || pc.Recovery != nil || pc.Stage != compactStageQueued || c.r.durableProcess(c.rec.Backend) {
		return false
	}
	if c.compactPending == nil && !c.quitKeepsRetiredHandoff() {
		c.update((*Record).cancelPendingCompaction)
	}
	return true
}

// clearDroppedPendingCompaction clears persisted PendingCompaction on drop or
// failure: non-durable Stage==compactStageQueued records once c.compactPending
// is nil, and nonqueued/durable worker records, keeping quit-kept retired handoffs.
func (c *conv) clearDroppedPendingCompaction() {
	if c.rec.PendingCompaction == nil || sessionRecoveryOf(c.record()) != nil || c.quitKeepsRetiredHandoff() || c.clearQueuedPendingCompaction() || !c.tracksNativeHandoff() {
		return
	}
	c.update((*Record).cancelPendingCompaction)
}

func (c *conv) persistWorkerPendingCompaction(stage string, afterSeq uint64) {
	hasRestore := c.r != nil && c.r.opts.RestoreBundle != nil
	note := strings.TrimSpace(strings.TrimPrefix(c.compactNote, compactionRestoreMarker))
	if !hasRestore && stage == compactStageCompleted && note == "" {
		note = c.compactionFallbackRestoreNote()
	}
	// Only a queued record rebuilds a request on restart; it carries the
	// still-pending request's hint.
	hint := ""
	if stage == compactStageQueued && c.compactPending != nil {
		hint = c.compactPending.hint
	}
	c.update(func(rec *Record) {
		sends := rec.Sends
		rec.PendingCompaction = &PendingCompaction{
			Note:              note,
			RestoreBundle:     hasRestore,
			Resume:            true,
			ResumeInternal:    c.compactResumeInternal,
			Origin:            c.compactOrigin,
			RotatedAfterSends: &sends,
			Stage:             stage,
			AfterSeq:          afterSeq,
			Hint:              hint,
		}
		rec.rebindUnanswered()
	})
}

// persistLeadQueuedCompaction records a non-durable lead's accepted queued
// ws/compact request with empty Note and RestoreBundle=false so a downgraded
// older daemon does not inject a premature continuation on restart (T0).
func (c *conv) persistLeadQueuedCompaction(req *compactRequest) {
	if req == nil {
		return
	}
	origin := wslive.TriggerManual
	if req.auto {
		origin = wslive.TriggerAuto
	}
	afterSeq := c.seq
	c.update(func(rec *Record) {
		sends := rec.Sends
		rec.PendingCompaction = &PendingCompaction{
			Note:              "",
			RestoreBundle:     false,
			Resume:            req.resume,
			ResumeInternal:    req.resume && req.internal,
			Origin:            origin,
			RotatedAfterSends: &sends,
			Stage:             compactStageQueued,
			AfterSeq:          afterSeq,
			Hint:              req.hint,
		}
	})
}

// persistPendingCompactionHint rewrites an existing queued or retired record
// with the pending request's appended hint so it also survives a restart.
func (c *conv) persistPendingCompactionHint(hint string) {
	pc := c.rec.PendingCompaction
	if pc == nil || (pc.Stage != compactStageQueued && pc.Stage != compactStageRetired) || pc.Hint == hint {
		return
	}
	c.update(func(rec *Record) {
		if rec.PendingCompaction == nil {
			return
		}
		cp := clonePendingCompaction(rec.PendingCompaction)
		cp.Hint = hint
		rec.PendingCompaction = cp
	})
}

type compactRequest struct {
	selfQueued    bool
	resume        bool
	internal      bool
	auto          bool
	crossing      bool
	forceRotate   bool
	promptRefresh bool
	// workflowModeTarget is the accepted forced-rotation apply target
	// this request carries, empty for every ordinary compaction. It
	// rides the request (and its pooled copy) so each start or restart
	// the rotation performs can arm the same target.
	workflowModeTarget wsflowmode.ModeID
	// workflowDurableRestart marks a durable apply whose checkpoint
	// has landed: dispatching it restarts the process on its existing
	// session instead of compacting again.
	workflowDurableRestart bool
	// retiredSummary marks a request reconstructed from a retired-holder
	// handoff. It keeps the retired summary routes (summary loading and
	// the restart budgets) available even when the request's trigger is
	// the workflow-mode apply that now owns the rotation.
	retiredSummary      bool
	nativeReconcile     bool
	reconcileOwnsResume bool
	triggerPath         string
	err                 error
	lead                *wscompact.LeadDraft
	rotate              bool
	target              *harnessTarget
	slotOverrideRev     uint64
	targetSlotID        string
	admittedSlot        slotAdmission
	restartProbe        *pendingRestartProbe
	// hint is the caller's raw compactor hint, carried whole (no length cap).
	// The final fold window and checkpoint render it scrubbed and escaped
	// outside the transcript.
	hint string
}

// recordWorkerInstruction persists a worker's whole original prompt and
// latest distinct parent/user instruction on Record alongside existing writes.
// An instruction equal to the original prompt clears LatestInstruction, so an
// older superseded instruction never outlives a recurrence of the original.
func recordWorkerInstruction(rec *Record, text string) {
	if rec == nil || rec.Lead || rec.isBoardSidecar() {
		return
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	if rec.InitialPrompt == "" {
		rec.InitialPrompt = trimmed
		return
	}
	setLatestInstruction(rec, trimmed)
}

// recordWorkerMailInstruction is recordWorkerInstruction for a parent mailbox
// assignment: it never seeds InitialPrompt, so a legacy record without one
// keeps recovering the spawn prompt from the ring at rotation.
func recordWorkerMailInstruction(rec *Record, text string) {
	if rec == nil || rec.Lead || rec.isBoardSidecar() {
		return
	}
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		setLatestInstruction(rec, trimmed)
	}
}

func setLatestInstruction(rec *Record, trimmed string) {
	if rec.InitialPrompt != "" && trimmed == rec.InitialPrompt {
		rec.LatestInstruction = ""
		return
	}
	rec.LatestInstruction = trimmed
}

// workerTaskFromRing scans full ring history (oldest to newest, including
// records before prior RingCompact cuts) to recover a legacy worker's original
// prompt and latest distinct user instruction when Record lacks them.
func workerTaskFromRing(records []wslive.RingRecord) (initial, latest string) {
	for _, rec := range records {
		if rec.Kind != wslive.RingUser {
			continue
		}
		text := strings.TrimSpace(rec.Text)
		if text == "" {
			continue
		}
		if initial == "" {
			initial = text
		} else if text != initial {
			latest = text
		}
	}
	return initial, latest
}

type compactionNudge struct {
	text       string
	level      int // 1 for soft, 2 and 3 for the two milestones
	standalone bool
}

// CompactResult is the additive compact tool's result. Queued does not claim
// completion: only a native successful end can restore context.
type CompactResult struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
	// TargetSessionKey is the resolved ws_session_key of the compacted target
	// for internal in-process callers (such as ws/prepare ledger reset). Never
	// serialized to the wire.
	TargetSessionKey string `json:"-"`
}

// Compact accepts self's key or an owned descendant's spawn address/key.
// The presented key is the authority on child connections, as for mailbox
// control; no key or lineage changes during compaction.
func (r *Runner) Compact(callerKey, target string, resume *bool) CompactResult {
	return r.CompactWithHint(callerKey, target, resume, "")
}

// CompactWithHint is Compact with an optional compactor hint. The hint travels
// with the request to whichever session is compacted, including an owned
// descendant named by target, and renders as a <hint> section in every
// summarizer pass and in the checkpoint. An empty hint renders nothing.
func (r *Runner) CompactWithHint(callerKey, target string, resume *bool, hint string) CompactResult {
	return r.compactSession(callerKey, target, resume, nil, false, hint)
}

// LeadSummaryRefusalPrefix starts the error CompactWithSummary returns when the
// caller's role or target cannot carry a summary; the mcp draft cache
// keys off it to drop a draft that can never be used.
const LeadSummaryRefusalPrefix = "summary is only available"

// CompactWithSummary queues a checkpoint with prose supplied by its own lead.
func (r *Runner) CompactWithSummary(callerKey, target string, resume *bool, lead *wscompact.LeadDraft) CompactResult {
	return r.compactSession(callerKey, target, resume, lead, false, "")
}

func (r *Runner) compactSession(callerKey, target string, resume *bool, lead *wscompact.LeadDraft, forceRotate bool, hint string) CompactResult {
	target = strings.TrimSpace(target)
	if target != "" {
		// A parked target is rehydrated first: only open sessions compact.
		for _, rec := range r.parkedRecords() {
			if rec.WSKey == target || AgentAddress(rec.ReplyID) == target {
				c := r.unpark(rec.ReplyID)
				r.atParkBoundary("compactUnpark", c)
			}
		}
	}
	knownOwnID := ""
	for retries := 0; ; retries++ {
		var own, dest *conv
		r.mu.Lock()
		convs := make([]*conv, 0, len(r.convs))
		for _, c := range r.convs {
			convs = append(convs, c)
		}
		// Capture parked identities with the resident snapshot so a concurrent
		// unpark cannot make the target disappear between two lookups.
		parkedTargetID, parkedOwnID := "", ""
		for id := range r.parked {
			rec, ok := r.closed[id]
			if !ok {
				continue
			}
			if target != "" && (rec.WSKey == target || AgentAddress(id) == target) {
				parkedTargetID = id
			}
			if id == knownOwnID || target != "" && rec.WSKey == callerKey && (target == callerKey || AgentAddress(id) == target) {
				parkedOwnID = id
			}
		}
		r.mu.Unlock()
		for _, c := range convs {
			rec := c.record()
			if rec.WSKey == callerKey {
				own = c
				knownOwnID = c.id
			}
			if rec.WSKey == target || AgentAddress(rec.ReplyID) == target {
				dest = c
			}
		}
		if own == nil && parkedOwnID != "" {
			if r.retryUnpark(parkedOwnID, retries) != nil {
				continue
			}
		}
		if dest == nil && parkedTargetID != "" {
			if r.retryUnpark(parkedTargetID, retries) != nil {
				continue
			}
		}
		if own == nil {
			return CompactResult{Status: "unsupported", Reason: "the caller is not a hosted session"}
		}
		if target == "" || target == callerKey {
			dest = own
		}
		if dest == nil {
			return CompactResult{Status: "error", Reason: "target is not an open hosted session"}
		}
		if dest != own && !r.compactDescendant(own.record(), dest.record()) {
			return CompactResult{Status: "error", Reason: "target is not this session's descendant"}
		}
		if strings.TrimSpace(hint) == "" {
			hint = ""
		} else if dest != own {
			// Accept-time caller scrub (2882): before the hint is attached,
			// appended or persisted, mask the hidden-target caller's key. A
			// restart or a multi-caller append renders without knowing who sent
			// it; render time still scrubs the compacted session's own key.
			hint = wscompact.Scrub(hint, callerKey)
		}
		again := dest == own
		if resume != nil {
			again = *resume
		}
		out := CompactResult{Status: "error", Reason: "session closed"}
		if dest.isParkedOut() {
			if r.retryUnpark(dest.id, retries) != nil {
				continue
			}
			return out
		}
		r.atParkBoundary("compact", dest)
		ran := dest.do(func() {
			if dest.quitting {
				return
			}
			if dest.boardRoute.Load() != nil || dest.boardReplace.Load() != nil {
				out = CompactResult{Status: "error", Reason: ErrConversationBusy.Error()}
				return
			}
			if !dest.syncPiCompactionPolicy() {
				out = CompactResult{Status: "error", Reason: "Pi compaction policy is changing. Retry when the session is idle."}
				return
			}
			wsWorker := dest.wsManagedWorkerCompaction()
			if why := dest.compactUnsupported(); why != "" && !wsWorker {
				out = CompactResult{Status: "unsupported", Reason: why}
				return
			}
			if lead != nil {
				if dest != own || !(dest.rec.Lead || dest.workerAcceptsCompactionSummary()) {
					out = CompactResult{Status: "error", Reason: LeadSummaryRefusalPrefix + " for a hosted lead or ws-mode worker compacting itself"}
					return
				}
			}
			// An active compaction answers before the holder check: a retire-first
			// rotation has no holder while its summarizer runs.
			if dest.compactPending != nil || dest.compacting || dest.compactCommand || dest.frozenCut() {
				out = CompactResult{Status: "queued", Reason: "compaction already pending" + dest.coalesceCompactHint(hint) + dest.compactQueuedGuidance(dest == own), TargetSessionKey: dest.rec.WSKey}
				return
			}
			if dest.proc == nil {
				out = CompactResult{Status: "error", Reason: "compaction requires a running harness"}
				return
			}
			if dest == own {
				if why := dest.compactionBudgetError(); why != "" {
					out = CompactResult{Status: "error", Reason: why}
					return
				}
			} else {
				// An explicit parent recovery starts a new external budget and
				// lifts a worker's cap-abort fence.
				dest.compactTurnRotations = 0
				dest.mu.Lock()
				dest.compactCapAborted = nil
				dest.mu.Unlock()
				dest.resetHardOverflow()
			}
			req := &compactRequest{
				selfQueued:  dest == own && dest.turn,
				resume:      again,
				internal:    dest.compactInternalTurn,
				crossing:    dest.aboveCompactHard(),
				forceRotate: forceRotate,
				rotate:      forceRotate,
				triggerPath: "manual",
				lead:        lead,
				hint:        hint,
			}
			hintNote := ""
			if hint != "" && !dest.compactHintReaches(req) {
				// Native harness /compact takes no hint (2881): drop it and say so.
				req.hint, hintNote = "", compactHintNotAppliedNative
			}
			dest.compactPending, dest.compactCutResume = req, false
			dest.armCompactBoundary(req.selfQueued)
			dest.publishCompaction(false)
			usesRotation := forceRotate || dest.wsManagedCompaction()
			if usesRotation {
				out = CompactResult{Status: "queued", Reason: "ws-managed compaction queued" + hintNote + dest.compactQueuedGuidance(dest == own), TargetSessionKey: dest.rec.WSKey}
			} else {
				out = CompactResult{Status: "queued", Reason: "native compaction waits for the idle boundary" + hintNote + dest.compactQueuedGuidance(dest == own), TargetSessionKey: dest.rec.WSKey}
			}
			dest.kick()
			if req.err != nil {
				out = CompactResult{Status: "error", Reason: req.err.Error()}
			} else if dest.compactPending == req && !dest.r.durableProcess(dest.rec.Backend) {
				if dest.rec.Lead {
					dest.persistLeadQueuedCompaction(req)
				} else if req.resume {
					dest.persistWorkerPendingCompaction(compactStageQueued, dest.seq)
				}
			}
		})
		if !ran && dest.isParkedOut() && r.retryUnpark(dest.id, retries) != nil {
			continue
		}
		return out
	}
}

// Not-applied hint notes (2872)/(2881). They extend an existing "queued"
// reason; the compaction itself is never cancelled or restarted.
const (
	compactHintNotAppliedNative   = "; the hint was not applied because native harness compaction takes no hint"
	compactHintNotAppliedCaptured = "; the hint was not applied because the running compaction already captured its inputs"
	compactHintAppended           = "; the hint was added to the pending compaction"
)

// compactHintReaches reports whether req's hint reaches a compactor: a
// ws-managed rotation or the in-process durable (Werk) compactor. A native
// harness /compact command carries none.
func (c *conv) compactHintReaches(req *compactRequest) bool {
	return c.wsManagedCompaction() || c.r.durableProcess(c.rec.Backend) || req != nil && (req.rotate || req.forceRotate)
}

// coalesceCompactHint folds a hinted call into an already pending compaction
// (2872) and returns the reason suffix. Capture point: compactIdle dequeuing
// compactPending (compactPending = nil, compactCommand = true) on the
// conversation loop; evidence capture and every summarizer prompt read the
// dequeued request after that. Both this append and that dequeue run on the
// loop, so a request still in compactPending has not been captured: its hint
// is appended in arrival order, blank-line separated, and an existing queued
// or retired record is rewritten. Afterwards the hint is reported unapplied.
func (c *conv) coalesceCompactHint(hint string) string {
	if hint == "" {
		return ""
	}
	req := c.compactPending
	if req == nil {
		return compactHintNotAppliedCaptured
	}
	if !c.compactHintReaches(req) {
		return compactHintNotAppliedNative
	}
	if req.hint == "" {
		req.hint = hint
	} else {
		req.hint += "\n\n" + hint
	}
	c.persistPendingCompactionHint(req.hint)
	return compactHintAppended
}

// retiresFirst reports a compaction (pooled-summary) rotation whose holder is
// retired before the separate summarizer starts. Harness-switch, account-slot
// and durable rotations keep retirement inside finishExternalSessionRotation.
func (c *conv) retiresFirst(req *compactRequest) bool {
	return req.target == nil && req.targetSlotID == "" && req.slotOverrideRev == 0 &&
		!strings.Contains(req.triggerPath, "account_slot") && !c.r.durableProcess(c.rec.Backend)
}

// retireBeforeSummary ends the old holder once rotation evidence is captured
// and persists the retired handoff so a daemon restart mid-summary completes
// the rotation rather than resuming the retired session.
func (c *conv) retireBeforeSummary(hint string) error {
	// One record write carries both the cleared holder and the retired
	// handoff, so a crash never sees a holderless record without it.
	deferred := c.deferRecordPersist
	c.deferRecordPersist = true
	defer func() {
		c.deferRecordPersist = deferred
		if !deferred {
			c.flushRecord()
		}
	}()
	if err := c.retireCompactionProcess(); err != nil {
		return fmt.Errorf("retire session holder: %w", err)
	}
	resume, internal, origin := c.compactResume, c.compactResume && c.compactResumeInternal, c.compactOrigin
	var recovery *sessionRecovery
	if pc := c.record().PendingCompaction; pc != nil && pc.Recovery != nil {
		resume, internal = pc.Resume, pc.ResumeInternal
		recovery = cloneSessionRecovery(pc.Recovery)
	}
	c.update(func(rec *Record) {
		rec.PendingCompaction = &PendingCompaction{Resume: resume, ResumeInternal: internal, Origin: origin, Stage: compactStageRetired, Hint: hint, Recovery: recovery}
		rec.rebindUnanswered()
	})
	return nil
}

// clearRetiredSummaryHandoff drops a retired handoff whose rotation failed on
// the live loop; the failure path already reported it.
func (c *conv) clearRetiredSummaryHandoff() {
	if c.quitKeepsRetiredHandoff() || sessionRecoveryOf(c.record()) != nil {
		return
	}
	if pc := c.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRetired {
		c.update((*Record).cancelPendingCompaction)
	}
}

func (r *Runner) compactDescendant(own, child Record) bool {
	for child.Parent != nil {
		if child.Parent.ReplyID == own.ReplyID {
			return true
		}
		parent := r.convKnown(child.Parent.ReplyID)
		if parent == nil {
			return false
		}
		child = parent.record()
	}
	return false
}

func (c *conv) compactUnsupported() string {
	if c.wsManagedWorkerCompaction() {
		// Rotation needs no native command or lifecycle detection.
		if c.caps != nil && !c.caps.Allows(ItemCompaction) {
			return "the session catalog reports compaction unsupported"
		}
		return ""
	}
	p := c.r.opts.Backends[c.rec.Backend].CompactionProtocol()
	if !p.DetectsLifecycle() {
		return "native compaction lifecycle is unsupported by this harness descriptor"
	}
	leadLike := c.leadLikeCompaction()
	if (leadLike && !p.LeadCommand && !c.wsManagedLeadCompaction()) || (!leadLike && !p.WorkerCommand) {
		return "native compaction command is unsupported for this role"
	}
	// The catalog describes native commands. WS-managed lead rotation does
	// not need /compact (Rig Studio disables slash commands entirely).
	wsLeadRotation := c.rec.CompanionRole != companionRoleBody && c.wsManagedLeadCompaction()
	if c.caps != nil && !c.caps.Allows(ItemCompaction) && !wsLeadRotation {
		return "the session catalog reports compaction unsupported"
	}
	return ""
}
