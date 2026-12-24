package wsremote

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wssecret"
)

// fixtureProtector is a fixed machine identity, so no test reads host identity
// and every reopen of one fixture database agrees on the same keyring.
var fixtureProtector = wssecret.MachineProtector(wssecret.ProtectorMachineID,
	func() string { return "0123456789abcdef0123456789abcdef" })

// fixtureSecrets opens the keyring beside the fixture database at
// <db-dir>/auth. A missing keyring file is a valid (absent) handle.
func fixtureSecrets(t testing.TB, dbPath string) *wssecret.Keyring {
	t.Helper()
	k, err := wssecret.OpenWithProtector(filepath.Join(filepath.Dir(dbPath), "auth"), fixtureProtector)
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatalf("open the fixture keyring: %v", err)
	}
	return k
}

// openFixtureBridgeStore is OpenBridgeStore with the fixture keyring filled in.
func openFixtureBridgeStore(t testing.TB, path string, opts BridgeStoreOptions) (*BridgeStore, error) {
	t.Helper()
	opts.Secrets = fixtureSecrets(t, path)
	return OpenBridgeStore(path, opts)
}

func TestBridgeStoreRequiresSecrets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "never-created")
	s, err := OpenBridgeStore(filepath.Join(dir, BridgeDBName), BridgeStoreOptions{})
	if err == nil {
		_ = s.Close()
		t.Fatal("OpenBridgeStore accepted a nil keyring")
	}
	if !errors.Is(err, errBridgeSecretsRequired) {
		t.Fatalf("err = %v, want errBridgeSecretsRequired", err)
	}
	if _, statErr := os.Stat(dir); statErr == nil {
		t.Fatal("nil-keyring rejection touched the disk")
	}
}

func TestBridgeStoreFixtureSecretsStableAcrossReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	for i := 0; i < 2; i++ {
		s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
