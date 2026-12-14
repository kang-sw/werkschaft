package wsagent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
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

// PendingCompaction holds a carry-forward compaction handoff (for a rotated
// lead or an in-flight/completed worker resume compaction) until the session
// completes continuation. Additive top-level member on Record; preserved as
// unknown by older daemons (T0).
// RotatedAfterSends records Record.Sends when persisted so a downgrade-reopen
// (where an older daemon ran newer turns without knowing about
// PendingCompaction) drops the stale handoff instead of replaying it.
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
}

func clonePendingCompaction(pc *PendingCompaction) *PendingCompaction {
	if pc == nil {
		return nil
	}
	cp := *pc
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
		}
		if pc.Origin != "" {
			c.compactOrigin = pc.Origin
		}
		return
	}
	if pc.Stage == compactStageQueued && (!c.rec.Lead || c.compactCutResume) {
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
		if pc.Origin != "" {
			c.compactOrigin = pc.Origin
		}
		return
	}
	if !c.rec.Lead && pc.Stage == compactStageRunning {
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
	} else {
		c.compactNote = pc.Note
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
	c.compactResume = pc.Resume
	c.compactResumeInternal = pc.Resume && pc.ResumeInternal
	if pc.Origin != "" {
		c.compactOrigin = pc.Origin
	}
}

func (c *conv) clearPendingCompactionResume() {
	if c.rec.PendingCompaction == nil {
		return
	}
	if !c.rec.Lead && c.rec.PendingCompaction.Stage != compactStageCompleted {
		c.update(func(rec *Record) { rec.PendingCompaction = nil })
		return
	}
	if !c.rec.PendingCompaction.Resume && !c.rec.PendingCompaction.ResumeInternal {
		return
	}
	c.update(func(rec *Record) {
		if rec.PendingCompaction == nil {
			return
		}
		pc := clonePendingCompaction(rec.PendingCompaction)
		pc.Resume, pc.ResumeInternal = false, false
		rec.PendingCompaction = pc
	})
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
	selfQueued          bool
	resume              bool
	internal            bool
	auto                bool
	crossing            bool
	forceRotate         bool
	promptRefresh       bool
	nativeReconcile     bool
	reconcileOwnsResume bool
	triggerPath         string
	err                 error
	lead                *wscompact.LeadDraft
	rotate              bool
	target              *harnessTarget
	slotOverrideRev     uint64
	targetSlotID        string
	// hint is the caller's raw compactor hint, carried whole (no length cap).
	// Every prompt and checkpoint section rendering it scrubs and escapes it;
	// it is never part of the flattened delta's byte-mass share.
	hint string
}

