package wsremote

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

const BridgeDBName = "remote-bridge.sqlite"

type BridgeStoreOptions struct {
	Now             func() time.Time
	DefaultHostName string
	// Secrets is the keyring that seals the store's secrets at rest. It is
	// required: a nil handle fails OpenBridgeStore before any disk access. An
	// absent keyring (wssecret.ErrAbsent) is a valid handle.
	Secrets *wssecret.Keyring
}

// errBridgeSecretsRequired is returned when BridgeStoreOptions.Secrets is nil.
var errBridgeSecretsRequired = errors.New("wsremote: bridge store requires a secret keyring")

// BridgeStoreCounters count SQL queries, delta commits/setup statements, and
// application-level file/driver opens, not SQLite's individual filesystem syscalls.
type BridgeStoreCounters struct {
	SQLReads, SQLWrites, FileOpens int64
}

type HostIdentity struct {
	HostID     string    `json:"host_id"`
	HostName   string    `json:"host_name"`
	PublicKey  []byte    `json:"public_key"`
	PrivateKey []byte    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
}

func (h HostIdentity) String() string { return "HostIdentity{credentials redacted}" }

type ServeConfig struct {
	TransportKind    TransportKind `json:"transport_kind"`
	RelayURL         string        `json:"relay_url"`
	HostID           string        `json:"host_id"`
	HostToken        string        `json:"-"`
	PendingHostToken string        `json:"-"`
}

func (c ServeConfig) String() string { return "ServeConfig{credentials redacted}" }

// CFDeployMetadata is the persisted, non-secret state for a Cloudflare Worker.
// Active and pending host tokens remain in ServeConfig so this record can be
// safely exposed to deploy status callers.
type CFDeployMetadata struct {
	WorkerName      string
	AccountID       string
	PendingRelayURL string
	CFOwnedDevices  bool
	UpdatedAt       time.Time
}

type DevicePushRecord struct {
	Endpoint        string `json:"endpoint"`
	P256DH          string `json:"p256dh"`
	Auth            string `json:"-"`
	VAPIDPublicKey  string `json:"vapid_public_key"`
	VAPIDPrivateKey string `json:"-"`
}

func (p DevicePushRecord) String() string { return "DevicePushRecord{credentials redacted}" }

type PairedDevice struct {
	DeviceID   string            `json:"device_id"`
	SlotID     string            `json:"slot_id"`
	Label      string            `json:"label"`
	Kind       string            `json:"kind"`
	PublicKey  []byte            `json:"public_key"`
	SlotToken  string            `json:"-"`
	Push       *DevicePushRecord `json:"-"`
	PairedAt   time.Time         `json:"paired_at"`
	LastSeenAt time.Time         `json:"last_seen_at"`
}

// BridgeStore is isolated Type 2 state. One held connection restores RAM once;
// each mutation commits one delta transaction before publishing it in RAM.
// Older daemons never open this sidecar; the mailbox schema stays unchanged.
type BridgeStore struct {
	mu                  sync.RWMutex
	db                  *sql.DB
	conn                *sql.Conn
	opts                BridgeStoreOptions
	closed              bool
	hostPlain           []byte // host key opened once by checkBridgeKey
	hostPlainOK         bool
	host                HostIdentity
	serve               ServeConfig
	pwaOrigin           string
	cfDeploy            CFDeployMetadata
	account             accountStored
	mesh                bridgeMeshState
	legacyRelay         legacyRelay
	movedSlots          map[string]bool
	pairingScopes       map[string]pairingChoice
	slotGrants          map[string]slotGrantRow
	devices             map[string]PairedDevice
	deviceFeatures      map[string][]string
	peerFeatures        map[string][]string
	pushPrefs           map[string]devicePushPrefsState
	capabilitiesChanged func()
	watermarks          map[string]uint64
	sealer              *wssecret.Sealer // PurposeBridge, set once at open
	lookup              *wssecret.Sealer // PurposeBridgeLookup, set once at open
	reads               atomic.Int64
	writes              atomic.Int64
	opens               atomic.Int64
}

var bridgeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// OpenBridgeStore takes the full filename, normally <state-dir>/remote-bridge.sqlite.
func OpenBridgeStore(path string, opts BridgeStoreOptions) (_ *BridgeStore, err error) {
	if path == "" {
		return nil, errors.New("wsremote: empty bridge store path")
	}
	if opts.Secrets == nil {
		return nil, errBridgeSecretsRequired
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	s := &BridgeStore{
		opts:           opts,
		devices:        map[string]PairedDevice{},
		deviceFeatures: map[string][]string{},
		peerFeatures:   map[string][]string{},
		watermarks:     map[string]uint64{},
	}
	// Unopenable sealed data needs operator action; the guidance names the bridge.
	defer func() { err = wssecret.RecoveryError("wsremote: remote bridge "+path, err) }()
	// An existing but unreadable keyring must leave the store untouched, even
	// one with an unclean WAL that SQLite would replay on its first read. The
	// preflight only loads the cached sealer; it never mints, and an absent
	// keyring stays legal until the authoritative version is known.
	if _, err = opts.Secrets.Sealer(wssecret.PurposeBridge); err != nil && !errors.Is(err, wssecret.ErrAbsent) {
		return nil, err
	}
	fresh, err := bridgeFileAbsent(path)
	if err != nil {
		return nil, err
	}
	if fresh {
		s.opens.Add(1)
		if err = createPrivateFile(path); err != nil {
			return nil, err
		}
	}
	// Sidecars are owner-only before SQLite can create or open them: its first
	// read already touches -wal/-shm of a WAL store.
	if err = prepareBridgeFiles(path); err != nil {
		return nil, err
	}
	dropFresh := false
	defer func() {
		// A fresh file whose keyring could not be minted must not be left behind.
		if err != nil && dropFresh {
			for _, suffix := range []string{"", "-wal", "-shm"} {
				_ = os.Remove(path + suffix)
			}
		}
	}()
	s.opens.Add(1)
	s.db, err = sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, err
	}
	s.db.SetMaxOpenConns(1)
	s.db.SetMaxIdleConns(1)
	defer func() {
		if err != nil {
			_ = s.Close()
		}
	}()
	s.conn, err = s.db.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	if err = s.execPragmas("PRAGMA busy_timeout=5000", "PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		return nil, err
	}
	var version int
	s.reads.Add(1)
	if err = s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if version > bridgeSchemaVersion {
		return nil, fmt.Errorf("wsremote: unsupported bridge schema %d", version)
	}
	// Key readiness precedes every write, including the journal-mode switch
	// of a store not yet in WAL, so an unusable keyring leaves it as found.
	// Only the authoritative version may mint, so orphan sidecars cannot make
	// a populated store look fresh.
	if err = s.readySecrets(version); err != nil {
		dropFresh = fresh && version == 0
		return nil, err
	}
	if version == bridgeSchemaVersion {
		if err = s.checkBridgeKey(); err != nil {
			return nil, err
		}
	}
	// SQLite may drop an empty sidecar of a non-WAL store; recreate it
	// owner-only before the switch to WAL makes SQLite create it.
	if err = prepareBridgeFiles(path); err != nil {
		return nil, err
	}
	if err = s.execPragmas("PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL"); err != nil {
		return nil, err
	}
	if err = s.checkpointBridge(); err != nil {
		return nil, err
	}
	if version == 1 {
		// Zero the plaintext cells the migration replaces.
		if err = s.execPragmas("PRAGMA secure_delete=ON"); err != nil {
			return nil, err
		}
	}
	if err = s.upgradeBridge(version); err != nil {
		return nil, err
	}
	if version == 1 {
		// Rebuild the file so free space from earlier plaintext rewrites does
		// not keep secrets the migration no longer stores.
		if err = s.execPragmas("VACUUM"); err != nil {
			return nil, err
		}
	}
	if version < bridgeSchemaVersion {
		// The v2 header and sealed rows land in the main file, not the WAL.
		if err = s.checkpointBridge(); err != nil {
			return nil, err
		}
	}
	if err = s.restoreBridge(); err != nil {
		return nil, err
	}
	if err = s.restoreAccountStore(); err != nil {
		return nil, err
	}
	if err = s.restoreMesh(s.account.AccountID); err != nil {
		return nil, err
	}
	if err = s.restorePairingScopes(); err != nil {
		return nil, err
	}
	if err = s.restoreSlotGrants(); err != nil {
		return nil, err
	}
	if err = s.restoreMigration(); err != nil {
		return nil, err
	}
	if err = s.restoreCapabilities(); err != nil {
		return nil, err
	}
	if err = s.restorePushPrefs(); err != nil {
		return nil, err
	}
	if s.host.HostID == "" {
		if err = s.createHost(); err != nil {
			return nil, err
		}
	}
	if err = restrictBridgeFiles(path); err != nil {
		return nil, err
	}
	return s, nil
}

