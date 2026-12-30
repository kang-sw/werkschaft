package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
)

var (
	pooledSummaryResponseStartBudget         = 30 * time.Second
	pooledSummaryInferenceBudget             = 600 * time.Second
	retiredSummaryRestartMaxPasses           = 3
	retiredSummaryRestartResponseStartBudget = 30 * time.Second
	retiredSummaryRestartInferenceBudget     = 2 * time.Minute
	retiredSummaryRestartWallClockBudget     = 5 * time.Minute
	errRejectedSummary                       = errors.New(EphemeralErrRejectedSummary)
	errSummarySuperseded                     = fmt.Errorf("compaction summary superseded: %w", context.Canceled)
	errSummaryInterrupted                    = fmt.Errorf("compaction summary interrupted: %w", context.Canceled)
)

// Executor, native/ACP recovery and companion handoffs share a live budget.
// Restart replay has a separate policy even when the limits coincide.
const (
	handoffSummaryResponseStartBudget = 30 * time.Second
	handoffSummaryInferenceBudget     = 2 * time.Minute
	handoffSummaryMaxPasses           = 3
	handoffSummaryWallClockBudget     = 5 * time.Minute

	nativeRecoveryTriggerPath = "native_session_recovery"
	acpRecoveryTriggerPath    = "acp_session_recovery"
)

func summaryStageSize(stage SupervisorStage) string {
	if size := wsconfig.NormalizedTier(stage.Size); size != "" {
		return size
	}
	return "small"
}

type summaryTargetKey struct{ harness, ceiling string }
type compactionSummaryCache struct {
	wired   bool
	loaded  bool
	gen     uint64
	policy  wsconfig.HarnessPolicy
	mode    map[string]bool
	targets map[summaryTargetKey]AcquireSpec
	tiers   map[summaryTargetKey]string
}

// Resolve routes at startup/config refresh, never during the summary call.
// A replacement holder reuses this cache at the same generation.
func (c *conv) loadCompactionSummary(gen uint64) {
	w := c.r.compactionSummaryWiring()
	if !c.summaryStatePrimed && w.PrimeState != nil {
		w.PrimeState(c.rec.WSKey)
		c.summaryStatePrimed = true
	}
	if c.summaryCache.loaded && c.summaryCache.gen == gen {
		return
	}
	cache := compactionSummaryCache{loaded: true, gen: gen, policy: wsconfig.LoadHarnessPolicy(c.r.opts.Config), mode: map[string]bool{}, targets: map[summaryTargetKey]AcquireSpec{}, tiers: map[summaryTargetKey]string{}}
	resolver := c.compactionResolver(c.record())
	harnesses := TierHarnesses(c.r.opts.Backends)
	anyPooled := false
	for _, h := range harnesses {
		v, _, err := resolver.Compaction(c.rec.WSKey, wsconfig.ItemCompactionSummaryMode, h)
		// compaction.summary_mode is deprecated: stored "self" values remain
		// readable, while runtime behavior treats both self and pooled as pooled.
		cache.mode[h] = err == nil && (v.Value == wsconfig.CompactionSummaryPooled || v.Value == wsconfig.CompactionSummarySelf)
		anyPooled = anyPooled || cache.mode[h]
	}
	cache.wired = w.Pool != nil && strings.TrimSpace(w.Stage.SystemPrompt) != "" && len(w.Stage.Schema) > 0
	if anyPooled && cache.wired {
		rec := c.record()
		cfg := c.r.supervisorConfig(rec)
		resolve := c.r.summaryTargetResolver(cfg, c.r.TierContext(c.r.holderCaller(rec)))
		for _, h := range harnesses {
			for _, ceiling := range []string{"", "small", "medium", "large", "xlarge"} {
				spec, tier, ok := resolve(h, primarySummaryCeiling(ceiling))
				if ok {
					cache.targets[summaryTargetKey{h, ceiling}] = spec
					cache.tiers[summaryTargetKey{h, ceiling}] = tier
				}
			}
		}
	}
	c.summaryCache = cache
	// Publish independent immutable maps: actor-owned state stays private.
	snapshot := cache
	snapshot.mode = maps.Clone(cache.mode)
	snapshot.targets = maps.Clone(cache.targets)
	snapshot.tiers = maps.Clone(cache.tiers)
	c.summarySnapshot.Store(&snapshot)
}

