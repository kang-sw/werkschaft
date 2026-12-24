package wsremote

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssecret"
)

// rawExec runs stmts on the store file and closes it before returning.
func rawExec(t testing.TB, path string, stmts ...string) {
	t.Helper()
	db := openRawBridge(t, path)
	defer db.Close()
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func mustFailOpen(t testing.TB, path string, opts BridgeStoreOptions) error {
	t.Helper()
	s, err := OpenBridgeStore(path, opts)
	if err == nil {
		_ = s.Close()
		t.Fatal("OpenBridgeStore succeeded, want a fail-closed refusal")
	}
	return err
}

func mustKeyringAbsent(t testing.TB, dbPath string) {
	t.Helper()
	if _, err := os.Stat(keyringPathFor(dbPath)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a keyring was minted: %v", err)
	}
}

// assertNotKeyringFailure checks a non-keyring failure is not reported as
// unopenable sealed data needing a reset.
func assertNotKeyringFailure(t testing.TB, err error, want string) {
	t.Helper()
	for _, kind := range []error{wssecret.ErrAbsent, wssecret.ErrKeyMismatch, wssecret.ErrAuthFailed, wssecret.ErrKeyringUnreadable, wssecret.ErrMintRefused} {
		if errors.Is(err, kind) {
			t.Fatalf("err = %v, misreported as %v", err, kind)
		}
	}
	if msg := err.Error(); !strings.Contains(msg, want) || strings.Contains(msg, "reset-keyring") {
		t.Fatalf("err = %q, want %q without reset guidance", msg, want)
	}
}

// A sealed value copied into another column or another device row fails
// authentication: the AAD binds table, column and row identity.
func TestBridgeSecretsSwappedCiphertextFailsAuthentication(t *testing.T) {
	for _, tc := range []struct{ name, swap, column string }{
		{"cross-column", "UPDATE bridge_serve SET host_token=(SELECT slot_token FROM bridge_devices WHERE device_id='dev-a')", "bridge_serve.host_token"},
		{"cross-device", "UPDATE bridge_devices SET slot_token=(SELECT slot_token FROM bridge_devices WHERE device_id='dev-a') WHERE device_id='dev-b'", "bridge_devices.slot_token"},
		{"cross-grant-row", "UPDATE bridge_slot_grants SET nonce=(SELECT nonce FROM bridge_slot_grants WHERE slot_id='dev-a') WHERE slot_id='dev-b'", "bridge_slot_grants.nonce"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path := newMigratedBridge(t)
			rawExec(t, path, tc.swap)
			err := mustFailOpen(t, path, BridgeStoreOptions{Secrets: fixtureSecrets(t, path), Now: func() time.Time { return fxNow }})
			assertRecoveryGuidance(t, err, path, wssecret.ErrAuthFailed, "open sealed "+tc.column+":", "corrupt or was tampered with")
			if errors.Is(err, wssecret.ErrKeyMismatch) {
				t.Fatalf("a swap within one keyring reads as a foreign keyring: %v", err)
			}
		})
	}
}

// A sealed store whose keyring is missing, foreign, or unreadable fails
// closed with the reset guidance, and neither the store nor the keyring is
// rewritten (no replacement keyring is minted).
func TestBridgeSecretsUnopenableKeyringFailsClosedWithoutRewrite(t *testing.T) {
	other := wssecret.MachineProtector(wssecret.ProtectorMachineID, func() string { return "fedcba9876543210fedcba9876543210" })
	for _, tc := range []struct {
		name  string
		kind  error
		setup func(t *testing.T, path, keyID string) (*wssecret.Keyring, []string)
	}{
		{"missing", wssecret.ErrAbsent, func(t *testing.T, path, _ string) (*wssecret.Keyring, []string) {
			if err := os.Remove(keyringPathFor(path)); err != nil {
				t.Fatal(err)
			}
			return fixtureSecrets(t, path), []string{"keyring absent"}
		}},
		{"foreign", wssecret.ErrKeyMismatch, func(t *testing.T, path, keyID string) (*wssecret.Keyring, []string) {
			foreignDir := filepath.Join(t.TempDir(), "auth")
			k, err := wssecret.OpenWithProtector(foreignDir, fixtureProtector)
			if !errors.Is(err, wssecret.ErrAbsent) {
				t.Fatal(err)
			}
			if err = k.EnsureFor(""); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(foreignDir, wssecret.KeyringName))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(keyringPathFor(path), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			return fixtureSecrets(t, path), []string{"encrypted with a different keyring (" + keyID + ")"}
		}},
		{"unreadable", wssecret.ErrKeyringUnreadable, func(t *testing.T, path, _ string) (*wssecret.Keyring, []string) {
			k, err := wssecret.OpenWithProtector(filepath.Dir(keyringPathFor(path)), other)
			if !errors.Is(err, wssecret.ErrKeyringUnreadable) {
				t.Fatalf("keyring under another identity opened: %v", err)
			}
			return k, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path := newMigratedBridge(t)
			keyID := hex.EncodeToString(independentBridgeKeys(t, path).keyID)
			k, extra := tc.setup(t, path, keyID)
			before := snapshotFiles(t, path, path+"-wal", keyringPathFor(path))
			err := mustFailOpen(t, path, BridgeStoreOptions{Secrets: k})
			assertRecoveryGuidance(t, err, path, tc.kind, extra...)
			assertFilesUnchanged(t, before, false)
			if tc.kind == wssecret.ErrAbsent {
				mustKeyringAbsent(t, path)
			}
		})
	}
}