const bridgeSchema = `
CREATE TABLE IF NOT EXISTS bridge_host (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), host_id TEXT NOT NULL,
 host_name TEXT NOT NULL, public_key BLOB NOT NULL, private_key BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_serve (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), transport_kind TEXT NOT NULL,
 relay_url TEXT NOT NULL, host_id TEXT NOT NULL, host_token TEXT NOT NULL, pending_host_token TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_devices (
 device_id TEXT PRIMARY KEY, slot_id TEXT NOT NULL UNIQUE, label TEXT NOT NULL, kind TEXT NOT NULL,
 public_key BLOB NOT NULL, slot_token TEXT NOT NULL, push_json TEXT NOT NULL,
 paired_at TEXT NOT NULL, last_seen_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_watermarks (key TEXT PRIMARY KEY, seq TEXT NOT NULL);
PRAGMA user_version=2;
`

func (s *BridgeStore) execPragmas(stmts ...string) error {
	for _, stmt := range stmts {
		s.writes.Add(1)
		if _, err := s.conn.ExecContext(context.Background(), stmt); err != nil {
			return err
		}
	}
	return nil
}

const bridgeCFDeploySchema = `
CREATE TABLE IF NOT EXISTS bridge_cf_deploy (
 singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
 worker_name TEXT NOT NULL DEFAULT '',
 account_id TEXT NOT NULL DEFAULT '',
 pending_relay_url TEXT NOT NULL DEFAULT '',
 cf_owned_devices INTEGER NOT NULL DEFAULT 0,
 updated_at INTEGER NOT NULL DEFAULT 0);
`