// recordWorkerInstruction persists a worker's whole original prompt and
// latest distinct parent/user instruction on Record alongside existing writes.
func recordWorkerInstruction(rec *Record, text string) {
	if rec == nil || rec.Lead {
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
	if trimmed != rec.InitialPrompt {
		rec.LatestInstruction = trimmed
	}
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
	var own, dest *conv
	if target != "" {
		// A parked target is rehydrated first: only open sessions compact.
		for _, rec := range r.parkedRecords() {
			if rec.WSKey == target || AgentAddress(rec.ReplyID) == target {
				r.unpark(rec.ReplyID)
			}
		}
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	for _, c := range convs {
		rec := c.record()
		if rec.WSKey == callerKey {
			own = c
		}
		if rec.WSKey == target || AgentAddress(rec.ReplyID) == target {
			dest = c
		}
	}
	if own == nil {
		return CompactResult{"unsupported", "the caller is not a hosted session"}
	}
	if target == "" || target == callerKey {
		dest = own
	}
	if dest == nil {
		return CompactResult{"error", "target is not an open hosted session"}
	}
	if dest != own && !r.compactDescendant(own.record(), dest.record()) {
		return CompactResult{"error", "target is not this session's descendant"}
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
	out := CompactResult{"error", "session closed"}
	dest.do(func() {
		wsWorker := dest.wsManagedWorkerCompaction()
		if why := dest.compactUnsupported(); why != "" && !wsWorker {
			out = CompactResult{"unsupported", why}
			return
		}
		if lead != nil {
			if dest != own || !(dest.rec.Lead || dest.workerAcceptsCompactionSummary()) {
				out = CompactResult{"error", LeadSummaryRefusalPrefix + " for a hosted lead or ws-mode worker compacting itself"}
				return
			}
		}
		// An active compaction answers before the holder check: a retire-first
		// rotation has no holder while its summarizer runs.
		if dest.compactPending != nil || dest.compacting || dest.compactCommand {
			out = CompactResult{"queued", "compaction already pending" + dest.coalesceCompactHint(hint) + dest.compactQueuedGuidance(dest == own)}
			return
		}
		if dest.proc == nil {
			out = CompactResult{"error", "compaction requires a running harness"}
			return
		}
		if dest == own {
			if why := dest.compactionBudgetError(); why != "" {
				out = CompactResult{"error", why}
				return
			}
		} else {
			// An explicit parent recovery starts a new external budget.
			dest.compactTurnRotations = 0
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
			out = CompactResult{"queued", "ws-managed compaction queued" + hintNote + dest.compactQueuedGuidance(dest == own)}
		} else {
			out = CompactResult{"queued", "native compaction waits for the idle boundary" + hintNote + dest.compactQueuedGuidance(dest == own)}
		}
		dest.kick()
		if req.err != nil {
			out = CompactResult{"error", req.err.Error()}
		} else if !dest.rec.Lead && !dest.r.durableProcess(dest.rec.Backend) && dest.compactPending == req && req.resume {
			dest.persistWorkerPendingCompaction(compactStageQueued, dest.seq)
		}
	})
	return out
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
	c.update(func(rec *Record) {
		rec.PendingCompaction = &PendingCompaction{Resume: resume, ResumeInternal: internal, Origin: origin, Stage: compactStageRetired, Hint: hint}
	})
	return nil
}

// clearRetiredSummaryHandoff drops a retired handoff whose rotation failed on
// the live loop; the failure path already reported it.
func (c *conv) clearRetiredSummaryHandoff() {
	if pc := c.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRetired {
		c.update(func(rec *Record) { rec.PendingCompaction = nil })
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
	if (c.rec.Lead && !p.LeadCommand && !c.wsManagedLeadCompaction()) || (!c.rec.Lead && !p.WorkerCommand) {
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

// compactionConfigGen is bumped in memory whenever config.tune writes or resets
// a compaction key so running conversations re-resolve thresholds lazily at the
// next threshold check without file polling or watchers.
var compactionConfigGen atomic.Uint64

// NotifyCompactionConfigChanged signals running conversations to re-resolve
// compaction thresholds on their next threshold check.
func NotifyCompactionConfigChanged() {
	compactionConfigGen.Add(1)
}

// loadCompaction runs at process start, loading thresholds and resetting
// process-scoped usage observations. During an in-progress rotation
// (c.compacting), it preserves rotation-carried circuit-breaker state
// (compactHardAtStart, compactOrigin, compactPostRotationNoShrink) and never
// clears compactTurnRotations (which is owned by the logical turn lifecycle).
func (c *conv) loadCompaction() {
	c.loadCompactionThresholds()
	c.compactLoaded = true
	c.compactUsageFresh, c.compactAwaitTurn, c.compactContinueAtIdle = false, false, false
	c.compactPrevTokens, c.compactPrevWindow = 0, 0
	c.compactHardSteerID = ""
	c.compactWorkerBand, c.compactWorkerSteerID, c.compactWorkerSteerBand = 0, "", 0
	c.compactHardStepPending = false
	c.compactHardBoundaries = 0
	c.compactHardInterrupt, c.compactHardAbort, c.compactHardForce = false, false, false
	c.compactAdvised, c.compactM1Issued, c.compactM2Issued = false, false, false
	c.compactNudge = compactionNudge{}
	if !c.compacting {
		c.compactHardIssued, c.compactHardSteered, c.compactHardHandled, c.compactHardAtStart = false, false, false, false
		c.resetHardOverflow()
		c.compactOrigin = ""
	}
}

func (c *conv) wsManagedLeadCompaction() bool {
	return c.rec.Lead && !c.r.durableProcess(c.rec.Backend) && c.leadCompactionMode(c.record()) == wsconfig.CompactionModeWS
}

// wsManagedWorkerCompaction reports a non-durable hosted worker whose effective
// compaction.worker_mode is ws: it compacts by ws-managed session rotation.
func (c *conv) wsManagedWorkerCompaction() bool {
	return !c.rec.Lead && !c.r.durableProcess(c.rec.Backend) && c.workerCompactionMode(c.record()) == wsconfig.CompactionModeWS
}

func (c *conv) wsManagedCompaction() bool {
	return c.wsManagedLeadCompaction() || c.wsManagedWorkerCompaction()
}

// workerAcceptsCompactionSummary reports a hosted worker (external ws-managed
// or durable Werk) whose effective compaction.worker_mode is ws and therefore
// accepts summary + reread on ws/compact.
func (c *conv) workerAcceptsCompactionSummary() bool {
	return !c.rec.Lead && c.workerCompactionMode(c.record()) == wsconfig.CompactionModeWS
}

// WorkerCompactionMode reports the effective mode of an open hosted worker.
func (r *Runner) WorkerCompactionMode(conversation string) string {
	c := r.resident(conversation)
	if c == nil {
		return ""
	}
	c.mu.Lock()
	rec, openWorker := c.rec, !c.rec.Lead && !c.closed
	c.mu.Unlock()
	if !openWorker {
		return ""
	}
	return c.workerCompactionMode(rec)
}

func (c *conv) workerCompactionMode(rec Record) string {
	c.compactModeMu.Lock()
	defer c.compactModeMu.Unlock()
	gen := compactionConfigGen.Load()
	if c.compactWorkerMode != "" && c.compactWorkerModeGen == gen {
		return c.compactWorkerMode
	}
	var raw string
	if !WorkerCompactionWSOnly(rec.Backend, c.r.opts.Backends) {
		resolver := c.compactionResolver(rec)
		if value, _, err := resolver.Compaction(rec.WSKey, wsconfig.ItemCompactionWorkerMode, rec.Backend, ""); err == nil {
			raw = value.Value
		}
	}
	c.compactWorkerMode = EffectiveWorkerCompactionMode(rec.Backend, raw, c.r.opts.Backends)
	c.compactWorkerModeGen = gen
	return c.compactWorkerMode
}

// emptyWorkerSummary asks a ws-managed rotation to rebuild the checkpoint from
// the ring dialog alone, so a worker that supplies no prose never stalls.
func emptyWorkerSummary() *wscompact.LeadSummary {
	return &wscompact.LeadSummary{Prose: make([]string, len(wscompact.ProseFields()))}
}

// LeadCompactionMode reports the effective mode of an authenticated open
// hosted lead. Discovery needs only the in-memory binding and mode cache.
func (r *Runner) LeadCompactionMode(conversation string) string {
	c := r.resident(conversation)
	if c == nil {
		return ""
	}
	c.mu.Lock()
	rec, openLead := c.rec, c.rec.Lead && !c.closed
	c.mu.Unlock()
	if !openLead {
		return ""
	}
	return c.leadCompactionMode(rec)
}

func (c *conv) leadCompactionMode(rec Record) string {
	c.compactModeMu.Lock()
	defer c.compactModeMu.Unlock()
	gen := compactionConfigGen.Load()
	if c.compactLeadMode != "" && c.compactModeGen == gen {
		return c.compactLeadMode
	}
	var raw string
	if !LeadCompactionWSOnly(rec.Backend, c.r.opts.Backends) {
		resolver := c.compactionResolver(rec)
		if value, _, err := resolver.Compaction(rec.WSKey, wsconfig.ItemCompactionLeadMode, rec.Backend, ""); err == nil {
			raw = value.Value
		}
	}
	c.compactLeadMode = EffectiveLeadCompactionMode(rec.Backend, raw, c.r.opts.Backends)
	c.compactModeGen = gen
	return c.compactLeadMode
}

func (c *conv) compactionResolver(rec Record) wsconfig.Resolver {
	cfg := c.r.opts.Config
	cfg.RepoRoot = rec.Root
	if roots, ok := c.r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
		if root, found := roots.Root(rec.WSKey); found {
			cfg.RepoRoot = root
		}
	}
	reader, _ := c.r.opts.Keys.(wsconfig.SessionReader)
	return wsconfig.NewResolver(cfg, nil, reader, nil)
}

func (c *conv) loadCompactionThresholds() {
	// Capture generation before reading config so a concurrent tune during the
	// read leaves compactGen behind and triggers one more reload next check.
	gen := compactionConfigGen.Load()
	r := c.compactionResolver(c.record())
	p := c.r.opts.Backends[c.rec.Backend].CompactionProtocol()
	role := "worker"
	if c.rec.Lead {
		role = "lead"
	}
	c.compactAdvisoryEnabled = true
	if c.rec.Lead && p.AdvisoryEnabled != "" {
		v, err := r.Get(c.rec.WSKey, p.AdvisoryEnabled)
		c.compactAdvisoryEnabled = err == nil && v.Value != "false"
	}
	for _, slot := range []struct {
		name string
		to   *wsconfig.Threshold
	}{{"advisory", &c.compactAdvisory}, {"hard", &c.compactHard}} {
		key := "compaction." + role + "_" + slot.name
		v, _, err := r.Compaction(c.rec.WSKey, key, c.rec.Backend, p.LegacyKey(key))
		if err == nil {
			*slot.to, err = wsconfig.ParseThreshold(v.Value)
		}
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: %s: %v\n", c.rec.ReplyID, key, err)
			*slot.to = wsconfig.Threshold{}
		}
	}
	c.loadIdleCompactionNudgeConfig(&r)
	c.loadNativeFallbackPercent(&r)
	c.loadCompactionSummary(gen)
	c.compactGen = gen
}

func (c *conv) compactMilestones(window float64) (m1, m2 float64, ok bool) {
	if !c.compactAdvisoryEnabled {
		return 0, 0, false
	}
	soft := c.compactAdvisory.Point(window)
	hard := c.compactHard.Point(window)
	if math.IsInf(soft, 0) || math.IsInf(hard, 0) || !(hard > soft) {
		return 0, 0, false
	}
	step := (hard - soft) / 3
	return soft + step, soft + 2*step, true
}

const (
	workerMilestoneMaxStep  = 50_000.0
	workerMilestoneMaxCount = 20
)

// workerCompactionBands returns the ordered pre-hard milestone token points
// for a worker (starting at soft and strictly below hard), spaced by the more
// granular of 50k tokens or (hard - soft)/3, capped at workerMilestoneMaxCount.
func (c *conv) workerCompactionBands(window float64) []float64 {
	if !c.compactAdvisoryEnabled {
		return nil
	}
	soft := c.compactAdvisory.Point(window)
	if math.IsInf(soft, 0) || math.IsNaN(soft) || soft <= 0 {
		return nil
	}
	hard := c.compactHard.Point(window)
	if math.IsInf(hard, 0) || math.IsNaN(hard) {
		return []float64{soft}
	}
	if !(hard > soft) {
		return nil
	}
	span := hard - soft
	step := math.Min(workerMilestoneMaxStep, math.Max(1, span/3))
	if minStep := span / float64(workerMilestoneMaxCount); step < minStep {
		step = minStep
	}
	limit := hard - step*0.01
	var bands []float64
	for i := 0; i < workerMilestoneMaxCount; i++ {
		p := soft + float64(i)*step
		if p >= limit {
			break
		}
		bands = append(bands, p)
	}
	return bands
}

func (c *conv) workerCompactionBandIndex(tokens, window float64) (bandIdx int, bands []float64) {
	bands = c.workerCompactionBands(window)
	for i, point := range bands {
		if tokens >= point {
			bandIdx = i + 1
		} else {
			break
		}
	}
	return bandIdx, bands
}

func (c *conv) usageCompaction(window int64) *wslive.UsageCompaction {
	if !c.compactLoaded {
		return nil
	}
	w := float64(window)
	finite := func(v float64) int64 {
		if math.IsInf(v, 0) || math.IsNaN(v) || v <= 0 {
			return 0
		}
		return int64(math.Round(v))
	}
	soft := finite(c.compactAdvisory.Point(w))
	hard := finite(c.compactHard.Point(w))
	var milestones []int64
	if m1, m2, ok := c.compactMilestones(w); ok {
		milestones = []int64{int64(math.Round(m1)), int64(math.Round(m2))}
	}
	if soft == 0 && hard == 0 && len(milestones) == 0 {
		return nil
	}
	return &wslive.UsageCompaction{
		Soft:            soft,
		Hard:            hard,
		Milestones:      milestones,
		AdvisoryEnabled: c.compactAdvisoryEnabled,
	}
}

func (c *conv) disarmCompactionLatches() {
	c.maybeResetIdleCompactionLatch(c.compactTokens)
	if c.compactTokens < c.compactAdvisory.Point(c.compactWindow) {
		c.compactAdvised = false
	}
	if m1, m2, ok := c.compactMilestones(c.compactWindow); ok {
		if c.compactTokens < m1 {
			c.compactM1Issued = false
		}
		if c.compactTokens < m2 {
			c.compactM2Issued = false
		}
	} else {
		c.compactM1Issued, c.compactM2Issued = false, false
	}
	if c.compactTokens < c.compactHard.Point(c.compactWindow) {
		// A healthy usage sample may precede restore delivery (or report zero
		// tokens). Clearing overflow latches must not consume that floor check.
		floor := c.compactFloorCheck
		c.resetHardOverflow()
		c.compactFloorCheck = floor
		c.compactHardSteerID = ""
	}
	if !c.rec.Lead {
		curBand, _ := c.workerCompactionBandIndex(c.compactTokens, c.compactWindow)
		if c.compactWorkerBand > curBand {
			c.compactWorkerBand = curBand
		}
		if c.compactWorkerSteerBand > curBand {
			c.compactWorkerSteerID, c.compactWorkerSteerBand = "", 0
		}
	}
}

// refreshCompaction lazily reloads thresholds when config.tune has modified a
// compaction key since this conversation last loaded them. Steady-state checks
// perform only an atomic load with zero file I/O.
func (c *conv) refreshCompaction() {
	if !c.compactLoaded || c.r == nil {
		return
	}
	if compactionConfigGen.Load() == c.compactGen {
		return
	}
	c.loadCompactionThresholds()
	if c.compactUsageFresh && !c.compacting {
		c.disarmCompactionLatches()
	}
}

func (c *conv) observeCompaction(ev wslive.Event) {
	if ev.Kind == wslive.KindReset {
		c.resetIdleCompactionNudge()
	}
	if ev.Kind == wslive.KindTurnStart {
		c.compactUsageFresh, c.compactAwaitTurn = false, false
		c.compactContinueAtIdle = false
		c.compactHardInterrupt, c.compactHardAbort, c.compactHardBoundaries = false, false, 0
		c.compactHardStepPending = false
		c.resetZeroToolHardSteer()
		c.clearCompactionSteerReplies()
	}
	if ev.Kind != wslive.KindStatus || ev.Context == nil || c.compactAwaitTurn {
		return
	}
	ctx := ev.Context
	c.compactUsageFresh = false
	// Absolute token thresholds also resolve without a known window.
	if ctx.Tokens == nil || *ctx.Tokens < 0 || *ctx.Tokens > wslive.MaxContextTokens {
		return
	}
	c.compactTokens, c.compactWindow = float64(*ctx.Tokens), float64(max(ctx.Window, 0))
	c.compactUsageFresh = true
	window := c.contextWindow
	if ctx.Window > 0 {
		window = ctx.Window // applyMode publishes this same report to contextWindow.
	}
	c.observeCompactionFloor(*ctx.Tokens, window)
	c.refreshCompaction()
	c.observeIdleCompactionUsage(c.compactTokens, c.compactWindow)
	if c.compactHardSteered {
		// A fresh context-usage sample while steered indicates a new model
		// step ran after the Stage 1 steer, allowing the next tool boundary to
		// advance compactHardBoundaries once rather than counting queued
		// pre-steer sequential tool completions.
		c.compactHardStepPending = true
		c.compactZeroToolStepPending = true
	}
	if c.compactPostRotationCheck {
		c.compactPostRotationCheck = false
		if c.aboveCompactHard() {
			c.compactNoShrink = c.compactPostRotationNoShrink
			c.compactHardHandled = c.compactNoShrink >= compactNoShrinkCap
		} else {
			c.compactPostRotationNoShrink = 0
		}
	}
	c.disarmCompactionLatches()
	if c.compactPending != nil && c.aboveCompactHard() {
		c.compactPending.crossing = true
	}
}

// checkUsageDropCompaction detects native compaction completion on harnesses
// whose descriptor declares UsageDropRatio rather than explicit wire events.
// A window change resets the baseline (model/tokenizer switch, not compaction).
func (c *conv) checkUsageDropCompaction(ev wslive.Event) {
	if c.r == nil || ev.Kind != wslive.KindStatus || ev.Context == nil || ev.Context.Tokens == nil {
		return
	}
	p := c.r.opts.Backends[c.rec.Backend].CompactionProtocol()
	if p.UsageDropRatio <= 0 || p.UsageDropRatio >= 1 {
		return
	}
	used, window := *ev.Context.Tokens, ev.Context.Window
	if used <= 0 || used > wslive.MaxContextTokens {
		return
	}
	if c.compactPrevWindow > 0 && window != c.compactPrevWindow {
		c.compactPrevTokens, c.compactPrevWindow = 0, window
		return
	}
	prev := c.compactPrevTokens
	c.compactPrevTokens, c.compactPrevWindow = used, window
	if prev <= 0 {
		return
	}
	dropped := prev - used
	if dropped < p.UsageDropMinDelta || float64(used) >= float64(prev)*p.UsageDropRatio {
		return
	}
	trigger := wslive.TriggerAuto
	if c.compacting {
		trigger = c.compactOrigin
		if trigger == "" {
			trigger = wslive.TriggerManual
		}
	} else {
		c.compacting = true
	}
	c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger})
	// This sample is already post-compaction: keep it as the new baseline and
	// fresh usage so the next turn does not re-trigger on the same drop.
	c.compactPrevTokens = used
	c.compactAwaitTurn = false
	c.compactTokens, c.compactWindow, c.compactUsageFresh = float64(used), float64(max(window, 0)), true
	c.observeIdleCompactionUsage(c.compactTokens, c.compactWindow)
	c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger})
	if !c.compactCommand {
		c.stopCompactWatchdog()
	}
}

