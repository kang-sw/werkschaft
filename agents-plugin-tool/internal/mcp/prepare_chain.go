package mcp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// The steps of the prepare fallback chain, in evaluation order. A candidate's
// Step is the first step that produced its binding.
const (
	PrepareStepSmall        = wsconfig.PrepareTierRole + ":small"
	PrepareStepMedium       = wsconfig.PrepareTierRole + ":medium"
	PrepareStepCallerSmall  = "@caller.small"
	PrepareStepCallerMedium = "@caller.medium"
	PrepareStepCallerSelf   = "caller_self"
)

// ErrNoPrepareCandidate means no step of the prepare chain gave a usable
// binding.
var ErrNoPrepareCandidate = errors.New("prepare: no usable candidate")

// PrepareCandidate is one concrete binding the prepare call may run on. Two
// candidates with the same Backend, Provider, Model, and Effort are the same
// candidate; Step, Bundle, and Trace only say where it came from.
type PrepareCandidate struct {
	Step     string
	Backend  string
	Provider string
	Model    string
	Effort   string
	Bundle   string
	Trace    string
}

type prepareBindingKey struct{ backend, provider, model, effort string }

func (c PrepareCandidate) key() prepareBindingKey {
	return prepareBindingKey{c.Backend, c.Provider, c.Model, c.Effort}
}

// PrepareChainResult is the ordered, deduplicated chain. Each warning is one
// line: "prepare.candidate_skipped step=<step> reason=<reason>: <detail>" or
// "prepare.forbidden_scope key=<key> scope=<scope>: <detail>".
type PrepareChainResult struct {
	Candidates []PrepareCandidate
	Warnings   []string
}

// prepareAdmission checks that a concrete binding may run now and returns it.
type prepareAdmission func(step string, res wsconfig.TierResolution) (wsconfig.AgentTier, error)

// ResolvePrepareChain evaluates the fixed prepare chain: prepare:small,
// prepare:medium, @caller.small, @caller.medium, then callerSelf (the calling
// session's own binding; nil when unknown, such as an external client). Each
// step resolves to a concrete binding first, then a binding an earlier step
// already gave is dropped. A step that is disabled, unset, or unresolvable is
// skipped with a warning; the error is ErrNoPrepareCandidate, and only when no
// step is left. A non-nil resolver also adds a warning for each prepare.*
// value stored at a scope the key does not allow.
//
// This form checks the harness policy and provider setup only.
// Server.ResolvePrepareChain also applies the server's availability checks.
func ResolvePrepareChain(opts wsconfig.Options, resolver *wsconfig.Resolver, sessionKey string, roles []wsconfig.TierRole, backends []map[string]wsagent.BackendRegistration, tierCtx wsconfig.TierContext, callerSelf *PrepareCandidate) (PrepareChainResult, error) {
	graph, graphErr := wsconfig.LoadTierGraph(opts, roles, wsagent.TierHarnesses(backends...))
	tiers := wsagent.NewTierBindingResolver(opts, backends...)
	admit := func(_ string, res wsconfig.TierResolution) (wsconfig.AgentTier, error) {
		binding, err := tiers.Routed(res)
		if err != nil {
			return wsconfig.AgentTier{}, err
		}
		if why := tiers.ProviderGap(binding.Backend, binding.Provider); why != "" {
			return wsconfig.AgentTier{}, errors.New(why)
		}
		return binding, nil
	}
	chain := newPrepareChain(opts, graph, graphErr, tiers, backends, tierCtx, admit)
	return chain.resolve(resolver, sessionKey, callerSelf)
}

// ResolvePrepareChain is the package function for sessionKey, with this
// server's playbook roles, backends, and layered config, and with the checks
// agent.spawn applies to a resolved tier (resolvedTierBinding).
func (s *Server) ResolvePrepareChain(sessionKey string, tierCtx wsconfig.TierContext, callerSelf *PrepareCandidate) (PrepareChainResult, error) {
	opts := s.sessionConfigOptions(sessionKey)
	backends := s.agentBackends()
	graph, graphErr := s.tierGraph(opts)
	tiers := wsagent.NewTierBindingResolver(opts, backends...)
	admit := func(step string, res wsconfig.TierResolution) (wsconfig.AgentTier, error) {
		_, binding, err := s.resolvedTierBinding(step, res, tiers)
		return binding, err
	}
	resolver := s.sessionResolver(sessionKey, builtinConfigDefaults())
	chain := newPrepareChain(opts, graph, graphErr, tiers, backends, tierCtx, admit)
	return chain.resolve(&resolver, sessionKey, callerSelf)
}