func (s *BridgeStore) restoreBridge() error {
	ctx := context.Background()
	s.reads.Add(1)
	errPWA := s.conn.QueryRowContext(ctx, "SELECT pwa_origin FROM bridge_pwa_config WHERE singleton=1").Scan(&s.pwaOrigin)
	if errPWA != nil && !errors.Is(errPWA, sql.ErrNoRows) {
		return errPWA
	}
	s.reads.Add(1)
	var created string
	var private, token, pending []byte
	err := s.conn.QueryRowContext(ctx, "SELECT host_id,host_name,public_key,private_key,created_at FROM bridge_host WHERE singleton=1").Scan(
		&s.host.HostID, &s.host.HostName, &s.host.PublicKey, &private, &created)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if s.hostPlainOK {
		s.host.PrivateKey, s.hostPlain, s.hostPlainOK = s.hostPlain, nil, false
	} else if s.host.PrivateKey, err = s.openBlob("bridge_host", "private_key", bridgeSingletonRow, private); err != nil {
		return err
	}
	s.host.CreatedAt = parseStamp(created)
	s.reads.Add(1)
	err = s.conn.QueryRowContext(ctx, "SELECT transport_kind,relay_url,host_id,host_token,pending_host_token FROM bridge_serve WHERE singleton=1").Scan(
		&s.serve.TransportKind, &s.serve.RelayURL, &s.serve.HostID, &token, &pending)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if s.serve.HostToken, err = s.openText("bridge_serve", "host_token", bridgeSingletonRow, token); err != nil {
		return err
	}
	if s.serve.PendingHostToken, err = s.openText("bridge_serve", "pending_host_token", bridgeSingletonRow, pending); err != nil {
		return err
	}
	s.reads.Add(1)
	var updatedAt int64
	err = s.conn.QueryRowContext(ctx, "SELECT worker_name,account_id,pending_relay_url,cf_owned_devices,updated_at FROM bridge_cf_deploy WHERE singleton=1").Scan(
		&s.cfDeploy.WorkerName, &s.cfDeploy.AccountID, &s.cfDeploy.PendingRelayURL, &s.cfDeploy.CFOwnedDevices, &updatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if updatedAt != 0 {
		s.cfDeploy.UpdatedAt = time.Unix(0, updatedAt).UTC()
	}
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(ctx, "SELECT device_id,slot_id,label,kind,public_key,slot_token,push_json,paired_at,last_seen_at FROM bridge_devices")
	if err != nil {
		return err
	}
	for rows.Next() {
		var d PairedDevice
		var slotToken, sealedPush []byte
		var paired, seen string
		if err = rows.Scan(&d.DeviceID, &d.SlotID, &d.Label, &d.Kind, &d.PublicKey, &slotToken, &sealedPush, &paired, &seen); err != nil {
			break
		}
		if d.SlotToken, err = s.openText("bridge_devices", "slot_token", d.DeviceID, slotToken); err != nil {
			break
		}
		var push []byte
		if push, err = s.openBlob("bridge_devices", "push_json", d.DeviceID, sealedPush); err != nil {
			break
		}
		var p persistedDevicePush
		if err = json.Unmarshal(push, &p); err != nil {
			break
		}
		d.Push = p.record()
		d.PairedAt, d.LastSeenAt = parseStamp(paired), parseStamp(seen)
		s.devices[d.DeviceID] = d
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	s.reads.Add(1)
	rows, err = s.conn.QueryContext(ctx, "SELECT key,seq FROM bridge_watermarks")
	if err != nil {
		return err
	}
	for rows.Next() {
		var key string
		var seq uint64
		if err = rows.Scan(&key, &seq); err != nil {
			break
		}
		s.watermarks[key] = seq
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *BridgeStore) createHost() error {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	var id [8]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	name := s.opts.DefaultHostName
	if name == "" {
		name, _ = os.Hostname()
	}
	h := HostIdentity{HostID: "host-" + hex.EncodeToString(id[:]), HostName: name,
		PublicKey: key.PublicKey().Bytes(), PrivateKey: key.Bytes(), CreatedAt: s.opts.Now()}
	c := ServeConfig{TransportKind: TransportLocalOnly, HostID: h.HostID}
	err = s.delta(func(tx *sql.Tx) error {
		private, e := s.sealBlob("bridge_host", "private_key", bridgeSingletonRow, h.PrivateKey)
		if e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT INTO bridge_host VALUES(1,?,?,?,?,?)", h.HostID, h.HostName, h.PublicKey, private, stamp(h.CreatedAt)); e != nil {
			return e
		}
		return s.writeBridgeConfig(tx, c)
	})
	if err == nil {
		s.host, s.serve = h, c
	}
	return err
}

// delta is called under mu after open. Only the affected records are written.
func (s *BridgeStore) delta(change func(*sql.Tx) error) error {
	if s.closed {
		return ErrClosed
	}
	tx, err := s.conn.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		s.writes.Add(1)
	}
	return err
}

func (s *BridgeStore) HostIdentity() HostIdentity {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := s.host
	h.PublicKey, h.PrivateKey = append([]byte(nil), h.PublicKey...), append([]byte(nil), h.PrivateKey...)
	return h
}

func (s *BridgeStore) SetHostName(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if name == s.host.HostName {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE bridge_host SET host_name=? WHERE singleton=1", name)
		return err
	}); err != nil {
		return err
	}
	s.host.HostName = name
	return nil
}

func (s *BridgeStore) ServeConfig() ServeConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.serve
}

func (s *BridgeStore) CFDeployMetadata() CFDeployMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfDeploy
}

func writeCFDeployMetadata(tx *sql.Tx, m CFDeployMetadata) error {
	updatedAt := int64(0)
	if !m.UpdatedAt.IsZero() {
		updatedAt = m.UpdatedAt.UnixNano()
	}
	_, err := tx.Exec(`INSERT INTO bridge_cf_deploy(singleton,worker_name,account_id,pending_relay_url,cf_owned_devices,updated_at)
VALUES(1,?,?,?,?,?) ON CONFLICT(singleton) DO UPDATE SET worker_name=excluded.worker_name,
 account_id=excluded.account_id,pending_relay_url=excluded.pending_relay_url,
 cf_owned_devices=excluded.cf_owned_devices,updated_at=excluded.updated_at`,
		m.WorkerName, m.AccountID, m.PendingRelayURL, m.CFOwnedDevices, updatedAt)
	return err
}

