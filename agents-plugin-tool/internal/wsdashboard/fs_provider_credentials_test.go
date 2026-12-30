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

func TestProviderCredentialResolvedHandlePathNames(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	protected := filepath.Join(root, "credentials")
	guard := &ProviderCredentialProtection{deny: loadedDenySet([]string{protected})}
	for _, path := range []string{protected, filepath.Join(protected, "missing")} {
		if err := guard.CheckResolvedHandlePath(path); !errors.Is(err, errProviderCredentialPath) {
			t.Errorf("protected name %s: %v", path, err)
		}
	}
	for _, path := range []string{root, filepath.Join(root, "credentials-other"), filepath.Join(root, "missing")} {
		if err := guard.CheckResolvedHandlePath(path); err != nil {
			t.Errorf("benign path %s: %v", path, err)
		}
	}
}

func TestProviderCredentialResolvedHandlePathAliases(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(root, "real-directory")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("ancestor", func(t *testing.T) {
		alias := filepath.Join(root, "configured-directory")
		if err := os.Symlink(dir, alias); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		guard := &ProviderCredentialProtection{deny: loadedDenySet([]string{alias})}
		for _, path := range []string{dir, file, filepath.Join(dir, "missing")} {
			if guard.DeniesName(path) {
				t.Fatalf("alias fixture already denied by name: %s", path)
			}
			if err := guard.CheckResolvedHandlePath(path); !errors.Is(err, errProviderCredentialPath) {
				t.Errorf("protected ancestor identity %s: %v", path, err)
			}
		}
		if err := guard.CheckResolvedHandlePath(filepath.Join(root, "ordinary")); err != nil {
			t.Fatalf("benign sibling: %v", err)
		}
	})
	t.Run("leaf", func(t *testing.T) {
		alias := filepath.Join(root, "configured-file")
		if err := os.Link(file, alias); err != nil {
			t.Skipf("hardlinks unavailable: %v", err)
		}
		guard := &ProviderCredentialProtection{deny: loadedDenySet([]string{alias})}
		if guard.DeniesName(file) {
			t.Fatal("hardlink fixture already denied by name")
		}
		if err := guard.CheckResolvedHandlePath(file); !errors.Is(err, errProviderCredentialPath) {
			t.Fatalf("protected file identity: %v", err)
		}
		if err := guard.CheckResolvedHandlePath(dir); err != nil {
			t.Fatalf("benign parent: %v", err)
		}
	})
}

func TestProviderCredentialResolvedHandlePathIdentityError(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	protected := filepath.Join(root, "credentials")
	want := errors.New("fixture identity failure")
	for _, lazy := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "lazy"}[lazy], func(t *testing.T) {
			guard := &ProviderCredentialProtection{deny: loadedDenySet([]string{protected})}
			calls := 0
			guard.deny.stat = func(string) (os.FileInfo, error) {
				calls++
				if lazy {
					guard.identityErr = want
				}
				return nil, want
			}
			if !lazy {
				guard.identityErr = want
			}
			for _, name := range []string{"ordinary", "another"} {
				if err := guard.CheckResolvedHandlePath(filepath.Join(root, name)); !errors.Is(err, want) {
					t.Errorf("identity error lost: %v", err)
				}
			}
			if calls != 1 {
				t.Errorf("credential identity lookups = %d, want 1", calls)
			}
			if err := guard.CheckResolvedHandlePath(protected); !errors.Is(err, errProviderCredentialPath) {
				t.Errorf("name denial must precede identity error: %v", err)
			}
		})
	}
}

func TestProviderCredentialResolvedHandlePathDoesNotResolveAgain(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	protected, path := filepath.Join(root, "credentials"), filepath.Join(root, "ordinary")
	for _, name := range []string{protected, path} {
		if err := os.WriteFile(name, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	guard := &ProviderCredentialProtection{deny: loadedDenySet([]string{protected})}
	if err := guard.CheckResolvedHandlePath(path); err != nil {
		t.Fatal(err)
	}
	// A handle path is a snapshot. Simulate a pathname retarget after lookup:
	// the trusted check reuses the cached identity verdict, while CheckPath
	// must still resolve an ordinary caller's current symlink target.
	if err := os.Rename(path, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(protected, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := guard.CheckResolvedHandlePath(path); err != nil {
		t.Fatalf("trusted handle path was resolved again: %v", err)
	}
	if err := guard.CheckPath(path); !errors.Is(err, errProviderCredentialPath) {
		t.Fatalf("ordinary symlink path lost protection: %v", err)
	}
}
