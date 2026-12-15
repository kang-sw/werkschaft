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
	"github.com/kang-sw/devenv/internal/wslive"
)

var (
	pooledSummaryResponseStartBudget         = 30 * time.Second
	pooledSummaryInferenceBudget             = 600 * time.Second
	retiredSummaryRestartMaxPasses           = 2
	retiredSummaryRestartResponseStartBudget = 30 * time.Second
	retiredSummaryRestartInferenceBudget     = 2 * time.Minute
	retiredSummaryRestartWallClockBudget     = 5 * time.Minute
	errSummarySuperseded                     = fmt.Errorf("compaction summary superseded: %w", context.Canceled)
	errSummaryInterrupted                    = fmt.Errorf("compaction summary interrupted: %w", context.Canceled)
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
	mode    map[string]bool
	targets map[summaryTargetKey]AcquireSpec
	tiers   map[summaryTargetKey]string
	// large holds the uncapped compaction-summary:large tuple per harness
	// (ladder Passes 4-5); it shares the primary entries' generation.
	large      map[string]AcquireSpec
	largeTiers map[string]string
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
	cache := compactionSummaryCache{loaded: true, gen: gen, mode: map[string]bool{}, targets: map[summaryTargetKey]AcquireSpec{}, tiers: map[summaryTargetKey]string{}, large: map[string]AcquireSpec{}, largeTiers: map[string]string{}}
	resolver := c.compactionResolver(c.record())
	harnesses := TierHarnesses(c.r.opts.Backends)
	anyPooled := false
	for _, h := range harnesses {
		v, _, err := resolver.Compaction(c.rec.WSKey, wsconfig.ItemCompactionSummaryMode, h, "")
		// compaction.summary_mode is deprecated: stored "self" values remain
		// readable, while runtime behavior treats both self and pooled as pooled.
		cache.mode[h] = err == nil && (v.Value == wsconfig.CompactionSummaryPooled || v.Value == wsconfig.CompactionSummarySelf)
		anyPooled = anyPooled || cache.mode[h]
	}
	cache.wired = w.Pool != nil && strings.TrimSpace(w.Stage.SystemPrompt) != "" && len(w.Stage.Schema) > 0
	if anyPooled && cache.wired {
		cfg := c.r.supervisorConfig(c.record())
		leadHarness := c.r.RootLeadHarness(c.r.holderCaller(c.record()))
		resolve, resolveLarge := c.r.summaryTargetResolvers(cfg, leadHarness)
		for _, h := range harnesses {
			for _, ceiling := range []string{"", "small", "medium", "large", "xlarge"} {
				spec, tier, ok := resolve(h, primarySummaryCeiling(ceiling))
				if ok {
					cache.targets[summaryTargetKey{h, ceiling}] = spec
					cache.tiers[summaryTargetKey{h, ceiling}] = tier
				}
			}
			if spec, tier, ok := resolveLarge(h); ok {
				cache.large[h] = spec
				cache.largeTiers[h] = tier
			}
		}
	}
	c.summaryCache = cache
	// Publish independent immutable maps: actor-owned state stays private.
	snapshot := cache
	snapshot.mode = maps.Clone(cache.mode)
	snapshot.targets = maps.Clone(cache.targets)
	snapshot.tiers = maps.Clone(cache.tiers)
	snapshot.large = maps.Clone(cache.large)
	snapshot.largeTiers = maps.Clone(cache.largeTiers)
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

// primarySummaryCeiling bounds ladder Passes 1-3 at medium: small sessions keep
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

func (c *conv) pooledSummaryEnabled(req *compactRequest) bool {
	h := c.rec.Backend
	if req != nil && req.target != nil {
		h = req.target.backend
	}
	_, primary := c.summaryCache.targets[summaryTargetKey{h, summaryTierCeiling(c.rec.Tier)}]
	_, large := c.summaryCache.large[h]
	return c.summaryCache.mode[c.rec.Backend] && c.summaryCache.wired && (primary || large)
}

func (c *conv) summaryAccountSlot(req *compactRequest, routedHarness string) string {
	spec := AcquireSpec{Harness: routedHarness}
	c.bindSummaryAccountSlot(req, &spec)
	return spec.AccountSlotID
}

// Pin each ladder tuple before leaving the actor. Pending and explicit targets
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

// Cross-harness summaries, including Werk's ladder, inherit the routed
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
	done   chan struct{}
	cancel context.CancelCauseFunc
	err    error
	after  []func(error) error
	abort  []func()
	// retired marks a compaction rotation whose holder already retired; only
	// conversation close or daemon quit may still abort it.
	retired bool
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
		c.summaryPending = nil
		reason := context.Canceled
		if len(cause) > 0 {
			reason = cause[0]
		}
		p.cancel(reason)
		p.abortRotation()
	}
}

