package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wssecret"
)

// assertCLISealedCredential checks credPath through its bytes and a fresh
// Store: the file is the sealed envelope without the key in the clear, and a
// newly opened store decrypts want for OpenRouter.
func assertCLISealedCredential(t *testing.T, credPath, want string) {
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

// resetFixture is a cache home with a sealed credential file, its keyring,
// and stand-in bridge database files (their bytes are only moved, never read).
type resetFixture struct {
	cache, dir, credPath, authDir string
	keyID                         string
	present                       map[string]string // path -> content
}

func newResetFixture(t *testing.T) resetFixture {
	t.Helper()
	cache := t.TempDir()
	dir, err := wsdashboard.Dir(cache)
	if err != nil {
		t.Fatal(err)
	}
	credPath, _ := wscred.DefaultPath(cache)
	if _, errOut, code := runCredentialCLI(t, nil, cache, credentialCLIFixtureKey+"\n", "credential", "set", "openrouter"); code != 0 {
		t.Fatalf("set = %d %q", code, errOut)
	}
	f := resetFixture{cache: cache, dir: dir, credPath: credPath, authDir: filepath.Dir(credPath), present: map[string]string{}}
	f.keyID = readKeyID(t, f.authDir)
	for _, name := range []string{"remote-bridge.sqlite", "remote-bridge.sqlite-wal"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("fixture "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range wssecret.ResetPaths(f.authDir) {
		if raw, err := os.ReadFile(path); err == nil {
			f.present[path] = string(raw)
		}
	}
	if len(f.present) != 4 {
		t.Fatalf("fixture files = %d, want keyring, credentials, bridge db and wal", len(f.present))
	}
	return f
}

func readKeyID(t *testing.T, authDir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(authDir, wssecret.KeyringName))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		KeyID string `json:"key_id"`
	}
	if json.Unmarshal(raw, &rec) != nil || rec.KeyID == "" {
		t.Fatal("unreadable keyring fixture")
	}
	return rec.KeyID
}

// assertUntouched: every fixture file keeps its name and bytes, and no
// quarantined name exists.
func (f resetFixture) assertUntouched(t *testing.T) {
	t.Helper()
	for path, want := range f.present {
		if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
			t.Fatalf("%s changed: %v", path, err)
		}
	}
	for _, dir := range []string{f.dir, f.authDir} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if strings.Contains(e.Name(), ".unrecoverable-") {
				t.Fatalf("a file was moved aside: %s", e.Name())
			}
		}
	}
}

func pinResetClock(t *testing.T) string {
	t.Helper()
	restore := keyringResetNow
	keyringResetNow = func() time.Time { return time.Date(2026, 12, 24, 23, 45, 6, 0, time.FixedZone("KST", 9*3600)) }
	t.Cleanup(func() { keyringResetNow = restore })
	return ".unrecoverable-20261224T144506Z"
}

func TestCredentialResetKeyringDryRunMovesNothing(t *testing.T) {
	f := newResetFixture(t)
	suffix := pinResetClock(t)
	out, errOut, code := runCredentialCLI(t, nil, f.cache, "", "credential", "reset-keyring")
	if code != 0 || !strings.HasPrefix(out, "Would move 4 files aside:\n") || !strings.Contains(out, "--confirm") {
		t.Fatalf("dry run = %d %q %q", code, out, errOut)
	}
	for path := range f.present {
		if !strings.Contains(out, path+" -> "+path+suffix+"\n") {
			t.Fatalf("dry run does not list %s: %q", path, out)
		}
	}
	out, _, code = runCredentialCLI(t, nil, f.cache, "", "credential", "reset-keyring", "--format", "json")
	var report keyringResetReport
	if code != 0 || json.Unmarshal([]byte(out), &report) != nil || report.Confirmed || len(report.Moves) != 4 {
		t.Fatalf("json dry run = %d %q", code, out)
	}
	f.assertUntouched(t)
	assertCLISealedCredential(t, f.credPath, credentialCLIFixtureKey)
}

func TestCredentialResetKeyringConfirmedQuarantinesEveryPresentFile(t *testing.T) {
	f := newResetFixture(t)
	suffix := pinResetClock(t)
	out, errOut, code := runCredentialCLI(t, nil, f.cache, "", "credential", "reset-keyring", "--confirm")
	if code != 0 || !strings.HasPrefix(out, "Moved 4 files aside:\n") {
		t.Fatalf("confirmed reset = %d %q %q", code, out, errOut)
	}
	for _, path := range wssecret.ResetPaths(f.authDir) {
		want, present := f.present[path]
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", path, err)
		}
		raw, err := os.ReadFile(path + suffix)
		switch {
		case present && (err != nil || string(raw) != want):
			t.Fatalf("%s was not moved intact: %v", path, err)
		case !present && !os.IsNotExist(err):
			t.Fatalf("an absent file was given a quarantined name: %s (%v)", path, err)
		}
	}
	// The next owner mints a fresh keyring and the user signs in again.
	if _, errOut, code := runCredentialCLI(t, nil, f.cache, credentialCLIFixtureKey+"\n", "credential", "set", "openrouter"); code != 0 {
		t.Fatalf("set after reset = %d %q", code, errOut)
	}
	if id := readKeyID(t, f.authDir); id == f.keyID {
		t.Fatal("the keyring after a reset reuses the old key id")
	}
	assertCLISealedCredential(t, f.credPath, credentialCLIFixtureKey)
}