// recordInferredCompaction records a daemon-inferred compaction boundary in the
// process's audit capture with meta.estimated = true (Decision 6). It never
// blocks and is a no-op when audit capture is inactive.
func (c *conv) recordInferredCompaction(trigger, inferredBy string, preTokens, postTokens int64) {
	if c.proc == nil {
		return
	}
	rec, ok := c.proc.(auditSyntheticRecorder)
	if !ok {
		return
	}
	at := time.Now()
	if c.r != nil && c.r.opts.Now != nil {
		at = c.r.opts.Now()
	}
	ev, err := wsaudit.NewEnvelope(c.rec.ReplyID, c.rec.Backend, at, wsaudit.KindCompaction)
	if err != nil {
		return
	}
	ev.Subkind = trigger
	meta := map[string]any{
		wsaudit.MetaEstimated: true,
		"inferred_by":         inferredBy,
	}
	if trigger != "" {
		meta["trigger"] = trigger
	}
	if preTokens > 0 {
		meta["pre_tokens"] = preTokens
	}
	if postTokens > 0 {
		meta["post_tokens"] = postTokens
	}
	ev.Meta = meta
	rec.recordAuditEvent("", ev)
}

// compactIdle precedes inbox reads. All crossing/lifecycle state is in memory.
func (c *conv) compactIdle() bool {
	defer func() {
		if c.turnDaemonInternal && !c.turn && !c.compacting && !c.compactCommand {
			c.finishAlarmCompactionBoundary()
			c.armIdle()
			c.notifyLeadIdle(c.leadTurnSnapshot(false, true, ""))
		}
	}()
	defer c.publishCompaction(false)
	if c.summaryPending != nil || c.compacting || c.compactCommand {
		return true
	}
	if (strings.HasPrefix(c.compactNote, restartRestoreMarker) || strings.HasPrefix(c.compactNote, compactionRestoreMarker)) && !c.r.startupReady() {
		return true
	}
	if c.accountSlotBoundaryPending || c.compactPending != nil {
		c.reconcileAdoptedAccountSlot()
	}
	if c.accountSlotBoundaryPending {
		c.accountSlotBoundaryPending = false
		if (c.compactPending == nil || !c.compactPending.nativeReconcile) && !c.r.durableProcess(c.rec.Backend) && c.authenticatedPendingAccountSlot("compact_boundary") != "" {
			if !c.rec.Lead && !c.compactResume {
				if err := c.retireAndCommitPendingSlot(); err != nil {
					c.setStatus(func() { c.lastErr = "account slot switch: " + err.Error() })
				}
				return false
			}
			if err := c.coldRestartPendingAccountSlot("compact_boundary"); err != nil {
				c.setStatus(func() { c.lastErr = "account slot switch: " + err.Error() })
				c.compactResume, c.compactResumeInternal = false, false
				return false
			}
			goto postCompact
		}
	}
	if c.compactNote == "" && c.compactUsageFresh {
		c.refreshCompaction()
		if c.aboveCompactHard() {
			c.stageHardCompaction(c.compactContinueAtIdle, c.compactIdleInternal)
		} else if c.compactPending == nil {
			c.stageCompactionNudge(c.compactHard.Point(c.compactWindow))
		}
	}
	if req := c.compactPending; req != nil {
		if c.proc == nil && c.compactCutResume && c.r.durableProcess(c.rec.Backend) {
			if err := c.startProcess(); err != nil {
				c.durableTurnError("start for compaction", err)
				return true
			}
		}
		if req.promptRefresh && c.proc == nil {
			// The process already stopped before the queued persona refresh ran;
			// Record.CompanionSystemPrompt is already updated for the next start.
			c.compactPending = nil
			c.releaseHeld()
			return false
		}
		if req.promptRefresh && c.r.durableProcess(c.rec.Backend) {
			// Durable backend (Werk): restart the in-process loop on the same
			// SessionID before acquiring admitDurableTransition (restartProcess
			// calls startProcess which acquires it), so startLead() rewrites
			// instructions.md and loads the refreshed persona into
			// werk.Config.Instructions with zero LLM calls and full transcript
			// continuity.
			if !req.crossing && !req.resume && req.lead == nil && req.hint == "" {
				c.compactPending = nil
				if err := c.restartProcess(); err != nil {
					req.err = err
				}
				return false
			}
			// A real compaction was coalesced with the persona refresh: refresh
			// the durable loop's instructions first, then continue into the
			// pending compaction on the restarted loop.
			c.compactPending = nil
			if err := c.restartProcess(); err != nil {
				req.err = err
				return false
			}
			if c.proc == nil {
				return false
			}
			c.compactPending = req
		}
		if c.r.durableProcess(c.rec.Backend) {
			release, err := c.r.admitDurableTransition()
			if err != nil {
				return true
			}
			defer release()
		}
		pinnedAccountSwitch := req.targetSlotID != "" || req.slotOverrideRev != 0
		pendingAccountSwitch := !c.r.durableProcess(c.rec.Backend) && c.authenticatedPendingAccountSlot("compact") != ""
		if c.proc == nil && !pendingAccountSwitch && !pinnedAccountSwitch && !req.forceRotate {
			c.compactPending = nil
			if !c.rec.Lead && c.rec.PendingCompaction != nil {
				c.update(func(rec *Record) { rec.PendingCompaction = nil })
			}
			c.setStatus(func() { c.lastErr = "compaction requires a running harness" })
			c.releaseHeld()
			return false
		}
		if c.proc == nil && req.triggerPath == retiredSummaryTriggerPath {
			// A restart-restored retired handoff rotates processless: no start
			// loaded the summary routes, so resolve them before the ladder.
			c.loadCompactionSummary(compactionConfigGen.Load())
		}
		hasDelta := true
		if req.lead == nil {
			_, _, hasDelta = c.ringPostCutState()
		}
		if req.lead == nil && req.auto && !req.nativeReconcile && !req.crossing && !c.aboveCompactHard() && !c.compactHardForce &&
			!req.forceRotate && !req.promptRefresh && req.target == nil && !pendingAccountSwitch && !pinnedAccountSwitch && !hasDelta && req.hint == "" {
			c.compactPending = nil
			c.compactCommand = false
			c.publishCompaction(false)
			c.releaseHeld()
			return false
		}
		c.compactPending = nil
		c.notifyLeadBusy()
		c.turnDaemonInternal = true
		if pendingAccountSwitch || pinnedAccountSwitch {
			if !c.rec.Lead && !req.resume && !pinnedAccountSwitch {
				// Worker finished natural turn-end compaction with resume=false:
				// retire the process and commit the pending account slot before
				// going idle so the next wake spawns with the new slot's env (D6).
				if err := c.retireAndCommitPendingSlot(); err != nil {
					req.err = err
					c.setStatus(func() { c.lastErr = "account slot switch: " + err.Error() })
				}
				c.releaseHeld()
				return false
			}
			// Block c.proc reuse even in native compaction mode by routing
			// through rotateExternalSession (retire -> commit slot -> respawn).
			req.rotate = true
		}
		c.compactResume, c.compactCommand = req.resume, true
		c.compactResumeInternal = req.resume && req.internal
		trigger := wslive.TriggerManual
		if req.auto {
			trigger = wslive.TriggerAuto
		}
		c.compactOrigin = trigger
		_, acceptsSummary := c.proc.(leadSummaryCompactor)
		if !acceptsSummary && req.target == nil && req.lead == nil && c.wsManagedCompaction() {
			// A fresh session installs static instructions once and keeps prior
			// recovery messages out of the harness's retained native history.
			req.rotate = true
		}
		if (req.lead != nil || req.rotate) && (!acceptsSummary || pendingAccountSwitch || pinnedAccountSwitch) {
			rotated, err := c.rotateExternalSession(req, trigger)
			if c.deferCompactRotation(req, err) {
				return true
			}
			if checkout, ok := releasedInput(err); ok {
				req.err = err
				c.compactOrigin = ""
				c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
				c.dropReleasedInput("compaction", checkout)
				c.releaseHeld()
				return false
			}
			if err != nil {
				req.err = err
				c.compactCommand = false
				c.stopCompactWatchdog()
				if c.compacting {
					c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
					c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
				} else {
					c.compactResume, c.compactResumeInternal, c.compactOrigin = false, false, ""
					c.publishCompaction(false)
				}
				c.setStatus(func() { c.lastErr = "compaction: " + err.Error() })
				c.releaseHeld()
				return false
			}
			if rotated {
				// CompactEnd already ran synchronously inside rotateExternalSession;
				// fall through so compactResume opens the continuation turn now.
				goto postCompact
			}
		}
		cmd := wsinbox.Command{Name: "compact"}
		// The compaction starts with its command, behind the last release
		// check: a refused one leaves no started compaction to unwind.
		err := c.sendStandalonePrompt(false, func() error {
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: trigger})
			// A hint reaches only an in-process compactor (Werk); a native
			// harness /compact command carries none.
			hc, hinted := c.proc.(hintCompactor)
			hinted = hinted && req.hint != ""
			if req.lead == nil && !hinted {
				return c.runCommand(cmd)
			}
			var err error
			if hinted {
				err = hc.compactWithHint(req.lead, req.hint)
			} else if p, ok := c.proc.(leadSummaryCompactor); ok {
				err = p.compactWithSummary(req.lead)
			} else {
				return errors.New("lead summary requires a running builtin lead")
			}
			if err == nil {
				c.armCompactWatchdog()
			}
			return err
		})
		if checkout, ok := releasedInput(err); ok {
			req.err = err
			c.compactOrigin = ""
			c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
			if !c.rec.Lead && c.rec.PendingCompaction != nil {
				c.update(func(rec *Record) { rec.PendingCompaction = nil })
			}
			c.dropReleasedInput("compaction", checkout)
			c.releaseHeld()
			return false
		}
		if err != nil {
			c.compactCommand = false
			c.stopCompactWatchdog()
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
			req.err = err
			if !c.rec.Lead && c.rec.PendingCompaction != nil {
				c.update(func(rec *Record) { rec.PendingCompaction = nil })
			}
			c.setStatus(func() { c.lastErr = "compaction: " + err.Error() })
			c.releaseHeld()
			return false
		}
		if !c.rec.Lead && !c.r.durableProcess(c.rec.Backend) && c.compactResume {
			if c.compacting || c.compactCommand {
				c.persistWorkerPendingCompaction(compactStageRunning, c.seq)
			} else {
				c.persistWorkerPendingCompaction(compactStageCompleted, 0)
			}
		}
		return true
	}
