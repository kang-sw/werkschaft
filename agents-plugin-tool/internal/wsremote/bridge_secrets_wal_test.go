package wsremote

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// bridgeSecretsWALHelperEnv carries a helper spec to the re-executed binary.
const bridgeSecretsWALHelperEnv = "WSREMOTE_BRIDGE_SECRETS_WAL_HELPER"

type bridgeSecretsWALSpec struct {
	Path  string   `json:"path"`
	Stmts []string `json:"stmts"`
}

// TestBridgeSecretsWALFixtureHelperProcess is the re-exec entry point of
// newUncleanV1Bridge: it commits the statements with the 0.56.x pragmas and
// exits without closing, as an unclean shutdown does, so the commit stays in
// the WAL un-checkpointed. Without the env variable it does nothing.
func TestBridgeSecretsWALFixtureHelperProcess(t *testing.T) {
	raw := os.Getenv(bridgeSecretsWALHelperEnv)
	if raw == "" {
		return
	}
	var spec bridgeSecretsWALSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		os.Stderr.WriteString("bad helper spec\n")
		os.Exit(2)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(spec.Path))
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(2)
	}
	defer db.Close() // never reached: os.Exit below skips the checkpoint
	conn, err := db.Conn(context.Background())
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(2)
	}
	for _, stmt := range append(append([]string{}, bridgeV1Pragmas...), spec.Stmts...) {
		if _, err := conn.ExecContext(context.Background(), stmt); err != nil {
			os.Stderr.WriteString(stmt + ": " + err.Error() + "\n")
			os.Exit(3)
		}
	}
	os.Exit(0)
}

// newUncleanV1Bridge writes the clean v1 fixture, then a real modernc child
// process commits fxWALToken and dies before checkpoint: a 0.56.x unclean
// shutdown with a populated v1 main file and a non-empty v1 WAL.
func newUncleanV1Bridge(t *testing.T) (bridgeV1Fixture, string) {
	t.Helper()
	isolateBridgeSecretsHome(t)
	f := newBridgeV1Fixture(t)
	path := filepath.Join(t.TempDir(), BridgeDBName)
	f.writeBridgeV1(t, path)
	spec, err := json.Marshal(bridgeSecretsWALSpec{Path: path, Stmts: []string{
		"UPDATE bridge_serve SET host_token='" + fxWALToken + "' WHERE singleton=1"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestBridgeSecretsWALFixtureHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), bridgeSecretsWALHelperEnv+"="+string(spec))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper process: %v\n%s", err, out)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("helper left no un-checkpointed WAL: %v", err)
	}
	main, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(main, []byte(fxServeToken)) || bytes.Contains(main, []byte(fxWALToken)) {
		t.Fatal("the WAL-only commit reached the main file")
	}
	mustKeyringAbsent(t, path)
	return f, path
}

