package wspricing

import (
	"math"
	"testing"
)

func TestEstimateDimensionsAndMatching(t *testing.T) {
	c := Builtin()
	for _, id := range []string{"claude-sonnet-4-6", "anthropic/claude-sonnet-4-6", "claude-haiku-4.5", "gpt-5.4", "openai/gpt-5.3-codex", "gemini-3.8-flash", "google/gemini-2.5-pro"} {
		if _, ok := c.Match(id); !ok {
			t.Errorf("unmatched real harness ID %s", id)
		}
	}
	for _, id := range []string{"gemini-4-neon-high", "unknown", "reseller/claude-sonnet-4-6", "gpt-5.4-made-up", "openai/claude-sonnet-4-6"} {
		if _, ok := c.Match(id); ok {
			t.Errorf("guessed %s", id)
		}
	}
	e := c.Estimate("claude-sonnet-4-6", Tokens{Input: 1000000, Output: 2000000, CacheRead: 3000000, CacheWrite: 4000000})
	if math.Abs(e.PricedUSD-48.9) > 1e-10 || e.PricedTokens != 10000000 || e.UnpricedTokens != 0 || !e.Matched {
		t.Fatalf("dimensions: %+v", e)
	}
	e = c.Estimate("gpt-5.4", Tokens{Input: 100, CacheWrite: 50})
	if e.PricedTokens != 100 || e.UnpricedTokens != 50 || !e.Matched {
		t.Fatalf("partial: %+v", e)
	}
	e = c.Estimate("unknown", Tokens{Input: 3, Output: 4, CacheRead: 5, CacheWrite: 6})
	if e.PricedTokens != 0 || e.UnpricedTokens != 18 || e.Matched || e.PricedUSD != 0 {
		t.Fatalf("unknown: %+v", e)
	}
	if e = c.Estimate("gpt-5.4", Tokens{}); e.PricedTokens != 0 || e.UnpricedTokens != 0 {
		t.Fatal(e)
	}
	if EstimateBuiltin("gpt-5.4", Tokens{Input: 1000000}).PricedUSD != 2.5 {
		t.Fatal("convenience")
	}
}

func TestModelsDevValidationAndFirstParty(t *testing.T) {
	raw := []byte(`{"openai":{"models":{"gpt-test":{"cost":{"input":2,"output":8,"cache_read":0}}}},"google":{"models":{"imagen-4":{"cost":{"input":2}}}},"reseller":{"models":{"gpt-test":{"cost":{"input":0.01,"output":0.01}}}}}`)
	c, err := ParseModelsDev(raw, "2026-12-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Estimate("openai/gpt-test", Tokens{Input: 1000000, Output: 1000000, CacheRead: 7, CacheWrite: 3})
	if e.PricedUSD != 10 || e.PricedTokens != 2000007 || e.UnpricedTokens != 3 {
		t.Fatal(e)
	}
	if c.Metadata().Source != "models.dev" || c.Metadata().AsOf != "2026-12-01T00:00:00Z" {
		t.Fatal(c.Metadata())
	}
	for _, bad := range []string{`null`, `[]`, `{}`, `{"openai":{"models":{}}}`, `{"openai":{"models":{"gpt-x":{"cost":{"input":-1}}}}}`, `{"openai":{"models":{"gpt-x":{"cost":{"output":10000001}}}}}`, `{"openai":{"models":{"gpt-x":{"cost":{"input":null}}}}}`, `{"openai":{"models":{"gpt-x":{"cost":{"input":"2"}}}}}`, `{"openai":{"models":{"claude-x":{"cost":{"input":2}}}}}`} {
		if _, err := ParseModelsDev([]byte(bad), "2026-12-01"); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