postCompact:
	if c.compactResume && c.compactNote != "" {
		if c.proc == nil && c.rec.PendingCompaction != nil {
			if err := c.startProcess(); err != nil {
				if c.deferCompactRotation(&compactRequest{resume: c.compactResume}, err) {
					return true
				}
				if errors.Is(err, errDurableStopping) || errors.Is(err, errExecNotBound) {
					// Held with the resume intact: BindExecJobs signals the inbox.
					return true
				}
				c.compactResume, c.compactResumeInternal = false, false
				c.clearPendingCompactionResume()
				var refused *admissionRefusal
				if errors.As(err, &refused) {
					c.refuseStart(refused)
					if dead := c.r.deadBindingRefusal(c.record(), refused.checkout); dead != nil {
						c.closeDeadAfterRefusal(dead)
					}
					return true
				}
				c.setStatus(func() { c.lastErr, c.wakeRefused = "resume after compaction: "+err.Error(), false })
				return false
			}
			c.setStatus(func() { c.wakeRefused = false })
		}
	}
	if c.compactResume && c.compactNote != "" && c.proc != nil {
		if c.r.durableProcess(c.rec.Backend) {
			return c.compactDurableContinue()
		}
		note := c.compactionContinuationNote()
		text := strings.TrimSpace(note) + "\n\nContinue the work that was pending."
		if !c.rec.Lead {
			text += "\n\n" + wscompact.WorkerConvergenceDirective(c.compactTurnRotations, compactTurnRotationCap)
		}
		if c.rec.Lead {
			text = c.appendAmbient(text, c.rec.WhiteboardOnly)
		}
		c.compactResume = false
		if err := c.sendStandalonePrompt(!c.compactResumeInternal, func() error { return c.proc.Send(text) }); err != nil {
			c.compactResumeInternal = false
			c.clearPendingCompactionResume()
			if checkout, ok := releasedInput(err); ok {
				c.dropReleasedInput("continuation after compaction", checkout)
				c.releaseHeld()
				return false
			}
			c.setStatus(func() { c.lastErr = err.Error() })
			c.releaseHeld()
			return false
		}
		c.submittedRemoteMail(c.rec.Mail...)
		c.update(func(rec *Record) { rec.Mail = nil })
		c.clearPendingNote()
		c.compactInternalTurn, c.compactResumeInternal = c.compactResumeInternal, false
		c.turnDaemonInternal = true
		if c.rec.PendingCompaction != nil {
			c.update(func(rec *Record) { rec.PendingCompaction = nil })
		}
		c.markIdleCompactionContinuationTurn()
		c.beginTurn(false)
		return true
	}
	// A restart marker restores context on the next real input (compactInput).
	// It alone is no work to resume, even when mailbox mail has not yet
	// been claimed. Explicit compaction continuations run above.
	return false
}

func (c *conv) aboveCompactHard() bool {
	return c.compactUsageFresh && c.compactTokens >= c.compactHard.Point(c.compactWindow)
}

// stageHardCompaction runs before settlement so a worker's report can wait
// through a compaction and its continuation. Dispatch still waits for idle.
func (c *conv) stageHardCompaction(resume, internal bool) {
	c.refreshCompaction()
	if c.quitting || c.replaying || c.compacting || c.compactCommand || c.leverC != nil ||
		!c.aboveCompactHard() || c.compactHardHandled {
		return
	}
	if c.compactPending != nil {
		c.compactPending.crossing = true
		if c.compactPending.promptRefresh && c.compactHardForce {
			c.compactPending.resume = true
		}
		return
	}
	if c.compactHardIssued {
		return
	}
	if why := c.compactionBudgetError(); why != "" {
		c.compactHardHandled = true
		c.compactContinueAtIdle, c.compactResume, c.compactResumeInternal = false, false, false
		c.setStatus(func() { c.lastErr = why })
		c.changed(false)
		return
	}
	c.compactHardIssued, c.compactAdvised, c.compactM1Issued, c.compactM2Issued = true, true, true, true
	c.compactNudge = compactionNudge{}
	if why := c.compactUnsupported(); why != "" {
		c.setStatus(func() { c.lastErr = why })
		if c.compactAdvisoryEnabled && c.compactNote == "" {
			usage := fmt.Sprintf("Context usage is %.0f tokens", c.compactTokens)
			if c.compactWindow > 0 {
				usage += fmt.Sprintf(" (%.0f%%)", c.compactTokens/c.compactWindow*100)
			}
			c.compactNote = fmt.Sprintf("%s. Native compaction is unavailable. %s\n", usage, c.compactionStateInstruction())
		}
		return
	}
	// Only leads auto-resume after a natural-end crossing: workers report
	// their finished turn to their parent and compact without reopening it.
	// A Stage 2 forced interrupt aborted the worker mid-work, so it must
	// resume (its report is held by compactHoldsReport) instead of settling.
	// Explicit ws/compact calls already returned above via c.compactPending != nil.
	resume = (resume && c.rec.Lead) || c.compactHardForce
	triggerPath := "auto_hard_cap"
	if c.compactHardForce {
		triggerPath = "stage2_hard_cap"
	}
	// ws-managed leads and workers rotate from the ring dialog through a
	// separate summarizer; native mode dispatches the harness's own command.
	req := &compactRequest{resume: resume, internal: internal, auto: true, crossing: true, triggerPath: triggerPath}
	if c.wsManagedCompaction() {
		req.rotate = true
	}
	c.compactPending = req
	c.publishCompaction(false)
}

// compactNoShrinkCap bounds consecutive hard-crossing compactions that left
// usage at or above hard, so a compaction that frees nothing cannot loop.
const compactNoShrinkCap = 2

// compactTurnRotationCap bounds consecutive model and automatic compactions within one
// logical turn even when each compaction shrinks context, preventing a task
// that repeatedly re-inflates to hard from looping indefinitely.
const compactTurnRotationCap = 3

// compactionBudgetError admits every self/model request against the same budget.
// Only external input or explicit parent recovery starts another budget.
func (c *conv) compactionBudgetError() string {
	if c.compactTurnRotations < compactTurnRotationCap {
		return ""
	}
	if !c.rec.Lead {
		return fmt.Sprintf("compaction rotation cap reached (%d consecutive compactions); stop exploring and immediately report retained findings and gaps to your parent", compactTurnRotationCap)
	}
	return fmt.Sprintf("auto-compaction paused after %d consecutive compactions; request external recovery or split the task", compactTurnRotationCap)
}

// resetHardOverflow clears every hard-cap latch and Stage 2 counter: usage
// fell below hard, or a fresh session replaced the overflowed one. It never
// resets compactTurnRotations, which spans rotations within a logical turn.
func (c *conv) resetHardOverflow() {
	c.resetZeroToolHardSteer()
	c.compactHardIssued, c.compactHardSteered, c.compactHardHandled, c.compactHardAtStart = false, false, false, false
	c.compactHardBoundaries, c.compactNoShrink = 0, 0
	c.compactHardStepPending = false
	c.compactHardInterrupt, c.compactHardAbort, c.compactHardForce = false, false, false
	c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0
	c.compactFloorCheck = compactionFloorOff
}

// escalateHardOverflow is Stage 2 of hard-cap enforcement. At a tool boundary
// (never mid-tool, never during compaction) a turn that ignored the hard-cap
// steer, or that reached 120% of hard, is interrupted so endTurn can compact
// and resume it. A worker whose harness takes no compaction steer escalates
// on the 120% ceiling alone, leaving the harness's own auto-compaction room.
func (c *conv) escalateHardOverflow() {
	if !c.turn || c.proc == nil || c.quitting || c.replaying || c.wrapHold || c.closed || c.hidden ||
		c.compacting || c.compactCommand || (c.compactPending != nil && !c.compactQueuedForIdle()) || c.compactInternalTurn ||
		c.compactInterruptOwned() || c.compactNoShrink >= compactNoShrinkCap ||
		c.caps != nil && !c.caps.Allows(ItemInterrupt) {
		return
	}
	c.refreshCompaction()
	pendingFallbackRotate := c.compactPending != nil && c.compactPending.forceRotate && !c.compactPending.promptRefresh
	if !pendingFallbackRotate && !c.aboveCompactHard() {
		return
	}
	over := c.compactUsageFresh && c.compactTokens >= c.compactHard.Point(c.compactWindow)*120/100
	trigger := false
	switch {
	case pendingFallbackRotate:
		trigger = true
	case c.compactHardSteered:
		if c.compactHardStepPending {
			c.compactHardStepPending = false
			c.compactHardBoundaries++
		}
		trigger = over || c.compactHardBoundaries >= 3
	case !c.rec.Lead && c.r.lifecycle(c.rec.Backend).NoWorkerCompactionSteer:
		trigger = over
	}
	if !trigger {
		return
	}
	c.executeHardOverflowEscalation(pendingFallbackRotate)
}

