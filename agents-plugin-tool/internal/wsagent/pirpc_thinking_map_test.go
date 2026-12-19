package wsagent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func piStrPtr(s string) *string { return &s }

func piThinkingMapForTest(pairs map[string]*string) map[string]*string {
	out := make(map[string]*string, len(pairs))
	for k, v := range pairs {
		out[k] = v
	}
	return out
}

func equalPiThinkingMaps(a, b map[string]*string) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || (av == nil) != (bv == nil) {
			return false
		}
		if av != nil && *av != *bv {
			return false
		}
	}
	return true
}

func validPiMetadataForTest() piModelMetadata {
	return piModelMetadata{
		Provider:      "openrouter",
		ID:            "meta/muse-ember-1.1",
		Source:        "catalog",
		ContextWindow: 128_000,
		MaxTokens:     8192,
		Reasoning:     piStrPtrBool(true),
	}
}

func piStrPtrBool(b bool) *bool { return &b }

func TestPiThinkingLevelMapDTOValidation(t *testing.T) {
	validMaps := map[string]map[string]*string{
		"nil map":   nil,
		"empty map": {},
		"explicit nil values disable levels": {
			"off": piStrPtr("off"), "xhigh": nil, "max": nil,
		},
		"identity map through max": {
			"off": piStrPtr("off"), "minimal": piStrPtr("minimal"), "low": piStrPtr("low"),
			"medium": piStrPtr("medium"), "high": piStrPtr("high"), "xhigh": piStrPtr("xhigh"), "max": piStrPtr("max"),
		},
		"provider-renamed value": {"high": piStrPtr("xhigh")},
	}
	for name, m := range validMaps {
		t.Run("valid/"+name, func(t *testing.T) {
			meta := validPiMetadataForTest()
			meta.ThinkingLevelMap = piThinkingMapForTest(m)
			if m == nil {
				meta.ThinkingLevelMap = nil
			}
			if !validPiModelMetadata(&meta) {
				t.Fatalf("valid map %v rejected", m)
			}
			if !validPiThinkingLevelMap(meta.ThinkingLevelMap) && m != nil {
				t.Fatalf("validPiThinkingLevelMap(%v) = false", m)
			}
		})
	}

	invalidMaps := map[string]map[string]*string{
		"unknown key":       {"bogus": piStrPtr("low")},
		"uppercase key":     {"XHigh": piStrPtr("low")},
		"unknown value":     {"xhigh": piStrPtr("bogus")},
		"empty value":       {"low": piStrPtr("")},
		"provider spelling": {"high": piStrPtr("none")},
	}
	for name, m := range invalidMaps {
		t.Run("invalid/"+name, func(t *testing.T) {
			meta := validPiMetadataForTest()
			meta.ThinkingLevelMap = m
			if validPiModelMetadata(&meta) {
				t.Fatalf("invalid map %v accepted", m)
			}
			if validPiThinkingLevelMap(m) {
				t.Fatalf("validPiThinkingLevelMap(%v) = true, want false", m)
			}
		})
	}
	if validPiThinkingLevelMap(nil) {
		t.Fatal("nil map reported valid by validPiThinkingLevelMap")
	}

	// Provisional entries may never carry a thinkingLevelMap.
	provisional := piProvisionalMetadata("meta/muse-ember-1.1")
	if !validPiModelMetadata(provisional) {
		t.Fatal("bare provisional metadata invalid")
	}
	for name, m := range map[string]map[string]*string{
		"populated": {"low": piStrPtr("low")},
		"empty":     {},
	} {
		meta := *provisional
		meta.ThinkingLevelMap = m
		if validPiModelMetadata(&meta) {
			t.Fatalf("provisional with %s thinkingLevelMap accepted", name)
		}
	}

	// JSON round-trip: an explicit null value survives as a nil pointer,
	// and the map field is present on the wire when non-nil.
	meta := validPiMetadataForTest()
	meta.ThinkingLevelMap = map[string]*string{"low": piStrPtr("low"), "max": nil}
	raw, err := json.Marshal(&meta)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"thinkingLevelMap"`) || !strings.Contains(string(raw), `"max":null`) {
		t.Fatalf("wire form = %s, want thinkingLevelMap with max:null", raw)
	}
	var decoded piModelMetadata
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !equalPiThinkingMaps(decoded.ThinkingLevelMap, meta.ThinkingLevelMap) {
		t.Fatalf("round-tripped map = %v, want %v", decoded.ThinkingLevelMap, meta.ThinkingLevelMap)
	}
}

func TestPiRPCThinkingLevelMapEchoInjection(t *testing.T) {
	const baseFields = `"provider":"openrouter","id":"meta/muse-ember-1.1","source":"catalog","contextWindow":128000,"reasoning":true`
	cases := []struct {
		name     string
		selected piSelectedModel
		wantNil  bool
		check    func(t *testing.T, got *piModelMetadata)
	}{
		{
			name: "positive map with explicit null value",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage("{" + baseFields + `,"thinkingLevelMap":{"high":"high","xhigh":null}}`)},
			check: func(t *testing.T, got *piModelMetadata) {
				if !equalPiThinkingMaps(got.ThinkingLevelMap, map[string]*string{"high": piStrPtr("high"), "xhigh": nil}) {
					t.Fatalf("echoed map = %v", got.ThinkingLevelMap)
				}
			},
		},
		{
			name: "no map is valid absence",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage("{" + baseFields + "}")},
			check: func(t *testing.T, got *piModelMetadata) {
				if got.ThinkingLevelMap != nil {
					t.Fatalf("absent map decoded as %v", got.ThinkingLevelMap)
				}
			},
		},
		{
			name: "explicit null map rejected",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage("{" + baseFields + `,"thinkingLevelMap":null}`)},
			wantNil: true,
		},
		{
			name: "invalid level value rejected",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage("{" + baseFields + `,"thinkingLevelMap":{"xhigh":"bogus"}}`)},
			wantNil: true,
		},
		{
			name: "invalid level key rejected",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage("{" + baseFields + `,"thinkingLevelMap":{"bogus":"low"}}`)},
			wantNil: true,
		},
		{
			name: "provisional with map rejected",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage(`{"provider":"openrouter","id":"meta/muse-ember-1.1","source":"provisional","contextWindow":128000,"maxTokens":8192,"thinkingLevelMap":{"low":"low"}}`)},
			wantNil: true,
		},
		{
			name: "bundled selection never injects",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1", Bundled: true,
				Metadata: json.RawMessage("{" + baseFields + `,"thinkingLevelMap":{"low":"low"}}`)},
			wantNil: true,
		},
		{
			name: "unknown field rejected",
			selected: piSelectedModel{Provider: "openrouter", ID: "meta/muse-ember-1.1",
				Metadata: json.RawMessage("{" + baseFields + `,"thinkingLevelMap":{"low":"low"},"surprise":1}`)},
			wantNil: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.selected.injection("meta/muse-ember-1.1")
			if tc.wantNil {
				if got != nil {
					t.Fatalf("injection = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("injection = nil, want metadata")
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func TestPiThinkingLevelMapDeepClone(t *testing.T) {
	if clonePiThinkingLevelMap(nil) != nil {
		t.Fatal("clone of nil map is non-nil")
	}
	if got := clonePiThinkingLevelMap(map[string]*string{}); got == nil || len(got) != 0 {
		t.Fatalf("clone of empty map = %v, want non-nil empty", got)
	}
	original := map[string]*string{"low": piStrPtr("low"), "max": nil}
	cloned := clonePiThinkingLevelMap(original)
	*cloned["low"] = "max"
	cloned["high"] = piStrPtr("high")
	delete(cloned, "max")
	if *original["low"] != "low" {
		t.Fatal("mutating cloned value reached original")
	}
	if _, ok := original["high"]; ok {
		t.Fatal("mutating cloned map reached original")
	}
	if _, ok := original["max"]; !ok {
		t.Fatal("deleting cloned key reached original")
	}
}

func TestPiThinkingLevelMapResolveClonesCatalogDTO(t *testing.T) {
	snap, err := parseOpenRouterCatalog([]byte(`{"data":[` +
		`{"id":"vendor/new-reasoning","context_length":128000,"supported_parameters":["tools","reasoning"]},` +
		`{"id":"vendor/plain","context_length":64000,"supported_parameters":["tools"]}` +
		`]}`))
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	catalog := &openRouterCatalog{
		now:       func() time.Time { return fixed },
		snapshot:  snap,
		refreshAt: fixed.Add(time.Hour),
	}
	backend := PiRPCBackend{catalog: catalog}
	home := t.TempDir()

	got, window := backend.resolveOpenRouterModel(context.Background(), home, "vendor/new-reasoning")
	if got == nil || window != 128_000 {
		t.Fatalf("resolve = %+v window=%d", got, window)
	}
	wantMap := defaultOpenRouterThinkingLevelMap()
	if !equalPiThinkingMaps(got.ThinkingLevelMap, wantMap) {
		t.Fatalf("resolved map = %v, want default %v", got.ThinkingLevelMap, wantMap)
	}
	// Mutate the returned DTO hard; the catalog snapshot and the next
	// resolve must be untouched (deep clone on the way out).
	*got.ThinkingLevelMap["low"] = "max"
	delete(got.ThinkingLevelMap, "high")
	got.ThinkingLevelMap["bogus"] = piStrPtr("low")

	again, _ := backend.resolveOpenRouterModel(context.Background(), home, "vendor/new-reasoning")
	if !equalPiThinkingMaps(again.ThinkingLevelMap, wantMap) {
		t.Fatalf("second resolve map = %v, want pristine default", again.ThinkingLevelMap)
	}
	stored := snap.metadata["vendor/new-reasoning"]
	if !equalPiThinkingMaps(stored.ThinkingLevelMap, wantMap) {
		t.Fatalf("catalog snapshot map mutated: %v", stored.ThinkingLevelMap)
	}
}

func TestPiThinkingLevelMapDynamicOpenRouterDefaults(t *testing.T) {
	snap, err := parseOpenRouterCatalog([]byte(`{"data":[` +
		`{"id":"vendor/new-reasoning","context_length":128000,"supported_parameters":["tools","reasoning"]},` +
		`{"id":"vendor/include-reasoning","context_length":128000,"supported_parameters":["tools","include_reasoning"]},` +
		`{"id":"vendor/plain","context_length":64000,"supported_parameters":["tools"]},` +
		`{"id":"vendor/unknown","context_length":64000}` +
		`]}`))
	if err != nil {
		t.Fatal(err)
	}
	wantDefault := map[string]*string{
		"minimal": piStrPtr("minimal"), "low": piStrPtr("low"), "medium": piStrPtr("medium"),
		"high": piStrPtr("high"), "xhigh": piStrPtr("xhigh"),
	}
	for _, id := range []string{"vendor/new-reasoning", "vendor/include-reasoning"} {
		meta, ok := snap.metadata[id]
		if !ok {
			t.Fatalf("metadata[%s] missing", id)
		}
		if meta.Reasoning == nil || !*meta.Reasoning {
			t.Fatalf("%s Reasoning = %v, want true", id, meta.Reasoning)
		}
		if !equalPiThinkingMaps(meta.ThinkingLevelMap, wantDefault) {
			t.Fatalf("%s map = %v, want minimal..xhigh default (no max/off)", id, meta.ThinkingLevelMap)
		}
		if _, hasMax := meta.ThinkingLevelMap["max"]; hasMax {
			t.Fatalf("%s default map must not inject max", id)
		}
		if !validPiModelMetadata(&meta) {
			t.Fatalf("%s synthesized metadata invalid", id)
		}
	}
	// Non-reasoning dynamic model: explicit false reasoning, no map.
	plain := snap.metadata["vendor/plain"]
	if plain.Reasoning == nil || *plain.Reasoning {
		t.Fatalf("plain Reasoning = %v, want explicit false", plain.Reasoning)
	}
	if plain.ThinkingLevelMap != nil {
		t.Fatalf("plain map = %v, want nil", plain.ThinkingLevelMap)
	}
	// Catalog silent about reasoning: unknown, no map.
	unknown := snap.metadata["vendor/unknown"]
	if unknown.Reasoning != nil || unknown.ThinkingLevelMap != nil {
		t.Fatalf("unknown metadata = %+v, want Reasoning and map nil", unknown)
	}
}

func TestPiThinkingLevelMapDynamicChoicesAndInheritance(t *testing.T) {
	thinkingTrue := true
	thinkingFalse := false
	bundledBase := ModelChoice{
		ID: "openrouter/meta/muse-ember", Provider: "openrouter",
		rawEfforts:                    []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"},
		rawEffortsKnown:               true,
		effortThinkingLevelMapPresent: true,
	}
	bundled := []ModelChoice{bundledBase}

	// Inherited: version-stripped base map wins, retaining max.
	dynamic := ModelChoice{
		ID: "openrouter/meta/muse-ember-1.1", Provider: "openrouter",
		Thinking: &thinkingTrue,
	}
	applyDynamicPiEfforts(&dynamic, bundled)
	wantInherited := []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	if !dynamic.rawEffortsKnown || !reflect.DeepEqual(dynamic.rawEfforts, wantInherited) || !reflect.DeepEqual(dynamic.Efforts, wantInherited) {
		t.Fatalf("inherited choice = %+v", dynamic)
	}
	// Inheritance clones: mutating the dynamic choice cannot rewrite the base.
	dynamic.rawEfforts[0] = "bogus"
	dynamic.Efforts[0] = "bogus"
	if bundled[0].rawEfforts[0] != "off" {
		t.Fatal("inherited levels alias the bundled base choice")
	}
	if !thinkingTrue || dynamic.Thinking == nil || !*dynamic.Thinking {
		t.Fatal("inheritance altered the input Thinking flag")
	}

	// New reasoning family without a bundled base: default through xhigh.
	fresh := ModelChoice{ID: "openrouter/vendor/new-model", Provider: "openrouter", Thinking: &thinkingTrue}
	applyDynamicPiEfforts(&fresh, bundled)
	wantDefault := []string{"off", "minimal", "low", "medium", "high", "xhigh"}
	if !reflect.DeepEqual(fresh.rawEfforts, wantDefault) {
		t.Fatalf("fresh reasoning raw = %v, want %v", fresh.rawEfforts, wantDefault)
	}

	// A base without an actual host thinkingLevelMap never inherits.
	noMapBase := bundledBase
	noMapBase.effortThinkingLevelMapPresent = false
	orphan := ModelChoice{ID: "openrouter/meta/muse-ember-2.0", Provider: "openrouter", Thinking: &thinkingTrue}
	applyDynamicPiEfforts(&orphan, []ModelChoice{noMapBase})
	if !reflect.DeepEqual(orphan.rawEfforts, wantDefault) {
		t.Fatalf("no-map-base raw = %v, want default %v", orphan.rawEfforts, wantDefault)
	}

	// Non-reasoning and unknown choices never inherit.
	plain := ModelChoice{ID: "openrouter/meta/muse-ember-1.1", Provider: "openrouter", Thinking: &thinkingFalse}
	applyDynamicPiEfforts(&plain, bundled)
	if !plain.rawEffortsKnown || !reflect.DeepEqual(plain.rawEfforts, []string{"off"}) {
		t.Fatalf("non-reasoning raw = %v known=%v, want [off]", plain.rawEfforts, plain.rawEffortsKnown)
	}
	unknown := ModelChoice{ID: "openrouter/meta/muse-ember-1.1", Provider: "openrouter"}
	applyDynamicPiEfforts(&unknown, bundled)
	if unknown.rawEffortsKnown || unknown.rawEfforts != nil || unknown.Efforts != nil {
		t.Fatalf("unknown choice = %+v, want untouched unknown levels", unknown)
	}
}

func TestPiThinkingLevelMapInheritanceDoesNotAlterEchoOrInput(t *testing.T) {
	// The validated DTO echoes unchanged even though the registered model
	// may inherit a bundled base map on the host: injection() returns the
	// exact input map, and JSON re-marshal of it carries the same entries.
	meta := validPiMetadataForTest()
	meta.ThinkingLevelMap = map[string]*string{"low": piStrPtr("low"), "xhigh": piStrPtr("xhigh")}
	raw, err := json.Marshal(&meta)
	if err != nil {
		t.Fatal(err)
	}
	selected := piSelectedModel{Provider: "openrouter", ID: meta.ID, Metadata: raw}
	got := selected.injection(meta.ID)
	if got == nil {
		t.Fatal("injection rejected a valid echoed DTO")
	}
	if !equalPiThinkingMaps(got.ThinkingLevelMap, meta.ThinkingLevelMap) {
		t.Fatalf("echoed map = %v, want input %v", got.ThinkingLevelMap, meta.ThinkingLevelMap)
	}
	remarshaled, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(remarshaled, &wire); err != nil {
		t.Fatal(err)
	}
	var echoedMap map[string]*string
	if err := json.Unmarshal(wire["thinkingLevelMap"], &echoedMap); err != nil {
		t.Fatal(err)
	}
	if !equalPiThinkingMaps(echoedMap, meta.ThinkingLevelMap) {
		t.Fatalf("wire echoed map = %v, want %v", echoedMap, meta.ThinkingLevelMap)
	}

	// refreshModelEfforts re-derives projections on fresh copies: the
	// input listing's Efforts stay exactly as handed in.
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache, _ := newPiEffortTestCache(t0)
	backend := PiRPCBackend{efforts: cache}
	key := piEffortTestKey("meta/muse-ember-1.1")
	cache.learn(key, "xhigh", nil)
	choice := ModelChoice{
		ID:              "openrouter/meta/muse-ember-1.1",
		Provider:        "openrouter",
		Efforts:         []string{"off", "low", "high", "xhigh", "max"},
		rawEfforts:      []string{"off", "low", "high", "xhigh", "max"},
		rawEffortsKnown: true,
		effortEndpoint:  "https://openrouter.ai/api/v1",
	}
	input := []ModelChoice{choice}
	out := backend.refreshModelEfforts(input)
	if len(out) != 1 || !reflect.DeepEqual(out[0].Efforts, []string{"off", "low", "high"}) {
		t.Fatalf("refreshed efforts = %+v, want learned [xhigh max] filtered", out)
	}
	if !reflect.DeepEqual(input[0].Efforts, []string{"off", "low", "high", "xhigh", "max"}) {
		t.Fatalf("input listing mutated: %v", input[0].Efforts)
	}
	out[0].Efforts[0] = "bogus"
	out[0].rawEfforts[0] = "bogus"
	if input[0].rawEfforts[0] != "off" {
		t.Fatal("projection aliases input raw levels")
	}
}
