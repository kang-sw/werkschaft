package wsremote

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssecret"
)

// bridgeWithKeyring builds a bridge over a store sealed by protector, reusing
// the fixture's mailbox and directory. No host identity is read.
func bridgeWithKeyring(t *testing.T, protector wssecret.Protector) (*Bridge, string) {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	dir := t.TempDir()
	k, err := wssecret.OpenWithProtector(filepath.Join(dir, "auth"), protector)
	if err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		t.Fatal(err)
	}
	if err = k.Ensure(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenBridgeStore(filepath.Join(dir, BridgeDBName), BridgeStoreOptions{Secrets: k})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	opts := f.opts
	opts.Store = store
	b, err := NewBridge(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b, dir
}

func TestBridgeStatusProtectionWarningSaltOnly(t *testing.T) {
	b, dir := bridgeWithKeyring(t, wssecret.SaltOnlyProtector())
	got := b.ServeStatus().ProtectionWarning
	if got != BridgeProtectionWarning {
		t.Fatalf("warning=%q", got)
	}
	if strings.Contains(got, dir) || strings.ContainsRune(got, filepath.Separator) {
		t.Fatalf("warning leaks a path: %q", got)
	}
	if !strings.Contains(got, "salt-only") || !strings.Contains(got, "keyring") {
		t.Fatalf("warning must name the protector and the risk: %q", got)
	}
}

func TestBridgeStatusNoProtectionWarningWithMachineKeyring(t *testing.T) {
	b, _ := bridgeWithKeyring(t, fixtureProtector)
	if got := b.ServeStatus().ProtectionWarning; got != "" {
		t.Fatalf("machine-protected keyring warned: %q", got)
	}
}
