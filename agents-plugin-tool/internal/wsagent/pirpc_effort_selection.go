package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Endpoint-aware effort selection state for pi-rpc.
//
// The SDK owns the raw per-model thinking levels (wsThinkingLevels on the
// private host projections) and the actual live level after clamping. Go
// keeps two distinct values per process: the user's requested intent,
// preserved verbatim from StartSpec or a positively acknowledged SetEffort,
// and the live level the SDK actually settled on. Learned constraints in
// piEffortCache are keyed by (provider, endpoint, model); every projection
// handed to a picker is a fresh copy whose Efforts are re-derived from the
// immutable raw levels, so a cache entry expiring after its 7-day TTL
// re-widens the picker on the next read without any inventory rewrite.
// Unresolved endpoints, ambiguous duplicates, and credentialed/template
// endpoint strings retain the unfiltered raw levels instead of guessing a
// cache key. No endpoint value here ever leaves the daemon: ModelChoice
// carries them only in unexported fields and no JSON shape changes.

// piEffortLiveState is the immutable snapshot the mapper publishes for one
// selected model: the resolved cache key (zero when the endpoint cannot be
// resolved), the actual live thinking level, and the raw SDK levels.
type piEffortLiveState struct {
	key       wsmeta.PiEffortKey
	live      string
	available []string
}

// canonicalPiEffortEndpoint mirrors the host sanitizeBaseUrl contract:
// only plain http(s) URLs without credentials, query, fragment, templates,
// or whitespace name an endpoint. The result drops a single trailing
// slash, matching the host.
func canonicalPiEffortEndpoint(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return "", false
		}
	}
	if strings.ContainsAny(trimmed, "{}?#") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	if u.User != nil || u.Host == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", false
	}
	if path := strings.ToLower(u.EscapedPath()); strings.Contains(path, "%7b") || strings.Contains(path, "%7d") {
		return "", false
	}
	return strings.TrimSuffix(u.String(), "/"), true
}

// piChoiceEffortIdentity splits a picker choice into the provider/model
// pair the SDK uses. Picker IDs carry the provider as the first segment
// ("openrouter/meta/muse-ember-1.1"); an explicit Provider wins when set.
func piChoiceEffortIdentity(c ModelChoice) (provider, model string) {
	model = strings.TrimSpace(c.ID)
	provider = strings.TrimSpace(c.Provider)
	if provider != "" {
		return provider, strings.TrimPrefix(model, provider+"/")
	}
	if p, m, found := strings.Cut(model, "/"); found {
		return strings.TrimSpace(p), strings.TrimSpace(m)
	}
	return "", model
}

// piChoiceEffortEndpoint resolves the endpoint a choice's levels are
// scoped to: its own projected baseUrl when present (a present but
// unusable value is an auth/template override and never falls back), else
// — for dynamically discovered OpenRouter choices only — the dedicated
// OpenRouter provider default stamped from the private probe, else
// unresolved. A bundled OpenRouter choice whose host projection omitted
// the endpoint (the host deletes credentialed/ambiguous endpoints)
// never falls back to the provider default.
func piChoiceEffortEndpoint(c ModelChoice) (string, bool) {
	if strings.TrimSpace(c.effortEndpoint) != "" {
		return canonicalPiEffortEndpoint(c.effortEndpoint)
	}
	provider, _ := piChoiceEffortIdentity(c)
	if provider == "openrouter" && c.effortDynamicOpenRouter {
		return canonicalPiEffortEndpoint(c.effortProviderDefault)
	}
	return "", false
}

// piChoiceEndpointDescriptor names a choice's endpoint state for
// duplicate-conflict detection: the resolved endpoint, a present but
// unusable endpoint value, or missing. Missing vs present is a
// conflict, so two duplicates whose endpoints differ in presence (or
// in resolved value) never share a learned-constraint filter.
func piChoiceEndpointDescriptor(c ModelChoice) string {
	if endpoint, ok := piChoiceEffortEndpoint(c); ok {
		return "resolved:" + endpoint
	}
	if own := strings.TrimSpace(c.effortEndpoint); own != "" {
		return "present:" + own
	}
	return "missing"
}