// rotateExternalSession executes ws-managed compaction for an external hosted
// lead or ws-mode worker: builds the checkpoint, replaces the holder, and
// records the explicit audit cut before sending any input to the replacement.
func (c *conv) rotateExternalSession(req *compactRequest, trigger string) (bool, error) {
	c.cancelSummaryRotation(errSummarySuperseded)
	rec := c.record()
	var (
		rp  ResolvedProfile
		err error
	)
	if req.target != nil {
		rp = req.target.resolved
	} else {
		rp, err = c.r.resolve(rec.Profile, rec.Root)
		if err != nil {
			return false, fmt.Errorf("resolve profile: %w", err)
		}
	}
	// The actor captures only the drain, the bounded tool evidence and the ring;
	// a pooled summary reads and flattens the full window off the actor.
	audit, drainTimedOut := c.captureRotationEvidence(rec.ReplyID)
	tools := audit.tools
	records := c.readRingRecords()
	hasDelta := c.dir == "" || wscompact.HasPostCutDelta(records) || len(tools.Records) > 0
	priorSummary := c.r.loadPriorCompactionSummary(context.Background(), rec.ReplyID)
	dialogRes := wscompact.BuildRingDialog(records, "ring", rec.WSKey)
	postCutDialog := wscompact.BuildPostCutRingDialog(records, "ring")
	initialPrompt, latestInstruction := "", ""
	ticket := dialogRes.Ticket
	if !rec.Lead {
		initialPrompt, latestInstruction = rec.InitialPrompt, rec.LatestInstruction
		if initialPrompt == "" {
			ringInitial, ringLatest := workerTaskFromRing(records)
			initialPrompt = ringInitial
			if latestInstruction == "" {
				latestInstruction = ringLatest
			}
		}
		if ticket == "" {
			if t := wscompact.TicketRefRE.FindString(latestInstruction); t != "" {
				ticket = t
			} else if t := wscompact.TicketRefRE.FindString(initialPrompt); t != "" {
				ticket = t
			}
		}
	}
	priorCutID := ""
	if audit.window.Compaction != nil {
		priorCutID = audit.window.Compaction.ID
	}
	var summary *wscompact.LeadSummary
	var priorProseSummary *wscompact.LeadSummary
	autoFallback := false
	switch {
	case req.lead != nil:
		var base *wscompact.LeadDraft
		if !hasDelta {
			base = wscompact.DraftFromSummary(priorSummary)
		} else {
			base = wscompact.ProseOnlyDraft(priorSummary)
		}
		summary = req.lead.Overlay(base).Summary()
		if !rec.Lead {
			priorProseSummary = summary
		}
	case !hasDelta:
		if priorSummary != nil {
			summary = priorSummary.Clone()
		} else {
			summary = emptyWorkerSummary()
		}
	default:
		priorProse := wscompact.ProseOnlyDraft(priorSummary)
		priorProseSummary = priorProse.Summary()
		fallbackIn := externalRotationInput{rec: rec, dialog: dialogRes, postCutDialog: postCutDialog}
		summary, autoFallback = rotationFallback(records, rec, rotationFallbackTranscript(fallbackIn, tools), priorProse)
	}
	if summary == nil {
		summary = emptyWorkerSummary()
	}
	in := externalRotationInput{
		rec: rec, rp: rp, dialog: dialogRes, postCutDialog: postCutDialog,
		priorCutID:   priorCutID,
		spanCapture:  &rotationSpanCapture{session: rec.ReplyID, secret: rec.WSKey, ring: records, drainTimedOut: drainTimedOut},
		priorSummary: priorProseSummary, hasDelta: hasDelta, hint: req.hint,
		initialPrompt: initialPrompt, latestInstruction: latestInstruction, ticket: ticket,
		summary: summary, autoFallback: autoFallback,
		state:                c.r.compactionState(rec.ReplyID)(dialogRes.LastCompactAt),
		carryoverUnavailable: wscompact.HasCarryoverUnavailableNote(priorSummary),
	}
	if err := c.startPooledRotation(req, trigger, in); err != nil {
		return false, err
	}
	return c.finishExternalSessionRotation(req, trigger, in)
}

func (c *conv) finishExternalSessionRotation(req *compactRequest, trigger string, in externalRotationInput) (bool, error) {
	rec, rp, dialogRes := in.rec, in.rp, in.dialog
	initialPrompt, latestInstruction, ticket := in.initialPrompt, in.latestInstruction, in.ticket
	summary, autoFallback := in.summary, in.autoFallback
	prose := wscompact.WithCarryoverUnavailableNote(scrubRotationProse(summary), in.carryoverUnavailable)
	// <dialog> is only a safety net for the mechanical fallback (pool disabled
	// or every ladder pass failed): an accepted pass sets summaryPass >= 1, and
	// zero-delta or explicit (req.lead) rotations carry authored/prior prose.
	dialog := ""
	if usedFallback := in.hasDelta && req.lead == nil && in.summaryPass == 0; usedFallback {
		dialog = dialogRes.Dialog
	}
	var rereads string
	effectivePaths := summary.Paths
	if len(summary.Paths) > 0 {
		counts := wsdashboard.CountWorktreeTextLines(rec.Root, summary.Paths, wscompact.RereadLineScanBytes)
		paths := summary.Paths
		if autoFallback {
			// Index only readable text among auto-extracted tool paths.
			readable := make([]string, 0, len(paths))
			for _, p := range paths {
				if _, ok := counts[p]; ok {
					readable = append(readable, p)
				}
			}
			paths = readable
		}
		effectivePaths = paths
		rereads = wscompact.FormatRereadIndex(paths, counts, rec.WSKey)
	}
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{
		Lead:                rec.Lead,
		WorkerRotation:      c.compactTurnRotations + 1,
		WorkerRotationLimit: compactTurnRotationCap,
		Ticket:              ticket,
		Playbook:            dialogRes.Playbook,
		InitialPrompt:       initialPrompt,
		LatestInstruction:   latestInstruction,
		State:               in.state,
		OmitChildren:        rec.Lead && c.r.opts.RestoreBundle != nil,
		LiveStateOnly:       true,
		Prose:               prose,
		Rereads:             rereads,
		Dialog:              dialog,
		OmittedNotice:       wscompact.OmittedNotice(in.omitted),
		Hint:                in.hint,
		Secrets:             []string{rec.WSKey},
	})

	preTokens := int64(math.Round(c.compactTokens))
	at := time.Now()
	if c.r.opts.Now != nil {
		at = c.r.opts.Now()
	}
	cut, err := wsaudit.NewEnvelope(rec.ReplyID, rec.Backend, at, wsaudit.KindCompaction)
	if err != nil {
		err = fmt.Errorf("build compaction audit envelope: %w", err)
		c.failStartedRotation(in.earlyCompactStart, err)
		return false, err
	}
	cut.Subkind, cut.Out = trigger, checkpoint
	cutMeta := map[string]any{"mode": wsconfig.CompactionModeWS, "trigger": trigger}
	if preTokens > 0 {
		cutMeta["pre_tokens"] = preTokens
	}
	if req.triggerPath != "" {
		cutMeta["trigger_path"] = req.triggerPath
	}
	if req.target != nil {
		cutMeta["from_backend"] = rec.Backend
		cutMeta["to_backend"] = req.target.backend
	}
	if trigger == wslive.TriggerAuto {
		cutMeta["turn_rotations"] = c.compactTurnRotations + 1
	}
	if snapMeta, ok := wscompact.EncodeCompactionSummaryMeta(&wscompact.LeadSummary{Prose: prose, Paths: effectivePaths}); ok {
		cutMeta[wsaudit.MetaCompactionSummary] = snapMeta
	}
	prevCutID := in.priorCutID
	if prevCutID == "" {
		prevCutID = in.span.PriorCutID()
	}
	addCutLinkMeta(cutMeta, prevCutID, in.summaryPass, in.omitted)
	cut.Meta = cutMeta

	started := false
	var old Record
	err = c.sendStandalonePrompt(false, func() error {
		if req.target != nil && (c.r.durableProcess(rec.Backend) || c.r.durableProcess(req.target.backend)) {
			// This callback also runs after asynchronous pooled summaries. Hold
			// one admission across retirement, direct startLead and authority
			// transfer; nested durable admissions would deadlock Full Quit.
			release, err := c.r.admitDurableTransition()
			if err != nil {
				return err
			}
			defer release()
		}
		if req.target != nil && c.r.durableProcess(rec.Backend) {
			if err := c.ackInboxClaims(); err != nil {
				return fmt.Errorf("acknowledge switched session input: %w", err)
			}
		}
		started = true
		// A retire-first rotation published its start before retiring the
		// holder; one whose start was undone meanwhile starts again.
		if !in.earlyCompactStart || !c.compacting {
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: trigger})
		}

		// A pooled summary may outlive the old process's first SessionID event.
		old = c.record()
		if err := c.retireCompactionProcess(); err != nil {
			return fmt.Errorf("retire session holder: %w", err)
		}

		if req.target != nil {
			c.r.revokeToken(rec.ReplyID)
		}

		noteBefore := c.compactNote
		var switchState *harnessSwitchState
		if req.target != nil {
			switchState = c.beginHarnessSwitch(req.target)
		}

		// Durable targets use the staged journal ID; external targets launch
		// with an empty native binding. The source stays authoritative on disk
		// until launch and checkpoint commit both succeed.
		// Rotation may spend time retiring the holder. Refresh a global
		// pending choice immediately before consuming it; explicit SwitchNow
		// keeps its admission cursor and commits that choice only on success.
		if req.target == nil && req.targetSlotID == "" && req.triggerPath != "account_slot_2b" {
			c.reconcileAdoptedAccountSlot()
		}
		fresh := c.record()
		if req.target == nil || !c.r.durableProcess(req.target.backend) {
			fresh.SessionID = ""
		}
		fresh.SessionFile = ""
		pendingSlot := ""
		if req.target == nil {
			if req.targetSlotID != "" {
				pendingSlot = wscred.NormalizeAccountSlotID(req.targetSlotID)
			} else if req.triggerPath == "account_slot_2b" {
				pendingSlot = c.pendingAccountSlot()
			} else {
				pendingSlot = c.authenticatedPendingAccountSlot("rotate")
			}
			if pendingSlot != "" {
				if req.triggerPath != "account_slot_2b" {
					if err := c.r.slotTargetAuthPreflight(fresh, pendingSlot); err != nil {
						return fmt.Errorf("account slot rotation target: %w", err)
					}
				}
				fresh.AccountSlotID = storedAccountSlotID(pendingSlot)
				clearPendingAccountSlotIfApplied(&fresh, pendingSlot)
			}
		}
		start := c.startLead
		if !rec.Lead {
			start = c.startWorker
		}
		if err := start(fresh, rp.Definition, false); err != nil {
			if req.target != nil {
				c.r.revokeToken(rec.ReplyID)
			}
			c.rollbackHarnessSwitch(switchState, noteBefore)
			return fmt.Errorf("start fresh session: %w", err)
		}

		if committer, ok := c.proc.(auditCheckpointCommitter); ok {
			id := wsaudit.SourceID{Source: "ws-compact-" + newReportID(), Seq: 1}
			if err := committer.commitAuditCheckpoint(context.Background(), id, cut); err != nil {
				c.compactNote = noteBefore
				retireErr := c.retireCompactionProcess()
				if req.target != nil {
					c.r.revokeToken(rec.ReplyID)
				}
				c.rollbackHarnessSwitch(switchState, noteBefore)
				return errors.Join(fmt.Errorf("commit compaction audit checkpoint: %w", err), retireErr)
			}
		}

		c.compactRotated = true
		c.queueRestore(RestoreCompaction)
		c.appendRestoreInstructions()
		c.compactRotated = false
		if strings.TrimSpace(c.compactNote) != "" {
			c.compactNote += "\n\n" + checkpoint
		} else {
			c.compactNote = checkpoint
		}
		pending := pendingCompactionFromState(c.compactNote, c.compactResume, c.compactResumeInternal, trigger)
		pending.Stage = compactStageCompleted
		if switchState != nil {
			// Commit the switched record before emitting CompactEnd so a WAL/disk
			// persistence failure rolls back and emits CompactFailed instead of
			// publishing a falsely completed compaction.
			if err := c.commitHarnessSwitch(switchState, req.target, pending); err != nil {
				retireErr := c.retireCompactionProcess()
				if req.target != nil {
					c.r.revokeToken(rec.ReplyID)
				}
				c.rollbackHarnessSwitch(switchState, noteBefore)
				return errors.Join(fmt.Errorf("persist switched record: %w", err), retireErr)
			}
		}

		prevPostRotationNoShrink := max(c.compactPostRotationNoShrink, c.compactNoShrink)
		c.compactOrigin = trigger
		c.compactCommand = false
		c.compactRotated = true
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger})
		c.compactRotated = false
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger, CompactionBytes: int64(len(checkpoint))})
		// The replacement session starts with a clean immediate hard-cap slate;
		// if its first fresh usage sample is still >= hard, observeCompaction
		// restores the no-shrink count from compactPostRotationNoShrink. A
		// cross-harness switch moves to a different harness/window, so it never
		// carries the source harness's hard-cap/no-shrink state forward.
		c.resetHardOverflow()
		// A harness switch clears the compaction-mode cache and starts on a new
		// window; it neither arms the floor check nor re-reads the mode here.
		if req.target == nil && c.wsManagedCompaction() {
			c.compactFloorCheck = compactionFloorAwaitDelivery
		}
		if req.target == nil {
			c.compactPostRotationCheck = true
			c.compactPostRotationNoShrink = prevPostRotationNoShrink + 1
		}
		if req.target == nil {
			c.compactTurnRotations++
		}
		c.accountSlotBoundaryPending = false
		c.slot2aVerifyPending = false
		if switchState == nil {
			c.update(func(rec *Record) {
				sends := rec.Sends
				saved := clonePendingCompaction(pending)
				saved.RotatedAfterSends = &sends
				rec.SessionID, rec.SessionFile = "", ""
				if pendingSlot != "" {
					rec.AccountSlotID = storedAccountSlotID(pendingSlot)
					clearPendingAccountSlotIfApplied(rec, pendingSlot)
					rec.advanceAccountSlotStamp(req.slotOverrideRev)
				} else if req.slotOverrideRev > rec.validAccountSlotRev() {
					rec.advanceAccountSlotStamp(req.slotOverrideRev)
				}
				rec.PendingCompaction = saved
				if !rec.Lead && rec.InitialPrompt == "" && initialPrompt != "" {
					rec.InitialPrompt = initialPrompt
					if rec.LatestInstruction == "" && latestInstruction != "" && latestInstruction != initialPrompt {
						rec.LatestInstruction = latestInstruction
					}
				}
			})
			if pendingSlot != "" {
				c.changed(false)
				c.watched()
			}
		}
		return nil
	})
	if err != nil {
		c.failStartedRotation(started || in.earlyCompactStart, err)
		return false, err
	}
	if old.SessionID != "" && old.SessionID != c.record().SessionID {
		c.r.discardRotatedNativeSession(old.ReplyID, old.Backend, old.SessionID, old.AccountSlotID)
	}
	return true, nil
}