func deleteCFDeployMetadata(tx *sql.Tx) error {
	_, err := tx.Exec("DELETE FROM bridge_cf_deploy WHERE singleton=1")
	return err
}

func (s *BridgeStore) SetCFDeployMetadata(m CFDeployMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if m == s.cfDeploy {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error { return writeCFDeployMetadata(tx, m) }); err != nil {
		return err
	}
	s.cfDeploy = m
	return nil
}

func (s *BridgeStore) ClearCFDeployMetadata() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.cfDeploy == (CFDeployMetadata{}) {
		return nil
	}
	if err := s.delta(deleteCFDeployMetadata); err != nil {
		return err
	}
	s.cfDeploy = CFDeployMetadata{}
	return nil
}

func (s *BridgeStore) ClearCFOwnedDevices() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if !s.cfDeploy.CFOwnedDevices {
		return nil
	}
	m := s.cfDeploy
	m.CFOwnedDevices = false
	if err := s.delta(func(tx *sql.Tx) error { return writeCFDeployMetadata(tx, m) }); err != nil {
		return err
	}
	s.cfDeploy = m
	return nil
}

func validateBridgeConfig(c ServeConfig) error {
	switch c.TransportKind {
	case TransportLocalOnly:
		return nil
	case TransportDirectRelayWS, TransportCFOAuth:
		if _, err := ValidateRelayURL(c.RelayURL); err != nil {
			return err
		}
		if c.HostToken == "" {
			return errors.New("wsremote: host token is required")
		}
		return nil
	default:
		return errors.New("wsremote: invalid transport kind")
	}
}

