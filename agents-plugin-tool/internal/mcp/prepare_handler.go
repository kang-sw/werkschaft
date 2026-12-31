package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

const prepareTool = "prepare"

// prepareModeMemoMax bounds the prepare.mode memo of one connection.
const prepareModeMemoMax = 256

// prepareModeMemo is the last resolved prepare.mode of one session and the
// config generation it was read at.
type prepareModeMemo struct {
	mode       string
	generation uint64
}

// prepareMode resolves prepare.mode for sessionKey and remembers it for
// prepareConfiguredListed. An empty key means the connection's own session, as in
// tools/list. An unreadable or unknown value is off, so a config error never
// exposes the tool.
func (s *Server) prepareMode(sessionKey string) string {
	generation := webResearchConfigGeneration.Load()
	mode := s.resolvePrepareMode(sessionKey)
	s.codeCatalog.mu.Lock()
	defer s.codeCatalog.mu.Unlock()
	if s.codeCatalog.prepareModes == nil {
		s.codeCatalog.prepareModes = map[string]prepareModeMemo{}
	}
	key := strings.TrimSpace(sessionKey)
	if _, known := s.codeCatalog.prepareModes[key]; !known && len(s.codeCatalog.prepareModes) >= prepareModeMemoMax {
		clear(s.codeCatalog.prepareModes) // a miss only resolves again
	}
	s.codeCatalog.prepareModes[key] = prepareModeMemo{mode: mode, generation: generation}
	return mode
}

func (s *Server) resolvePrepareMode(sessionKey string) string {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		key = s.connectionSessionKey()
	}
	opts := s.sessionConfigOptions(key)
	if opts.RepoRoot == "" && s.root != "" && s.root != "." {
		opts.RepoRoot = s.root
	}
	adapter := sessionConfigAdapter{s: s.sessions}
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), adapter, adapter)
	resolved, err := resolver.Get(key, wsconfig.ItemPrepareMode)
	if err != nil {
		return PrepareModeOff
	}
	switch mode := strings.ToLower(strings.TrimSpace(resolved.Value)); mode {
	case PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce:
		return mode
	default:
		return PrepareModeOff
	}
}

func (s *Server) prepareEnabled(sessionKey string) bool {
	return s.effectivePrepareMode(sessionKey) != PrepareModeOff
}

func (s *Server) prepareListed(sessionKey string) bool {
	return s.prepareEnabled(sessionKey)
}

// prepareConfiguredListed answers the stored switch from memory for catalog projection,
// which runs on every response. It resolves only on a first read or after a
// config write in this daemon. Capability keys apply live admission afterwards.
func (s *Server) prepareConfiguredListed(sessionKey string) bool {
	s.codeCatalog.mu.RLock()
	memo, ok := s.codeCatalog.prepareModes[strings.TrimSpace(sessionKey)]
	s.codeCatalog.mu.RUnlock()
	if ok && memo.generation == webResearchConfigGeneration.Load() {
		return memo.mode != PrepareModeOff
	}
	return s.prepareMode(sessionKey) != PrepareModeOff
}

// prepareDisabledRefusal refuses configured-off and unavailable prepare calls
// before dispatch side effects, preserving distinct diagnostics for each.
func (s *Server) prepareDisabledRefusal(args map[string]any) string {
	key, _ := args["session_key"].(string)
	configured := s.prepareMode(key)
	if configured == PrepareModeOff {
		return s.prepareDisabledText()
	}
	if strings.TrimSpace(key) == "" {
		key = s.connectionSessionKey()
	}
	entry, found := s.lookupSession(key)
	return s.prepareCapabilityDiagnostic(s.livePrepareEligibilitySnapshot(key, entry, found))
}

func (s *Server) prepareDisabledText() string {
	return fmt.Sprintf("prepare_disabled: %s/prepare is off for this session. A lead can turn it on by setting prepare.mode to shadow with config.tune.", s.runtimeNamespace())
}

