package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestProviderCredentialProtectionMissingName(t *testing.T) {
	t.Setenv(wsstate.EnvCacheHome, t.TempDir())
	path, err := wscred.DefaultPath("")
	if err != nil {
		t.Fatal(err)
	}
	guard := NewProviderCredentialProtection()
	if info, err := guard.deny.stat(path); info != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat of missing credential = %v, %v", info, err)
	}
	if err := guard.checkIdentityError(); err != nil {
		t.Fatalf("missing name invalidated the guard: %v", err)
	}
	if !guard.DeniesName(path) {
		t.Fatal("missing credential name was not protected")
	}
}

func keyringFixture(t *testing.T) (keyring string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(wsstate.EnvCacheHome, t.TempDir())
	path, err := wscred.DefaultPath("")
	if err != nil {
		t.Fatal(err)
	}
	keyring = filepath.Join(filepath.Dir(path), wssecret.KeyringName)
	if err := os.MkdirAll(filepath.Dir(keyring), 0o700); err != nil {
		t.Fatal(err)
	}
	return keyring
}

func TestProviderCredentialKeyringProtected(t *testing.T) {
	keyring := keyringFixture(t)
	if err := os.WriteFile(keyring, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, guard := range map[string]*ProviderCredentialProtection{
		"provider": NewProviderCredentialProtection(),
		"file":     NewFileCredentialProtection(),
	} {
		if !guard.DeniesName(keyring) {
			t.Errorf("%s: keyring name not denied", name)
		}
		if err := guard.CheckPath(keyring); err == nil {
			t.Errorf("%s: keyring path allowed", name)
		}
		if err := guard.CheckGitWorktreeCredentials(); err != nil {
			t.Errorf("%s: ordinary keyring refused by git guard: %v", name, err)
		}
	}
}

func TestProviderCredentialKeyringHardlinkAndGitGuard(t *testing.T) {
	keyring := keyringFixture(t)
	if err := os.WriteFile(keyring, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias.txt")
	if err := os.Link(keyring, alias); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	for name, guard := range map[string]*ProviderCredentialProtection{
		"provider": NewProviderCredentialProtection(),
		"file":     NewFileCredentialProtection(),
	} {
		f, err := os.Open(alias)
		if err != nil {
			t.Fatal(err)
		}
		info, _ := f.Stat()
		if err := guard.CheckOpened(f, info); err == nil {
			t.Errorf("%s: hardlink alias of keyring allowed", name)
		}
		f.Close()
		if err := guard.CheckGitWorktreeCredentials(); err == nil {
			t.Errorf("%s: git guard missed keyring hard link", name)
		}
	}
}

func TestProviderCredentialKeyringCommittedSymlinkTarget(t *testing.T) {
	keyring := keyringFixture(t)
	target := filepath.Join(t.TempDir(), "real-keyring.json")
	if err := os.WriteFile(target, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, keyring); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	guard := NewProviderCredentialProtection()
	f, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()
	if err := guard.CheckOpened(f, info); err == nil {
		t.Error("symlink target identity of keyring allowed")
	}
	if err := guard.CheckGitWorktreeCredentials(); err == nil {
		t.Error("git guard missed keyring symlink")
	}
}