func summaryTierCeiling(recorded string) string {
	if strings.TrimSpace(recorded) == "" {
		return ""
	}
	if size := wsconfig.NormalizedTier(recorded); size != "" {
		return size
	}
	return "small"
}

func summaryTierRank(size string) int {
	switch size {
	case "small":
		return 1
	case "medium":
		return 2
	case "large":
		return 3
	case "xlarge":
		return 4
	}
	return 1
}

// primarySummaryCeiling bounds all windows at medium: small sessions keep
// small, and unrecorded or larger tiers never exceed medium.
func primarySummaryCeiling(ceiling string) string {
	if ceiling == "" || summaryTierRank(ceiling) > summaryTierRank("medium") {
		return "medium"
	}
	return ceiling
}

// Keep the routed harness, but bind its bare ceiling directly. Re-entering the
// graph here would let an alias or bundle upgrade the clamped size again.
func capSummaryRoute(route wsconfig.TierResolution, ceiling string) wsconfig.TierResolution {
	if ceiling != "" && summaryTierRank(route.Rank()) > summaryTierRank(ceiling) {
		return wsconfig.TierResolution{Harness: route.Harness, Size: ceiling}
	}
	return route
}

// summaryHarnessPolicy returns the immutable global harness policy captured
// with the current summary route generation. A scalar policy write bumps
// compactionConfigGen, so a loaded stale cache reads the live policy once to
// keep disabled targets fail-closed before refreshCompaction reloads the
// routes. An unloaded cache holds no production routes and keeps its zero
// policy without touching config.
func (c *conv) summaryHarnessPolicy() wsconfig.HarnessPolicy {
	if !c.summaryCache.loaded || c.summaryCache.gen == compactionConfigGen.Load() {
		return c.summaryCache.policy
	}
	return wsconfig.LoadHarnessPolicy(c.r.opts.Config)
}

func summaryPolicyRefuses(policy wsconfig.HarnessPolicy, harnesses ...string) bool {
	for _, harness := range harnesses {
		concrete := concretePolicyHarness(harness)
		if concrete != "" && policy.Check(concrete) != nil {
			return true
		}
	}
	return false
}

func (c *conv) summaryTarget(rec Record, req *compactRequest) (summaryTargetKey, AcquireSpec, bool) {
	h := rec.Backend
	if req != nil && req.target != nil {
		h = req.target.backend
	}
	key := summaryTargetKey{h, summaryTierCeiling(rec.Tier)}
	spec, primary := c.summaryCache.targets[key]
	if !primary || !c.summaryCache.mode[rec.Backend] || !c.summaryCache.wired {
		return key, AcquireSpec{}, false
	}
	return key, spec, true
}

func (c *conv) pooledSummaryEnabledFor(rec Record, req *compactRequest) bool {
	key, spec, ok := c.summaryTarget(rec, req)
	if !ok {
		return false
	}
	return !summaryPolicyRefuses(c.summaryHarnessPolicy(), key.harness, spec.Harness)
}

func (c *conv) pooledSummaryEnabled(req *compactRequest) bool {
	return c.pooledSummaryEnabledFor(c.record(), req)
}

func (c *conv) summaryAccountSlot(req *compactRequest, routedHarness string) string {
	spec := AcquireSpec{Harness: routedHarness}
	c.bindSummaryAccountSlot(req, &spec)
	return spec.AccountSlotID
}

// Pin the summary tuple before leaving the actor. Pending and explicit targets
// are user choices even when their normalized ID matches the current default.
func (c *conv) bindSummaryAccountSlot(req *compactRequest, spec *AcquireSpec) {
	if req.target != nil || spec.Harness != c.rec.Backend {
		c.r.bindActiveSummarySlot(spec)
		return
	}
	if !wscred.SupportedSlotHarness(spec.Harness) {
		return
	}
	slot := req.targetSlotID
	if slot == "" {
		slot = c.pendingAccountSlot()
	}
	if slot != "" {
		spec.AccountSlotID = wscred.NormalizeAccountSlotID(slot)
		spec.implicitDefault = false
		return
	}
	spec.AccountSlotID = wscred.NormalizeAccountSlotID(c.rec.AccountSlotID)
	spec.implicitDefault = spec.AccountSlotID == wscred.DefaultAccountSlotID
}

