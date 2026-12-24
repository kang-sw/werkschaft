package wsdashboard

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssecret"
)

// bridgeFixtureProtector is a fixed machine identity: no test reads host
// identity, and every reopen of one fixture database agrees on one keyring.
var bridgeFixtureProtector = wssecret.MachineProtector(wssecret.ProtectorMachineID,
	func() string { return "0123456789abcdef0123456789abcdef" })

// openFixtureBridgeStore opens a bridge store whose keyring lives beside the
// database at <db-dir>/auth. A missing keyring file is a valid absent handle.
func openFixtureBridgeStore(t testing.TB, path string, opts wsremote.BridgeStoreOptions) (*wsremote.BridgeStore, error) {
	t.Helper()
	k, err := wssecret.OpenWithProtector(filepath.Join(filepath.Dir(path), "auth"), bridgeFixtureProtector)
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatalf("open the fixture keyring: %v", err)
	}
	opts.Secrets = k
	return wsremote.OpenBridgeStore(path, opts)
}
