package main

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"testing"
)

// ordinaryCLIInventory selects legacy full discovery for inventory tests.
func ordinaryCLIInventory(t *testing.T, configHome string) {
	t.Helper()
	r := wsconfig.NewResolver(wsconfig.Options{ConfigHome: configHome}, nil, nil, nil)
	if err := r.Set(wsconfig.ItemMCPCodeMode+".all", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Unset(wsconfig.ItemMCPCodeMode+".all", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal})
	})
}