// Cross-harness summaries, including Werk, inherit the routed
// harness's active slot. Use the in-memory registry snapshot even at revision 0.
func (r *Runner) bindActiveSummarySlot(spec *AcquireSpec) {
	if !wscred.SupportedSlotHarness(spec.Harness) || r.opts.AccountSlots == nil {
		return
	}
	slot, _ := r.effectiveHarnessSlotTarget(spec.Harness)
	if slot == "" {
		slot, _ = r.opts.AccountSlots.ActiveSlotState(spec.Harness)
	}
	spec.AccountSlotID = wscred.NormalizeAccountSlotID(slot)
	spec.implicitDefault = spec.AccountSlotID == wscred.DefaultAccountSlotID
}

// pendingRotation carries completion through callers without blocking the conv
// loop. Callers attach their ordinary post-rotation work on the loop; public API
// methods wait for done only after c.do returns.
type pendingRotation struct {
	done     chan struct{}
	cancel   context.CancelCauseFunc
	err      error
	after    []func(error) error
	abort    []func()
	before   func() error
	executor bool
	recovery bool
	// retired marks a compaction rotation whose holder already retired; only
	// conversation close or daemon quit may still abort it.
	retired bool
	// workflowModeTarget is the accepted apply target this rotation
	// carries, empty for ordinary compactions.
	workflowModeTarget wsflowmode.ModeID
}

func (*pendingRotation) Error() string { return "compaction summary pending" }

func rotationPending(err error) *pendingRotation {
	var p *pendingRotation
	if errors.As(err, &p) {
		return p
	}
	return nil
}

func afterRotation(err error, next func(error) error) error {
	if p := rotationPending(err); p != nil {
		p.after = append(p.after, next)
		return p
	}
	return next(err)
}

func afterSessionRotation(rotated bool, err error, next func(bool, error) error) error {
	if p := rotationPending(err); p != nil {
		return afterRotation(p, func(err error) error { return next(err == nil, err) })
	}
	return next(rotated, err)
}

func awaitRotation(err error) error {
	for p := rotationPending(err); p != nil; p = rotationPending(err) {
		<-p.done
		err = p.err
	}
	return err
}

func (p *pendingRotation) finish(err error, callbacks bool) {
	if callbacks {
		for _, next := range p.after {
			err = afterRotation(err, next)
		}
	}
	p.err = err
	close(p.done)
}

func (p *pendingRotation) abortRotation() {
	for _, abort := range p.abort {
		abort()
	}
	p.finish(context.Canceled, false)
}

func (c *conv) cancelSummaryRotation(cause ...error) {
	if p := c.summaryPending; p != nil {
		reason := context.Canceled
		if len(cause) > 0 {
			reason = cause[0]
		}
		p.cancel(reason)
		// Executor EOF/epoch supersession ends inference but retains its
		// prepared mechanical checkpoint and continuation. Explicit stops
		// still remove it and run abort cleanup. Toggles always abort.
		if p.executor && errors.Is(reason, errSummarySuperseded) {
			return
		}
		c.summaryPending = nil
		p.abortRotation()
	}
}

func parsePooledSummary(raw string, paths []string, prior *wscompact.LeadSummary) (*wscompact.LeadSummary, bool) {
	summary, ok, _ := decodePooledSummary(raw, paths, prior)
	return summary, ok
}

// Only zero-delta folds may use this lenient decoder.
// Return the salvage reason with the decoded reply so classification never
// reparses and rescrubs a model response to reconstruct its diagnostic.
func decodePooledSummary(raw string, paths []string, prior *wscompact.LeadSummary) (*wscompact.LeadSummary, bool, string) {
	normalized, reason, usable := normalizePooledSummary(raw)
	if !usable && (prior == nil || normalized == nil) {
		return nil, false, ""
	}
	draft, _, err := wscompact.ParseLeadSummaryDraft(normalized)
	if err != nil || draft == nil {
		return nil, false, ""
	}
	// Overlay prose only onto prior prose so omitted/null fields preserve prior
	// values, "" explicitly clears, and prior reread paths are never sticky across
	// delta merges.
	summary := draft.Overlay(wscompact.ProseOnlyDraft(prior)).Summary()
	// The model can select only paths the old checkpoint already intended to
	// reread. Generated prose cannot cause file enrichment.
	allowed := make(map[string]bool, len(paths))
	for _, path := range paths {
		allowed[path] = true
	}
	filtered := make([]string, 0, len(summary.Paths))
	for _, path := range summary.Paths {
		if allowed[path] {
			filtered = append(filtered, path)
			delete(allowed, path)
		}
	}
	summary.Paths = filtered
	// Authored continuity prose is never cut; only scrubbing and framing-tag
	// escaping apply. The reply itself is bounded by MaxLeadSummaryBytes.
	for i := range summary.Prose {
		summary.Prose[i] = wscompact.EscapeFramingCloseTags(wscompact.Scrub(summary.Prose[i]))
	}
	return summary, true, reason
}