type prepareChain struct {
	opts     wsconfig.Options
	graph    *wsconfig.TierGraph
	graphErr error
	tiers    *wsagent.TierBindingResolver
	known    []string
	caller   string // blank for a caller without a known harness
	walkCtx  wsconfig.TierContext
	admit    prepareAdmission

	result PrepareChainResult
	seen   map[prepareBindingKey]bool
}

func newPrepareChain(opts wsconfig.Options, graph *wsconfig.TierGraph, graphErr error, tiers *wsagent.TierBindingResolver, backends []map[string]wsagent.BackendRegistration, tierCtx wsconfig.TierContext, admit prepareAdmission) *prepareChain {
	caller := strings.ToLower(strings.TrimSpace(tierCtx.CallerHarness))
	tierCtx.CallerHarness = caller
	if caller == "" {
		// The placeholder keeps the walk symbolic, as resolveAgentTierIn does.
		tierCtx.CallerHarness = "<caller>"
	}
	return &prepareChain{
		opts: opts, graph: graph, graphErr: graphErr, tiers: tiers,
		known: wsagent.TierSelectableHarnesses(backends...), caller: caller, walkCtx: tierCtx,
		admit: admit, seen: map[prepareBindingKey]bool{},
	}
}

func (c *prepareChain) resolve(resolver *wsconfig.Resolver, sessionKey string, callerSelf *PrepareCandidate) (PrepareChainResult, error) {
	for _, step := range []struct {
		name string
		walk func() (wsconfig.TierResolution, error)
	}{
		{PrepareStepSmall, func() (wsconfig.TierResolution, error) {
			return c.graph.ResolveNodeIn(wsconfig.PrepareTierRole, "small", c.walkCtx)
		}},
		{PrepareStepMedium, func() (wsconfig.TierResolution, error) {
			return c.graph.ResolveNodeIn(wsconfig.PrepareTierRole, "medium", c.walkCtx)
		}},
		{PrepareStepCallerSmall, func() (wsconfig.TierResolution, error) {
			return c.graph.ResolveDynamicIn("@caller", "small", c.walkCtx)
		}},
		{PrepareStepCallerMedium, func() (wsconfig.TierResolution, error) {
			return c.graph.ResolveDynamicIn("@caller", "medium", c.walkCtx)
		}},
	} {
		if c.graphErr != nil {
			c.skip(step.name, c.graphErr)
			continue
		}
		res, err := step.walk()
		if err != nil {
			c.skip(step.name, err)
			continue
		}
		binding, err := c.bind(step.name, res)
		if err != nil {
			c.skip(step.name, err)
			continue
		}
		c.add(step.name, res.Bundle, res.Trace(), binding)
	}
	c.addCallerSelf(callerSelf)

	if resolver != nil {
		for _, key := range []string{wsconfig.ItemPrepareMode, wsconfig.ItemPrepareTimeoutSec} {
			warnings, err := prepareForbiddenScopeWarnings(resolver, sessionKey, key)
			if err != nil {
				warnings = []string{fmt.Sprintf("prepare.scope_check_failed key=%s: %v", key, err)}
			}
			c.result.Warnings = append(c.result.Warnings, warnings...)
		}
	}
	if len(c.result.Candidates) == 0 {
		return c.result, ErrNoPrepareCandidate
	}
	return c.result, nil
}

// bind turns a walk's terminal into the concrete binding it runs on. A walk
// that fell through to the bare size resolves that size as the bare token
// does, fallback chain included (resolveAgentTierIn); so does any symbolic
// terminal of a caller without a known harness.
func (c *prepareChain) bind(step string, res wsconfig.TierResolution) (wsconfig.AgentTier, error) {
	symbolic := c.caller == "" && (res.CallerFallthrough || strings.HasPrefix(res.Harness, "@"))
	bareSize := res.CallerFallthrough && !res.CallerSink && !c.tiers.RequiresOwnBinding(res.Harness)
	if !symbolic && !bareSize {
		return c.admit(step, res)
	}
	backend, model, effort, _, err := wsconfig.ResolveAgentTierForHarness(c.opts, res.Size, c.caller)
	if err != nil {
		return wsconfig.AgentTier{}, err
	}
	if backend == "" || model == "" {
		return wsconfig.AgentTier{}, fmt.Errorf("tier %q has no backend and model", res.Size)
	}
	// A resolution that carries its own model is admitted as that binding.
	res.Harness, res.Model, res.Effort = backend, model, effort
	return c.admit(step, res)
}