// failStartedRotation reports a rotation that failed after its CompactStart
// (in the send callback, or early before a retire-first summary) exactly once.
func (c *conv) failStartedRotation(started bool, err error) {
	if started && c.compacting {
		c.compactCommand = false
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
	}
}

func (c *conv) retireCompactionProcess() error {
	proc := c.proc
	c.setStatus(func() { c.proc = nil })
	c.events = nil
	c.clearProcessMCP()
	c.clearWorkerRejoin()
	if proc != nil {
		// Werk Close joins the loop (including its callbacks) before switch
		// staging can mutate c.rec. Actor-owned events cannot run in this call.
		_ = proc.Close()
		if audited, ok := proc.(interface{ waitForAudit() }); ok {
			audited.waitForAudit()
		}
		c.releaseHolder(proc)
	}
	return c.retireHolder()
}

func (c *conv) compactionStateInstruction() string {
	if c.rec.CompanionRole == companionRoleBody {
		// No ws/compact or agenda tool: the daemon carries companion-body state.
		return ""
	}
	if !c.rec.Lead && c.workerPermissionLevel == PermissionReadOnly {
		return "Put the state needed to resume in your report."
	}
	if c.r != nil && c.compactUnsupported() == "" {
		return "Save resume state with agenda.set (or agenda.clear) before calling ws/compact."
	}
	return "Save the state needed to resume in your agenda."
}

// compactQueuedForIdle reports a compaction request that is only waiting for
// the idle boundary (a mid-turn ws/compact, or one restored after a restart):
// nothing is dispatched or rotating yet, so the open turn is what delays it.
// Hard-cap enforcement must keep working for such a turn; otherwise a long
// tool loop that never ends its turn outgrows the cap unchecked.
func (c *conv) compactQueuedForIdle() bool {
	req := c.compactPending
	return req != nil && !c.compacting && !c.compactCommand
}

// compactionSteerer is an optional narrow interface implemented by a steerer
// that delivers mid-turn compaction guidance directly (including fire-and-forget
// worker nudges on harnesses whose user/mail ItemSteer stays GradeUnsupported).
type compactionSteerer interface {
	steerCompaction(text string) (string, error)
}

func (c *conv) allowsCompactionSteer() bool {
	if c.proc == nil {
		return false
	}
	if !c.rec.Lead && c.r.lifecycle(c.rec.Backend).NoWorkerCompactionSteer {
		return false
	}
	st := controlsFor(c.proc).steer
	if st == nil {
		return false
	}
	if c.caps == nil || c.caps.Allows(ItemSteer) {
		return true
	}
	// A worker backend that keeps ItemSteer=GradeUnsupported (no recoverable
	// user/mail steer) can still deliver fire-and-forget compaction nudges by
	// implementing compactionSteerer while leaving NoWorkerCompactionSteer false.
	_, ok := st.(compactionSteerer)
	return !c.rec.Lead && ok
}

func (c *conv) canSteerCompaction() bool {
	return c.turn && c.proc != nil && !c.quitting && !c.replaying && !c.wrapHold && !c.closed && !c.hidden &&
		!c.compacting && !c.compactCommand && (c.compactPending == nil || c.compactQueuedForIdle()) && !c.compactHardHandled && !c.compactHardIssued && !c.compactInterruptOwned() &&
		c.compactCut.issued == nil && c.allowsCompactionSteer() &&
		// A turn that outlived its checkout's release gets no guidance.
		c.released() == ""
}

// steerCompaction delivers mid-turn compaction guidance. For leads it fires
// only at or above hard (live usage for the first warning and one completed
// tool batch for each subsequent warning). For steer-capable workers it also
// delivers one non-destructive escalating steer per granular pre-hard
// milestone band at tool-call boundaries, without cancelling the running turn.
func (c *conv) steerCompaction(boundary bool) {
	if !c.canSteerCompaction() {
		return
	}
	c.refreshCompaction()
	ctl := controlsFor(c.proc)
	st := ctl.steer
	if st == nil {
		return
	}
	if !c.aboveCompactHard() {
		if boundary && !c.holdsNotices(ctl) {
			c.steerWorkerMilestone(st)
		}
		return
	}
	if c.compactHardSteerID != "" ||
		(c.compactHardSteered && (c.r.lifecycle(c.rec.Backend).SingleHardCompactionSteer ||
			!boundary && !c.canResendZeroToolHardSteer())) {
		return
	}
	hard := c.compactHard.Point(c.compactWindow)
	var text string
	if c.rec.CompanionRole == companionRoleBody {
		// A companion-body session cannot call ws/compact: only ask it to end
		// the turn so the daemon-managed rotation can run.
		text = fmt.Sprintf("Context usage is %s and has passed the hard point of %s. Wrap up and end your turn now so the session can be refreshed.", compactTokenCount(c.compactTokens), compactTokenCount(hard))
	} else if c.compactPending != nil && !c.compactHardSteered {
		// ws/compact is already queued: calling it again changes nothing, only
		// ending the turn lets it run.
		text = fmt.Sprintf("Context usage is %s and has passed the hard point of %s. Your ws/compact request is queued and cannot run while your turn is open: stop calling tools and end your turn now so compaction can run and work can continue.", compactTokenCount(c.compactTokens), compactTokenCount(hard))
	} else if c.compactHardSteered {
		text = fmt.Sprintf("Hard %s, +%.0f%% (%s). End your turn for auto-compaction and continuation.", compactTokenCount(hard), (c.compactTokens/hard-1)*100, compactTokenCount(c.compactTokens))
	} else if !c.rec.Lead {
		text = c.workerHardSteerText(hard)
	} else {
		text = fmt.Sprintf("Context usage is %s and has reached the hard point of %s. %s Wrap up the current step and end your turn so compaction can run and work can continue.", compactTokenCount(c.compactTokens), compactTokenCount(hard), c.compactionStateInstruction())
	}
	id, err, refused := c.deliverCompactionSteer(st, text)
	if refused || err != nil {
		return
	}
	if c.compactHardSteered && !boundary {
		c.compactHardSteerAt = c.r.opts.Now()
		c.compactZeroToolSteers++
		c.compactZeroToolStepPending = false
	}
	if id == "" {
		if !c.compactHardSteered {
			c.compactHardStepPending = false
			c.compactZeroToolStepPending = false
			c.compactHardSteerAt = c.r.opts.Now()
		}
		c.compactHardSteered = true
	} else if !c.compactHardSteered {
		c.compactHardSteerID = id
	}
}

func (c *conv) deliverCompactionSteer(st steerer, text string) (id string, err error, refused bool) {
	// canSteerCompaction's release check is a snapshot; the steer is
	// admitted against it once more, and a refused one is dropped quietly.
	if checkout := c.admitInput(func() {
		if p, ok := c.proc.(durableSteerProcess); ok && c.rec.DurableTurn != nil {
			err = p.submitSteer(c.rec.DurableTurn.ID, durableSteer{ID: newReportID(), Text: text})
		} else if advisory, ok := st.(interface{ steerCompaction(string) (string, error) }); ok {
			id, err = advisory.steerCompaction(text)
		} else {
			err = st.Steer(text)
		}
	}); checkout != "" {
		c.dropReleasedInput("compaction guidance", checkout)
		return "", nil, true
	}
	if errors.Is(err, errCompactionSteerTurnSettled) {
		return "", nil, true
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: steer compaction guidance: %v\n", c.rec.ReplyID, err)
	}
	return id, err, false
}

