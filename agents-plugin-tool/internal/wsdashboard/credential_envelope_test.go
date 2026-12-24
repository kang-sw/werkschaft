package wsdashboard

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// assertSealedCredential checks credPath through its bytes and a fresh
// Store: the file is the sealed envelope without the key in the clear, and a
// newly opened store decrypts want for OpenRouter.
func assertSealedCredential(t *testing.T, credPath, want string) {
	t.Helper()
	raw, err := os.ReadFile(credPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		SchemaVersion int             `json:"schema_version"`
		Envelope      json.RawMessage `json:"envelope"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.SchemaVersion != 2 || len(doc.Envelope) == 0 || strings.Contains(string(raw), want) {
		t.Fatal("the credential file is not the sealed envelope, or carries the key in the clear")
	}
	got, err := wscred.NewStore(credPath).Credential(context.Background(), wscred.Request{Provider: wscred.ProviderOpenRouter})
	if err != nil || got.Secret.Reveal() != want {
		t.Fatalf("a fresh store does not decrypt the key: %v", err)
	}
}

const legacyCredentialBody = `{"schema_version":1,"providers":{"openrouter":{"kind":"api_key","api_key":"` + credFixtureKey + `"}}}`

func writeCredentialFile(t *testing.T, credPath, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestDaemonStartSealsALegacyCredentialFileUnderItsLock: the daemon, as the
// file's owner, rewrites a plaintext file sealed once at start and serves the
// same key; a restart leaves the sealed file as it is.
func TestDaemonStartSealsALegacyCredentialFileUnderItsLock(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "auth", wscred.FileName)
	writeCredentialFile(t, credPath, legacyCredentialBody)
	cd := startCredentialDaemon(t, dir, credPath, nil)
	assertSealedCredential(t, credPath, credFixtureKey)
	if cred, err := routeCredential(t, cd, tokenPermitted); err != nil || cred.Secret.Reveal() != credFixtureKey {
		t.Fatalf("the sealed key is not served: %v", err)
	}
	sealed, _ := os.ReadFile(credPath)
	cd.d.Close()
	cd = startCredentialDaemon(t, dir, credPath, nil)
	if again, _ := os.ReadFile(credPath); string(again) != string(sealed) {
		t.Fatal("a restart rewrote the sealed file")
	}
	if strings.Contains(cd.log.String(), credFixtureKey) {
		t.Fatal("the daemon log carries the key")
	}
}

// TestDaemonStartKeepsServingCredentialsWhenSealingIsRefused: with no keyring but a
// sealed sibling store, minting is refused; the daemon logs the recovery
// guidance, leaves the plaintext file untouched, and still serves it.
func TestDaemonStartKeepsServingCredentialsWhenSealingIsRefused(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "auth", wscred.FileName)
	writeCredentialFile(t, credPath, legacyCredentialBody)
	header := make([]byte, 100)
	copy(header, "SQLite format 3\x00")
	binary.BigEndian.PutUint32(header[60:], 2)
	if err := os.WriteFile(filepath.Join(dir, "remote-bridge.sqlite"), header, 0o600); err != nil {
		t.Fatal(err)
	}
	cd := startCredentialDaemon(t, dir, credPath, nil)
	if raw, _ := os.ReadFile(credPath); string(raw) != legacyCredentialBody {
		t.Fatal("a refused seal changed the plaintext file")
	}
	if _, err := os.Lstat(filepath.Join(dir, "auth", wssecret.KeyringName)); !os.IsNotExist(err) {
		t.Fatalf("a keyring was minted beside a sealed store: %v", err)
	}
	if !strings.Contains(cd.log.String(), "reset-keyring") || strings.Contains(cd.log.String(), credFixtureKey) {
		t.Fatalf("daemon log = %q", cd.log.String())
	}
	if cred, err := routeCredential(t, cd, tokenPermitted); err != nil || cred.Secret.Reveal() != credFixtureKey {
		t.Fatalf("the plaintext key is not served: %v", err)
	}
}

func accountStatusBody(t *testing.T, store *wscred.Store) (int, string) {
	t.Helper()
	d := authFixture(t)
	d.home = t.TempDir()
	d.credentials = store
	return piDoLocal(t, d, http.MethodGet, accountPrefix+"status", "")
}

// TestAccountStatusGivesFixedRecoveryForAForeignKeyring: a sealed file the
// keyring here cannot open answers the fixed code with fixed guidance, and
// leaks neither a path, a key id, nor the store's own error text.
func TestAccountStatusGivesFixedRecoveryForAForeignKeyring(t *testing.T) {
	defer wssecret.SetWarningWriter(io.Discard)()
	sealedPath := filepath.Join(t.TempDir(), "auth", wscred.FileName)
	if _, err := wscred.NewStore(sealedPath).Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: wscred.NewSecret(credFixtureKey)}); err != nil {
		t.Fatal(err)
	}
	credPath := filepath.Join(t.TempDir(), "auth", wscred.FileName)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	foreign, _ := wssecret.OpenWithProtector(filepath.Dir(credPath), wssecret.SaltOnlyProtector())
	if err := foreign.Ensure(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(sealedPath)
	if err != nil {
		t.Fatal(err)
	}
	writeCredentialFile(t, credPath, string(raw))
	store := wscred.NewStore(credPath)
	if _, err := store.Status(); !errors.Is(err, wssecret.ErrKeyMismatch) {
		t.Fatalf("fixture status = %v, want a key mismatch", err)
	}
	code, body := accountStatusBody(t, store)
	var refusal map[string]string
	if code != http.StatusServiceUnavailable || json.Unmarshal([]byte(body), &refusal) != nil ||
		refusal["error"] != "credential_unavailable" || refusal["recovery"] != credentialKeyringRecovery || len(refusal) != 2 {
		t.Fatalf("status = %d %s", code, body)
	}
	for _, leak := range []string{credPath, filepath.Dir(credPath), foreign.KeyID(), "wssecret", credFixtureKey} {
		if strings.Contains(body, leak) {
			t.Fatalf("the refusal leaks %q: %s", leak, body)
		}
	}
	if after, _ := os.ReadFile(credPath); string(after) != string(raw) {
		t.Fatal("the status request rewrote the sealed file")
	}
}

// TestAccountStatusCarriesTheProtectionWarning: a salt-only keyring's
// warning reaches the authenticated status as protection_warning.
func TestAccountStatusCarriesTheProtectionWarning(t *testing.T) {
	defer wssecret.SetWarningWriter(io.Discard)()
	credPath := filepath.Join(t.TempDir(), "auth", wscred.FileName)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	k, _ := wssecret.OpenWithProtector(filepath.Dir(credPath), wssecret.SaltOnlyProtector())
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	code, body := accountStatusBody(t, wscred.NewStore(credPath))
	var status struct {
		OpenRouter wscred.ProviderStatus `json:"openrouter"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &status) != nil || !strings.Contains(status.OpenRouter.ProtectionWarning, wssecret.ProtectorSaltOnly) {
		t.Fatalf("status = %d %s", code, body)
	}
}

