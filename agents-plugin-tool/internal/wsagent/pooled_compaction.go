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
	pooledSummaryResponseStartBudget = 30 * time.Second
	pooledSummaryInferenceBudget     = 600 * time.Second
	errSummarySuperseded             = fmt.Errorf("compaction summary superseded: %w", context.Canceled)
	errSummaryInterrupted            = fmt.Errorf("compaction summary interrupted: %w", context.Canceled)
)

func summaryStageSize(stage SupervisorStage) string {
	if size := wsconfig.NormalizedTier(stage.Size); size != "" {
		return size
	}
	return "medium"
}

type summaryTargetKey struct{ harness, ceiling string }
type compactionSummaryCache struct {
	wired         bool
	selfSupported map[string]bool
	loaded        bool
	gen           uint64
	mode          map[string]bool
	targets       map[summaryTargetKey]AcquireSpec
	tiers         map[summaryTargetKey]string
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
	cache := compactionSummaryCache{selfSupported: map[string]bool{}, loaded: true, gen: gen, mode: map[string]bool{}, targets: map[summaryTargetKey]AcquireSpec{}, tiers: map[summaryTargetKey]string{}}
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
	if cache.wired {
		for _, h := range harnesses {
			cache.selfSupported[h] = w.Pool.SupportsHarness(TierRuntimeHarness(h))
		}
	}
	if anyPooled && cache.wired {
		cfg := c.r.supervisorConfig(c.record())
		leadHarness := c.r.RootLeadHarness(c.r.holderCaller(c.record()))
		resolve := c.r.summaryTargetResolver(cfg, leadHarness)
		for _, h := range harnesses {
			for _, ceiling := range []string{"", "small", "medium", "large", "xlarge"} {
				spec, tier, ok := resolve(h, ceiling)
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
	snapshot.selfSupported = maps.Clone(cache.selfSupported)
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
	return c.summaryCache.mode[c.rec.Backend] && c.summaryCache.wired && (primary || c.summaryCache.selfSupported[h])
}

func (c *conv) summarySelfTuple(req *compactRequest, prompt string) AcquireSpec {
	backend, model, effort, provider := c.rec.Backend, c.rec.Model, c.rec.Effort, c.rec.Provider
	if req.target != nil {
		backend, model, effort, provider = req.target.backend, req.target.model, req.target.effort, req.target.provider
	}
	harness := strings.TrimSpace(TierRuntimeHarness(strings.TrimSpace(backend)))
	return AcquireSpec{Harness: harness, Model: strings.TrimSpace(model), Effort: strings.TrimSpace(effort),
		Provider: strings.TrimSpace(provider), AccountSlotID: strings.TrimSpace(c.summaryAccountSlot(req, harness)),
		Mode: PureOneShot, SystemPrompt: prompt}
}

func (c *conv) summaryAccountSlot(req *compactRequest, routedHarness string) string {
	// Non-slot harnesses must use the same empty slot for primary and self.
	if !wscred.SupportedSlotHarness(routedHarness) {
		return ""
	}
	destination := c.rec.Backend
	if req.target != nil {
		destination = req.target.backend
	}
	if req.target != nil || routedHarness != destination {
		harness := routedHarness
		if c.r.opts.AccountSlots != nil && wscred.SupportedSlotHarness(harness) {
			slot, _ := c.r.effectiveHarnessSlotTarget(harness)
			if slot == "" {
				slot = c.r.opts.AccountSlots.ActiveSlot(harness).ID
			}
			return wscred.NormalizeAccountSlotID(slot)
		}
		return ""
	}
	if req.targetSlotID != "" {
		return wscred.NormalizeAccountSlotID(req.targetSlotID)
	}
	if pending := c.pendingAccountSlot(); pending != "" {
		return wscred.NormalizeAccountSlotID(pending)
	}
	return wscred.NormalizeAccountSlotID(c.rec.AccountSlotID)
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

// summaryPrompt only formats the captured inputs; reread contents are not
// included. Project after budgets so mail references always have a survivor.
func (c *conv) summaryPrompt(in externalRotationInput, retainPercent int) string {
	task, state, transcript, held := summaryPromptFields(in, retainPercent)
	var priorSnap *wscompact.SummarySnapshot
	if in.priorSummary != nil {
		priorSnap = wscompact.SnapshotFromSummary(&wscompact.LeadSummary{Prose: in.priorSummary.Prose}, in.rec.WSKey)
	}
	return wscompact.SummaryInput(struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary,omitempty"`
		Task         string                     `json:"task"`
		State        string                     `json:"state"`
		HeldMail     string                     `json:"held_mail"`
		RereadPaths  []string                   `json:"reread_paths"`
	}{priorSnap, task, state, held, []string{}}, transcript)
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
	// Reserve framing overhead from the single overall summary budget.
	budget := wscompact.MaxSummaryBytes - 2048
	for i := range summary.Prose {
		summary.Prose[i] = wscompact.BoundedText(wscompact.EscapeFramingCloseTags(wscompact.Scrub(summary.Prose[i])), budget)
		budget -= len(summary.Prose[i])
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
	clean := func(text string) string {
		return wscompact.BoundedText(wscompact.EscapeFramingCloseTags(wscompact.Scrub(text)), wscompact.MaxSummaryBytes-2048)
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
			if len(text) > wscompact.MaxSummaryBytes-2048 {
				reason = "truncated"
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
					reason = "truncated"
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
	if len(encoded) > wscompact.MaxSummaryBytes {
		budget := wscompact.MaxSummaryBytes / 2
		for _, field := range wscompact.ProseFields() {
			if text, ok := fields[field.Key].(string); ok {
				fields[field.Key] = wscompact.BoundedText(text, budget)
				budget -= len(fields[field.Key].(string))
			}
		}
		encoded, _ = json.Marshal(fields)
		if len(encoded) > wscompact.MaxSummaryBytes {
			fields = map[string]any{"residual_details": clean(raw[:min(len(raw), wscompact.MaxSummaryBytes/8)])}
			encoded, _ = json.Marshal(fields)
		}
		reason = "truncated"
	}
	return encoded, reason, true
}

type externalRotationInput struct {
	rec                                      Record
	rp                                       ResolvedProfile
	dialog                                   wscompact.RingDialogResult
	postCutDialog                            wscompact.RingDialogResult
	failedTools                              []wscompact.ToolEvidence
	summaryTranscript                        *wscompact.Transcript
	summaryState, heldMail                   string
	priorSummary                             *wscompact.LeadSummary
	hasDelta                                 bool
	initialPrompt, latestInstruction, ticket string
	summary                                  *wscompact.LeadSummary
	rereadBudget                             int
	autoFallback                             bool
	state                                    wscompact.CompactionState
}

// startPooledRotation returns a pendingRotation only when an off-loop call was
// started. Unsupported/disabled/explicit-lead-summary/zero-delta paths keep the
// synchronous rotation. The old holder stays live and held until valid reentry.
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
		spec.AccountSlotID = c.summaryAccountSlot(req, spec.Harness)
	}
	w := c.r.compactionSummaryWiring()
	self := c.summarySelfTuple(req, w.Stage.SystemPrompt)
	selfSupported := c.summaryCache.selfSupported[harness]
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
	ctx, cancel := context.WithCancelCause(context.Background())
	p := &pendingRotation{done: make(chan struct{}), cancel: cancel}
	proc, turnEpoch := c.proc, c.summaryTurnEpoch
	c.summaryPending = p
	c.stopCompactWatchdog()
	c.compactCommand = true
	c.syncLoopBusy()
	// Capture loop-owned inputs before starting the attempt chain.
	responseBudget, inferenceBudget := pooledSummaryResponseStartBudget, pooledSummaryInferenceBudget
	c.r.wg.Add(1)
	go func() {
		defer c.r.wg.Done()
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
		var primary, fallback *AcquireSpec
		if primaryAvailable {
			primary = &spec
		}
		skip := ""
		switch {
		case self.Harness == "":
			skip = "no_self_tuple"
		case !selfSupported:
			skip = "unsupported_harness"
		default:
			fallback = &self
		}
		result := runSummaryLadder(ctx, summaryLadder{
			Primary: primary, Self: fallback, SkipSelfReason: skip, RetrySelfOnFailure: true,
			Prior: in.priorSummary, Log: log,
			Render: func(percent int) string { return c.summaryPrompt(in, percent) },
			Attempt: func(ctx context.Context, target AcquireSpec, prompt, role string) (string, error) {
				return w.Pool.Execute(ctx, EphemeralRequest{
					Acquire: target, Prompt: prompt, ResponseSchema: append(json.RawMessage(nil), w.Stage.Schema...),
					ResponseStartTimeout: responseBudget, InferenceTimeout: inferenceBudget,
					Attribution: EphemeralAttribution{Role: role, Tier: summaryTier, Session: in.rec.ReplyID},
				})
			},
		})
		summary, accepted, outcome := result.Summary, result.Accepted, result.Outcome
		if !c.do(func() {
			if c.summaryPending != p {
				log("outcome", "aborted")
				return
			}
			c.summaryPending = nil
			select {
			case <-c.r.quit:
				log("outcome", "aborted")
				p.abortRotation()
				return
			default:
			}
			if ctx.Err() != nil || c.closed || c.quitting || c.proc != proc || c.summaryTurnEpoch != turnEpoch {
				log("outcome", "aborted")
				c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
				c.compactOrigin = ""
				p.abortRotation()
				c.releaseHeld()
				return
			}
			if accepted && summary != nil {
				in.summary = mergePooledWorkerSummary(summary, req.lead, in.summary)
			}
			log("outcome", outcome)
			rotated, err := c.finishExternalSessionRotation(req, trigger, in)
			if err == nil && !rotated {
				err = errors.New("session rotation did not complete")
			}
			if err != nil {
				c.compactCommand = false
			}
			c.finishAlarmCompactionBoundary()
			p.finish(err, true)
			if p.err == nil {
				c.kick()
			}
			c.releaseHeld()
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

// The pool key supplies the canonical tuple; prompt and mode do not identify it.
func summaryTupleKey(spec AcquireSpec) ephemeralSlotKey {
	key := slotKeyFor(spec)
	key.mode, key.systemPrompt = 0, ""
	return key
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
		c.compactCommand, c.compactResume, c.compactResumeInternal = false, false, false
		c.compactOrigin = ""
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
		if !c.rec.Lead && c.rec.PendingCompaction != nil {
			c.update(func(rec *Record) { rec.PendingCompaction = nil })
		}
		c.releaseHeld()
		c.publishCompaction(false)
		return err
	})
	return true
}

// summaryTargetResolver shares tier selection between compaction and import.
// Resolve configuration once per refresh, not once per harness and ceiling.
func (r *Runner) summaryTargetResolver(cfg wsconfig.Options, leadHarness string) func(string, string) (AcquireSpec, string, bool) {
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
		routed, err := graph.Resolve(CompactionSummaryRole+":"+summaryStageSize(w.Stage), harness, leadHarness)
		if err != nil {
			return AcquireSpec{}, "", false
		}
		capped := capSummaryRoute(routed, ceiling)
		binding, err := bindings.Routed(capped)
		if err != nil || !w.Pool.SupportsHarness(TierRuntimeHarness(capped.Harness)) {
			return AcquireSpec{}, "", false
		}
		return AcquireSpec{Harness: TierRuntimeHarness(capped.Harness), Model: binding.Model, Effort: binding.Effort, Provider: binding.Provider, Mode: PureOneShot, SystemPrompt: w.Stage.SystemPrompt}, capped.Rank(), true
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
