package wsagent

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Endpoint-aware selection coverage beyond the 56cffee6ba pins (cache
// learn/filter/normalize, fake-clock expiry, DTO/clone/inheritance unit
// cases): the raw host inventory is parsed verbatim, merged with dynamic
// OpenRouter choices, then projected per (provider, endpoint, model) by
// refreshModelEfforts — the exact seam Support pickers, the companion
// singleton refresh, PiRPCBackend.Choices and a live process's
// AvailableModels all share. Cached/raw listings are never rewritten, so
// learning and TTL expiry re-derive purely on read.

const (
	piEffortSelEndpointA = "https://openrouter.ai/api/v1"
	piEffortSelEndpointB = "https://dup.example/v1"
	piEffortSelEndpointC = "https://custom.example/v1"
	piEffortSelAnthropic = "https://api.anthropic.com/v1"
)

func piEffortSelKey(provider, endpoint, model string) wsmeta.PiEffortKey {
	return wsmeta.PiEffortKey{Provider: provider, Endpoint: endpoint, Model: model}
}

func piEffortFindChoice(t *testing.T, models []ModelChoice, id string) ModelChoice {
	t.Helper()
	for _, c := range models {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("choice %q not in %+v", id, models)
	return ModelChoice{}
}

// piEffortHostInventoryForTest is a real get_available_models data payload
// (the mapper's parsePiRPCModelsEx contract): bundled models carry their
// own sanitized baseUrl and wsThinkingLevels; one bundled OpenRouter entry
// omits baseUrl entirely (credentialed/ambiguous on the host); the
// dedicated provider default rides wsOpenRouterBaseUrl.
const piEffortHostInventoryForTest = `{"models":[` +
	`{"id":"meta/muse-ember","provider":"openrouter","name":"Muse Ember","reasoning":true,"contextWindow":200000,` +
	`"wsThinkingLevels":["off","minimal","low","medium","high","xhigh","max"],` +
	`"thinkingLevelMap":{"off":"off","minimal":"minimal","low":"low","medium":"medium","high":"high","xhigh":"xhigh","max":"max"},` +
	`"baseUrl":"https://openrouter.ai/api/v1"},` +
	`{"id":"claude-x","provider":"anthropic","name":"Claude X","reasoning":true,"contextWindow":200000,` +
	`"wsThinkingLevels":["off","low","high"],"baseUrl":"https://api.anthropic.com/v1"},` +
	`{"id":"vendor/no-map-base","provider":"openrouter","name":"No Map Base","reasoning":true,"contextWindow":128000,` +
	`"wsThinkingLevels":["off","low","high"],"baseUrl":"https://openrouter.ai/api/v1"},` +
	`{"id":"vendor/bundled-no-endpoint","provider":"openrouter","name":"No Endpoint","reasoning":true,"contextWindow":128000,` +
	`"wsThinkingLevels":["off","high","xhigh"],"thinkingLevelMap":{"high":"high"}}` +
	`],"wsOpenRouterBaseUrl":"https://openrouter.ai/api/v1"}`

func piEffortParseInventoryForTest(t *testing.T, payload string) []ModelChoice {
	t.Helper()
	models, providerDefault := parsePiRPCModelsEx(json.RawMessage(payload))
	stampPiOpenRouterDefault(models, providerDefault)
	if len(models) == 0 {
		t.Fatal("host inventory payload parsed to no choices")
	}
	return models
}

func TestPiRPCEffortSelectionRawInventoryMergeAndRefreshIsolation(t *testing.T) {
	thinkingTrue, thinkingFalse := true, false
	raw := piEffortParseInventoryForTest(t, piEffortHostInventoryForTest)

	// Raw inventory is verbatim: Efforts mirrors the SDK levels, the
	// host baseUrl is the choice's own endpoint, and the missing-map
	// base is distinguishable from the mapped one.
	bundled := piEffortFindChoice(t, raw, "openrouter/meta/muse-ember")
	if !bundled.rawEffortsKnown || !equalStringsForTest(bundled.rawEfforts, piEffortAllLevels) ||
		!equalStringsForTest(bundled.Efforts, piEffortAllLevels) || !bundled.effortThinkingLevelMapPresent {
		t.Fatalf("bundled muse raw inventory = %+v", bundled)
	}
	if ep, ok := piChoiceEffortEndpoint(bundled); !ok || ep != piEffortSelEndpointA {
		t.Fatalf("bundled endpoint = %q,%v want %q", ep, ok, piEffortSelEndpointA)
	}
	noMapBase := piEffortFindChoice(t, raw, "openrouter/vendor/no-map-base")
	if noMapBase.effortThinkingLevelMapPresent || !equalStringsForTest(noMapBase.rawEfforts, []string{"off", "low", "high"}) {
		t.Fatalf("no-map base = %+v, want known raw levels without a thinkingLevelMap", noMapBase)
	}
	noEndpoint := piEffortFindChoice(t, raw, "openrouter/vendor/bundled-no-endpoint")
	if _, ok := piChoiceEffortEndpoint(noEndpoint); ok {
		t.Fatalf("bundled missing-baseUrl endpoint resolved via %q, want unresolved", noEndpoint.effortProviderDefault)
	}

	dynamic := openRouterSnapshot{piChoices: []ModelChoice{
		{ID: "meta/muse-ember-1.1", Thinking: &thinkingTrue},
		{ID: "meta/muse-ember-9.9", Thinking: &thinkingFalse},
		{ID: "vendor/new-reasoning", Thinking: &thinkingTrue},
		{ID: "vendor/no-map-base-2.0", Thinking: &thinkingTrue},
		{ID: "vendor/override-ep", Thinking: &thinkingTrue, effortEndpoint: piEffortSelEndpointC},
	}}
	merged := mergePiRPCOpenRouterChoices(raw, dynamic)

	// Dynamic derivation through the real merge: bundled-base inheritance
	// (retaining max) only for reasoning models whose version-stripped
	// base actually carries a thinkingLevelMap.
	wantRaw := map[string][]string{
		"openrouter/meta/muse-ember-1.1":    piEffortAllLevels,
		"openrouter/meta/muse-ember-9.9":    {"off"},
		"openrouter/vendor/new-reasoning":   {"off", "minimal", "low", "medium", "high", "xhigh"},
		"openrouter/vendor/no-map-base-2.0": {"off", "minimal", "low", "medium", "high", "xhigh"},
	}
	for id, want := range wantRaw {
		got := piEffortFindChoice(t, merged, id)
		if !got.rawEffortsKnown || !equalStringsForTest(got.rawEfforts, want) || !equalStringsForTest(got.Efforts, want) {
			t.Fatalf("%s merged raw = %v known=%v, want %v", id, got.rawEfforts, got.rawEffortsKnown, want)
		}
	}

	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache, _ := newPiEffortTestCache(t0)
	backend := PiRPCBackend{efforts: cache}
	// Full (provider, endpoint, model) isolation: the same level rejected
	// under one key must not filter any sibling key.
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "meta/muse-ember"), "xhigh", nil)
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "vendor/new-reasoning"), "high", nil)
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointC, "vendor/override-ep"), "low", nil)
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "vendor/override-ep"), "off", nil) // no-op learn via the default endpoint: sibling key untouched
	cache.learn(piEffortSelKey("anthropic", piEffortSelAnthropic, "claude-x"), "high", nil)
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "vendor/bundled-no-endpoint"), "xhigh", nil)

	mergedBefore := make([]ModelChoice, len(merged))
	copy(mergedBefore, merged)
	refreshed := backend.refreshModelEfforts(merged)
	wantEfforts := map[string][]string{
		"openrouter/meta/muse-ember":            {"off", "minimal", "low", "medium", "high"},
		"openrouter/meta/muse-ember-1.1":        piEffortAllLevels, // distinct model key: bundled constraint does not leak
		"openrouter/vendor/new-reasoning":       {"off", "minimal", "low", "medium"},
		"openrouter/vendor/override-ep":         {"off", "minimal"}, // own endpoint override, not the provider default
		"anthropic/claude-x":                    {"off", "low"},
		"openrouter/vendor/bundled-no-endpoint": {"off", "high", "xhigh"}, // missing baseUrl never guesses wsOpenRouterBaseUrl
		"openrouter/vendor/no-map-base-2.0":     {"off", "minimal", "low", "medium", "high", "xhigh"},
		"openrouter/vendor/no-map-base":         {"off", "low", "high"},
	}
	for id, want := range wantEfforts {
		got := piEffortFindChoice(t, refreshed, id)
		if !equalStringsForTest(got.Efforts, want) {
			t.Fatalf("%s refreshed Efforts = %v, want %v (raw %v)", id, got.Efforts, want, got.rawEfforts)
		}
	}
	// Refresh never rewrites the merged/raw listing it was handed.
	if !reflect.DeepEqual(merged, mergedBefore) {
		t.Fatalf("refreshModelEfforts mutated its input:\nbefore %+v\nafter  %+v", mergedBefore, merged)
	}

	// No endpoint identity ever reaches JSON, on raw or refreshed choices.
	for name, list := range map[string][]ModelChoice{"raw": raw, "refreshed": refreshed} {
		blob, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		for _, leaked := range []string{piEffortSelEndpointA, piEffortSelEndpointB, piEffortSelEndpointC,
			piEffortSelAnthropic, "baseUrl", "wsOpenRouter", "effortEndpoint", "effortProviderDefault", "rawEfforts"} {
			if strings.Contains(string(blob), leaked) {
				t.Fatalf("%s choices JSON leaks %q: %s", name, leaked, blob)
			}
		}
	}
}