// summaryPrompt only formats the captured inputs; it carries no reread paths
// or file contents. Project after budgets so mail references always have a
// survivor.
func (c *conv) summaryPrompt(in externalRotationInput, share int) (string, *wscompact.OmittedRange) {
	return c.summaryPromptWithHint(in, wscompact.HintSection(in.hint, in.rec.WSKey), share)
}

// summaryPromptWithHint renders one pass with a pre-framed hint section. The
// ladder renders the (unbounded, caller-sized) hint once per rotation: its
// scrub is a full regex scan, so repeating it per pass multiplies the cost.
func (c *conv) summaryPromptWithHint(in externalRotationInput, hintSection string, share int) (string, *wscompact.OmittedRange) {
	task, state, transcript, held, omitted := summaryPromptFields(in, share)
	var priorSnap *wscompact.SummarySnapshot
	if in.priorSummary != nil {
		priorSnap = wscompact.SnapshotFromSummary(&wscompact.LeadSummary{Prose: in.priorSummary.Prose}, in.rec.WSKey)
	}
	return wscompact.SummaryInput(struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary,omitempty"`
		Task         string                     `json:"task"`
		State        string                     `json:"state"`
		HeldMail     string                     `json:"held_mail"`
	}{priorSnap, task, state, held}, hintSection, transcript), omitted
}