// handlePrepare answers a prepare call. Dispatch already refuses it in off
// mode; the check here covers direct callers.
func (s *Server) handlePrepare(ctx context.Context, id json.RawMessage, args map[string]any) response {
	text := func(name string) string {
		value, _ := args[name].(string)
		return strings.TrimSpace(value)
	}
	key := text("session_key")
	if refusal := s.prepareDisabledRefusal(args); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	mode := s.prepareMode(key)
	call := prepareCall{key: key, intent: text("intent"), step: text("step")}
	if call.intent == "" {
		return toolErrorTextResponse(id, "prepare: intent is required")
	}
	if call.key == "" {
		call.key = s.connectionSessionKey()
	}
	call.force, _ = args["force_redeliver"].(bool)
	if mode == PrepareModeEnforce || mode == PrepareModeWarn {
		entry, found := s.lookupSession(call.key)
		snapshot := s.livePrepareEligibilitySnapshot(call.key, entry, found)
		_, diagnostic := s.effectivePrepareModeFor(snapshot, mode)
		if diagnostic != "" {
			call.diagnostics = append(call.diagnostics, diagnostic)
		}
	}
	resp, err := s.runPrepare(ctx, call)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	data, err := json.Marshal(resp)
	return toolTextResponse(id, string(data), err)
}

// prepareCall is one validated prepare call.
type prepareCall struct {
	key, intent, step string
	force             bool
	diagnostics       []string
}

// runPrepare answers one call within its budget, which starts now and covers
// rendering the palette and waiting for the session's previous call and for a
// free Selector lane. A failing or late Selector falls back to the keyword
// rules; only a canceled caller, an unknown session, or a render or storage
// failure is an error.
func (s *Server) runPrepare(ctx context.Context, call prepareCall) (PrepareResponse, error) {
	clock := s.prepareClock
	if clock == nil {
		clock = realPrepareClock{}
	}
	entered := clock.Now()
	caller := s.resolvePrepareCaller(call.key)
	budget, notice := s.prepareBudget(call.key, caller)
	deadline := entered.Add(budget)
	if notice != "" {
		call.diagnostics = append(call.diagnostics, notice)
	}

	palette, err := s.buildPreparePalette(call.key)
	if err != nil {
		return PrepareResponse{}, err
	}
	match := matchPrepareKeywordRules(call.intent, call.step, palette)
	turn, err := s.prepareTurns().acquire(ctx, clock, deadline, call.key)
	if ctxErr := ctx.Err(); ctxErr != nil {
		if turn != nil {
			turn.release(clock.Now())
		}
		return PrepareResponse{}, ctxErr
	}
	var selected PrepareSelectorOutput
	if err == nil {
		defer func() { turn.release(clock.Now()) }()
		ledger, _, loadErr := s.sessions.loadPrepareLedger(call.key)
		if loadErr != nil {
			return PrepareResponse{}, fmt.Errorf("prepare: %w", loadErr)
		}
		history := turn.begin(ledger.Epoch)
		if s.prepareHasSelector() {
			selected, err = s.selectPrepareInLane(ctx, clock, deadline, prepareSelection{
				key: call.key, epoch: ledger.Epoch, intent: call.intent, step: call.step,
				palette: palette, match: match, history: history, caller: caller,
			})
		}
	}
	// A canceled caller never sees the reply, so nothing may count as delivered.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return PrepareResponse{}, ctxErr
	}
	fallback := PrepareFallbackNone
	switch {
	case !s.prepareHasSelector():
		fallback = PrepareFallbackNoPool
	case err != nil:
		fallback = PrepareFallbackExhausted
		s.debugEvent("prepare.fallback", map[string]any{"error": err.Error()})
	}
	if fallback != PrepareFallbackNone {
		selected = deterministicPrepareSelection(call.intent, call.step, palette, match)
	}
	// Only the Selector may ask for a history scan; it is too costly to guess.
	var rationale []PrepareRationaleItem
	if fallback == PrepareFallbackNone && len(selected.RationaleQueries) > 0 {
		items, notices, err := s.queryPrepareRationale(ctx, clock, deadline, call.key, selected.RationaleQueries)
		if err != nil {
			return PrepareResponse{}, err
		}
		rationale = items
		call.diagnostics = append(call.diagnostics, notices...)
	}

	// Resolve the immutable daemon binding before entering the database lock;
	// the callback must never look up sessions or acquire the session store.
	var scratch wsfs.ScratchBinding
	if s.fileWrites != nil {
		scratch = s.fileWrites.Scratch
	}
	namespace := s.runtimeNamespace()
	var resp PrepareResponse
	var deliveredRuleIDs []string
	if _, err := s.sessions.updatePrepareLedger(call.key, func(ledger *PrepareLedger) (err error) {
		resp, err = injectPrepareResponse(ledger, prepareInjection{
			Palette: palette, Selection: selected, Rationale: rationale, FallbackMode: fallback,
			Intent: call.intent, Step: call.step, ForceRedeliver: call.force, Diagnostics: call.diagnostics,
		})
		if err != nil {
			return err
		}
		for _, rule := range resp.RulesVerbatim {
			deliveredRuleIDs = append(deliveredRuleIDs, rule.ID)
		}
		resp, err = spillPrepareResponse(resp, scratch, namespace)
		return err
	}); err != nil {
		return PrepareResponse{}, fmt.Errorf("prepare: %w", err)
	}
	if turn != nil {
		turn.record(resp.Epoch, prepareHistoryEntry(call, selected, resp, deliveredRuleIDs))
	}
	return resp, nil
}