// assertBridgeV1Plaintext checks the store is still the untouched v1 fixture.
func assertBridgeV1Plaintext(t testing.TB, path string, f bridgeV1Fixture) {
	t.Helper()
	db := openRawBridge(t, path)
	defer db.Close()
	if v := rawUserVersion(t, db); v != 1 {
		t.Fatalf("user_version = %d, want 1", v)
	}
	want := f.cells(fxServeToken)
	for _, c := range bridgeTestSealedColumns {
		for _, cell := range rawColumn(t, db, c.table, c.column, c.identity) {
			name := c.table + "." + c.column + "/" + cell.row
			if !bytes.Equal(cell.value, want[name]) {
				t.Fatalf("%s no longer holds its v1 plaintext", name)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("v1 cells lost: %v", want)
	}
	if codes := rawColumn(t, db, "bridge_pairing_scope", "code", "''"); len(codes) != 1 || string(codes[0].value) != fxPairingCode {
		t.Fatal("the v1 pairing code was rewritten")
	}
}

// A failure in the middle of the sealing transaction (after earlier tables
// were already rewritten in it) rolls everything back: user_version stays 1
// and every plaintext cell is intact, so a later open can still migrate.
func TestBridgeSecretsMidMigrationFailureRollsBack(t *testing.T) {
	f := newBridgeV1Fixture(t)
	path := filepath.Join(t.TempDir(), BridgeDBName)
	f.writeBridgeV1(t, path)
	// bridge_slot_grants is sealed after the host, serve, device, account and
	// relay columns, so the abort lands mid-transaction.
	rawExec(t, path, "CREATE TRIGGER bridge_secrets_abort BEFORE UPDATE ON bridge_slot_grants BEGIN SELECT RAISE(ABORT,'injected mid-migration failure'); END")
	opts := BridgeStoreOptions{Now: func() time.Time { return fxNow }}
	opts.Secrets = fixtureSecrets(t, path)
	err := mustFailOpen(t, path, opts)
	assertNotKeyringFailure(t, err, "injected mid-migration failure")
	assertBridgeV1Plaintext(t, path, f)

	rawExec(t, path, "DROP TRIGGER bridge_secrets_abort")
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{Now: func() time.Time { return fxNow }})
	if err != nil {
		t.Fatalf("migration after the rollback: %v", err)
	}
	assertFixtureRAM(t, s, f, fxServeToken)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	assertBridgeSealedAtRest(t, path, f.cells(fxServeToken), fxPairingCode)
}

// A store from a newer schema is refused before any write or keyring mint.
func TestBridgeSecretsRefusesSchema3(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	rawExec(t, path, "CREATE TABLE future(v BLOB)", "PRAGMA user_version=3")
	before := snapshotFiles(t, path, path+"-wal")
	err := mustFailOpen(t, path, BridgeStoreOptions{Secrets: fixtureSecrets(t, path)})
	assertNotKeyringFailure(t, err, "wsremote: unsupported bridge schema 3")
	assertFilesUnchanged(t, before, false)
	mustKeyringAbsent(t, path)
}

// With no keyring but a sealed credentials.json beside it, a fresh bridge
// refuses to mint (a new keyring would orphan the credentials) and leaves
// the credentials file and an empty bridge behind.
func TestBridgeSecretsFreshBridgeRefusesMintBesideSealedCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	cred := filepath.Join(filepath.Dir(path), "auth", "credentials.json")
	if err := os.MkdirAll(filepath.Dir(cred), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []byte(`{"schema_version":2,"envelope":{"alg":"A256GCM","key_id":"0011223344556677","nonce":"AAAAAAAAAAAAAAAA","ciphertext":"AAAAAAAAAAAAAAAAAAAAAA=="}}`)
	if err := os.WriteFile(cred, env, 0o600); err != nil {
		t.Fatal(err)
	}
	err := mustFailOpen(t, path, BridgeStoreOptions{Secrets: fixtureSecrets(t, path)})
	assertRecoveryGuidance(t, err, path, wssecret.ErrMintRefused, "keyring missing while sealed stores exist", cred)
	mustKeyringAbsent(t, path)
	if got, err := os.ReadFile(cred); err != nil || !bytes.Equal(got, env) {
		t.Fatalf("credentials.json changed: %v", err)
	}
	if info, err := os.Stat(path); err == nil && info.Size() != 0 {
		t.Fatalf("refused bridge wrote %d bytes", info.Size())
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