func (c *prepareChain) addCallerSelf(self *PrepareCandidate) {
	if self == nil {
		return
	}
	backend, model := strings.ToLower(strings.TrimSpace(self.Backend)), strings.TrimSpace(self.Model)
	if !slices.Contains(c.known, backend) {
		c.skip(PrepareStepCallerSelf, fmt.Errorf("unknown backend %q", self.Backend))
		return
	}
	if model == "" {
		c.skip(PrepareStepCallerSelf, errors.New("the calling session has no model"))
		return
	}
	binding, err := c.admit(PrepareStepCallerSelf, wsconfig.TierResolution{
		Token: PrepareStepCallerSelf, Harness: backend, Model: model,
		Provider: strings.TrimSpace(self.Provider), Effort: strings.TrimSpace(self.Effort),
	})
	if err != nil {
		c.skip(PrepareStepCallerSelf, err)
		return
	}
	trace := self.Trace
	if trace == "" {
		trace = PrepareStepCallerSelf
	}
	c.add(PrepareStepCallerSelf, self.Bundle, trace, binding)
}

func (c *prepareChain) add(step, bundle, trace string, binding wsconfig.AgentTier) {
	candidate := PrepareCandidate{
		Step: step, Backend: binding.Backend, Provider: strings.TrimSpace(binding.Provider),
		Model: strings.TrimSpace(binding.Model), Effort: strings.TrimSpace(binding.Effort),
		Bundle: bundle, Trace: trace,
	}
	if c.seen[candidate.key()] {
		return
	}
	c.seen[candidate.key()] = true
	c.result.Candidates = append(c.result.Candidates, candidate)
}

func (c *prepareChain) skip(step string, err error) {
	reason := "unresolved"
	if errors.Is(err, wsconfig.ErrDisabledHarness) {
		reason = "disabled_harness"
	}
	c.result.Warnings = append(c.result.Warnings, fmt.Sprintf("prepare.candidate_skipped step=%s reason=%s: %v", step, reason, err))
}

// prepareForbiddenScopeWarnings names every scope that stores key without
// being allowed to. Resolver.Get ignores those values.
func prepareForbiddenScopeWarnings(resolver *wsconfig.Resolver, sessionKey, key string) ([]string, error) {
	scopes, err := resolver.ForbiddenOverrideScopes(sessionKey, key)
	if err != nil {
		return nil, err
	}
	var warnings []string
	for _, scope := range scopes {
		warnings = append(warnings, fmt.Sprintf("prepare.forbidden_scope key=%s scope=%s: value ignored; allowed scopes: %s",
			key, scope, strings.Join(allowedScopeEnum(key), ", ")))
	}
	return warnings, nil
}

// ResolvePrepareTimeout reads prepare.timeout_sec, the total budget of one
// prepare call. An unset key is DefaultPrepareTimeout. A stored value that is
// not a whole number of seconds from MinPrepareTimeout to MaxPrepareTimeout is
// reported as a warning and also gives the default. The error is a config read
// failure; the returned duration is the default then too.
func ResolvePrepareTimeout(resolver *wsconfig.Resolver, sessionKey string) (time.Duration, []string, error) {
	if resolver == nil {
		return DefaultPrepareTimeout, nil, nil
	}
	key := wsconfig.ItemPrepareTimeoutSec
	warnings, err := prepareForbiddenScopeWarnings(resolver, sessionKey, key)
	if err != nil {
		return DefaultPrepareTimeout, nil, err
	}
	stored, err := resolver.Get(sessionKey, key)
	if err != nil {
		return DefaultPrepareTimeout, warnings, err
	}
	if stored.Scope == wsconfig.ScopeBuiltin && stored.Value == "" {
		return DefaultPrepareTimeout, warnings, nil
	}
	value, err := prepareTimeoutSecKey.parse(stored.Value)
	seconds, ok := value.(int64)
	if err != nil || !ok {
		warnings = append(warnings, fmt.Sprintf("prepare.invalid_override key=%s scope=%s: %v; using %s", key, stored.Scope, err, DefaultPrepareTimeout))
		return DefaultPrepareTimeout, warnings, nil
	}
	return time.Duration(seconds) * time.Second, warnings, nil
}