// normalizePooledSummary is deliberately consumer-local: supervisor and other
// ephemeral callers retain their strict response contracts.
func normalizePooledSummary(raw string) (json.RawMessage, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "empty", false
	}
	// The memory-DoS ceiling rejects an oversized reply whole; authored prose
	// below it is never truncated.
	if len(raw) > wscompact.MaxLeadSummaryBytes {
		return nil, "oversized", false
	}
	clean := func(text string) string {
		return wscompact.EscapeFramingCloseTags(wscompact.Scrub(text))
	}
	fields := map[string]any{}
	reason := ""
	candidate := raw
	if extracted, err := extractJSONReply(raw); err == nil {
		candidate = extracted
	}
	var object map[string]any
	if json.Unmarshal([]byte(candidate), &object) != nil || object == nil {
		// Bare JSON punctuation is an interrupted response, not useful prose.
		if strings.Trim(strings.TrimSpace(raw), `{}[],:"`) == "" {
			return nil, "unusable", false
		}
		fields["residual_details"] = clean(raw)
		reason = "raw_text"
	} else {
		if wrapped, ok := object["summary"].(map[string]any); ok {
			delete(object, "summary")
			for key, value := range wrapped {
				object[key] = value
			}
			reason = "extra_keys"
		}
		for _, field := range wscompact.ProseFields() {
			value, present := object[field.Key]
			if !present {
				continue
			}
			delete(object, field.Key)
			if value == nil {
				continue
			}
			text, ok := value.(string)
			if !ok {
				encoded, _ := json.Marshal(value)
				text = string(encoded)
				reason = "extra_keys"
			}
			fields[field.Key] = clean(text)
		}
		if reread, ok := object["reread"]; ok {
			delete(object, "reread")
			if items, ok := reread.([]any); ok {
				valid := []string{}
				for _, item := range items {
					if path, ok := item.(string); ok && strings.TrimSpace(path) != "" {
						valid = append(valid, path)
					}
				}
				if len(valid) > 12 {
					reason = "reread_capped"
				}
				fields["reread"] = valid
			} else {
				object["reread"] = reread
				reason = "extra_keys"
			}
		}
		if len(object) > 0 {
			extra, _ := json.Marshal(object)
			existing, _ := fields["residual_details"].(string)
			fields["residual_details"] = clean(existing + string(rune(10)) + string(extra))
			reason = "extra_keys"
		}
	}
	usable := false
	for _, field := range wscompact.ProseFields() {
		if _, ok := fields[field.Key].(string); ok {
			usable = true
		}
	}
	if !usable {
		encoded, _ := json.Marshal(fields)
		return encoded, "", false
	}
	encoded, _ := json.Marshal(fields)
	// Scrub/escape and JSON re-encoding can grow an input just under the ceiling;
	// reject rather than cut so the downstream draft parser never sees a partial.
	if len(encoded) > wscompact.MaxLeadSummaryBytes {
		return nil, "oversized", false
	}
	return encoded, reason, true
}

type externalRotationInput struct {
	rec           Record
	rp            ResolvedProfile
	dialog        wscompact.RingDialogResult
	postCutDialog wscompact.RingDialogResult
	// priorCutID is the leading cut the actor's capture saw (prev_cut_id).
	priorCutID string
	// spanCapture is what the actor fixed for the off-actor full-window read;
	// a pooled summary turns it into span before its first pass.
	spanCapture *rotationSpanCapture
	// span is the unified post-cut delta (prior cut output + all audit kinds +
	// ring-only kinds) captured once for the fold.
	span *wscompact.FlatSpan
	// summaryPass counts completed windows only on success. A discarded
	// chain can link the entire delta through omitted instead.
	summaryPass            int
	omitted                *wscompact.OmittedRange
	summaryState, heldMail string
	// hint is the request's raw compactor hint: rendered outside the delta in
	// the final window and in the checkpoint, never trimmed ("" renders nothing).
	hint                                     string
	priorSummary                             *wscompact.LeadSummary
	hasDelta                                 bool
	initialPrompt, latestInstruction, ticket string
	summary                                  *wscompact.LeadSummary
	autoFallback                             bool
	state                                    wscompact.CompactionState
	// carryoverUnavailable keeps wscompact.CarryoverUnavailableNote in the
	// rendered summary even when new prose replaced the prior residual.
	carryoverUnavailable bool
	// earlyCompactStart marks a retire-first rotation that already emitted
	// CompactStart before its holder retired; finishExternalSessionRotation
	// then emits only the matching end (or failure), never a second start.
	earlyCompactStart bool
	// reusedNote is a completed checkpoint's actual body a workflow-mode
	// rotation reuses verbatim (stale instructions stripped); empty for
	// every ordinary rotation.
	reusedNote string
}