func equalStringsForTest(a, b []string) bool { return reflect.DeepEqual(a, b) }

func TestPiRPCEffortSelectionDuplicateEndpointsThroughMergeAndSingleton(t *testing.T) {
	// Real parse of duplicate entries: same model, conflicting endpoints
	// (A vs B), conflicting raw levels, and missing-vs-present endpoint.
	payload := `{"models":[` +
		`{"id":"vendor/dup-ep","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","low","high","xhigh"],"thinkingLevelMap":{"high":"high"},"baseUrl":"https://openrouter.ai/api/v1"},` +
		`{"id":"vendor/dup-ep","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","low","high","xhigh"],"thinkingLevelMap":{"high":"high"},"baseUrl":"https://dup.example/v1"},` +
		`{"id":"vendor/dup-levels","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","high"],"baseUrl":"https://openrouter.ai/api/v1"},` +
		`{"id":"vendor/dup-levels","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","low"],"baseUrl":"https://openrouter.ai/api/v1"},` +
		`{"id":"vendor/dup-missing","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","high"],"baseUrl":"https://openrouter.ai/api/v1"},` +
		`{"id":"vendor/dup-missing","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","high"]},` +
		`{"id":"vendor/dup-same","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","high","xhigh"],"baseUrl":"https://openrouter.ai/api/v1"},` +
		`{"id":"vendor/dup-same","provider":"openrouter","reasoning":true,"wsThinkingLevels":["off","high","xhigh"],"baseUrl":"https://openrouter.ai/api/v1"}` +
		`],"wsOpenRouterBaseUrl":"https://openrouter.ai/api/v1"}`
	raw := piEffortParseInventoryForTest(t, payload)
	if len(raw) != 4 {
		t.Fatalf("parsed duplicates = %d choices, want 4 deduped: %+v", len(raw), raw)
	}
	for _, id := range []string{"openrouter/vendor/dup-ep", "openrouter/vendor/dup-levels", "openrouter/vendor/dup-missing"} {
		if c := piEffortFindChoice(t, raw, id); !c.effortDuplicateConflict {
			t.Fatalf("%s: real duplicate conflict not recorded at parse: %+v", id, c)
		}
	}
	if c := piEffortFindChoice(t, raw, "openrouter/vendor/dup-same"); c.effortDuplicateConflict {
		t.Fatalf("identical duplicates flagged conflicting: %+v", c)
	}

	merged := mergePiRPCOpenRouterChoices(raw, openRouterSnapshot{})

	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache, _ := newPiEffortTestCache(t0)
	backend := PiRPCBackend{efforts: cache}
	for _, ep := range []string{piEffortSelEndpointA, piEffortSelEndpointB} {
		cache.learn(piEffortSelKey("openrouter", ep, "vendor/dup-ep"), "xhigh", nil)
	}
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "vendor/dup-levels"), "high", nil)
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "vendor/dup-missing"), "high", nil)
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "vendor/dup-same"), "xhigh", nil)

	refreshed := backend.refreshModelEfforts(merged)
	wantUnfiltered := map[string][]string{
		"openrouter/vendor/dup-ep":      {"off", "low", "high", "xhigh"},
		"openrouter/vendor/dup-levels":  {"off", "high"},
		"openrouter/vendor/dup-missing": {"off", "high"},
	}
	for id, want := range wantUnfiltered {
		if got := piEffortFindChoice(t, refreshed, id); !equalStringsForTest(got.Efforts, want) {
			t.Fatalf("%s refreshed = %v, want unfiltered %v (ambiguous endpoints stay raw)", id, got.Efforts, want)
		}
		// Singleton refresh (the companion path) must not forget the
		// conflict recorded when the duplicate was dropped.
		single := backend.refreshModelEfforts([]ModelChoice{piEffortFindChoice(t, merged, id)})
		if len(single) != 1 || !equalStringsForTest(single[0].Efforts, want) {
			t.Fatalf("%s singleton refresh = %+v, want unfiltered %v", id, single, want)
		}
	}
	if got := piEffortFindChoice(t, refreshed, "openrouter/vendor/dup-same"); !equalStringsForTest(got.Efforts, []string{"off", "high"}) {
		t.Fatalf("identical-duplicate refreshed = %v, want learned-filtered [off high]", got.Efforts)
	}
}

