package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func disabledHarnessMiniSetPolicy(t *testing.T, opts wsconfig.Options, value string) {
	t.Helper()
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	var err error
	if value == "" {
		err = resolver.Unset(wsconfig.ItemAgentDisabledHarnesses, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	} else {
		err = resolver.Set(wsconfig.ItemAgentDisabledHarnesses, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	}
	if err != nil {
		t.Fatalf("set disabled harnesses %q: %v", value, err)
	}
}

func TestDisabledHarnessMiniCatalogFiltersDisabledAndRestores(t *testing.T) {
	s, key := doTestServer(t)
	opts := s.sessionConfigOptions(key)
	for _, harness := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendPiRPC} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "small", "", harness+"-small", harness, "low"); err != nil {
			t.Fatalf("set %s small tier: %v", harness, err)
		}
	}
	available := func(harness string) string {
		switch harness {
		case wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendPiRPC:
			return ""
		default:
			return "offline"
		}
	}
	catalog := s.NewMiniTierCatalog(available)
	catalog.Refresh(key, wsagent.BackendClaude)
	baseline := catalog.AvailableHarnesses()
	for _, want := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendPiRPC} {
		if !slices.Contains(baseline, want) {
			t.Fatalf("baseline available harnesses = %v, missing %s", baseline, want)
		}
	}

	disabledHarnessMiniSetPolicy(t, opts, wsagent.BackendClaude+","+wsagent.BackendCodex)
	catalog.Refresh(key, wsagent.BackendClaude)
	filtered := catalog.AvailableHarnesses()
	if slices.Contains(filtered, wsagent.BackendClaude) || slices.Contains(filtered, wsagent.BackendCodex) ||
		!slices.Contains(filtered, wsagent.BackendPiRPC) {
		t.Fatalf("available harnesses while claude/codex disabled = %v", filtered)
	}
	for _, harness := range []string{wsagent.BackendClaude, wsagent.BackendCodex} {
		_, err := catalog.Resolve(context.Background(), harness, wsagent.BackendClaude, key)
		if !errors.Is(err, wsconfig.ErrDisabledHarness) {
			t.Fatalf("Resolve(%s) = %v, want wrapped ErrDisabledHarness", harness, err)
		}
		var unavailable *wsagent.MiniUnavailableError
		if !errors.As(err, &unavailable) || unavailable.Code != "disabled_harness" || unavailable.Harness != harness ||
			!strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), "Harness adapters settings") {
			t.Fatalf("Resolve(%s) unavailable = %#v (%v)", harness, unavailable, err)
		}
	}
	// Empty explicit selector falls back to the lead harness and is refused
	// with the same canonical disabled error.
	_, err := catalog.Resolve(context.Background(), "", wsagent.BackendClaude, key)
	if !errors.Is(err, wsconfig.ErrDisabledHarness) {
		t.Fatalf("Resolve lead claude fallback = %v, want wrapped ErrDisabledHarness", err)
	}

	disabledHarnessMiniSetPolicy(t, opts, "")
	catalog.Refresh(key, wsagent.BackendClaude)
	restored := catalog.AvailableHarnesses()
	if !slices.Equal(restored, baseline) {
		t.Fatalf("restored available harnesses = %v, want %v", restored, baseline)
	}
	tier, err := catalog.Resolve(context.Background(), wsagent.BackendClaude, wsagent.BackendClaude, key)
	if err != nil || tier.Harness != wsagent.BackendClaude || tier.Model != "claude-small" || tier.Effort != "low" {
		t.Fatalf("restored claude tier = %+v, %v", tier, err)
	}
}

func TestDisabledHarnessMiniCatalogKeepsPersistedPiSelectorUnaliased(t *testing.T) {
	s, key := doTestServer(t)
	opts := s.sessionConfigOptions(key)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, "small", "", "pi-rpc-small", wsagent.BackendPiRPC, "high"); err != nil {
		t.Fatal(err)
	}
	catalog := s.NewMiniTierCatalog(func(harness string) string {
		if harness == wsagent.BackendPiRPC {
			return ""
		}
		return "offline"
	})

	disabledHarnessMiniSetPolicy(t, opts, wsagent.BackendPiRPC)
	catalog.Refresh(key, wsagent.BackendClaude)
	if slices.Contains(catalog.AvailableHarnesses(), wsagent.BackendPiRPC) {
		t.Fatalf("pi-rpc listed while disabled: %v", catalog.AvailableHarnesses())
	}
	_, err := catalog.Resolve(context.Background(), wsagent.BackendPiRPC, wsagent.BackendClaude, key)
	var unavailable *wsagent.MiniUnavailableError
	if !errors.Is(err, wsconfig.ErrDisabledHarness) || !errors.As(err, &unavailable) ||
		unavailable.Code != "disabled_harness" || unavailable.Harness != wsagent.BackendPiRPC {
		t.Fatalf("disabled pi-rpc = %#v (%v)", unavailable, err)
	}
	// Stored legacy spelling "pi" is never aliased to pi-rpc on read, even when
	// pi-rpc is disabled; it stays a separate unavailable selector.
	_, err = catalog.Resolve(context.Background(), wsagent.BackendPi, wsagent.BackendClaude, key)
	unavailable = nil
	if errors.As(err, &unavailable) && unavailable.Code == "disabled_harness" {
		t.Fatalf("persisted pi selector was aliased to disabled pi-rpc: %#v", unavailable)
	}

	disabledHarnessMiniSetPolicy(t, opts, "")
	catalog.Refresh(key, wsagent.BackendClaude)
	restored, err := catalog.Resolve(context.Background(), wsagent.BackendPiRPC, wsagent.BackendClaude, key)
	if err != nil || restored.Harness != wsagent.BackendPiRPC || restored.Model != "pi-rpc-small" || restored.Effort != "high" {
		t.Fatalf("restored pi-rpc = %+v, %v", restored, err)
	}
}
