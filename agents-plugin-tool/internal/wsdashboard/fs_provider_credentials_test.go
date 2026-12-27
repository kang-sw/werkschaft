package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

// TestProviderCredentialHTTPAuthStoreProtected mirrors the keyring guards for
// the HTTP auth store and its staged write.
func TestProviderCredentialHTTPAuthStoreProtected(t *testing.T) {
	dir := filepath.Dir(keyringFixture(t))
	for _, base := range []string{wshttpauth.FileName, wshttpauth.FileName + ".staged"} {
		t.Run(base, func(t *testing.T) {
			store := filepath.Join(dir, base)
			if err := os.WriteFile(store, []byte("k"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Remove(store) })
			alias := filepath.Join(t.TempDir(), "alias.txt")
			if err := os.Link(store, alias); err != nil {
				t.Skipf("hardlinks unavailable: %v", err)
			}
			for name, guard := range map[string]*ProviderCredentialProtection{
				"provider": NewProviderCredentialProtection(),
				"file":     NewFileCredentialProtection(),
			} {
				if !guard.DeniesName(store) {
					t.Errorf("%s: store name not denied", name)
				}
				if err := guard.CheckPath(store); err == nil {
					t.Errorf("%s: store path allowed", name)
				}
				f, err := os.Open(alias)
				if err != nil {
					t.Fatal(err)
				}
				info, _ := f.Stat()
				if err := guard.CheckOpened(f, info); err == nil {
					t.Errorf("%s: hardlink alias of store allowed", name)
				}
				f.Close()
				if err := guard.CheckGitWorktreeCredentials(); err == nil {
					t.Errorf("%s: git guard missed store hard link", name)
				}
			}
		})
	}
}

func TestProviderCredentialHTTPAuthStoreCommittedSymlinkTarget(t *testing.T) {
	store := filepath.Join(filepath.Dir(keyringFixture(t)), wshttpauth.FileName)
	target := filepath.Join(t.TempDir(), "real-store.json")
	if err := os.WriteFile(target, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, store); err != nil {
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
		t.Error("symlink target identity of the HTTP auth store allowed")
	}
}

// AliasNamesUnder lets a caller that joins names onto one root spelling deny
// a base configured through another: a symlinked spelling of the root, the
// resolved base under a symlinked root, and a link outside the root that
// points straight at a directory inside it.
func TestProviderCredentialAliasNamesUnderSymlinkSpellings(t *testing.T) {
	isolateCredentialComparisonEnvironment(t)
	real := wstestutil.CanonicalTempDir(t)
	if err := os.MkdirAll(filepath.Join(real, "gh"), 0o700); err != nil {
		t.Fatal(err)
	}
	links := wstestutil.CanonicalTempDir(t)
	alias := filepath.Join(links, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(links, "outside"), 0o700); err != nil {
		t.Fatal(err)
	}
	direct := filepath.Join(links, "outside", "gh-link")
	if err := os.Symlink(filepath.Join(real, "gh"), direct); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, base, root string }{
		{"base through symlinked root", filepath.Join(alias, "gh"), real},
		{"resolved base under symlinked root", filepath.Join(real, "gh"), alias},
		{"direct link outside root, canonical root", direct, real},
		{"direct link outside root, symlinked root", direct, alias},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GH_CONFIG_DIR", tc.base)
			p := NewFileCredentialProtection()
			hosts := filepath.Join(tc.root, "gh", "hosts.yml")
			if p.DeniesName(hosts) {
				t.Fatalf("fixture already denies %s by name; the case proves nothing", hosts)
			}
			p.AliasNamesUnder(tc.root, "relative", `//server/share`)
			for _, denied := range []string{hosts, filepath.Join(tc.root, "gh"), filepath.Join(real, "gh", "hosts.yml")} {
				if !p.DeniesName(denied) {
					t.Errorf("DeniesName(%s) = false after AliasNamesUnder(%s)", denied, tc.root)
				}
			}
			for _, ordinary := range []string{filepath.Join(tc.root, "a.go"), filepath.Join(tc.root, "gh-other", "x"), tc.root} {
				if p.DeniesName(ordinary) {
					t.Errorf("DeniesName(%s) = true for an ordinary path", ordinary)
				}
			}
		})
	}
}