// startPooledRotation returns a pendingRotation only when an off-loop call was
// started. Unsupported/disabled/explicit-lead-summary/zero-delta paths keep the
// synchronous rotation, which reads no full audit window. The old holder stays
// live and held until valid reentry.
func (c *conv) startPooledRotation(req *compactRequest, trigger string, in externalRotationInput) error {
	if req.lead != nil && in.rec.Lead || !in.hasDelta {
		return nil
	}
	// Check the initiating and routed concrete harnesses before launching the
	// off-loop rotation; the ephemeral pool retains its final live admission.
	targetKey, spec, ok := c.summaryTarget(in.rec, req)
	if !ok || summaryPolicyRefuses(c.summaryHarnessPolicy(), targetKey.harness, spec.Harness) {
		return nil
	}
	// Supply resolved explicit worker prose to inference; restore supplied fields
	// afterward so a model cannot rewrite or truncate the worker's intent.
	if req.lead != nil {
		in.priorSummary = in.summary.Clone()
	}
	c.bindSummaryAccountSlot(req, &spec)
	w := c.r.compactionSummaryWiring()
	summaryTier := c.summaryCache.tiers[targetKey]
	if summaryTier == "" {
		summaryTier = summaryStageSize(w.Stage)
	}
	c.captureSummaryState(&in)
	reqCopy := *req
	if req.target != nil {
		targetCopy := *req.target
		reqCopy.target = &targetCopy
	}
	req = &reqCopy
	c.cancelSummaryRotation(errSummarySuperseded)
	// Evidence is captured: a compaction rotation retires the old holder before
	// the separate summarizer starts. compactCommand, summaryPending and the held
	// inbox stay set across retire -> summarize -> respawn.
	retired := c.retiresFirst(req)
	if retired {
		// The holder is gone for the whole summarizer window: publish the
		// compaction before retiring it so the session reads as compacting,
		// not stopped. compactEvent cancels a pending summary, so this runs
		// before summaryPending is set below. The phase is published to the
		// live slot only: its recovery write rides the next snapshot write.
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
		c.applyRAM(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: trigger})
		in.earlyCompactStart = true
		if err := c.retireBeforeSummary(req.hint); err != nil {
			c.failEarlyCompactStart(err.Error())
			return err
		}
	}
	// The capture boundary is fixed here, on the actor and after retirement:
	// the off-actor full-window read below sees exactly this compaction's span.
	if in.spanCapture != nil {
		sc := *in.spanCapture
		sc.bound = c.captureRotationBound(in.rec.ReplyID)
		in.spanCapture = &sc
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	p := &pendingRotation{done: make(chan struct{}), cancel: cancel, retired: retired, workflowModeTarget: req.workflowModeTarget, executor: req.target != nil && req.target.sidecar != nil, recovery: recoveryRotation(req)}
	proc, turnEpoch := c.proc, c.summaryTurnEpoch
	c.summaryPending = p
	c.stopCompactWatchdog()
	c.compactCommand = true
	c.syncLoopBusy()
	// Capture loop-owned inputs and budget overrides on the actor before
	// starting the attempt chain.
	responseBudget, inferenceBudget := pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget
	maxPasses := summaryFoldMaxPasses
	if req.triggerPath == retiredSummaryTriggerPath || req.retiredSummary {
		responseBudget = retiredSummaryRestartResponseStartBudget
		inferenceBudget = retiredSummaryRestartInferenceBudget
		maxPasses = retiredSummaryRestartMaxPasses
	}
	foldBudget := summaryFoldBudget(maxPasses, responseBudget, inferenceBudget)
	if req.triggerPath == retiredSummaryTriggerPath || req.retiredSummary {
		foldBudget = min(foldBudget, retiredSummaryRestartWallClockBudget)
	} else if req.target != nil && req.target.sidecar != nil ||
		req.triggerPath == nativeRecoveryTriggerPath || req.triggerPath == acpRecoveryTriggerPath {
		responseBudget, inferenceBudget = handoffSummaryResponseStartBudget, handoffSummaryInferenceBudget
		maxPasses, foldBudget = handoffSummaryMaxPasses, handoffSummaryWallClockBudget
	}
	r := c.r
	restart := req.triggerPath == "account_slot_restart_2b" && req.targetSlotID != "" && r.strictSlotAdmission(in.rec.Backend)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer cancel(nil)
		go func() {
			select {
			case <-c.r.quit:
				cancel(nil)
			case <-c.done:
				cancel(nil)
			case <-ctx.Done():
			}
		}()
		log := func(step, class string) {
			fmt.Fprintf(c.r.opts.Log, "agent %s: compaction summary %s: %s\n", in.rec.ReplyID, step, class)
		}
		// The full-window audit read and flatten run here, off the actor: the
		// session keeps serving send/stop/kick while they run, and only the
		// rotation's own context (close, quit, interrupt) cuts them short.
		if sc := in.spanCapture; sc != nil {
			in.span = c.r.readRotationSpan(ctx, *sc)
			in.spanCapture = nil
		}
		// Expiry of the probe and fold budget still permits deterministic
		// fallback. Only the outer rotation context can abort completion.
		foldCtx, cancelLadder := context.WithTimeout(ctx, foldBudget)
		result := runSummaryFold(foldCtx, summaryFold{
			Pool: w.Pool, Input: externalFoldInput(in), MaxPasses: maxPasses, Log: log, Sleep: w.foldSleep(),
			Explicit: req.lead, Resolved: in.summary, LiveTokens: r.LiveTokens,
			Request: EphemeralRequest{
				Acquire: spec, ResponseSchema: w.Stage.Schema,
				ResponseStartTimeout: responseBudget, InferenceTimeout: inferenceBudget,
				Attribution: EphemeralAttribution{Tier: summaryTier, Session: in.rec.ReplyID},
			},
		})
		cancelLadder()
		source := in.rec
		if restart && ctx.Err() == nil && !r.stopping.Load() {
			req.restartProbe = r.probePendingRestart(ctx, source, req.targetSlotID)
		}
		summary, accepted, outcome := result.Summary, result.Accepted, result.Outcome
		if !c.do(func() {
			if c.summaryPending != p {
				log("outcome", "aborted")
				return
			}
			if p.recovery {
				c.checkInterrupt()
			}
			c.summaryPending = nil
			if restart {
				defer c.publishCompaction(false)
			}
			stopping := (p.retired || restart || p.executor) && !c.closedMirror.Load() && r.stopping.Load()
			select {
			case <-c.r.quit:
				stopping = true
			default:
			}
			if stopping {
				log("outcome", "aborted")
				if restart {
					c.compactCommand = false
				}
				// No CompactFailed without an emitted CompactStart: hold automatic
				// restaging until a later turn boundary or genuine external input.
				c.holdFailedCompaction()
				if in.earlyCompactStart {
					c.failEarlyCompactStart("compaction summary aborted")
				}
				p.abortRotation()
				return
			}
			// A retired holder's own exit, an interrupt, or a new turn epoch cannot
			// resume the retired session: they land on the deterministic fallback
			// prepared before the fold and respawn. Only close or quit aborts.
			superseded := ctx.Err() != nil || c.proc != proc || c.summaryTurnEpoch != turnEpoch
			if restart && (c.restartCanceled(ctx) || c.restartSourceChanged(source)) {
				superseded = true
			}
			executorAbort := p.executor && ctx.Err() != nil && !errors.Is(context.Cause(ctx), errSummarySuperseded)
			if c.closedMirror.Load() || c.quitting || executorAbort || superseded && !p.retired && !p.executor {
				log("outcome", "aborted")
				c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
				c.compactOrigin = ""
				c.holdFailedCompaction()
				if in.earlyCompactStart {
					c.failEarlyCompactStart("compaction summary aborted")
				}
				p.abortRotation()
				if c.refreshHolding() {
					c.watched()
				}
				return
			}
			if accepted && summary != nil && !(p.executor && superseded) {
				in.summary = summary
				in.summaryPass, in.omitted = result.Pass, nil
			} else {
				// Keep the prepared fallback or explicit worker draft. No part
				// of a discarded chain contributes prose to the checkpoint.
				if result.HadRejection {
					in.omitted = in.span.FullRange()
				}
				if superseded {
					outcome = "deterministic_after_retire"
				}
			}
			log("outcome", outcome)
			if p.before != nil {
				if err := p.before(); err != nil {
					c.compactCommand = false
					c.holdFailedCompaction()
					p.finish(err, true)
					return
				}
			}
			rotated, err := c.finishExternalSessionRotation(req, trigger, in)
			if err == nil && !rotated {
				err = errors.New("session rotation did not complete")
			}
			if err != nil {
				c.compactCommand = false
				c.holdFailedCompaction()
				if p.retired {
					if c.quitKeepsRetiredHandoff() || (!c.closedMirror.Load() && errors.Is(err, errRunnerStopping)) {
						c.finishAlarmCompactionBoundary()
						p.abortRotation()
						return
					}
					c.clearRetiredSummaryHandoff()
				}
			}
			c.finishAlarmCompactionBoundary()
			p.finish(err, true)
			if p.err == nil {
				c.kick()
			}
			if c.refreshHolding() {
				c.watched()
			}
			if !c.turn && !c.compacting && !c.compactCommand {
				c.armCompactionSettledIdle()
				c.notifyLeadIdle(c.leadTurnSnapshot(false, true, ""))
			}
		}) {
			log("outcome", "aborted")
		}
	}()
	return p
}