func (s *Server) prepareHasSelector() bool {
	return s.ephemeralPool != nil || s.prepareExecutor != nil
}

// prepareHistoryEntry is what later Selector runs learn about a turn.
func prepareHistoryEntry(call prepareCall, selected PrepareSelectorOutput, resp PrepareResponse, rules []string) string {
	step := call.step
	if step == "" {
		step = selected.CurrentStep
	}
	line := func(text string) string {
		return clipPrepareEncoded(strings.Join(strings.Fields(text), " "), prepareHistoryTurnMaxByte/4)
	}
	return fmt.Sprintf("%s intent=%q step=%q rules=%s tools=%s", resp.IntentStatus, line(call.intent), line(step),
		strings.Join(rules, ","), strings.Join(resp.UnlockedTools, ","))
}

// prepareCaller is what is known about the backend behind a prepare call.
type prepareCaller struct {
	harness   string            // "" when unknown
	self      *PrepareCandidate // nil for a session without a recorded model
	lookupErr error             // set only when it left harness unknown
}

func (s *Server) resolvePrepareCaller(key string) prepareCaller {
	var caller prepareCaller
	rec, ok, err := s.callerRecord(key)
	if err == nil && ok {
		caller.harness = strings.TrimSpace(rec.Backend)
		if caller.harness != "" && strings.TrimSpace(rec.Model) != "" {
			caller.self = &PrepareCandidate{
				Step: PrepareStepCallerSelf, Backend: rec.Backend, Provider: rec.Provider,
				Model: rec.Model, Effort: rec.Effort, Trace: PrepareStepCallerSelf,
			}
		}
	}
	if caller.harness == "" {
		caller.harness = strings.TrimSpace(s.playbookHarness())
	}
	if caller.harness == "" {
		caller.lookupErr = err
	}
	return caller
}

// prepareBudget is the call's total budget: prepare.timeout_sec, lowered to
// stay PrepareClientCapHeadroom under the caller's own tool-call timeout so
// the reply arrives before the client gives up. notice tells the caller when
// it was lowered or when that timeout could not be looked up.
func (s *Server) prepareBudget(key string, caller prepareCaller) (budget time.Duration, notice string) {
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	budget, warnings, err := ResolvePrepareTimeout(&resolver, key)
	if len(warnings) > 0 || err != nil {
		s.debugEvent("prepare.timeout", map[string]any{"warnings": warnings, "error": fmt.Sprint(err)})
	}
	if caller.lookupErr != nil {
		s.debugEvent("prepare.caller_lookup", map[string]any{"error": caller.lookupErr.Error()})
		return budget, fmt.Sprintf("Client MCP tool-call cap unknown: caller lookup failed, so the %s/prepare deadline stays at %s.",
			s.runtimeNamespace(), prepareSeconds(budget))
	}
	limit := s.lifecycleOf(caller.harness).MaxMCPToolTimeout
	if limit <= PrepareClientCapHeadroom || budget <= limit-PrepareClientCapHeadroom {
		return budget, ""
	}
	clamped := limit - PrepareClientCapHeadroom
	return clamped, fmt.Sprintf("Client MCP tool-call cap %s: effective %s/prepare deadline clamped to %s (configured %s).",
		prepareSeconds(limit), s.runtimeNamespace(), prepareSeconds(clamped), prepareSeconds(budget))
}

func prepareSeconds(d time.Duration) string { return fmt.Sprintf("%ds", int64(d/time.Second)) }
