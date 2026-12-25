package wsagent

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"math"
	"sync/atomic"
	"time"
)

// compactionConfigGen is bumped in memory whenever config.tune writes or resets
// a compaction key so running conversations re-resolve thresholds lazily at the
// next threshold check without file polling or watchers.
var compactionConfigGen atomic.Uint64

// NotifyCompactionConfigChanged signals running conversations to re-resolve
// compaction thresholds on their next threshold check.
func NotifyCompactionConfigChanged() {
	compactionConfigGen.Add(1)
	wakePiCompactionLoops()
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
	c.compactMilestoneDeferred = false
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

// leadLikeCompaction reports conversations that follow lead compaction
// policy: real leads and the public persistent board sidecar. Private-router
// board workers (boardRoute set) retain worker policy. It never flips
// rec.Lead, so worker restore, natural-end and read-only semantics stay.
func (c *conv) leadLikeCompaction() bool {
	if c.rec.Lead {
		return true
	}
	rec := c.record()
	return rec.isBoardSidecar() && c.boardRoute.Load() == nil
}

func (c *conv) wsManagedLeadCompaction() bool {
	return c.leadLikeCompaction() && !c.r.durableProcess(c.rec.Backend) && c.leadCompactionMode(c.record()) == wsconfig.CompactionModeWS
}

// wsManagedWorkerCompaction reports a non-durable hosted worker whose effective
// compaction.worker_mode is ws: it compacts by ws-managed session rotation.
func (c *conv) wsManagedWorkerCompaction() bool {
	return !c.leadLikeCompaction() && !c.r.durableProcess(c.rec.Backend) && c.workerCompactionMode(c.record()) == wsconfig.CompactionModeWS
}

func (c *conv) wsManagedCompaction() bool {
	return c.wsManagedLeadCompaction() || c.wsManagedWorkerCompaction()
}

// workerAcceptsCompactionSummary reports a hosted worker (external ws-managed
// or durable Werk) whose effective compaction.worker_mode is ws and therefore
// accepts summary + reread on ws/compact.
func (c *conv) workerAcceptsCompactionSummary() bool {
	if c.leadLikeCompaction() && !c.rec.Lead {
		// Public persistent board sidecar: explicit summaries follow the
		// effective lead_mode, not worker_mode, so mode selection and
		// summary admission agree under divergent lead/worker configs.
		return c.leadCompactionMode(c.record()) == wsconfig.CompactionModeWS
	}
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
	if mode := c.piCompactionMode(rec); mode != "" {
		return mode
	}
	return c.configuredWorkerCompactionMode(rec)
}

func (c *conv) configuredWorkerCompactionMode(rec Record) string {
	c.compactModeMu.Lock()
	defer c.compactModeMu.Unlock()
	gen := compactionConfigGen.Load()
	if c.compactWorkerMode != "" && c.compactWorkerModeGen == gen {
		return c.compactWorkerMode
	}
	var raw string
	if !WorkerCompactionWSOnly(rec.Backend, c.r.opts.Backends) {
		resolver := c.compactionResolver(rec)
		if value, _, err := resolver.Compaction(rec.WSKey, wsconfig.ItemCompactionWorkerMode, rec.Backend); err == nil {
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
	if mode := c.piCompactionMode(rec); mode != "" {
		return mode
	}
	return c.configuredLeadCompactionMode(rec)
}

func (c *conv) configuredLeadCompactionMode(rec Record) string {
	c.compactModeMu.Lock()
	defer c.compactModeMu.Unlock()
	gen := compactionConfigGen.Load()
	if c.compactLeadMode != "" && c.compactModeGen == gen {
		return c.compactLeadMode
	}
	var raw string
	if !LeadCompactionWSOnly(rec.Backend, c.r.opts.Backends) {
		resolver := c.compactionResolver(rec)
		if value, _, err := resolver.Compaction(rec.WSKey, wsconfig.ItemCompactionLeadMode, rec.Backend); err == nil {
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
	leadLike := c.leadLikeCompaction()
	role := "worker"
	if leadLike {
		role = "lead"
	}
	c.compactAdvisoryEnabled = true
	if leadLike && p.AdvisoryEnabled != "" {
		v, err := r.Get(c.rec.WSKey, p.AdvisoryEnabled)
		c.compactAdvisoryEnabled = err == nil && v.Value != "false"
	}
	for _, slot := range []struct {
		name string
		to   *wsconfig.Threshold
	}{{"advisory", &c.compactAdvisory}, {"hard", &c.compactHard}} {
		key := "compaction." + role + "_" + slot.name
		v, _, err := r.Compaction(c.rec.WSKey, key, c.rec.Backend)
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
	if ev.Kind == wslive.KindReset && !c.replaying {
		c.advanceCompactionEpochForReset(ev.ResetSeq)
	}
	if ev.Kind == wslive.KindTurnStart {
		c.compactUsageFresh, c.compactAwaitTurn = false, false
		c.compactFailHold = false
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