// piChoiceDuplicateConflict reports whether two entries for the same
// model conflict on raw levels (both known and different) or on endpoint
// state (see piChoiceEndpointDescriptor).
func piChoiceDuplicateConflict(a, b ModelChoice) bool {
	if a.rawEffortsKnown && b.rawEffortsKnown &&
		strings.Join(canonicalPiEfforts(a.rawEfforts), ",") != strings.Join(canonicalPiEfforts(b.rawEfforts), ",") {
		return true
	}
	return piChoiceEndpointDescriptor(a) != piChoiceEndpointDescriptor(b)
}

func piChoiceEffortKey(c ModelChoice) (wsmeta.PiEffortKey, bool) {
	provider, model := piChoiceEffortIdentity(c)
	endpoint, ok := piChoiceEffortEndpoint(c)
	if !ok {
		return wsmeta.PiEffortKey{}, false
	}
	return resolvePiEffortKey(wsmeta.PiEffortKey{Provider: provider, Endpoint: endpoint, Model: model})
}

// clonePiModelChoice deep-copies the mutable slices so callers can never
// rewrite a cached choice's raw levels or a handed-out projection.
func clonePiModelChoice(c ModelChoice) ModelChoice {
	if c.Thinking != nil {
		thinking := *c.Thinking
		c.Thinking = &thinking
	}
	c.Efforts = clonePiEffortSlice(c.Efforts)
	c.rawEfforts = clonePiEffortSlice(c.rawEfforts)
	return c
}

var piVersionSuffixPattern = regexp.MustCompile(`-[0-9]+(?:\.[0-9]+)*$`)

// piBundledBaseIndex builds the version-stripped base lookup once for a
// whole bundled listing: OpenRouter slug (provider stripped) -> first
// bundled choice for it that carries both known raw levels and an actual
// thinkingLevelMap from the host projection. Mirroring the host's
// originals.find, the first eligible entry wins.
func piBundledBaseIndex(bundled []ModelChoice) map[string]ModelChoice {
	index := make(map[string]ModelChoice, len(bundled))
	for _, b := range bundled {
		provider, model := piChoiceEffortIdentity(b)
		if provider != "openrouter" || !b.rawEffortsKnown || !b.effortThinkingLevelMapPresent {
			continue
		}
		if _, dup := index[model]; !dup {
			index[model] = b
		}
	}
	return index
}

// piBundledBaseChoiceFromIndex finds the bundled base model for a
// dynamically discovered slug by stripping trailing version suffixes one
// at a time (meta/muse-ember-1.1 -> meta/muse-ember), mirroring the host
// inheritance lookup. Each stripped candidate is one O(1) index probe.
func piBundledBaseChoiceFromIndex(slug string, index map[string]ModelChoice) (ModelChoice, bool) {
	candidate := strings.TrimSpace(slug)
	for piVersionSuffixPattern.MatchString(candidate) {
		candidate = piVersionSuffixPattern.ReplaceAllString(candidate, "")
		if base, ok := index[candidate]; ok {
			return base, true
		}
	}
	return ModelChoice{}, false
}

// piBundledBaseChoice is piBundledBaseChoiceFromIndex over a freshly
// built index; the merge path builds the index once and reuses it.
func piBundledBaseChoice(slug string, bundled []ModelChoice) (ModelChoice, bool) {
	return piBundledBaseChoiceFromIndex(slug, piBundledBaseIndex(bundled))
}

// applyDynamicPiEfforts derives a dynamic OpenRouter choice's raw levels
// the way the host derives the registered model's: inherit the bundled
// base model's levels when the choice is a reasoning model and a
// version-stripped base with an actual thinkingLevelMap exists, default
// through xhigh for new reasoning families, off-only for explicitly
// non-reasoning models, and unknown when the catalog did not say.
// Non-reasoning and unknown choices never inherit.
func applyDynamicPiEfforts(choice *ModelChoice, bundled []ModelChoice) {
	applyDynamicPiEffortsIndexed(choice, piBundledBaseIndex(bundled))
}

