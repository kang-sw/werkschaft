package wsremote

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"golang.org/x/crypto/hkdf"
)

// Deterministic v1 (0.56.x) fixture: every sealed column holds a distinctive
// plaintext, so raw columns and raw file bytes can be searched for it.
const (
	fxHostID       = "host-v1fixture"
	fxServeToken   = "v1-fixture-serve-host-token"
	fxAccountToken = "v1-fixture-account-host-token" // also bridge_serve.pending_host_token
	fxSlotTokenA   = "v1-fixture-slot-token-a"
	fxSlotTokenB   = "v1-fixture-slot-token-b"
	fxPushAuthA    = "v1-fixture-push-auth-a"
	fxVAPIDPrivA   = "v1-fixture-vapid-private-a"
	fxBootstrap    = "v1-fixture-bootstrap-token"
	fxLegacyToken  = "v1-fixture-legacy-host-token"
	fxGrantA       = "v1-fixture-grant-id-a"
	fxNonceA       = "v1-fixture-grant-nonce-a"
	fxGrantB       = "v1-fixture-grant-id-b"
	fxNonceB       = "v1-fixture-grant-nonce-b"
	fxPairingCode  = "v1-fixture-pairing-code"
	fxWALToken     = "v1-fixture-wal-only-host-token" // committed only in an unclean WAL
)

var fxNow = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

// fxIdentity duplicates fixtureProtector's machine identity on purpose: the
// independent key derivation below must not reuse wssecret code paths.
const fxIdentity = "0123456789abcdef0123456789abcdef"

type bridgeV1Fixture struct {
	hostPriv, hostPub []byte
	approver, root    ed25519.PrivateKey
	devPubA, devPubB  []byte
	pushA, pushB      []byte // v1 persisted push_json
	account           []byte // v1 bridge_account.value
}

func newBridgeV1Fixture(t testing.TB) bridgeV1Fixture {
	t.Helper()
	x := func(b byte) *ecdh.PrivateKey {
		k, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{b}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	f := bridgeV1Fixture{
		hostPriv: x(0x41).Bytes(), hostPub: x(0x41).PublicKey().Bytes(),
		approver: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x42}, 32)),
		root:     ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x43}, 32)),
		devPubA:  x(0x44).PublicKey().Bytes(), devPubB: x(0x45).PublicKey().Bytes(),
	}
	var err error
	if f.pushA, err = json.Marshal(persistedDevicePush{true, "https://push.example/a", "p256dh-a", fxPushAuthA, "vapid-public-a", fxVAPIDPrivA}); err != nil {
		t.Fatal(err)
	}
	if f.pushB, err = json.Marshal(persistedDevicePush{}); err != nil {
		t.Fatal(err)
	}
	f.account = []byte(`{"enrollment_posted":false,"state":"unclaimed","account_id":"","root_pub":"","host_token":"` +
		fxAccountToken + `","relay_url":"wss://relay.example","enrollment_id":"","expires_at":"0001-01-01T00:00:00Z","own_cert_id":"","head":{"seq":0,"hash":""}}`)
	return f
}

// cells maps "table.column/row" to the plaintext each sealed cell must hold.
func (f bridgeV1Fixture) cells(serveToken string) map[string][]byte {
	return map[string][]byte{
		"bridge_host.private_key/singleton":                  f.hostPriv,
		"bridge_serve.host_token/singleton":                  []byte(serveToken),
		"bridge_serve.pending_host_token/singleton":          []byte(fxAccountToken),
		"bridge_devices.slot_token/dev-a":                    []byte(fxSlotTokenA),
		"bridge_devices.slot_token/dev-b":                    []byte(fxSlotTokenB),
		"bridge_devices.push_json/dev-a":                     f.pushA,
		"bridge_devices.push_json/dev-b":                     f.pushB,
		"bridge_account.value/singleton":                     f.account,
		"bridge_account_keys.approver_private/singleton":     f.approver,
		"bridge_account_keys.root_private/singleton":         f.root,
		"bridge_account_keys.bootstrap_token/singleton":      []byte(fxBootstrap),
		"bridge_account_bootstrap_installed.token/singleton": []byte(fxBootstrap),
		"bridge_legacy_relay.host_token/singleton":           []byte(fxLegacyToken),
		"bridge_slot_grants.grant_id/dev-a":                  []byte(fxGrantA),
		"bridge_slot_grants.nonce/dev-a":                     []byte(fxNonceA),
		"bridge_slot_grants.grant_id/dev-b":                  []byte(fxGrantB),
		"bridge_slot_grants.nonce/dev-b":                     []byte(fxNonceB),
	}
}

