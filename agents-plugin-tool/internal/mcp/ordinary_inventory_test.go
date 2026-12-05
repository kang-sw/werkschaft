package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// ordinaryToolInventory selects the full discovery contract for tests of
// individual tool schemas and legacy direct-tool gating.
func ordinaryToolInventory(t *testing.T, s *Server) {
	t.Helper()
	r := s.sessionResolver(s.connectionSessionKey(), builtinConfigDefaults())
	t.Cleanup(func() {
		_ = r.Unset(wsconfig.ItemMCPCodeMode+".all", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	})
	if err := r.Set(wsconfig.ItemMCPCodeMode+".all", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	// Fixtures may have probed discovery during login before selecting this surface.
	s.codeModeMu.Lock()
	s.codeModeResolved = false
	s.codeModeMu.Unlock()
}