// applyDynamicPiEffortsIndexed is applyDynamicPiEfforts against a base
// index built once per merge.
func applyDynamicPiEffortsIndexed(choice *ModelChoice, baseIndex map[string]ModelChoice) {
	if choice.Thinking != nil && *choice.Thinking {
		_, slug := piChoiceEffortIdentity(*choice)
		if base, ok := piBundledBaseChoiceFromIndex(slug, baseIndex); ok {
			choice.rawEfforts = clonePiEffortSlice(base.rawEfforts)
			choice.rawEffortsKnown = true
			choice.Efforts = clonePiEffortSlice(base.rawEfforts)
			return
		}
	}
	switch {
	case choice.Thinking != nil && *choice.Thinking:
		choice.rawEfforts = []string{"off", "minimal", "low", "medium", "high", "xhigh"}
		choice.rawEffortsKnown = true
		choice.Efforts = clonePiEffortSlice(choice.rawEfforts)
	case choice.Thinking != nil && !*choice.Thinking:
		choice.rawEfforts = []string{"off"}
		choice.rawEffortsKnown = true
		choice.Efforts = clonePiEffortSlice(choice.rawEfforts)
	}
}

// stampPiOpenRouterDefault records the dedicated provider default (the
// private probe's wsOpenRouterBaseUrl, itself sanitized) on every
// OpenRouter choice as a carrier value. It is only consulted as an
// endpoint by dynamically discovered choices (see
// piChoiceEffortEndpoint); bundled choices carrying it never fall back
// to it when their own endpoint is missing or unusable.
func stampPiOpenRouterDefault(models []ModelChoice, raw string) {
	endpoint, ok := canonicalPiEffortEndpoint(raw)
	if !ok {
		return
	}
	for i := range models {
		if provider, _ := piChoiceEffortIdentity(models[i]); provider == "openrouter" {
			models[i].effortProviderDefault = endpoint
		}
	}
}

// piOpenRouterDefaultFrom returns the single provider default stamped on
// a listing, or "" when none or conflicting defaults are present.
func piOpenRouterDefaultFrom(models []ModelChoice) string {
	found := ""
	for _, c := range models {
		if provider, _ := piChoiceEffortIdentity(c); provider != "openrouter" {
			continue
		}
		endpoint, ok := canonicalPiEffortEndpoint(c.effortProviderDefault)
		if !ok {
			continue
		}
		if found != "" && found != endpoint {
			return ""
		}
		found = endpoint
	}
	return found
}

// refreshModelEfforts returns fresh copies of models with Efforts
// re-derived from each choice's immutable raw levels under the live
// learned constraints for its (provider, endpoint, model) key. Choices
// without known raw levels keep their Efforts untouched; duplicate
// entries that conflict on raw levels or endpoint state (including
// missing vs present), choices carrying a recorded duplicate conflict,
// and choices whose endpoint cannot be resolved, retain the unfiltered
// raw levels. The input slice and its choices are never mutated, so cached listings
// (support picker cache, companion cache) stay raw and re-derive on
// every read, including right after a TTL expiry.
func (b PiRPCBackend) refreshModelEfforts(models []ModelChoice) []ModelChoice {
	if models == nil {
		return nil
	}
	out := make([]ModelChoice, len(models))
	for i, c := range models {
		out[i] = clonePiModelChoice(c)
	}
	if def := piOpenRouterDefaultFrom(out); def != "" {
		stampPiOpenRouterDefault(out, def)
	}
	type conflictGroup struct {
		rawSets   map[string]bool
		endpoints map[string]bool
		conflict  bool
	}
	groups := make(map[string]*conflictGroup)
	groupOf := make([]*conflictGroup, len(out))
	for i := range out {
		provider, model := piChoiceEffortIdentity(out[i])
		id := provider + "\x00" + model
		g := groups[id]
		if g == nil {
			g = &conflictGroup{rawSets: map[string]bool{}, endpoints: map[string]bool{}}
			groups[id] = g
		}
		groupOf[i] = g
		if out[i].rawEffortsKnown {
			g.rawSets[strings.Join(canonicalPiEfforts(out[i].rawEfforts), ",")] = true
		}
		g.endpoints[piChoiceEndpointDescriptor(out[i])] = true
	}
	for _, g := range groups {
		g.conflict = len(g.rawSets) > 1 || len(g.endpoints) > 1
	}
	for i := range out {
		c := &out[i]
		if !c.rawEffortsKnown {
			continue
		}
		g := groupOf[i]
		if g.conflict {
			c.effortDuplicateConflict = true
		}
		key, ok := piChoiceEffortKey(*c)
		if c.effortDuplicateConflict || g.conflict || !ok {
			c.Efforts = clonePiEffortSlice(c.rawEfforts)
			continue
		}
		c.Efforts = b.efforts.filter(key, c.rawEfforts)
	}
	return out
}