func assertWALFolded(t *testing.T, path string) {
	t.Helper()
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("WAL still holds %d bytes after the migration", info.Size())
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

// A v1 store with a leftover v1 WAL and no keyring migrates to v2 (keeping
// the WAL-only commit) and mints a keyring. The sibling credentials store
// sealing next to it (EnsureFor(StoreCredentials), the mint path of
// wscred.Store.SealLegacy) is never refused: not before the bridge opens,
// since the WAL reads as v1, and not after, since it reuses the keyring.
func TestBridgeSecretsUncleanV1WALMigratesBesideSiblingCredentials(t *testing.T) {
	opts := BridgeStoreOptions{Now: func() time.Time { return fxNow }}
	migrate := func(t *testing.T, f bridgeV1Fixture, path string) string {
		t.Helper()
		s, err := openFixtureBridgeStore(t, path, opts)
		if err != nil {
			t.Fatalf("open the unclean v1 store: %v", err)
		}
		assertFixtureRAM(t, s, f, fxWALToken)
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		assertWALFolded(t, path)
		assertBridgeSealedAtRest(t, path, f.cells(fxWALToken), fxPairingCode)
		assertNoPlaintextOnDisk(t, path, append(f.markers(), []byte(fxServeToken)))
		return hex.EncodeToString(independentBridgeKeys(t, path).keyID)
	}
	t.Run("bridge first", func(t *testing.T) {
		f, path := newUncleanV1Bridge(t)
		keyID := migrate(t, f, path)
		k := fixtureSecrets(t, path)
		if err := k.EnsureFor(wssecret.StoreCredentials); err != nil {
			t.Fatalf("credentials seal after the bridge migration: %v", err)
		}
		if k.KeyID() != keyID {
			t.Fatalf("credentials keyring %s, bridge keyring %s", k.KeyID(), keyID)
		}
	})
	t.Run("credentials first", func(t *testing.T) {
		f, path := newUncleanV1Bridge(t)
		before := snapshotFiles(t, path, path+"-wal", path+"-shm")
		k := fixtureSecrets(t, path)
		if err := k.EnsureFor(wssecret.StoreCredentials); err != nil {
			t.Fatalf("credentials seal refused beside an unclean v1 bridge WAL: %v", err)
		}
		assertFilesUnchanged(t, before, true) // the sibling probe only reads
		if keyID := migrate(t, f, path); keyID != k.KeyID() {
			t.Fatalf("bridge sealed under %s, credentials keyring is %s", keyID, k.KeyID())
		}
	})
}

// The real credential owner can seal its v1 sibling before the unopened v1
// bridge is touched. The bridge must then reuse that keyring while folding its
// WAL-only token into the v2 store.
func TestBridgeSecretsSealLegacyBesideUnopenedWAL(t *testing.T) {
	f, path := newUncleanV1Bridge(t)
	authDir := filepath.Join(filepath.Dir(path), "auth")
	t.Cleanup(func() { wssecret.Forget(authDir) })
	credentialsPath := filepath.Join(authDir, wscred.FileName)
	const credentialToken = "v1-fixture-sibling-credential"
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentialsPath, []byte(`{"schema_version":1,"providers":{"openrouter":{"kind":"api_key","api_key":"`+credentialToken+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bridgeBefore := snapshotFiles(t, path, path+"-wal", path+"-shm")

	credentials := wscred.NewStore(credentialsPath)
	if err := credentials.SealLegacy(); err != nil {
		t.Fatalf("seal the real sibling credentials store: %v", err)
	}
	sealedCredentials, err := os.ReadFile(credentialsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains([]byte(sealedCredentials), []byte(`"schema_version": 2`)) {
		t.Fatalf("credentials file is not v2: %s", sealedCredentials)
	}
	if bytes.Contains([]byte(sealedCredentials), []byte(credentialToken)) {
		t.Fatal("sealed credentials file contains the plaintext token")
	}
	assertFilesUnchanged(t, bridgeBefore, true)

	keyring, err := wssecret.Open(authDir)
	if err != nil {
		t.Fatalf("open the sibling keyring: %v", err)
	}
	store, err := OpenBridgeStore(path, BridgeStoreOptions{
		Now:     func() time.Time { return fxNow },
		Secrets: keyring,
	})
	if err != nil {
		t.Fatalf("open the unclean bridge with the sibling keyring: %v", err)
	}
	assertFixtureRAM(t, store, f, fxWALToken)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if got := store.ServeConfig().HostToken; got != fxWALToken {
		t.Fatalf("WAL token = %q, want %q", got, fxWALToken)
	}
	var credentialsEnvelope struct {
		Envelope wssecret.Envelope `json:"envelope"`
	}
	if err := json.Unmarshal(sealedCredentials, &credentialsEnvelope); err != nil {
		t.Fatalf("decode sealed credentials: %v", err)
	}
	if credentialsEnvelope.Envelope.KeyID != keyring.KeyID() {
		t.Fatalf("credentials envelope key id = %q, keyring key id = %q", credentialsEnvelope.Envelope.KeyID, keyring.KeyID())
	}
	keyID, err := hex.DecodeString(keyring.KeyID())
	if err != nil {
		t.Fatalf("decode keyring key id: %v", err)
	}
	db := openRawBridge(t, path)
	defer db.Close()
	var sealedHostToken []byte
	if err := db.QueryRow("SELECT host_token FROM bridge_serve WHERE singleton=1").Scan(&sealedHostToken); err != nil {
		t.Fatal(err)
	}
	var bridgeKeyID []byte
	if len(sealedHostToken) >= 9 {
		bridgeKeyID = sealedHostToken[1:9]
	}
	if !bytes.Equal(bridgeKeyID, keyID) {
		t.Fatalf("bridge sealed cell key id = %x, want %x", bridgeKeyID, keyID)
	}
}

// An unreadable keyring (another machine identity, via the protector seam)
// fails the open before SQLite can replay the WAL: the v1 main file, the
// leftover WAL and the keyring stay byte-identical and no sidecar appears.
// The right keyring still migrates every pre-crash and WAL-only secret.
func TestBridgeSecretsUnreadableKeyringLeavesUncleanV1ByteUnchanged(t *testing.T) {
	f, path := newUncleanV1Bridge(t)
	if err := fixtureSecrets(t, path).EnsureFor(wssecret.StoreCredentials); err != nil {
		t.Fatal(err)
	}
	before := snapshotFiles(t, path, path+"-wal", path+"-shm", keyringPathFor(path))
	other := wssecret.MachineProtector(wssecret.ProtectorMachineID, func() string { return "fedcba9876543210fedcba9876543210" })
	k, err := wssecret.OpenWithProtector(filepath.Dir(keyringPathFor(path)), other)
	if !errors.Is(err, wssecret.ErrKeyringUnreadable) {
		t.Fatalf("keyring under another identity opened: %v", err)
	}
	err = mustFailOpen(t, path, BridgeStoreOptions{Secrets: k})
	assertRecoveryGuidance(t, err, path, wssecret.ErrKeyringUnreadable)
	assertFilesUnchanged(t, before, true)

	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{Now: func() time.Time { return fxNow }})
	if err != nil {
		t.Fatalf("open with the readable keyring: %v", err)
	}
	assertFixtureRAM(t, s, f, fxWALToken)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	assertBridgeSealedAtRest(t, path, f.cells(fxWALToken), fxPairingCode)
}
