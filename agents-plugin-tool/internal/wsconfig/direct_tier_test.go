package wsconfig

import "testing"

func TestDirectPiTierAliasTokens(t *testing.T) {
	harnessCases := map[string]string{
		"pi":     "pi-rpc",
		" PI ":   "pi-rpc",
		"pi-rpc": "pi-rpc",
		"werk":   "werk",
		"claude": "claude",
		"":       "",
	}
	for in, want := range harnessCases {
		if got := DirectTierHarness(in); got != want {
			t.Errorf("DirectTierHarness(%q) = %q, want %q", in, got, want)
		}
	}

	tokenCases := map[string]string{
		"pi.small":     "pi-rpc.small",
		"pi.medium":    "pi-rpc.medium",
		"pi.large":     "pi-rpc.large",
		"pi.xlarge":    "pi-rpc.xlarge",
		"PI.LARGE":     "pi-rpc.large",
		" pi.medium":   "pi-rpc.medium",
		"pi-rpc.small": "pi-rpc.small",
		"werk.small":   "werk.small",
		"claude.large": "claude.large",
		// Negative admissions: malformed, bare and unknown sizes keep their
		// raw spelling so downstream validation refuses them.
		"pi":      "pi",
		"pi.":     "pi.",
		"pi.huge": "pi.huge",
		"small":   "small",
		"medium":  "medium",
		"":        "",
	}
	for in, want := range tokenCases {
		if got := DirectTierToken(in); got != want {
			t.Errorf("DirectTierToken(%q) = %q, want %q", in, got, want)
		}
	}

	for _, key := range []string{
		ItemAgentTierRoutingDynamicClassifier,
		ItemCompanionWorkTier,
		"dashboard.companion_body_tier",
	} {
		if got := DirectTierSelectorValue(key, "pi.small"); got != "pi-rpc.small" {
			t.Errorf("selector %s pi.small = %q, want pi-rpc.small", key, got)
		}
		if got := DirectTierSelectorValue(key, "pi.huge"); got != "pi.huge" {
			t.Errorf("selector %s pi.huge = %q, want raw refusal value", key, got)
		}
	}
	for key, value := range map[string]string{
		"global.test":         "pi.small",
		ItemAgentTierAliases:  "pi.small",
		ItemAgentTierRouting:  "pi.small",
		"dashboard.companion": "pi.small",
	} {
		if got := DirectTierSelectorValue(key, value); got != value {
			t.Errorf("non-selector %s = %q, want unchanged %q", key, got, value)
		}
	}

	// Raw stored selector bytes are never rewritten on read.
	opts := Options{ConfigHome: t.TempDir()}
	resolver := NewResolver(opts, nil, nil, nil)
	if err := resolver.Set(ItemCompanionWorkTier, "pi.small", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Overrides[ItemCompanionWorkTier]; got != "pi.small" {
		t.Fatalf("stored selector was canonicalized on load: %q", got)
	}
}