// steerWorkerMilestone injects one non-destructive mid-turn steer per granular
// pre-hard milestone band at a tool-call boundary for steer-capable workers.
// Backends with SingleHardCompactionSteer still receive each distinct milestone
// band once (never repeated on every tool step) without interrupting the turn.
func (c *conv) steerWorkerMilestone(st steerer) {
	if c.rec.Lead || c.rec.CompanionRole == companionRoleBody || c.compactInternalTurn ||
		c.compactPending != nil || c.compactHardSteered || c.compactHardSteerID != "" || c.compactWorkerSteerID != "" ||
		!c.compactUsageFresh || !c.compactAdvisoryEnabled {
		return
	}
	bandIdx, bands := c.workerCompactionBandIndex(c.compactTokens, c.compactWindow)
	if bandIdx == 0 || bandIdx <= c.compactWorkerBand {
		return
	}
	soft := c.compactAdvisory.Point(c.compactWindow)
	hard := c.compactHard.Point(c.compactWindow)
	text := c.workerMilestoneSteerText(soft, hard, bandIdx, bands)
	id, err, refused := c.deliverCompactionSteer(st, text)
	if refused || err != nil {
		return
	}
	if id == "" {
		c.compactWorkerBand = bandIdx
	} else {
		c.compactWorkerSteerID = id
		c.compactWorkerSteerBand = bandIdx
	}
}

func (c *conv) workerCompactCallHint() string {
	if c.workerPermissionLevel == PermissionReadOnly {
		return "call ws/compact and end your turn (or put resume state in your report)"
	}
	return "save resume state with agenda.set (or agenda.clear) before calling ws/compact, then end your turn"
}

func (c *conv) workerMilestoneSteerText(soft, hard float64, bandIdx int, bands []float64) string {
	cur := compactTokenCount(c.compactTokens)
	softLabel := compactTokenCount(soft)
	hardLabel := "none"
	progress := 0.0
	if !math.IsInf(hard, 0) && !math.IsNaN(hard) && hard > 0 {
		hardLabel = compactTokenCount(hard)
		if hard > soft {
			progress = (bands[bandIdx-1] - soft) / (hard - soft)
		}
	}
	callHint := c.workerCompactCallHint()
	switch {
	case bandIdx == 1:
		return fmt.Sprintf("Context is at ~%s (soft %s, hard %s; checkpoint %d/%d). Continue if you are close to finishing; otherwise, at your judgment, wrap up the current step and %s so the next segment starts clean.", cur, softLabel, hardLabel, bandIdx, len(bands), callHint)
	case progress >= 0.75 || (len(bands) >= 3 && bandIdx == len(bands)):
		return fmt.Sprintf("Context is getting close to the hard cap (~%s / %s; checkpoint %d/%d). Prefer finishing your current atomic edit or check and %s soon.", cur, hardLabel, bandIdx, len(bands), callHint)
	default:
		return fmt.Sprintf("Context has reached ~%s (soft %s, hard %s; checkpoint %d/%d). If you have more than a quick step left, wrap up at the next clean boundary and %s so the next segment starts clean.", cur, softLabel, hardLabel, bandIdx, len(bands), callHint)
	}
}

func (c *conv) workerHardSteerText(hard float64) string {
	cur := compactTokenCount(c.compactTokens)
	hardLabel := compactTokenCount(hard)
	if c.workerPermissionLevel == PermissionReadOnly {
		return fmt.Sprintf("Hard compaction threshold reached (~%s / %s). Put the state needed to resume in your report, or stop exploring and call ws/compact now, then end your turn; automatic forced rotation triggers at 120%%.", cur, hardLabel)
	}
	return fmt.Sprintf("Hard compaction threshold reached (~%s / %s). Stop exploring, save resume state with agenda.set (or agenda.clear), and call ws/compact now, then end your turn; automatic forced rotation triggers at 120%%.", cur, hardLabel)
}

func (c *conv) compactSteerAnswered(reply compactSteerReply) {
	if reply.id == c.compactHardSteerID {
		c.compactHardSteerID = ""
		if reply.refusal == "" {
			if !c.compactHardSteered {
				c.compactHardStepPending = false
				c.compactZeroToolStepPending = false
				c.compactHardSteerAt = c.r.opts.Now()
			}
			c.compactHardSteered = true
		} else {
			c.compactHardSteered = false
		}
	}
	if reply.id == c.compactWorkerSteerID {
		band := c.compactWorkerSteerBand
		c.compactWorkerSteerID, c.compactWorkerSteerBand = "", 0
		if reply.refusal == "" && band > c.compactWorkerBand {
			c.compactWorkerBand = band
		}
	}
	if reply.refusal != "" {
		fmt.Fprintf(c.r.opts.Log, "agent %s: the harness refused compaction guidance: %s\n", c.rec.ReplyID, reply.refusal)
	}
}

func (c *conv) clearCompactionSteerReplies() {
	c.compactHardSteerID = ""
	c.compactWorkerSteerID, c.compactWorkerSteerBand = "", 0
}

func compactTokenCount(tokens float64) string {
	if tokens < 1000 {
		return fmt.Sprintf("%.0f", tokens)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", tokens/1000), ".0") + "k"
}

// workerUsesMidTurnCompactionSteers reports a hosted worker whose backend
// delivers pre-hard compaction milestones as mid-turn steers instead of
// settle-time standalone prompts.
func (c *conv) workerUsesMidTurnCompactionSteers() bool {
	return !c.rec.Lead && c.allowsCompactionSteer()
}

// stageCompactionNudge prepares the note and the levels its delivery covers.
// A jump from below soft still uses the first advisory's wording.
func (c *conv) stageCompactionNudge(hard float64) {
	if c.turnAlarmCheckOnly || c.alarmCheckPending || c.alarmNudgeSuppressed {
		c.compactNudge = compactionNudge{}
		return
	}
	if !c.rec.Lead && (c.compactWorkerBand > 0 || (c.workerUsesMidTurnCompactionSteers() && !c.r.durableProcess(c.rec.Backend))) {
		// Steer-capable external workers receive mid-turn escalating milestone
		// steers during active turns; avoid waking an idle worker with a
		// settle-time standalone prompt. Durable workers (Werk) never send a
		// standalone wake and only prepend the advisory to the next real input
		// when no mid-turn steer already fired.
		c.compactNudge = compactionNudge{}
		return
	}
	soft := c.compactAdvisory.Point(c.compactWindow)
	level := 0
	var point float64
	if c.compactAdvisoryEnabled && c.compactTokens >= soft {
		level, point = 1, soft
		if m1, m2, ok := c.compactMilestones(c.compactWindow); ok {
			switch {
			case c.compactTokens >= m2:
				level, point = 3, m2
			case c.compactTokens >= m1:
				level, point = 2, m1
			}
		}
	}
	if level == 0 || c.compactAdvised && (level == 1 || level == 2 && c.compactM1Issued || level == 3 && c.compactM2Issued) {
		c.compactNudge = compactionNudge{}
		return
	}
	if c.rec.CompanionRole == companionRoleBody {
		// A companion-body session has no ws/compact tool to act on the advisory;
		// its rotation is daemon-managed (hard cap or runtime rotation).
		c.compactNudge = compactionNudge{}
		return
	}
	supported := c.compactUnsupported() == ""
	standalone := supported && !c.r.durableProcess(c.rec.Backend)
	denom := hard
	if !(denom > 0) || math.IsInf(denom, 0) || math.IsNaN(denom) {
		denom = c.compactWindow
	}
	usage := fmt.Sprintf("Context usage is %.0f tokens", c.compactTokens)
	if denom > 0 {
		usage += fmt.Sprintf(" (%.0f%%)", c.compactTokens/denom*100)
	}
	usage += "; "
	if c.compactAdvised {
		usage += fmt.Sprintf("compaction reminder %d/3 (%.0f tokens, hard point %.0f tokens). ", level-1, point, hard)
	} else {
		usage += fmt.Sprintf("advisory point %.0f tokens", soft)
		if denom > 0 {
			usage += fmt.Sprintf(" (%.0f%%)", soft/denom*100)
		}
		usage += ". "
	}
	action := "Write durable state to your agenda before compacting. No summary prose is requested."
	switch {
	case supported && (c.rec.Lead && (c.r.durableProcess(c.rec.Backend) || c.wsManagedLeadCompaction()) || c.workerAcceptsCompactionSummary()):
		action = "Save resume state with agenda.set (or agenda.clear) before calling ws/compact at a safe boundary."
	case supported:
		action = "Save resume state with agenda.set (or agenda.clear) before calling ws/compact at a safe boundary. No summary prose is requested."
	}
	c.compactNudge = compactionNudge{usage + action, level, standalone}
}

func (c *conv) consumeCompactionNudge() {
	if level := c.compactNudge.level; level > 0 {
		c.compactAdvised = true
		c.compactM1Issued = c.compactM1Issued || level >= 2
		c.compactM2Issued = c.compactM2Issued || level >= 3
		c.compactNudge = compactionNudge{}
	}
}

func (c *conv) compactionNudgeReady() bool {
	// A worker may still be waiting for the harness to resume its held turn.
	return !c.turnAlarmCheckOnly && !c.alarmCheckPending && !c.alarmNudgeSuppressed && c.compactNudge.standalone && c.compactUsageFresh && c.proc != nil &&
		!c.compacting && !c.compactCommand && c.compactPending == nil && c.compactNote == "" &&
		(c.rec.Lead || c.bgTasks == 0 && c.bgGraceTimer == nil)
}

func (c *conv) sendCompactionNudge() bool {
	if !c.compactionNudgeReady() {
		return false
	}
	c.releaseHeld()
	if err := c.sendStandalonePrompt(false, func() error { return c.proc.Send(c.compactNudge.text) }); err != nil {
		if checkout, ok := releasedInput(err); ok {
			// A release refused the nudge: nothing was sent, and the
			// process keeps running; the input that waits meets the same
			// refusal in kickInput.
			c.dropReleasedInput("compaction advisory", checkout)
			return false
		}
		// Leave the crossing unconsumed for the next fresh usage sample.
		// Ordinary input, if any, can restart the harness.
		c.setStatus(func() { c.lastErr = "send compaction advisory: " + err.Error() })
		c.stopProcess("")
		return false
	}
	c.noteRegularSoftAdvisoryDelivered()
	c.consumeCompactionNudge()
	c.compactInternalTurn = true
	c.beginTurn(false)
	return true
}

func (c *conv) armCompactWatchdog() {
	c.stopCompactWatchdog()
	if c.r != nil && c.r.opts.Timer != nil {
		c.compactC, c.compactStop = c.r.opts.Timer(c.compactWatchdogTimeout())
	}
}

func (c *conv) stopCompactWatchdog() {
	if c.compactStop != nil {
		c.compactStop()
	}
	c.compactC, c.compactStop = nil, nil
}

func (c *conv) compactTimedOut() {
	c.compactC, c.compactStop = nil, nil
	if !c.compacting && !c.compactCommand {
		return
	}
	teardown := func() {
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "compaction timed out"})
		c.setStatus(func() { c.lastErr = "compaction timed out" })
		c.stopProcess("compaction_timeout")
	}
	teardown()
	c.changed(false)
	c.kick()
	c.releaseHeld()
}