func TestPiRPCEffortSelectionStaleSupportPickerAndCompanionAfterExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache, clock := newPiEffortTestCache(t0)
	backend := PiRPCBackend{Command: "pi-effort-test", efforts: cache}
	runner := &Runner{opts: Options{
		Backends: map[string]BackendRegistration{
			BackendPiRPC: {Backend: backend, WorkerCapable: true},
		},
		lookPath: func(string) (string, error) { return "/usr/bin/pi-effort-test", nil },
	}}
	support := NewSupport(SupportOptions{Runner: runner, Dir: t.TempDir(), DeferLoad: true,
		Now: func() time.Time { return t0 }})
	raw := piEffortParseInventoryForTest(t, piEffortHostInventoryForTest)
	// Both picker caches hold the stale raw listing captured before any
	// learning; neither may be rewritten by a projection.
	support.pickerCache = map[string]cachedChoices{BackendPiRPC: {
		at: t0, models: raw, efforts: piEffortAllLevels, binaryGeneration: binaryGeneration.Load(),
	}}
	support.cache[BackendPiRPC] = cachedChoices{
		models: raw, efforts: []string{"off", "xhigh"},
		slotContext: support.choiceContext(BackendPiRPC, backend), binaryGeneration: binaryGeneration.Load(),
	}

	pickerEfforts := func() []string {
		t.Helper()
		out, _ := support.pickers(map[string]bool{})
		for _, h := range out {
			if h.Harness == BackendPiRPC {
				return piEffortFindChoice(t, h.Models, "openrouter/meta/muse-ember").Efforts
			}
		}
		t.Fatalf("Support pickers omitted pi-rpc: %+v", out)
		return nil
	}
	companionSupported := func(effort string) (bool, bool) {
		return runner.companionEffortSupported(wsconfig.CompanionModelChoice{
			Harness: BackendPiRPC, Model: "openrouter/meta/muse-ember", Effort: effort,
		})
	}

	if got := pickerEfforts(); !equalStringsForTest(got, piEffortAllLevels) {
		t.Fatalf("picker before learning = %v, want raw %v", got, piEffortAllLevels)
	}
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "meta/muse-ember"), "xhigh", nil)
	if got := pickerEfforts(); !equalStringsForTest(got, []string{"off", "minimal", "low", "medium", "high"}) {
		t.Fatalf("picker after learning = %v, want xhigh/max filtered off the stale cache", got)
	}
	if known, ok := companionSupported("xhigh"); !known || ok {
		t.Fatalf("companion xhigh after learning = known=%v supported=%v, want true,false", known, ok)
	}
	if known, ok := companionSupported("high"); !known || !ok {
		t.Fatalf("companion high after learning = known=%v supported=%v, want true,true", known, ok)
	}
	if got := piEffortFindChoice(t, raw, "openrouter/meta/muse-ember").Efforts; !equalStringsForTest(got, piEffortAllLevels) {
		t.Fatalf("stale cached listing rewritten in place: %v", got)
	}

	// Past the 7-day TTL the same stale cache re-widens on read: expiry
	// re-probes instead of leaving the picker permanently narrowed.
	clock.advance(piEffortTTL + time.Nanosecond)
	if got := pickerEfforts(); !equalStringsForTest(got, piEffortAllLevels) {
		t.Fatalf("picker after TTL expiry = %v, want re-widened %v", got, piEffortAllLevels)
	}
	if known, ok := companionSupported("xhigh"); !known || !ok {
		t.Fatalf("companion xhigh after expiry = known=%v supported=%v, want true,true", known, ok)
	}
}