// failEarlyCompactStart ends a retire-first rotation's early CompactStart on
// a path that never reaches finishExternalSessionRotation: one CompactFailed,
// then the cleared command lets cmpActive drop. A daemon quit keeps the
// persisted retired handoff (compactEvent), so a restart still finishes it.
func (c *conv) failEarlyCompactStart(text string) {
	c.compactCommand = false
	c.holdFailedCompaction()
	if c.compacting {
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: text})
	}
	c.publishCompaction(false)
}

// A shutdown must preserve a retire-first summary or a frozen cut at
// any stage, including during native dispatch, so
// restorePendingCompaction finishes the rotation after restart. BeginShutdown
// (r.stopping) or quit can reach a summary's completion on the loop before
// letGo marks the conversation quitting.
func (c *conv) quitKeepsRetiredHandoff() bool {
	if c.closedMirror.Load() {
		return false
	}
	if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired && !c.frozenCut() && pc.Recovery == nil {
		return false
	}
	if c.quitting {
		return true
	}
	if c.r == nil {
		return false
	}
	if c.r.stopping.Load() {
		return true
	}
	select {
	case <-c.r.quit:
		return true
	default:
		return false
	}
}

// pooledSummaryFailureDetail emits only fixed diagnostic codes. Error strings can
// contain credentials or model output, so unknown errors are never copied.
// The fixed codes come from summaryFixedErrorCodes, which also marks them
// permanent for the fold's retry decision.
func pooledSummaryFailureDetail(class string, err error) string {
	if class != "start_failed" && class != "turn_failed" {
		return class
	}
	if code, ok := summaryErrorCode(err); ok {
		return class + " reason=" + code
	}
	reason := "unclassified_error"
	for depth := 0; err != nil && depth < 16; depth++ {
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "deadline_exceeded"
		} else if errors.Is(err, context.Canceled) {
			reason = "canceled"
		}
		err = errors.Unwrap(err)
	}
	return class + " reason=" + reason
}