func (c *conv) compactEvent(ev wslive.Event) {
	if ev.Kind != wslive.KindCompact {
		return
	}
	if c.summaryPending != nil {
		c.cancelSummaryRotation(errSummarySuperseded)
		c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
		c.compactOrigin = ""
	}
	completed := false
	defer func() { c.publishCompaction(completed) }()
	switch ev.Phase {
	case wslive.CompactStart:
		if !c.compacting {
			c.notifyLeadBusy()
		}
		// Native auto-compaction may happen inside an ordinary model turn.
		// That turn still owns real input; only a separate compaction turn
		// carries daemon provenance through its eventual settlement.
		if !c.turn || c.compactCommand || c.compactInternalTurn {
			c.turnDaemonInternal = true
		}
		c.onIdleCompactionStart()
		c.stopIdle()
		if !c.compacting {
			c.compactHardAtStart = c.aboveCompactHard() || c.compactHardSteered
		}
		c.compacting = true
		c.clearCompactionSteerReplies()
		c.compactUsageFresh = false
		c.compactNudge = compactionNudge{}
		c.compactAdvised, c.compactM1Issued, c.compactM2Issued, c.compactHardIssued = true, true, true, true
	case wslive.CompactFailed:
		c.compacting, c.compactResume = false, false
		c.compactResumeInternal = false
		c.compactHardAtStart = false
		c.compactOrigin = ""
		if c.rec.PendingCompaction != nil && (c.compactCutResume || !c.rec.Lead && !c.replaying) {
			c.compactCutResume = false
			if !c.quitKeepsRetiredHandoff() {
				c.update(func(rec *Record) { rec.PendingCompaction = nil })
			}
		}
	case wslive.CompactEnd:
		// Duplicate ends carry neither a second note nor another continue turn.
		if !c.compacting {
			return
		}
		c.onIdleCompactionEnd()
		c.compacting = false
		c.passive.clearAdvisory()
		completed = true
		origin := c.compactOrigin
		if origin == "" {
			origin = wslive.CompactOriginNative
		}
		c.setStatus(func() { c.cmpCount++; c.cmpLast = origin })
		reconcile := !c.compactRotated && !c.replaying && c.wsManagedCompaction()
		if reconcile {
			c.reconcileNativeAutoCompaction()
		} else if c.compactPending != nil && c.compactPending.crossing && !c.compactPending.promptRefresh {
			// Native compaction already handled the queued request's crossing.
			c.compactPending = nil
		}
		// A compaction that began at or above hard counts as no-shrink until a
		// later sample drops below hard (disarmCompactionLatches resets it).
		// Only a bounded run of them disarms overflow protection.
		c.compactNoShrink++
		c.compactHardHandled = c.compactNoShrink >= compactNoShrinkCap
		if !c.compactRotated && !reconcile {
			c.compactTurnRotations++
		}
		c.compactHardAtStart = false
		// A stats answer queued before compaction may still carry old tokens.
		// Only the next model turn can produce a fresh post-compaction sample.
		c.compactTokens = 0
		c.compactAwaitTurn = true
		c.compactPrevTokens = 0
		c.compactAdvised, c.compactM1Issued, c.compactM2Issued, c.compactHardIssued, c.compactUsageFresh = false, false, false, false, false
		c.compactWorkerBand, c.compactWorkerSteerID, c.compactWorkerSteerBand = 0, "", 0
		if !c.compactRotated && !reconcile {
			c.queueRestore(RestoreCompaction)
			c.appendRestoreInstructions()
		}
		c.recordDurableCutCheckpoint()
		if !c.compactRotated && !c.replaying && !c.r.durableProcess(c.rec.Backend) && c.authenticatedPendingAccountSlot("compact_end") != "" {
			// Never tear down mid-turn during native auto-compaction; defer the
			// cold-restart commit until endTurn -> compactIdle() (D6).
			c.accountSlotBoundaryPending = true
		}
		if !c.compactRotated && !reconcile && !c.rec.Lead && !c.r.durableProcess(c.rec.Backend) && c.compactResume && !c.replaying && c.rec.PendingCompaction != nil {
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
		}
	}
}

// quitKeepsRetiredHandoff reports a daemon quit during a retire-first summary:
// the persisted retired handoff must survive it so restorePendingCompaction
// finishes the rotation after restart. The runner's quit can reach a summary's
// completion on the loop before letGo marks the conversation quitting.
func (c *conv) quitKeepsRetiredHandoff() bool {
	if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired {
		return false
	}
	if c.quitting {
		return true
	}
	if c.r == nil {
		return false
	}
	select {
	case <-c.r.quit:
		return true
	default:
		return false
	}
}

func (c *conv) appendRestoreInstructions() {
	if static := c.restoreInstructionsText(); static != "" {
		c.compactNoteStatic = static
		c.compactNote += static
	}
}

func (c *conv) restoreInstructionsText() string {
	if c.r.opts.Backends[c.rec.Backend].CompactionProtocol().PromptPersists {
		return ""
	}
	if c.rec.Lead {
		// startLead embeds static instructions; the restore bundle carries context.
		if !c.compactRotated || !c.r.lifecycle(c.rec.Backend).ComposedLeadInstructions {
			return c.leadManual(c.record())
		}
		return ""
	}
	// startWorker re-installs static instructions on every fresh launch.
	if c.compactRotated {
		return ""
	}
	if c.systemPrompt == "" && c.rec.SystemPrompt && c.dir != "" {
		if raw, err := os.ReadFile(filepath.Join(c.dir, systemPromptFile)); err == nil {
			c.systemPrompt = string(raw)
		}
	}
	if c.systemPrompt != "" {
		return c.systemPrompt + "\n"
	}
	return ""
}

func (c *conv) reconcileWorkerCompactionReplay() {
	if c.rec.Lead || c.r.durableProcess(c.rec.Backend) {
		return
	}
	if c.replayCompactFailed {
		c.replayCompactFailed, c.replayCompactEnded = false, false
		c.compacting, c.compactResume, c.compactResumeInternal, c.compactCommand = false, false, false, false
		c.compactOrigin = ""
		if c.rec.PendingCompaction != nil {
			c.update(func(rec *Record) { rec.PendingCompaction = nil })
		}
		return
	}
	if c.replayCompactEnded {
		c.replayCompactEnded = false
		c.compacting, c.compactCommand = false, false
		if c.compactResume {
			c.queueRestore(RestoreCompaction)
			c.appendRestoreInstructions()
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
		}
		return
	}
	if pc := c.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRunning && !c.compacting {
		// Non-quiet replay processed CompactEnd or CompactFailed while c.replaying
		// was true; reconcile disk PendingCompaction with the resulting memory state.
		c.compactCommand = false
		if c.compactResume {
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
		} else {
			c.update(func(rec *Record) { rec.PendingCompaction = nil })
		}
	}
}

// publishCompaction mirrors the compaction state State shows and tells the
// watchers when it changed: a compaction queued, running or ended (active), or
// one completed (completed).
func (c *conv) publishCompaction(completed bool) {
	active := c.compactPending != nil || c.compacting || c.compactCommand
	flipped := false
	c.setStatus(func() {
		if c.cmpActive != active {
			c.cmpActive, flipped = active, true
		}
	})
	if flipped || completed {
		c.watched()
	}
	if flipped {
		// Dashboard rows read Compacting from RAM (SessionMeta), which no
		// file write announces: wake them on the transition itself.
		c.changed(false)
	}
}

// seedCompactions raises the count a restarted runner begins from zero at to
// the one an earlier run's row still holds (a lower one is stale), taking the
// row's latest origin only while this run has completed none itself.
func (c *conv) seedCompactions(n int, origin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n > c.cmpCount {
		c.cmpCount = n
		if c.cmpLast == "" {
			c.cmpLast = origin
		}
	}
}

// seedCompactionWarnings restores held live telemetry without re-emitting
// milestones already reached by the previous runner.
func (c *conv) seedCompactionWarnings(n int) {
	c.setStatus(func() { c.cmpWarn = max(c.cmpWarn, n) })
}

func (c *conv) compactionCount() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cmpCount, c.cmpLast
}

func (c *conv) compactInput(text string) string {
	if !c.compactNudge.standalone && c.compactNudge.text != "" {
		text = c.compactNudge.text + "\n\n" + text
	}
	if c.compactNote != "" {
		text = strings.TrimSpace(c.renderPendingNote(c.compactNote)) + "\n\n" + text
		// Resolve identities once over the entire delivered recovery payload, after
		// every section's byte budget. Unread delivery/acknowledgement is untouched.
		text = new(wscompact.MailProjection).Project(text)
	}
	return text
}

func (c *conv) compactionFallbackRestoreNote() string {
	state := "Fresh session state is available through the lead-only ws workflow_state tool."
	if !c.rec.Lead {
		state = c.workerStateRecoveryHint()
	}
	return fmt.Sprintf("<ws-restore cause=\"compaction\">\nYour ws session key is `%s`. Context was compacted. %s Keep using this same key.\n</ws-restore>\n", wscompact.EscapeFramingCloseTags(c.rec.WSKey), state)
}

func (c *conv) queueRestore(cause RestoreCause) {
	c.compactNoteStatic = ""
	c.pendingCompactionBytes, c.deliveredCompactionBytes = 0, 0
	marker := compactionRestoreMarker
	if cause == RestoreRestart {
		marker = restartRestoreMarker
	}
	if c.r == nil || c.r.opts.RestoreBundle == nil {
		if cause == RestoreCompaction {
			c.compactNote = c.compactionFallbackRestoreNote()
		}
		return
	}
	c.compactNote = marker
}

// Continuations deliver all held mail, rather than the bounded evidence preview.
// Callers consume Mail only after send acceptance or durable input commit.
func (c *conv) compactionContinuationNote() string {
	note := c.renderPendingNote(c.compactNote)
	if mails := c.record().Mail; len(mails) > 0 {
		held := "<held-mail>\n" + wscompact.EscapeFramingCloseTags(strings.Join(c.mailLegend(mails, nil), "\n\n")) + "\n</held-mail>"
		note = insertBeforeRestoreClose(note, held)
	}
	note = new(wscompact.MailProjection).Project(note)
	c.measurePendingCompactionNote(c.compactNote, note)
	return note
}