// piEffortStubHost answers a live pipcProcess from an in-memory script:
// it records every set_thinking_level/prompt request and replies with the
// host's real response envelopes (clamping max down to xhigh the way the
// SDK does for a model without max in its thinkingLevelMap).
type piEffortStubHost struct {
	mu        sync.Mutex
	levels    []string
	thinking  []string
	prompts   int
	modelsRaw string
	stream    *streamProcess
}

func (h *piEffortStubHost) onWrite(line []byte) {
	var req struct {
		ID    string `json:"id"`
		Type  string `json:"type"`
		Level string `json:"level"`
	}
	if json.Unmarshal(line, &req) != nil || req.ID == "" {
		return
	}
	h.mu.Lock()
	resp := map[string]any{"id": req.ID, "type": "response", "success": true}
	switch req.Type {
	case "set_thinking_level":
		h.thinking = append(h.thinking, req.Level)
		level := req.Level
		if level == "max" {
			level = "xhigh"
		}
		resp["command"] = "set_thinking_level"
		resp["data"] = map[string]any{"thinkingLevel": level}
	case "get_available_thinking_levels":
		resp["command"] = "get_available_thinking_levels"
		resp["data"] = map[string]any{"levels": h.levels}
	case "get_available_models":
		resp["command"] = "get_available_models"
		resp["data"] = json.RawMessage(h.modelsRaw)
	case "prompt":
		h.prompts++
		resp["command"] = "prompt"
		resp["data"] = map[string]any{}
	default:
		return
	}
	h.mu.Unlock()
	go h.stream.feed([]byte(jsonLine(resp)), 0, false)
}