// markers is every fixture plaintext that must never reach disk after v2.
func (f bridgeV1Fixture) markers() [][]byte {
	out := [][]byte{f.hostPriv, f.approver.Seed(), f.root.Seed(), []byte(fxPairingCode), []byte(fxWALToken)}
	for _, s := range []string{fxServeToken, fxAccountToken, fxSlotTokenA, fxSlotTokenB, fxPushAuthA, fxVAPIDPrivA,
		fxBootstrap, fxLegacyToken, fxGrantA, fxNonceA, fxGrantB, fxNonceB} {
		out = append(out, []byte(s))
	}
	return out
}

// bridgeV1Pragmas mirror the 0.56.x bridge open, so fixtures share its
// EXCLUSIVE + WAL layout.
var bridgeV1Pragmas = []string{"PRAGMA busy_timeout=5000", "PRAGMA locking_mode=EXCLUSIVE", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL"}

// writeBridgeV1 creates a populated v1 store at path and closes it cleanly.
func (f bridgeV1Fixture) writeBridgeV1(t testing.TB, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	expires := stamp(fxNow.Add(time.Hour))
	stmts := []struct {
		q    string
		args []any
	}{
		{bridgeV1Schema(t) + bridgeAccountSchema + bridgePairingScopeSchema + bridgeSlotGrantSchema + bridgeMigrationSchema, nil},
		{"INSERT INTO bridge_host VALUES(1,?,'fixture PC',?,?,?)", []any{fxHostID, f.hostPub, f.hostPriv, stamp(fxNow)}},
		{"INSERT INTO bridge_serve VALUES(1,?,'wss://relay.example',?,?,?)", []any{string(TransportDirectRelayWS), fxHostID, fxServeToken, fxAccountToken}},
		{"INSERT INTO bridge_devices VALUES('dev-a','dev-a','phone','pwa',?,?,?,?,?)", []any{f.devPubA, fxSlotTokenA, string(f.pushA), stamp(fxNow), stamp(fxNow)}},
		{"INSERT INTO bridge_devices VALUES('dev-b','dev-b','tablet','pwa',?,?,?,?,?)", []any{f.devPubB, fxSlotTokenB, string(f.pushB), stamp(fxNow), stamp(fxNow)}},
		{"INSERT INTO bridge_account VALUES(1,?)", []any{string(f.account)}},
		{"INSERT INTO bridge_account_keys VALUES(1,?,?,?)", []any{[]byte(f.approver), []byte(f.root), fxBootstrap}},
		{"INSERT INTO bridge_account_bootstrap_installed VALUES(1,?)", []any{fxBootstrap}},
		{"INSERT INTO bridge_legacy_relay VALUES(1,'wss://old-relay.example',?,?)", []any{fxLegacyToken, stamp(fxNow)}},
		{"INSERT INTO bridge_slot_grants VALUES('dev-a','dev-a',?,?,0)", []any{fxGrantA, fxNonceA}},
		{"INSERT INTO bridge_slot_grants VALUES('dev-b','dev-b',?,?,1)", []any{fxGrantB, fxNonceB}},
		{"INSERT INTO bridge_pairing_scope VALUES(?,'slot',1,?)", []any{fxPairingCode, expires}},
	}
	for _, p := range bridgeV1Pragmas {
		if _, err = db.Exec(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	for _, s := range stmts {
		if _, err = db.Exec(s.q, s.args...); err != nil {
			t.Fatalf("v1 fixture %q: %v", s.q, err)
		}
	}
}

// newMigratedBridge writes the v1 fixture, migrates it once and closes it.
func newMigratedBridge(t testing.TB) (bridgeV1Fixture, string) {
	t.Helper()
	f := newBridgeV1Fixture(t)
	path := filepath.Join(t.TempDir(), BridgeDBName)
	f.writeBridgeV1(t, path)
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{Now: func() time.Time { return fxNow }})
	if err != nil {
		t.Fatalf("migrate the v1 fixture: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	return f, path
}

func keyringPathFor(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "auth", wssecret.KeyringName)
}

// bridgeIndependentKeys re-derives the remote-bridge subkeys straight from
// secret-keyring.json and the (7430)/(7433) constants, never via wssecret.
type bridgeIndependentKeys struct {
	keyID []byte
	aead  cipher.AEAD
	mac   []byte
}

func independentBridgeKeys(t testing.TB, dbPath string) bridgeIndependentKeys {
	t.Helper()
	raw, err := os.ReadFile(keyringPathFor(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		KeyID      string `json:"key_id"`
		Protector  string `json:"protector"`
		Salt       []byte `json:"salt"`
		Nonce      []byte `json:"nonce"`
		WrappedKey []byte `json:"wrapped_key"`
	}
	if err = json.Unmarshal(raw, &rec); err != nil || rec.Protector != "hkdf-sha256-machine-id" {
		t.Fatalf("keyring record %v protector %q", err, rec.Protector)
	}
	derive := func(ikm, salt []byte, info string) []byte {
		key := make([]byte, 32)
		if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte(info)), key); err != nil {
			t.Fatal(err)
		}
		return key
	}
	gcm := func(key []byte) cipher.AEAD {
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		a, err := cipher.NewGCM(block)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	kek := derive([]byte(fxIdentity), rec.Salt, "werkschaft/wssecret/kek/v1")
	dek, err := gcm(kek).Open(nil, rec.Nonce, rec.WrappedKey, []byte("werkschaft/wssecret/keyring/v1|"+rec.KeyID+"|"+rec.Protector))
	if err != nil {
		t.Fatalf("independent unwrap: %v", err)
	}
	keyID, err := hex.DecodeString(rec.KeyID)
	if err != nil || len(keyID) != 8 {
		t.Fatalf("key_id %q", rec.KeyID)
	}
	return bridgeIndependentKeys{keyID: keyID,
		aead: gcm(derive(dek, nil, "werkschaft/wssecret/v1/remote-bridge")),
		mac:  derive(dek, nil, "werkschaft/wssecret/v1/remote-bridge-lookup")}
}

// open decrypts one sealed cell: 0x02 | key_id(8) | nonce(12) | ct||tag under
// AAD werkschaft/remote-bridge/v2\0<table>\0<column>\0<row>.
func (k bridgeIndependentKeys) open(blob []byte, table, column, row string) ([]byte, error) {
	if len(blob) < 1+8+12+16 || blob[0] != 0x02 || !bytes.Equal(blob[1:9], k.keyID) {
		return nil, errors.New("not a sealed value of this keyring")
	}
	return k.aead.Open(nil, blob[9:21], blob[21:], []byte("werkschaft/remote-bridge/v2\x00"+table+"\x00"+column+"\x00"+row))
}

func (k bridgeIndependentKeys) digest(code string) string {
	m := hmac.New(sha256.New, k.mac)
	m.Write([]byte(code))
	return hex.EncodeToString(m.Sum(nil))
}

// bridgeTestSealedColumns is the test's own list of (7433) sealed columns.
var bridgeTestSealedColumns = []struct{ table, column, identity string }{
	{"bridge_host", "private_key", ""}, {"bridge_serve", "host_token", ""}, {"bridge_serve", "pending_host_token", ""},
	{"bridge_devices", "slot_token", "device_id"}, {"bridge_devices", "push_json", "device_id"},
	{"bridge_account", "value", ""}, {"bridge_account_keys", "approver_private", ""},
	{"bridge_account_keys", "root_private", ""}, {"bridge_account_keys", "bootstrap_token", ""},
	{"bridge_account_bootstrap_installed", "token", ""}, {"bridge_legacy_relay", "host_token", ""},
	{"bridge_slot_grants", "grant_id", "slot_id"}, {"bridge_slot_grants", "nonce", "slot_id"},
}

// openRawBridge opens the store file directly; callers close it before the
// store opens it again, since the store takes an EXCLUSIVE lock.
func openRawBridge(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func rawUserVersion(t testing.TB, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

type rawCell struct {
	row, kind string
	value     []byte
}

// rawColumn reads every row of one column and closes the iterator before
// returning, so callers may write afterwards.
func rawColumn(t testing.TB, db *sql.DB, table, column, identity string) []rawCell {
	t.Helper()
	if identity == "" {
		identity = "'singleton'"
	}
	rows, err := db.Query("SELECT " + identity + ",typeof(" + column + ")," + column + " FROM " + table)
	if err != nil {
		t.Fatal(err)
	}
	var out []rawCell
	for rows.Next() {
		var c rawCell
		if err = rows.Scan(&c.row, &c.kind, &c.value); err != nil {
			break
		}
		out = append(out, c)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// assertBridgeSealedAtRest checks a closed store is user_version 2, every
// non-empty sealed cell is a BLOB that opens under its exact AAD to want (a
// nil want accepts any plaintext), every want cell exists, and every pairing
// code is its independent lookup digest. It returns the raw sealed cells.
func assertBridgeSealedAtRest(t testing.TB, path string, want map[string][]byte, codes ...string) map[string][]byte {
	t.Helper()
	db := openRawBridge(t, path)
	defer db.Close()
	if v := rawUserVersion(t, db); v != 2 {
		t.Fatalf("user_version = %d, want 2", v)
	}
	keys := independentBridgeKeys(t, path)
	raw := map[string][]byte{}
	for _, c := range bridgeTestSealedColumns {
		for _, cell := range rawColumn(t, db, c.table, c.column, c.identity) {
			name := c.table + "." + c.column + "/" + cell.row
			if len(cell.value) == 0 {
				continue // absence stays as stored
			}
			if cell.kind != "blob" {
				t.Fatalf("%s is stored as %s, want a sealed blob", name, cell.kind)
			}
			plain, err := keys.open(cell.value, c.table, c.column, cell.row)
			if err != nil {
				t.Fatalf("%s does not open under its exact AAD: %v", name, err)
			}
			w, ok := want[name]
			if !ok {
				t.Fatalf("unexpected sealed cell %s", name)
			}
			if w != nil && !bytes.Equal(plain, w) {
				t.Fatalf("%s opens to %q, want %q", name, plain, w)
			}
			raw[name] = cell.value
		}
	}
	for name := range want {
		if raw[name] == nil {
			t.Fatalf("sealed cell %s is missing", name)
		}
	}
	stored := rawColumn(t, db, "bridge_pairing_scope", "code", "''")
	if len(stored) != len(codes) {
		t.Fatalf("%d pairing rows, want %d", len(stored), len(codes))
	}
	for i, code := range codes {
		got := map[string]bool{}
		for _, c := range stored {
			got[string(c.value)] = c.kind == "text"
		}
		if !got[keys.digest(code)] {
			t.Fatalf("pairing code %d is not stored as its lookup digest", i)
		}
		raw["bridge_pairing_scope.code/"+code] = []byte(keys.digest(code))
	}
	return raw
}

// assertNoPlaintextOnDisk searches the raw store, WAL and shm bytes.
func assertNoPlaintextOnDisk(t testing.TB, path string, markers [][]byte) {
	t.Helper()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(path + suffix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range markers {
			if bytes.Contains(b, m) {
				t.Fatalf("%s%s holds plaintext marker %d", BridgeDBName, suffix, i)
			}
		}
	}
}

// snapshotFiles records the bytes of each path; nil marks an absent file.
func snapshotFiles(t testing.TB, paths ...string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			out[p] = nil
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		out[p] = append([]byte{}, b...)
	}
	return out
}

// assertFilesUnchanged compares snapshots. With strict, an absent file must
// stay absent; otherwise an absent sidecar may reappear empty.
func assertFilesUnchanged(t testing.TB, before map[string][]byte, strict bool) {
	t.Helper()
	paths := make([]string, 0, len(before))
	for p := range before {
		paths = append(paths, p)
	}
	after := snapshotFiles(t, paths...)
	for p, b := range before {
		a := after[p]
		if strict && (a == nil) != (b == nil) {
			t.Fatalf("%s presence changed (before %v, after %v)", p, b != nil, a != nil)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("%s changed (%d -> %d bytes)", p, len(b), len(a))
		}
	}
}

// assertRecoveryGuidance checks a fail-closed open names the bridge and the
// reset command and never echoes a fixture secret.
func assertRecoveryGuidance(t testing.TB, err error, path string, kind error, extra ...string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("err = %v, want errors.Is %v", err, kind)
	}
	msg := err.Error()
	for _, s := range append([]string{"wsremote: remote bridge " + path, "left untouched", "ws-mcp credential reset-keyring --confirm"}, extra...) {
		if !strings.Contains(msg, s) {
			t.Fatalf("diagnostic %q lacks %q", msg, s)
		}
	}
	for _, secret := range []string{fxServeToken, fxSlotTokenA, fxSlotTokenB, fxBootstrap, fxPairingCode} {
		if strings.Contains(msg, secret) {
			t.Fatalf("diagnostic echoes a secret: %q", msg)
		}
	}
}

// isolateBridgeSecretsHome points home, cache and temp variables at a fresh
// directory; re-executed helper processes inherit them.
func isolateBridgeSecretsHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	tmp := filepath.Join(home, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, tmp)
	}
}
