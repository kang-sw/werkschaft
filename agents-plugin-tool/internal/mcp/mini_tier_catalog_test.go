package mcp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestMiniTierCatalogPersistedPiSelectorStaysUnaliased(t *testing.T) {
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
	catalog.Refresh(key, wsagent.BackendClaude)
	if got := catalog.AvailableHarnesses(); !slices.Equal(got, []string{wsagent.BackendPiRPC}) {
		t.Fatalf("available harnesses = %v, want only canonical pi-rpc", got)
	}
	got, err := catalog.Resolve(context.Background(), wsagent.BackendPiRPC, wsagent.BackendClaude, key)
	if err != nil || got.Harness != wsagent.BackendPiRPC || got.Model != "pi-rpc-small" || got.Effort != "high" {
		t.Fatalf("canonical pi-rpc = %+v, %v", got, err)
	}
	// A persisted selector spelling "pi" is never aliased on read in the
	// catalog, even while pi-rpc is available.
	_, err = catalog.Resolve(context.Background(), wsagent.BackendPi, wsagent.BackendClaude, key)
	var unavailable *wsagent.MiniUnavailableError
	if !errors.As(err, &unavailable) || unavailable.Harness != wsagent.BackendPi {
		t.Fatalf("persisted pi selector = %v, want unavailable pi", err)
	}
	// Mini selection is small-only: a dotted selector is not expanded or aliased.
	if _, err := catalog.Resolve(context.Background(), "pi-rpc.medium", wsagent.BackendClaude, key); err == nil {
		t.Fatal("dotted mini selector resolved")
	}
	if _, err := catalog.Resolve(context.Background(), "pi.small", wsagent.BackendClaude, key); err == nil {
		t.Fatal("persisted pi.small selector resolved")
	}
}