// --- mapper-held live selection state ---

// publishPiEffortLocked swaps in a fresh immutable snapshot from the
// mapper's current identity/live fields. effortMu must be held.
func (m *pirpcMapper) publishPiEffortLocked() {
	state := &piEffortLiveState{live: m.liveThinking}
	if m.effortRawKnown {
		state.available = clonePiEffortSlice(m.effortRaw)
	}
	if key, ok := resolvePiEffortKey(wsmeta.PiEffortKey{
		Provider: m.effortProvider, Endpoint: m.effortEndpoint, Model: m.effortModel,
	}); ok {
		state.key = key
	}
	m.effort.Store(state)
}

// notePiEffortIdentity records the selected model's provider/model,
// resolved endpoint, and raw SDK levels. The live level survives a model
// switch until the host reports the clamped one for the new model.
func (m *pirpcMapper) notePiEffortIdentity(provider, model, endpoint string, raw []string, rawKnown bool) {
	m.effortMu.Lock()
	defer m.effortMu.Unlock()
	m.effortProvider = strings.TrimSpace(provider)
	m.effortModel = strings.TrimSpace(model)
	if canonical, ok := canonicalPiEffortEndpoint(endpoint); ok {
		m.effortEndpoint = canonical
	} else {
		m.effortEndpoint = ""
	}
	m.effortRawKnown = rawKnown
	if rawKnown {
		m.effortRaw = canonicalPiEfforts(raw)
	} else {
		m.effortRaw = nil
	}
	m.publishPiEffortLocked()
}

// notePiLiveThinking records the level the SDK actually settled on after
// clamping (get_state, set_model's wsThinkingLevel, or
// set_thinking_level's thinkingLevel).
func (m *pirpcMapper) notePiLiveThinking(level string) {
	level = canonicalPiEffortLevel(level)
	if level == "" {
		return
	}
	m.effortMu.Lock()
	defer m.effortMu.Unlock()
	m.liveThinking = level
	m.publishPiEffortLocked()
}

// notePiAvailableLevels refreshes the selected model's raw SDK levels
// from get_available_thinking_levels without touching identity or live.
func (m *pirpcMapper) notePiAvailableLevels(levels []string) {
	if len(levels) == 0 {
		return
	}
	m.effortMu.Lock()
	defer m.effortMu.Unlock()
	m.effortRaw = canonicalPiEfforts(levels)
	m.effortRawKnown = true
	m.publishPiEffortLocked()
}

// --- process-level requested-vs-live state ---

// effortSnapshot returns the selected model's cache key (zero when the
// endpoint is unresolved), the actual live thinking level, and a copy of
// the raw SDK levels for it. It is safe for concurrent use and performs
// no RPC.
func (p *pirpcProcess) effortSnapshot() (wsmeta.PiEffortKey, string, []string) {
	if p == nil || p.m == nil {
		return wsmeta.PiEffortKey{}, "", nil
	}
	state := p.m.effort.Load()
	if state == nil {
		return wsmeta.PiEffortKey{}, "", nil
	}
	return state.key, state.live, clonePiEffortSlice(state.available)
}