func (s *BridgeStore) writeBridgeConfig(tx *sql.Tx, c ServeConfig) error {
	token, err := s.sealText("bridge_serve", "host_token", bridgeSingletonRow, c.HostToken)
	if err != nil {
		return err
	}
	pending, err := s.sealText("bridge_serve", "pending_host_token", bridgeSingletonRow, c.PendingHostToken)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO bridge_serve VALUES(1,?,?,?,?,?) ON CONFLICT(singleton) DO UPDATE SET
 transport_kind=excluded.transport_kind,relay_url=excluded.relay_url,host_id=excluded.host_id,
 host_token=excluded.host_token,pending_host_token=excluded.pending_host_token`,
		c.TransportKind, c.RelayURL, c.HostID, token, pending)
	return err
}

func (s *BridgeStore) setConfigLocked(c ServeConfig) error {
	if err := accountCredentialGuard(s.account.State); err != nil {
		return err
	}
	if s.closed {
		return ErrClosed
	}
	if c.HostID == "" {
		c.HostID = s.host.HostID
	}
	if c.HostID != s.host.HostID {
		return errors.New("wsremote: serve config host differs from identity")
	}
	if err := validateBridgeConfig(c); err != nil {
		return err
	}
	if c == s.serve {
		return nil
	}
	m := s.cfDeploy
	if c.TransportKind == TransportDirectRelayWS {
		m.CFOwnedDevices = false
	}
	if err := s.delta(func(tx *sql.Tx) error {
		if err := s.writeBridgeConfig(tx, c); err != nil {
			return err
		}
		if m != s.cfDeploy {
			return writeCFDeployMetadata(tx, m)
		}
		return nil
	}); err != nil {
		return err
	}
	s.serve = c
	s.cfDeploy = m
	return nil
}

func (s *BridgeStore) SetServeConfig(c ServeConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setConfigLocked(c)
}

func (s *BridgeStore) SetPendingHostToken(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.serve
	c.PendingHostToken = token
	return s.setConfigLocked(c)
}

func (s *BridgeStore) PromotePendingHostToken(kind TransportKind, relayURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := accountCredentialGuard(s.account.State); err != nil {
		return err
	}
	if s.serve.PendingHostToken == "" {
		return errors.New("wsremote: no pending host token")
	}
	if kind != TransportCFOAuth && kind != TransportDirectRelayWS {
		return errors.New("wsremote: pending token requires a remote transport")
	}
	c := s.serve
	c.TransportKind, c.RelayURL, c.HostToken = kind, relayURL, c.PendingHostToken
	c.PendingHostToken = ""
	if c.HostID == "" {
		c.HostID = s.host.HostID
	}
	if err := validateBridgeConfig(c); err != nil {
		return err
	}
	m := s.cfDeploy
	if kind == TransportCFOAuth {
		m.PendingRelayURL = ""
		m.CFOwnedDevices = true
		m.UpdatedAt = s.opts.Now()
	} else {
		m.CFOwnedDevices = false
	}
	if err := s.delta(func(tx *sql.Tx) error {
		if err := s.writeBridgeConfig(tx, c); err != nil {
			return err
		}
		return writeCFDeployMetadata(tx, m)
	}); err != nil {
		return err
	}
	s.serve, s.cfDeploy = c, m
	return nil
}

// DisconnectServeConfig atomically clears active relay credentials. CF OAuth
// credentials are retained for verify-only reconnect; direct credentials are
// never copied into the CF metadata row.
func (s *BridgeStore) DisconnectServeConfig() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := accountCredentialGuard(s.account.State); err != nil {
		return err
	}
	if s.closed {
		return ErrClosed
	}
	c, m := s.serve, s.cfDeploy
	next := c
	next.TransportKind, next.RelayURL, next.HostToken = TransportLocalOnly, "", ""
	if c.TransportKind == TransportCFOAuth && c.RelayURL != "" && c.HostToken != "" {
		next.PendingHostToken = c.HostToken
		m.PendingRelayURL, m.CFOwnedDevices, m.UpdatedAt = c.RelayURL, true, s.opts.Now()
	} else {
		if c.TransportKind == TransportDirectRelayWS {
			m.CFOwnedDevices = false
		}
	}
	if next == c && m == s.cfDeploy {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		if err := s.writeBridgeConfig(tx, next); err != nil {
			return err
		}
		if m == (CFDeployMetadata{}) {
			return deleteCFDeployMetadata(tx)
		}
		return writeCFDeployMetadata(tx, m)
	}); err != nil {
		return err
	}
	s.serve, s.cfDeploy = next, m
	return nil
}

// ResetAfterCFTeardown clears CF metadata. When purgeServe is false an active
// direct-relay configuration remains usable, but its pending token is removed.
func (s *BridgeStore) ResetAfterCFTeardown(purgeServe bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := accountCredentialGuard(s.account.State); err != nil {
		return err
	}
	if s.closed {
		return ErrClosed
	}
	next := s.serve
	if purgeServe {
		next.TransportKind, next.RelayURL, next.HostToken = TransportLocalOnly, "", ""
	}
	next.PendingHostToken = ""
	if next == s.serve && s.cfDeploy == (CFDeployMetadata{}) {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		if next != s.serve {
			if err := s.writeBridgeConfig(tx, next); err != nil {
				return err
			}
		}
		return deleteCFDeployMetadata(tx)
	}); err != nil {
		return err
	}
	s.serve, s.cfDeploy = next, CFDeployMetadata{}
	return nil
}

func clonePairedDevice(d PairedDevice) PairedDevice {
	d.PublicKey = append([]byte(nil), d.PublicKey...)
	if d.Push != nil {
		p := *d.Push
		d.Push = &p
	}
	return d
}

func (s *BridgeStore) Device(id string) (PairedDevice, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.devices[id]
	return clonePairedDevice(d), ok
}

func (s *BridgeStore) ListDevices() []PairedDevice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ds := make([]PairedDevice, 0, len(s.devices))
	for _, d := range s.devices {
		ds = append(ds, clonePairedDevice(d))
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].DeviceID < ds[j].DeviceID })
	return ds
}

// Persisted credentials deliberately have a separate representation: public
// API records redact private fields when marshalled by a caller.
type persistedDevicePush struct {
	Present                                                 bool
	Endpoint, P256DH, Auth, VAPIDPublicKey, VAPIDPrivateKey string
}

func (p persistedDevicePush) record() *DevicePushRecord {
	if !p.Present {
		return nil
	}
	return &DevicePushRecord{p.Endpoint, p.P256DH, p.Auth, p.VAPIDPublicKey, p.VAPIDPrivateKey}
}

func (s *BridgeStore) UpsertDevice(d PairedDevice) error {
	if d.DeviceID == "" {
		d.DeviceID = d.SlotID
	}
	if d.SlotID == "" {
		d.SlotID = d.DeviceID
	}
	if !bridgeIDPattern.MatchString(d.DeviceID) || !bridgeIDPattern.MatchString(d.SlotID) || d.DeviceID == LocalDrawerClientID || d.SlotID == LocalDrawerClientID {
		return errors.New("wsremote: invalid paired device ID")
	}
	if _, err := ecdh.X25519().NewPublicKey(d.PublicKey); err != nil {
		return errors.New("wsremote: invalid device public key")
	}
	d = clonePairedDevice(d)
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.PairedAt.IsZero() {
		if old, ok := s.devices[d.DeviceID]; ok {
			d.PairedAt = old.PairedAt
		} else {
			d.PairedAt = s.opts.Now()
		}
	}
	if old, ok := s.devices[d.DeviceID]; ok && reflect.DeepEqual(old, d) {
		if s.closed {
			return ErrClosed
		}
		return nil
	}
	p := persistedDevicePush{}
	if d.Push != nil {
		p = persistedDevicePush{true, d.Push.Endpoint, d.Push.P256DH, d.Push.Auth, d.Push.VAPIDPublicKey, d.Push.VAPIDPrivateKey}
	}
	push, err := json.Marshal(p)
	if err != nil {
		return err
	}
	err = s.delta(func(tx *sql.Tx) error {
		slotToken, e := s.sealText("bridge_devices", "slot_token", d.DeviceID, d.SlotToken)
		if e != nil {
			return e
		}
		sealedPush, e := s.sealText("bridge_devices", "push_json", d.DeviceID, string(push))
		if e != nil {
			return e
		}
		_, e = tx.Exec(`INSERT INTO bridge_devices VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(device_id) DO UPDATE SET
 slot_id=excluded.slot_id,label=excluded.label,kind=excluded.kind,public_key=excluded.public_key,
 slot_token=excluded.slot_token,push_json=excluded.push_json,paired_at=excluded.paired_at,last_seen_at=excluded.last_seen_at`,
			d.DeviceID, d.SlotID, d.Label, d.Kind, d.PublicKey, slotToken, sealedPush, stamp(d.PairedAt), stamp(d.LastSeenAt))
		return e
	})
	if err == nil {
		s.devices[d.DeviceID] = d
		s.notifyCapabilitiesChangedLocked()
	}
	return err
}

func (s *BridgeStore) DeleteDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	d, exists := s.devices[id]
	slot := d.SlotID
	if !exists {
		slot = id
	}
	_, hasGrant := s.slotGrants[slot]
	_, hasCaps := s.deviceFeatures[slot]
	_, hasPushPrefs := s.pushPrefs[slot]
	if !exists && !hasGrant && !hasCaps && !hasPushPrefs {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM bridge_devices WHERE device_id=?", id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM bridge_slot_grants WHERE slot_id=?", slot); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM remote_device_capabilities WHERE slot_id=?", slot); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM remote_push_prefs WHERE slot_id=?", slot)
		return err
	}); err != nil {
		return err
	}
	delete(s.devices, id)
	delete(s.slotGrants, slot)
	delete(s.deviceFeatures, slot)
	delete(s.pushPrefs, slot)
	if exists || hasCaps {
		s.notifyCapabilitiesChangedLocked()
	}
	return nil
}

func (s *BridgeStore) Watermark(key string) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.watermarks[key]
}

func (s *BridgeStore) SetWatermark(key string, seq uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.watermarks[key] == seq {
		return nil
	}
	// Store as decimal text so the full uint64 wire range survives SQLite's
	// signed INTEGER range without a lossy REAL conversion.
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec("INSERT INTO bridge_watermarks VALUES(?,?) ON CONFLICT(key) DO UPDATE SET seq=excluded.seq", key, fmt.Sprint(seq))
		return e
	}); err != nil {
		return err
	}
	s.watermarks[key] = seq
	return nil
}

func (s *BridgeStore) Counters() BridgeStoreCounters {
	return BridgeStoreCounters{s.reads.Load(), s.writes.Load(), s.opens.Load()}
}

func (s *BridgeStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var err error
	if s.conn != nil {
		err = s.conn.Close()
	}
	if s.db != nil {
		err = errors.Join(err, s.db.Close())
	}
	return err
}