func (h *piEffortStubHost) thinkingRequests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.thinking...)
}

func TestPiRPCEffortSelectionLiveProcessClampReprobeAndModelSwitch(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache, clock := newPiEffortTestCache(t0)
	mapper := newPiRPCMapper("effort-live", t.TempDir(), true)
	stream := newStreamProcess(mapper, pirpcProtocol{})
	host := &piEffortStubHost{levels: piEffortAllLevels, modelsRaw: piEffortHostInventoryForTest, stream: stream}
	stream.child = &pirpcStubChild{onWrite: host.onWrite}
	proc := &pirpcProcess{streamProcess: stream, m: mapper, epoch: "test", worker: true,
		backend: PiRPCBackend{efforts: cache}}

	model1 := piEffortSelKey("openrouter", piEffortSelEndpointA, "meta/muse-ember-1.1")
	model2 := piEffortSelKey("openrouter", piEffortSelEndpointB, "vendor/other")
	mapper.notePiEffortIdentity(model1.Provider, model1.Model, model1.Endpoint, piEffortAllLevels, true)
	mapper.notePiLiveThinking("xhigh")
	proc.noteRequestedEffort("xhigh")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	assertLevels := func(stage string, got, want []string) {
		t.Helper()
		if !equalStringsForTest(got, want) {
			t.Fatalf("%s = %v, want %v", stage, got, want)
		}
	}
	liveLevels := func(stage string) []string {
		t.Helper()
		got, err := proc.AvailableThinkingLevels(ctx)
		if err != nil {
			t.Fatalf("%s: AvailableThinkingLevels: %v", stage, err)
		}
		return got
	}

	assertLevels("available before learning", liveLevels("before"), piEffortAllLevels)
	cache.learn(model1, "xhigh", nil)
	assertLevels("available after learning xhigh", liveLevels("learned"),
		[]string{"off", "minimal", "low", "medium", "high"})
	// The inventory snapshot the mapper recorded stays raw; only the
	// active-levels answer is filtered.
	if _, live, available := proc.effortSnapshot(); live != "xhigh" || !equalStringsForTest(available, piEffortAllLevels) {
		t.Fatalf("snapshot after learning = live %q available %v, want raw inventory retained", live, available)
	}
	// Live AvailableModels applies the same endpoint projection to a
	// freshly parsed host inventory while rawEfforts stays verbatim.
	liveModels, err := proc.AvailableModels(ctx)
	if err != nil {
		t.Fatalf("AvailableModels: %v", err)
	}
	cache.learn(piEffortSelKey("openrouter", piEffortSelEndpointA, "meta/muse-ember"), "xhigh", nil)
	liveModels, err = proc.AvailableModels(ctx)
	if err != nil {
		t.Fatalf("AvailableModels after bundled learn: %v", err)
	}
	if got := piEffortFindChoice(t, liveModels, "openrouter/meta/muse-ember"); !equalStringsForTest(got.rawEfforts, piEffortAllLevels) ||
		!equalStringsForTest(got.Efforts, []string{"off", "minimal", "low", "medium", "high"}) {
		t.Fatalf("live AvailableModels bundled = Efforts %v raw %v, want filtered projection over raw", got.Efforts, got.rawEfforts)
	}

	// Pre-turn clamp: saved request xhigh, learned unsupported -> the
	// live level steps to high before the prompt, intent untouched.
	if err := proc.Send("one"); err != nil {
		t.Fatal(err)
	}
	assertLevels("set_thinking after clamp", host.thinkingRequests(), []string{"high"})
	if _, live, _ := proc.effortSnapshot(); live != "high" {
		t.Fatalf("live after clamp = %q, want high", live)
	}
	if got := proc.requestedEffortIntent(); got != "xhigh" {
		t.Fatalf("saved request after clamp = %q, want xhigh preserved", got)
	}
	if err := proc.Send("two"); err != nil {
		t.Fatal(err)
	}
	assertLevels("set_thinking after second send (no redundant RPC)", host.thinkingRequests(), []string{"high"})

	// TTL expiry: the next fresh prompt derives live from the saved
	// request again, re-probing xhigh exactly once.
	clock.advance(piEffortTTL + time.Nanosecond)
	if err := proc.Send("three"); err != nil {
		t.Fatal(err)
	}
	assertLevels("set_thinking after TTL re-probe", host.thinkingRequests(), []string{"high", "xhigh"})

	// SetEffort: intent is what the user asked (max); live is the SDK's
	// clamped answer (xhigh for this stub host).
	if err := proc.SetEffort("max"); err != nil {
		t.Fatal(err)
	}
	if got := proc.requestedEffortIntent(); got != "max" {
		t.Fatalf("saved request after SetEffort(max) = %q, want max", got)
	}
	if _, live, _ := proc.effortSnapshot(); live != "xhigh" {
		t.Fatalf("live after SetEffort(max) = %q, want SDK-clamped xhigh", live)
	}
	assertLevels("set_thinking after SetEffort", host.thinkingRequests(), []string{"high", "xhigh", "max"})

	// Learning max on model1: normalization derives xhigh from the saved
	// max, which is already live, so no RPC is spent at all.
	cache.learn(model1, "max", nil)
	if err := proc.Send("four"); err != nil {
		t.Fatal(err)
	}
	assertLevels("set_thinking after learning max (already at derived live)", host.thinkingRequests(),
		[]string{"high", "xhigh", "max"})

	// Model switch: identity (provider, endpoint=https://dup.example/v1,
	// model) changes, host reports its clamped live xhigh. Model1's
	// learned constraints must not clamp model2; the saved max request
	// is re-derived against model2's (unknown) constraints.
	mapper.notePiEffortIdentity(model2.Provider, model2.Model, model2.Endpoint, piEffortAllLevels, true)
	mapper.notePiLiveThinking("xhigh")
	assertLevels("available for switched model", liveLevels("switched"), piEffortAllLevels)
	if err := proc.Send("five"); err != nil {
		t.Fatal(err)
	}
	assertLevels("set_thinking after model switch", host.thinkingRequests(), []string{"high", "xhigh", "max", "max"})
	if got := proc.requestedEffortIntent(); got != "max" {
		t.Fatalf("saved request after switch = %q, want max preserved", got)
	}

	// Learning on model2's own key then clamps the next prompt to high,
	// and AvailableThinkingLevels filters by the switched selection.
	cache.learn(model2, "xhigh", nil)
	assertLevels("available for switched model after learning", liveLevels("switched-learned"),
		[]string{"off", "minimal", "low", "medium", "high"})
	if err := proc.Send("six"); err != nil {
		t.Fatal(err)
	}
	assertLevels("set_thinking after switched-model clamp", host.thinkingRequests(),
		[]string{"high", "xhigh", "max", "max", "high"})
	if _, live, _ := proc.effortSnapshot(); live != "high" {
		t.Fatalf("live at end = %q, want high", live)
	}
	if got := proc.requestedEffortIntent(); got != "max" {
		t.Fatalf("saved request at end = %q, want max (fallback/clamp never rewrites intent)", got)
	}

	// An unresolved endpoint (identity without a usable baseUrl) leaves
	// AvailableThinkingLevels and pre-turn derivation unfiltered.
	mapper.notePiEffortIdentity("openrouter", "vendor/unresolved", "https://user:secret@unresolved.example/v1", piEffortAllLevels, true)
	assertLevels("available with unresolved endpoint", liveLevels("unresolved"), piEffortAllLevels)
}