func parsePooledSummary(raw string, paths []string, prior *wscompact.LeadSummary) (*wscompact.LeadSummary, bool) {
	normalized, _, usable := normalizePooledSummary(raw)
	if !usable && (prior == nil || normalized == nil) {
		return nil, false
	}
	draft, _, err := wscompact.ParseLeadSummaryDraft(normalized)
	if err != nil || draft == nil {
		return nil, false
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
	return summary, true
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
	// ring-only kinds) rendered per ladder pass.
	span *wscompact.FlatSpan
	// summaryPass/omitted describe the accepted ladder pass (0/nil otherwise).
	summaryPass            int
	omitted                *wscompact.OmittedRange
	summaryState, heldMail string
	// hint is the request's raw compactor hint: rendered outside the delta in
	// every pass and in the checkpoint, never trimmed ("" renders nothing).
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
}

// startPooledRotation returns a pendingRotation only when an off-loop call was
// started. Unsupported/disabled/explicit-lead-summary/zero-delta paths keep the
// synchronous rotation, which reads no full audit window. The old holder stays
// live and held until valid reentry.
func (c *conv) startPooledRotation(req *compactRequest, trigger string, in externalRotationInput) error {
	if !c.pooledSummaryEnabled(req) || req.lead != nil && in.rec.Lead || !in.hasDelta {
		return nil
	}
	// Supply resolved explicit worker prose to inference; restore supplied fields
	// afterward so a model cannot rewrite or truncate the worker's intent.
	if req.lead != nil {
		in.priorSummary = in.summary.Clone()
	}
	harness := in.rec.Backend
	if req.target != nil {
		harness = req.target.backend
	}
	targetKey := summaryTargetKey{harness, summaryTierCeiling(in.rec.Tier)}
	spec, primaryAvailable := c.summaryCache.targets[targetKey]
	if primaryAvailable {
		c.bindSummaryAccountSlot(req, &spec)
	}
	largeSpec, largeAvailable := c.summaryCache.large[harness]
	if largeAvailable {
		c.bindSummaryAccountSlot(req, &largeSpec)
	}
	w := c.r.compactionSummaryWiring()
	summaryTier := c.summaryCache.tiers[targetKey]
	if summaryTier == "" {
		summaryTier = summaryStageSize(w.Stage)
	}
	largeTier := c.summaryCache.largeTiers[harness]
	if largeTier == "" {
		largeTier = "large"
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
	p := &pendingRotation{done: make(chan struct{}), cancel: cancel, retired: retired}
	proc, turnEpoch := c.proc, c.summaryTurnEpoch
	c.summaryPending = p
	c.stopCompactWatchdog()
	c.compactCommand = true
	c.syncLoopBusy()
	// Capture loop-owned inputs and budget overrides on the actor before
	// starting the attempt chain.
	responseBudget, inferenceBudget := pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget
	maxPasses := 0
	ladderBudget := summaryLadderBudget(responseBudget, inferenceBudget)
	if req.triggerPath == retiredSummaryTriggerPath {
		responseBudget = retiredSummaryRestartResponseStartBudget
		inferenceBudget = retiredSummaryRestartInferenceBudget
		maxPasses = retiredSummaryRestartMaxPasses
		passBudget := summaryLadderBudget(responseBudget, inferenceBudget)
		if maxPasses > 0 {
			passBudget = summaryLadderBudgetForPasses(maxPasses, responseBudget, inferenceBudget)
		}
		ladderBudget = min(passBudget, retiredSummaryRestartWallClockBudget)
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
		var primary, large *AcquireSpec
		if primaryAvailable {
			primary = &spec
		}
		if largeAvailable {
			large = &largeSpec
		}
		// The ladder-wide budget only bounds the LLM passes. Expiry is not an
		// abort: the rotation below still lands on the deterministic fallback
		// prepared before the ladder; aborts follow the outer ctx only.
		hintSection := wscompact.HintSection(in.hint, in.rec.WSKey)
		ladderCtx, cancelLadder := context.WithTimeout(ctx, ladderBudget)
		result := runSummaryLadder(ladderCtx, summaryLadder{
			Primary: primary, Large: large, MaxPasses: maxPasses,
			Prior: in.priorSummary, Log: log,
			Render: func(share int) (string, *wscompact.OmittedRange) {
				return c.summaryPromptWithHint(in, hintSection, share)
			},
			Attempt: func(ctx context.Context, target AcquireSpec, prompt, role string) (string, error) {
				tier := summaryTier
				if role == summaryRoleLarge {
					tier = largeTier
				}
				return w.Pool.Execute(ctx, EphemeralRequest{
					Acquire: target, Prompt: prompt, ResponseSchema: append(json.RawMessage(nil), w.Stage.Schema...),
					ResponseStartTimeout: responseBudget, InferenceTimeout: inferenceBudget,
					Attribution: EphemeralAttribution{Role: role, Tier: tier, Session: in.rec.ReplyID},
				})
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
			c.summaryPending = nil
			if restart {
				defer c.publishCompaction(false)
			}
			stopping := (p.retired || restart) && !c.closed && r.stopping.Load()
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
			// prepared before the ladder and respawn. Only close or quit aborts.
			superseded := ctx.Err() != nil || c.proc != proc || c.summaryTurnEpoch != turnEpoch
			if restart && (c.restartCanceled(ctx) || c.restartSourceChanged(source)) {
				superseded = true
			}
			if c.closed || c.quitting || superseded && !p.retired {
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
			if accepted && summary != nil {
				in.summary = mergePooledWorkerSummary(summary, req.lead, in.summary)
				in.summaryPass, in.omitted = result.Pass, result.Omitted
			} else if superseded {
				outcome = "deterministic_after_retire"
			}
			log("outcome", outcome)
			rotated, err := c.finishExternalSessionRotation(req, trigger, in)
			if err == nil && !rotated {
				err = errors.New("session rotation did not complete")
			}
			if err != nil {
				c.compactCommand = false
				c.holdFailedCompaction()
				if p.retired {
					if c.quitKeepsRetiredHandoff() || (!c.closed && errors.Is(err, errRunnerStopping)) {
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
				c.armIdle()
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

// quitKeepsRetiredHandoff reports a daemon quit or shutdown during a retire-first
// summary: the persisted retired handoff must survive it so
// restorePendingCompaction finishes the rotation after restart. BeginShutdown
// (r.stopping) or quit can reach a summary's completion on the loop before
// letGo marks the conversation quitting.
func (c *conv) quitKeepsRetiredHandoff() bool {
	if c.closed {
		return false
	}
	if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired {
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
func pooledSummaryFailureDetail(class string, err error) string {
	if class != "start_failed" && class != "turn_failed" {
		return class
	}
	reason := "unclassified_error"
	for depth := 0; err != nil && depth < 16; depth++ {
		switch err.Error() {
		case claudeSlotUnauthenticated, claudeSlotAuthUnreadable,
			claudeSlotAuthCorrupt, claudeSlotHomeUnresolved,
			"account_slot_not_found", "account_slot_unsupported", "slot_unauthenticated":
			return class + " reason=" + err.Error()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "deadline_exceeded"
		} else if errors.Is(err, context.Canceled) {
			reason = "canceled"
		}
		err = errors.Unwrap(err)
	}
	return class + " reason=" + reason
}

func classifyPooledSummary(ctx context.Context, raw string, err error, paths []string, prior *wscompact.LeadSummary) (*wscompact.LeadSummary, bool, string) {
	switch {
	case ctx.Err() != nil:
		return nil, false, "canceled"
	case errors.Is(err, ErrResponseStartTimeout):
		return nil, false, "phase1_timeout"
	case errors.Is(err, ErrInferenceTimeout):
		return nil, false, "phase2_timeout"
	case errors.Is(err, ErrEphemeralStartFailed):
		return nil, false, "start_failed"
	case errors.Is(err, ErrInvalidJSONResponse):
		return nil, false, "invalid_json"
	case errors.Is(err, ErrSchemaViolation):
		return nil, false, "schema_violation"
	case isCompactionOverflow(err):
		return nil, false, "context overflow"
	case err != nil:
		return nil, false, "turn_failed"
	}
	if summary, accepted := parsePooledSummary(raw, paths, prior); accepted {
		_, reason, _ := normalizePooledSummary(raw)
		if reason != "" {
			return summary, true, "pooled_salvaged reason=" + reason
		}
		return summary, true, "succeeded"
	}
	return nil, false, "rejected_summary"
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
func (r *Runner) summaryTargetResolver(cfg wsconfig.Options, leadHarness string) func(string, string) (AcquireSpec, string, bool) {
	primary, _ := r.summaryTargetResolvers(cfg, leadHarness)
	return primary
}

// summaryTargetResolvers resolve configuration once per refresh, not once per
// harness and ceiling. primary(harness, ceiling) is capped at ceiling;
// large(harness) resolves compaction-summary:large without capSummaryRoute
// (ladder Passes 4-5).
func (r *Runner) summaryTargetResolvers(cfg wsconfig.Options, leadHarness string) (primary func(string, string) (AcquireSpec, string, bool), large func(string) (AcquireSpec, string, bool)) {
	primary = func(string, string) (AcquireSpec, string, bool) { return AcquireSpec{}, "", false }
	large = func(string) (AcquireSpec, string, bool) { return AcquireSpec{}, "", false }
	w := r.compactionSummaryWiring()
	if w.Pool == nil {
		return primary, large
	}
	graph, err := r.tierGraph(AgentCaller{Config: cfg})
	if err != nil {
		return primary, large
	}
	bindings := NewTierBindingResolver(cfg, r.opts.Backends)
	bind := func(route wsconfig.TierResolution) (AcquireSpec, string, bool) {
		binding, err := bindings.Routed(route)
		if err != nil || !w.Pool.SupportsHarness(TierRuntimeHarness(route.Harness)) {
			return AcquireSpec{}, "", false
		}
		return AcquireSpec{Harness: TierRuntimeHarness(route.Harness), Model: binding.Model, Effort: binding.Effort, Provider: binding.Provider, Mode: PureOneShot, SystemPrompt: w.Stage.SystemPrompt}, route.Rank(), true
	}
	primary = func(harness, ceiling string) (AcquireSpec, string, bool) {
		routed, err := graph.Resolve(CompactionSummaryRole+":"+summaryStageSize(w.Stage), harness, leadHarness)
		if err != nil {
			return AcquireSpec{}, "", false
		}
		return bind(capSummaryRoute(routed, ceiling))
	}
	large = func(harness string) (AcquireSpec, string, bool) {
		routed, err := graph.Resolve(CompactionSummaryRole+":large", harness, leadHarness)
		if err != nil {
			return AcquireSpec{}, "", false
		}
		return bind(routed)
	}
	return primary, large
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