// resetKeyringFixture writes every reset file under a daemon directory.
func resetKeyringFixture(t *testing.T) (dir, credPath string, paths []string) {
	t.Helper()
	dir = t.TempDir()
	credPath = filepath.Join(dir, "auth", wscred.FileName)
	paths = wssecret.ResetPaths(filepath.Dir(credPath))
	for _, path := range paths {
		writeCredentialFile(t, path, "fixture "+filepath.Base(path))
	}
	return dir, credPath, paths
}

func assertResetFilesInPlace(t *testing.T, dir string, paths []string) {
	t.Helper()
	for _, path := range paths {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != "fixture "+filepath.Base(path) {
			t.Fatalf("%s is not in place: %v", path, err)
		}
	}
	for _, d := range []string{dir, filepath.Join(dir, "auth")} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.Contains(e.Name(), keyringResetSuffix) {
				t.Fatalf("left behind: %s", e.Name())
			}
		}
	}
}

// TestCredentialKeyringResetRollsBackAPartialMove: a rename failing midway moves the
// earlier files back, deletes nothing, and says so.
func TestCredentialKeyringResetRollsBackAPartialMove(t *testing.T) {
	dir, credPath, paths := resetKeyringFixture(t)
	injected := errors.New("injected rename failure")
	beforeKeyringResetMove = func(i int, _ KeyringResetMove) error {
		if i == 3 {
			return injected
		}
		return nil
	}
	t.Cleanup(func() { beforeKeyringResetMove = nil })
	moves, err := ResetKeyringOffline(dir, credPath, true, time.Now())
	if !errors.Is(err, injected) || moves != nil || !strings.Contains(err.Error(), "moved back") {
		t.Fatalf("partial reset = %v, %v", moves, err)
	}
	assertResetFilesInPlace(t, dir, paths)
}