func pooledSummaryErrorClass(ctx context.Context, err error) string {
	switch {
	case ctx.Err() != nil:
		return "canceled"
	case err == nil:
		return ""
	case errors.Is(err, ErrResponseStartTimeout):
		return "phase1_timeout"
	case errors.Is(err, ErrInferenceTimeout):
		return "phase2_timeout"
	case errors.Is(err, ErrEphemeralStartFailed):
		return "start_failed"
	case errors.Is(err, errRejectedSummary):
		return EphemeralErrRejectedSummary
	case errors.Is(err, ErrInvalidJSONResponse):
		return "invalid_json"
	case errors.Is(err, ErrSchemaViolation):
		return "schema_violation"
	case isCompactionOverflow(err):
		return "context overflow"
	default:
		return "turn_failed"
	}
}

func classifyPooledSummary(ctx context.Context, raw string, err error, paths []string, prior *wscompact.LeadSummary) (*wscompact.LeadSummary, bool, string) {
	if class := pooledSummaryErrorClass(ctx, err); class != "" {
		return nil, false, class
	}
	if summary, accepted, reason := decodePooledSummary(raw, paths, prior); accepted {
		if reason != "" {
			return summary, true, "pooled_salvaged reason=" + reason
		}
		return summary, true, "succeeded"
	}
	return nil, false, EphemeralErrRejectedSummary
}

