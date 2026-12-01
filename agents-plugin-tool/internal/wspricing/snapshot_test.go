package wspricing

import (
	"os"
	"testing"
)

// This fixture retains real first-party entries (including unrelated Google
// models and cost tier fields) from https://models.dev/api.json on 2026-12-01.
func TestModelsDevRealFirstPartySnapshot(t *testing.T) {
	raw, err := os.ReadFile("testdata/models-dev-first-party.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseModelsDev(raw, "2026-12-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"claude-sonnet-4-6", "claude-opus-5-5", "claude-haiku-5-5", "gpt-5.4", "gpt-5.3-codex", "gemini-3.8-flash", "gemini-2.5-pro"} {
		if _, ok := c.Match(id); !ok {
			t.Errorf("real ID missing %s", id)
		}
	}
	if _, ok := c.Match("gemini-4-neon-high"); ok {
		t.Fatal("internal codename guessed")
	}
	if e := c.Estimate("gpt-5.4", Tokens{Input: 1000000, Output: 1000000, CacheRead: 1000000, CacheWrite: 1000000}); e.PricedUSD != 17.75 || e.UnpricedTokens != 1000000 {
		t.Fatal(e)
	}
}