// TestCredentialKeyringResetNamesFilesItCannotMoveBack: when an original name is taken
// again before the rollback, the quarantined file stays and is named.
func TestCredentialKeyringResetNamesFilesItCannotMoveBack(t *testing.T) {
	dir, credPath, paths := resetKeyringFixture(t)
	var first KeyringResetMove
	beforeKeyringResetMove = func(i int, move KeyringResetMove) error {
		switch i {
		case 0:
			first = move
		case 1:
			if err := os.WriteFile(first.From, []byte("recreated"), 0o600); err != nil {
				t.Error(err)
			}
			return errors.New("injected rename failure")
		}
		return nil
	}
	t.Cleanup(func() { beforeKeyringResetMove = nil })
	_, err := ResetKeyringOffline(dir, credPath, true, time.Now())
	if err == nil || !strings.Contains(err.Error(), first.To) || !strings.Contains(err.Error(), "run the reset again") {
		t.Fatalf("partial reset = %v", err)
	}
	if raw, err := os.ReadFile(first.To); err != nil || string(raw) != "fixture "+filepath.Base(paths[0]) {
		t.Fatalf("the quarantined keyring was lost: %v", err)
	}
	if raw, _ := os.ReadFile(first.From); string(raw) != "recreated" {
		t.Fatal("the rollback overwrote the recreated file")
	}
}

// TestCredentialKeyringResetRefusesAMismatchedDaemonDirectory: the lock only guards
// stores in its own directory.
func TestCredentialKeyringResetRefusesAMismatchedDaemonDirectory(t *testing.T) {
	_, credPath, _ := resetKeyringFixture(t)
	if _, err := ResetKeyringOffline(t.TempDir(), credPath, false, time.Now()); err == nil {
		t.Fatal("a reset outside the lock's directory was planned")
	}
}

// TestFsDeniedKeyringFileAndItsHardlink: the keyring beside the credential
// file is refused by name and by identity, at the default and a relocated
// cache root, like credentials.json.
func TestFsDeniedKeyringFileAndItsHardlink(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for name, cacheHome := range map[string]string{"default": "", "relocated": filepath.Join(wstestutil.CanonicalTempDir(t), "cache")} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(wsstate.EnvCacheHome, cacheHome)
			credPath, err := wscred.DefaultPath("")
			if err != nil {
				t.Fatal(err)
			}
			keyring := filepath.Join(filepath.Dir(credPath), wssecret.KeyringName)
			writeCredentialFile(t, keyring, "fixture keyring")
			set := newDenySet()
			if !set.denied(keyring) {
				t.Fatal("the keyring path is readable")
			}
			alias := filepath.Join(wstestutil.CanonicalTempDir(t), "keyring.png")
			if err := os.Link(keyring, alias); err != nil {
				t.Skipf("hardlinks unavailable: %v", err)
			}
			info, err := os.Stat(alias)
			if err != nil || !newDenySet().opened(info) {
				t.Fatalf("an opened keyring hardlink is not denied: %v", err)
			}
		})
	}
	if root := t.TempDir(); !lanSecretName(root, filepath.Join(root, "x", wssecret.KeyringName)) {
		t.Fatal("LAN download admits the keyring name")
	}
}