func TestCredentialResetKeyringRefusesWhileADaemonHoldsTheLock(t *testing.T) {
	f := newResetFixture(t)
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: f.dir, Home: t.TempDir(), Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond, Credentials: wscred.NewStore(f.credPath)})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	t.Cleanup(d.Close)
	out, errOut, code := runCredentialCLI(t, nil, f.cache, "", "credential", "reset-keyring", "--confirm")
	if code == 0 || out != "" || !strings.Contains(errOut, "stop the daemon first") {
		t.Fatalf("reset beside a daemon = %d %q %q", code, out, errOut)
	}
	// Inside the daemon it is refused too, never forwarded or applied.
	out, errOut, code = runCredentialCLI(t, &proxyHost{credentials: wscred.NewStore(f.credPath)}, f.cache, "", "credential", "reset-keyring", "--confirm")
	if code == 0 || out != "" || !strings.Contains(errOut, "stop the daemon first") {
		t.Fatalf("hosted reset = %d %q %q", code, out, errOut)
	}
	f.assertUntouched(t)
}

func TestCredentialResetKeyringNeverOverwritesAQuarantinedName(t *testing.T) {
	f := newResetFixture(t)
	suffix := pinResetClock(t)
	taken := f.credPath + suffix
	if err := os.WriteFile(taken, []byte("earlier quarantine"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runCredentialCLI(t, nil, f.cache, "", "credential", "reset-keyring", "--confirm")
	if code == 0 || out != "" || !strings.Contains(errOut, "refusing to overwrite") {
		t.Fatalf("reset onto a taken name = %d %q %q", code, out, errOut)
	}
	if raw, err := os.ReadFile(taken); err != nil || string(raw) != "earlier quarantine" {
		t.Fatalf("the earlier quarantined file changed: %v", err)
	}
	if err := os.Remove(taken); err != nil {
		t.Fatal(err)
	}
	f.assertUntouched(t)
}

// TestCredentialShowBesideALockHolderNeverSeals: an offline show of a
// plaintext file while another process holds the daemon lock reads it from
// memory only: no rewrite, no keyring, no staging names.
func TestCredentialShowBesideALockHolderNeverSeals(t *testing.T) {
	cache := t.TempDir()
	dir, _ := wsdashboard.Dir(cache)
	credPath, _ := wscred.DefaultPath(cache)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"schema_version":1,"providers":{"openrouter":{"kind":"api_key","api_key":"` + credentialCLIFixtureKey + `"}}}`
	if err := os.WriteFile(credPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(dir, "dashboard.lock"))
	if ok, err := lock.TryLock(); !ok || err != nil {
		t.Fatalf("hold the daemon lock: %v", err)
	}
	t.Cleanup(func() { _ = lock.Unlock() })
	for _, argv := range [][]string{{"credential", "show"}, {"credential", "show", "--format", "json"}} {
		out, errOut, code := runCredentialCLI(t, nil, cache, "", argv...)
		if code != 0 || !strings.Contains(out, "sk-or-...0001") {
			t.Fatalf("%v = %d %q %q", argv, code, out, errOut)
		}
	}
	if raw, err := os.ReadFile(credPath); err != nil || string(raw) != body {
		t.Fatalf("show rewrote the file: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(credPath))
	if len(entries) != 1 {
		t.Fatalf("show created files beside the credential file: %v", entries)
	}
}

// TestCredentialShowWarnsOnceForAReducedProtectionKeyring: text output warns
// on stderr once; JSON stays a clean array carrying protection_warning.
func TestCredentialShowWarnsOnceForAReducedProtectionKeyring(t *testing.T) {
	defer wssecret.SetWarningWriter(io.Discard)()
	cache := t.TempDir()
	credPath, _ := wscred.DefaultPath(cache)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatal(err)
	}
	k, _ := wssecret.OpenWithProtector(filepath.Dir(credPath), wssecret.SaltOnlyProtector())
	if err := k.Ensure(); err != nil || !k.Degraded() {
		t.Fatalf("salt-only keyring: %v", err)
	}
	if _, errOut, code := runCredentialCLI(t, nil, cache, credentialCLIFixtureKey+"\n", "credential", "set", "openrouter"); code != 0 {
		t.Fatalf("set = %d %q", code, errOut)
	}
	out, errOut, code := runCredentialCLI(t, nil, cache, "", "credential", "show")
	if code != 0 || !strings.Contains(out, "sk-or-...0001") || strings.Count(errOut, "warning: ") != 1 || !strings.Contains(errOut, wssecret.ProtectorSaltOnly) {
		t.Fatalf("text show = %d %q %q", code, out, errOut)
	}
	if strings.Contains(out, wssecret.ProtectorSaltOnly) {
		t.Fatal("the warning went to stdout")
	}
	out, errOut, code = runCredentialCLI(t, nil, cache, "", "credential", "show", "--format", "json")
	var statuses []wscred.ProviderStatus
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &statuses) != nil || len(statuses) == 0 {
		t.Fatalf("json show = %d %q %q", code, out, errOut)
	}
	for _, s := range statuses {
		if !strings.Contains(s.ProtectionWarning, wssecret.ProtectorSaltOnly) {
			t.Fatalf("%s status lacks protection_warning", s.Provider)
		}
	}
}
