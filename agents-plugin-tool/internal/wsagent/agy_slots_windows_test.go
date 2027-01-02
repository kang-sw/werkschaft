//go:build windows

package wsagent

import (
	"path/filepath"
	"testing"
)

func TestAgyEphemeralSlotAuthSeedWindowsOwnerOnlyDACL(t *testing.T) {
	t.Parallel()
	home, _ := agySlotFixture(t)
	state := t.TempDir()
	spec := StartSpec{Ephemeral: true, AccountConfigDir: home, ephemeralStateDir: state}
	if err := agySeedEphemeralSlotAuth(spec); err != nil {
		t.Fatal(err)
	}
	assertMCPConfigOwnerOnly(t, filepath.Join(state, "antigravity-cli", "antigravity-oauth-token"), 0)
}