func (p *pirpcProcess) requestedEffortIntent() string {
	p.effortMu.Lock()
	defer p.effortMu.Unlock()
	if !p.hasRequestedEffort {
		return ""
	}
	return p.requestedEffort
}

func (p *pirpcProcess) noteRequestedEffort(effort string) {
	p.effortMu.Lock()
	defer p.effortMu.Unlock()
	p.requestedEffort = canonicalPiEffortLevel(effort)
	p.hasRequestedEffort = p.requestedEffort != ""
}

func parsePiThinkingLevelResponse(raw []byte) string {
	var data struct {
		ThinkingLevel string `json:"thinkingLevel"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &data) != nil {
		return ""
	}
	return canonicalPiEffortLevel(data.ThinkingLevel)
}

// setLiveEffort drives the live SDK level without touching the saved
// requested intent: it issues the same set_thinking_level RPC as
// SetEffort, adopts the SDK's clamped level when the host reports one,
// and skips the RPC entirely when the live level is already there.
func (p *pirpcProcess) setLiveEffort(ctx context.Context, effort string) error {
	if p == nil || p.m == nil {
		return errors.New("pi-rpc backend: process unavailable")
	}
	effort = canonicalPiEffortLevel(effort)
	if piEffortRank(effort) < 0 {
		return ErrUnsupported
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, live, _ := p.effortSnapshot(); live != "" && live == effort {
		return nil
	}
	raw, err := p.callContext(ctx, "setThinking", map[string]any{
		"type":  "set_thinking_level",
		"level": effort,
	})
	if err != nil {
		return err
	}
	actual := parsePiThinkingLevelResponse(raw)
	if actual == "" {
		actual = effort
	}
	p.m.notePiLiveThinking(actual)
	return nil
}

// clampPiEffortToAvailable steps desired down to the nearest raw SDK
// level at or below it (or the lowest available level when none is at or
// below), so pre-turn normalization never asks the SDK for a level it
// will only clamp back.
func clampPiEffortToAvailable(desired string, available []string) string {
	if len(available) == 0 {
		return desired
	}
	set, known := piEffortLevelSet(available)
	level := canonicalPiEffortLevel(desired)
	if !known || set[level] {
		return desired
	}
	rank := piEffortRank(level)
	if rank < 0 {
		return desired
	}
	for r := rank; r >= 0; r-- {
		if set[piThinkingLevels[r]] {
			return piThinkingLevels[r]
		}
	}
	for _, candidate := range piThinkingLevels {
		if set[candidate] {
			return candidate
		}
	}
	return desired
}

// normalizeEffortBeforePrompt derives the live level for the next fresh
// prompt from the saved requested intent (or the current live level when
// no explicit intent exists) under the live learned constraints for the
// selected (provider, endpoint, model). It is a no-op without an RPC
// when the key or live level is unresolved or the derived level is
// already live; after a TTL expiry the derived level is the requested
// intent again, so the higher level is re-probed exactly once.
func (p *pirpcProcess) normalizeEffortBeforePrompt(ctx context.Context) error {
	key, live, available := p.effortSnapshot()
	requested := p.requestedEffortIntent()
	if requested == "" {
		requested = live
	}
	if live == "" || piEffortRank(requested) < 0 || p.backend.efforts == nil {
		return nil
	}
	resolved, ok := resolvePiEffortKey(key)
	if !ok {
		return nil
	}
	var avail []string
	if len(available) > 0 {
		avail = available
	}
	desired := p.backend.efforts.normalize(resolved, requested, avail)
	desired = clampPiEffortToAvailable(desired, avail)
	if desired == "" || piEffortRank(desired) < 0 || desired == canonicalPiEffortLevel(live) {
		return nil
	}
	return p.setLiveEffort(ctx, desired)
}
