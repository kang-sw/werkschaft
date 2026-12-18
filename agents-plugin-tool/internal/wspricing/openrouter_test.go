package wspricing

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestEstimateOpenRouterOverlayAndDimensionSources(t *testing.T) {
	modelsDev := []byte(`{
		"deepseek":{"models":{"deepseek-chat":{"cost":{"input":0.27,"output":1.1,"cache_read":0.07}}}},
		"openrouter":{"models":{"deepseek/deepseek-chat":{"cost":{"input":0.5,"output":2,"cache_read":0.05,"cache_write":0.6}}}},
		"openai":{"models":{"gpt-5.4":{"cost":{"input":2.5,"output":15,"cache_read":0.25,"cache_write":3.75}}}},
		"reseller":{"models":{"gpt-5.4":{"cost":{"input":0.01,"output":0.02}},"deepseek/deepseek-chat":{"cost":{"input":0.001}}}}
	}`)
	base, err := ParseModelsDev(modelsDev, "2026-12-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	orRaw := []byte(`{"data":[{"id":"deepseek/deepseek-chat","pricing":{
		"prompt":"0.0000003","completion":"0.0000012","input_cache_read":"-1","input_cache_write":"0"
	}}]}`)
	or, err := ParseOpenRouter(orRaw, "2026-12-01T01:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	c := base.WithOpenRouter(or)
	meta := c.Metadata()
	if meta.Source != SourceModelsDev || meta.AsOf != "2026-12-01T00:00:00Z" || meta.OpenRouterSource != SourceOpenRouter || meta.OpenRouterAsOf != "2026-12-01T01:00:00Z" || meta.OpenRouterURL != OpenRouterModelsURL {
		t.Fatalf("metadata %+v", meta)
	}
	if base.Metadata() != (Metadata{Source: SourceModelsDev, AsOf: "2026-12-01T00:00:00Z", URL: "https://models.dev/api.json"}) {
		t.Fatalf("base metadata mutated %+v", base.Metadata())
	}
	e := c.Estimate("openrouter/deepseek/deepseek-chat", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000, CacheWrite: 1000000})
	if !e.Matched || math.Abs(e.PricedUSD-(0.3+1.2+0.05+0)) > 1e-9 || e.PricedTokens != 4000000 || e.UnpricedTokens != 0 {
		t.Fatalf("overlay: %+v", e)
	}
	if e.InputSource != SourceOpenRouter || e.OutputSource != SourceOpenRouter || e.CacheReadSource != SourceModelsDev || e.CacheWriteSource != SourceOpenRouter {
		t.Fatalf("sources: %+v", e)
	}
	// Exact vendor/slug without the explicit prefix hits the same layered identity.
	if got := c.Estimate("deepseek/deepseek-chat", Tokens{Input: 1000000, CacheRead: 1000000}); !got.Matched || got.InputSource != SourceOpenRouter || got.CacheReadSource != SourceModelsDev || math.Abs(got.PricedUSD-(0.3+0.07)) > 1e-9 {
		t.Fatalf("vendor/slug: %+v", got)
	}
	// models.dev's openrouter provider entry fills missing OR dimensions after the
	// first-party vendor entry in the unprefixed lookup order.
	orMissing, err := ParseOpenRouter([]byte(`{"data":[{"id":"anthropic/claude-sonnet-4-6","pricing":{"prompt":"0.000001"}}]}`), "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	withFirst := Builtin().WithOpenRouter(orMissing)
	bare := withFirst.Estimate("claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000, CacheWrite: 1000000})
	if math.Abs(bare.PricedUSD-22.05) > 1e-9 || bare.InputSource != SourceBuiltin || bare.OutputSource != SourceBuiltin {
		t.Fatalf("bare first-party changed: %+v", bare)
	}
	prefixed := withFirst.Estimate("openrouter/anthropic/claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000, CacheWrite: 1000000})
	if !prefixed.Matched || prefixed.InputSource != SourceOpenRouter || math.Abs(prefixed.PricedUSD-(1+15+0.3+3.75)) > 1e-9 {
		t.Fatalf("OR fallback dims: %+v", prefixed)
	}
	if _, ok := c.Match("deepseek-chat"); ok {
		t.Fatal("bare slug matched")
	}
	if got := c.Estimate("gpt-5.4", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000, CacheWrite: 1000000}); math.Abs(got.PricedUSD-21.5) > 1e-9 {
		t.Fatalf("reseller changed bare first-party: %+v", got)
	}
}

func TestEstimateOpenRouterVendorAndFamilyBoundaries(t *testing.T) {
	modelsDev := []byte(`{
		"openai":{"models":{"gpt-5.4":{"cost":{"input":2.5,"output":15}}}},
		"acme":{"models":{
			"claude-sonnet-4-6":{"cost":{"input":0.4,"output":1.5}},
			"gpt-5.4":{"cost":{"input":0.05,"output":0.06}}
		}},
		"reseller":{"models":{"claude-sonnet-4-6":{"cost":{"input":0.01}}}},
		"openrouter":{"models":{"anthropic/claude-sonnet-4-6":{"cost":{"input":0.9,"output":9}}}}
	}`)
	base, err := ParseModelsDev(modelsDev, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	orRaw := []byte(`{"data":[
		{"id":"acme/claude-sonnet-4-6","pricing":{"prompt":"0.000002"}},
		{"id":"acme/gpt-5.4","pricing":{"prompt":"0.000003","completion":"0.000006"}},
		{"id":"openai/custom-family","pricing":{"prompt":"0.000004","completion":"0.000005"}},
		{"id":"anthropic/claude-sonnet-4-6","pricing":{"prompt":"0.0000008"}}
	]}`)
	or, err := ParseOpenRouter(orRaw, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	c := base.WithOpenRouter(or)
	withBuiltin := Builtin().WithOpenRouter(or)

	// Explicit openrouter/ IDs require vendor and slug, so bare family names
	// never borrow first-party builtin rates.
	for _, id := range []string{
		"openrouter/gpt-5.4", "openrouter/claude-sonnet-4-6", "openrouter/gemini-2.5-pro",
		"openrouter/", "openrouter/anthropic", "openrouter//claude-sonnet-4-6", "openrouter/anthropic/",
	} {
		if _, ok := c.Match(id); ok {
			t.Errorf("openrouter bare family %s matched", id)
		}
		if e := c.Estimate(id, Tokens{Input: 1000000, Output: 1000000}); e.Matched || e.PricedTokens != 0 || e.UnpricedTokens != 2000000 {
			t.Errorf("openrouter bare family %s estimate: %+v", id, e)
		}
	}
	if e := withBuiltin.Estimate("claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000, CacheWrite: 1000000}); !e.Matched || math.Abs(e.PricedUSD-22.05) > 1e-9 || e.InputSource != SourceBuiltin {
		t.Fatalf("builtin bare first-party changed: %+v", e)
	}
	if e := withBuiltin.Estimate("gpt-5.4", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000}); !e.Matched || math.Abs(e.PricedUSD-17.75) > 1e-9 || e.InputSource != SourceBuiltin {
		t.Fatalf("builtin bare gpt changed: %+v", e)
	}
	if e := withBuiltin.Estimate("openai/gpt-5.4", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000}); !e.Matched || math.Abs(e.PricedUSD-17.75) > 1e-9 || e.InputSource != SourceBuiltin {
		t.Fatalf("first-party openai/gpt changed: %+v", e)
	}

	// Exact vendor collisions use that vendor's scoped rates even when the slug
	// looks like a first-party family, and still reject absent aliases.
	if e := c.Estimate("acme/claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-3.5) > 1e-9 || e.InputSource != SourceOpenRouter || e.OutputSource != SourceModelsDev {
		t.Fatalf("acme claude collision: %+v", e)
	}
	if e := c.Estimate("acme/gpt-5.4", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-9) > 1e-9 || e.InputSource != SourceOpenRouter || e.OutputSource != SourceOpenRouter {
		t.Fatalf("acme gpt collision: %+v", e)
	}
	if e := c.Estimate("reseller/claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-0.01) > 1e-9 || e.InputSource != SourceModelsDev || e.OutputSource != "" || e.UnpricedTokens != 1000000 {
		t.Fatalf("reseller exact scoped: %+v", e)
	}
	for _, id := range []string{
		"reseller/gpt-5.4", "other/claude-sonnet-4-6", "openai/claude-sonnet-4-6", "anthropic/gpt-5.4",
		"openrouter/openai/claude-sonnet-4-6", "openrouter/anthropic/gpt-5.4",
	} {
		if _, ok := c.Match(id); ok {
			t.Errorf("fabricated alias %s matched", id)
		}
	}

	// Exact scoped catalog entries under a first-party vendor with an unknown
	// family still match instead of being suppressed by the vendor guard.
	if e := c.Estimate("openai/custom-family", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-9) > 1e-9 || e.InputSource != SourceOpenRouter || e.OutputSource != SourceOpenRouter {
		t.Fatalf("unknown first-party family exact: %+v", e)
	}
	if e := c.Estimate("openrouter/openai/custom-family", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-9) > 1e-9 || e.InputSource != SourceOpenRouter {
		t.Fatalf("explicit unknown first-party family exact: %+v", e)
	}
	for _, id := range []string{"openai/unknown-family", "google/custom-family", "openrouter/openai/unknown-family"} {
		if _, ok := c.Match(id); ok {
			t.Errorf("unknown first-party alias %s matched", id)
		}
	}

	// Exact OpenRouter IDs overlay first-party and scoped identities, including
	// the explicit prefix, without affecting bare first-party lookups.
	if e := c.Estimate("anthropic/claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-9.8) > 1e-9 || e.InputSource != SourceOpenRouter || e.OutputSource != SourceModelsDev {
		t.Fatalf("exact first-party OR ID: %+v", e)
	}
	if e := c.Estimate("openrouter/anthropic/claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-9.8) > 1e-9 || e.InputSource != SourceOpenRouter || e.OutputSource != SourceModelsDev {
		t.Fatalf("explicit exact first-party OR ID: %+v", e)
	}
	if e := withBuiltin.Estimate("anthropic/claude-sonnet-4-6", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-15.8) > 1e-9 || e.InputSource != SourceOpenRouter || e.OutputSource != SourceBuiltin {
		t.Fatalf("first-party OR overlay: %+v", e)
	}
	if e := c.Estimate("openrouter/acme/gpt-5.4", Tokens{Input: 1000000, Output: 1000000}); !e.Matched || math.Abs(e.PricedUSD-9) > 1e-9 || e.InputSource != SourceOpenRouter {
		t.Fatalf("explicit exact OR ID: %+v", e)
	}
}

func TestModelsDevRelaxedProvidersAndOpenRouterData(t *testing.T) {
	raw := []byte(`{
		"deepseek":{"models":{"deepseek-r1":{"cost":{"input":0.55,"output":2.19}}}},
		"openrouter":{"models":{"deepseek/deepseek-r1":{"cost":{"input":0.6,"output":2.2,"cache_read":0.06}}}},
		"reseller":{"models":{"deepseek-r1":{"cost":{"input":0.01}},"deepseek/deepseek-r1":{"cost":{"input":0.02}}}},
		"anthropic":{"models":{"claude-sonnet-4-6":{"cost":{"input":3,"output":15}}}}
	}`)
	c, err := ParseModelsDev(raw, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := c.Match("deepseek/deepseek-r1"); !ok || r.Input.USDPerMillion != 0.55 || r.Output.USDPerMillion != 2.19 {
		t.Fatalf("provider identity: %+v %v", r, ok)
	}
	if r, ok := c.Match("openrouter/deepseek/deepseek-r1"); !ok || r.Input.USDPerMillion != 0.6 || !r.CacheRead.Known {
		t.Fatalf("models.dev openrouter identity: %+v %v", r, ok)
	}
	if _, ok := c.Match("deepseek-r1"); ok {
		t.Fatal("slug-only matched")
	}
	if _, ok := c.Match("openrouter/deepseek-r1"); ok {
		t.Fatal("slug-only openrouter matched")
	}
	// A reseller provider keyed by a different provider name never shadows the
	// exact vendor/provider identity.
	if r, ok := c.Match("openrouter/deepseek/deepseek-r1"); !ok || r.Input.USDPerMillion != 0.6 {
		t.Fatalf("reseller shadowed: %+v %v", r, ok)
	}
	if r, ok := c.Match("deepseek/deepseek-r1"); !ok || r.Input.USDPerMillion != 0.55 {
		t.Fatalf("reseller shadowed vendor identity: %+v %v", r, ok)
	}
}

func TestEstimateOpenRouterPricingValidation(t *testing.T) {
	raw := []byte(`{"data":[
		{"id":"acme/free","pricing":{"prompt":"0","completion":"0.0"}},
		{"id":"acme/partial","pricing":{"prompt":"0.000001","completion":"-1","input_cache_read":"0.0000001","input_cache_write":"0.0000002"}},
		{"id":"acme/dupe","pricing":{"prompt":"0.000001"}},
		{"id":"acme/dupe","pricing":{"prompt":"9"}},
		{"id":"noslash","pricing":{"prompt":"0.000001"}}
	]}`)
	c, err := ParseOpenRouter(raw, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if c.Metadata().Source != SourceOpenRouter || c.Metadata().AsOf != "2026-12-01" {
		t.Fatalf("metadata %+v", c.Metadata())
	}
	free := c.Estimate("openrouter/acme/free", Tokens{Input: 10, Output: 5})
	if !free.Matched || free.PricedUSD != 0 || free.PricedTokens != 15 || free.UnpricedTokens != 0 || free.InputSource != SourceOpenRouter {
		t.Fatalf("free: %+v", free)
	}
	partial := c.Estimate("openrouter/acme/partial", Tokens{Input: 1000000, Output: 7, CacheRead: 1000000, CacheWrite: 1000000})
	if !partial.Matched || math.Abs(partial.PricedUSD-(1+0.1+0.2)) > 1e-9 || partial.PricedTokens != 3000000 || partial.UnpricedTokens != 7 || partial.OutputSource != "" {
		t.Fatalf("partial: %+v", partial)
	}
	if r, ok := c.Match("acme/free"); !ok || r.Input.USDPerMillion != 0 || !r.Input.Known {
		t.Fatalf("exact vendor/slug: %+v %v", r, ok)
	}
	if r, ok := c.Match("acme/dupe"); !ok || r.Input.USDPerMillion != 1 {
		t.Fatalf("duplicate: %+v %v", r, ok)
	}
	bad := []string{
		`null`, `[]`, `{}`, `{"data":null}`, `{"data":[]}`, `{"data":{}}`,
		`{"data":[{"id":"a/b","pricing":null}]}`,
		`{"data":[{"id":"a/b","pricing":[]}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":"-2"}}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":"abc"}}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":"NaN"}}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":1}}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":null}}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":""}}]}`,
		`{"data":[{"id":"a/b","pricing":{"prompt":"10000001"}}]}`,
	}
	for _, raw := range bad {
		if _, err := ParseOpenRouter([]byte(raw), "2026-12-01"); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := ParseOpenRouter(raw, "not-a-date"); err == nil {
		t.Fatal("accepted invalid asOf")
	}
	// Bound: one row beyond the model cap is rejected before catalog growth.
	var b strings.Builder
	b.WriteString(`{"data":[`)
	for i := 0; i < maxOpenRouterCatalogModels+1; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":"v/m%d","pricing":{"prompt":"0.000001"}}`, i)
	}
	b.WriteString(`]}`)
	if _, err := ParseOpenRouter([]byte(b.String()), "2026-12-01"); err == nil {
		t.Fatal("accepted over-bound catalog")
	}
}