func (c *conv) deferCompactRotation(req *compactRequest, err error) bool {
	pending := rotationPending(err)
	if pending == nil {
		return false
	}
	afterRotation(pending, func(err error) error {
		if err == nil {
			c.kick()
			return nil
		}
		req.err = err
		c.failWorkflowModeApply(req)
		// Only a queued rotation owns the suppressed worker completion. A
		// process-start slot switch also defers here with just a resume flag.
		// Interim success updates Wait but leaves no terminal LastTurn stamp.
		interrupted := errors.Is(err, errSummaryInterrupted) && !pending.retired &&
			(req.rotate || req.lead != nil) && req.resume && !req.internal &&
			!c.rec.Lead && c.rec.Parent != nil && !c.rec.TurnOpen && c.rec.LastTurn == nil &&
			c.settled.Status == TurnDone && c.settled.mark == c.turnMark
		if interrupted {
			c.compactCutResume = false
		}
		c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
		c.compactOrigin = ""
		// Compacting or not, a failed rotation holds restaging until the next boundary or genuine input.
		c.holdFailedCompaction()
		c.stopCompactWatchdog()
		if checkout, ok := releasedInput(err); ok {
			c.dropReleasedInput("compaction", checkout)
		} else {
			if c.compacting {
				c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
				c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
			}
			c.setStatus(func() { c.lastErr = "compaction: " + err.Error() })
		}
		c.clearDroppedPendingCompaction()
		if interrupted {
			c.settleOrRetry(TurnInterrupted, errSummaryInterrupted.Error(), c.turnMark)
		} else if c.refreshHolding() {
			c.watched()
		}
		c.publishCompaction(false)
		return err
	})
	return true
}

// summaryTargetResolver shares tier selection between compaction and import.
// Each candidate harness resolves bundle-first in base with that harness as
// the caller: base's caller bundle pairs only with base.CallerHarness (the
// record's own backend), so any other candidate resolves @caller
// harness-only, while the root lead side stays base's.
func (r *Runner) summaryTargetResolver(cfg wsconfig.Options, base wsconfig.TierContext) func(string, string) (AcquireSpec, string, bool) {
	unavailable := func(string, string) (AcquireSpec, string, bool) { return AcquireSpec{}, "", false }
	w := r.compactionSummaryWiring()
	if w.Pool == nil {
		return unavailable
	}
	graph, err := r.tierGraph(AgentCaller{Config: cfg})
	if err != nil {
		return unavailable
	}
	bindings := NewTierBindingResolver(cfg, r.opts.Backends)
	return func(harness, ceiling string) (AcquireSpec, string, bool) {
		tierCtx := base
		if harness != base.CallerHarness {
			// Only the record's own backend pairs with its launch bundle.
			tierCtx.CallerHarness, tierCtx.CallerBundle = harness, ""
		}
		routed, err := graph.ResolveIn(CompactionSummaryRole+":"+summaryStageSize(w.Stage), tierCtx)
		if err != nil {
			return AcquireSpec{}, "", false
		}
		route := capSummaryRoute(routed, ceiling)
		binding, err := bindings.Routed(route)
		if err != nil {
			return AcquireSpec{}, "", false
		}
		concrete := TierRuntimeHarness(route.Harness)
		if bindings.CheckHarness(concrete) != nil || !w.Pool.SupportsHarness(concrete) {
			return AcquireSpec{}, "", false
		}
		return AcquireSpec{Harness: concrete, Model: binding.Model, Effort: binding.Effort, Provider: binding.Provider, Mode: PureOneShot, SystemPrompt: w.Stage.SystemPrompt}, route.Rank(), true
	}
}

// mergePooledWorkerSummary retains model coverage of post-cut history while
// explicit worker fields (including clears) and reread paths remain authoritative.
func mergePooledWorkerSummary(generated *wscompact.LeadSummary, explicit *wscompact.LeadDraft, resolved *wscompact.LeadSummary) *wscompact.LeadSummary {
	if explicit == nil {
		return generated
	}
	merged := explicit.Overlay(wscompact.DraftFromSummary(generated)).Summary()
	merged.Paths = append([]string(nil), resolved.Paths...)
	return merged
}
