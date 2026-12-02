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

	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

const BridgeDBName = "remote-bridge.sqlite"

type BridgeStoreOptions struct {
	Now             func() time.Time
	DefaultHostName string
}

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
	mu         sync.RWMutex
	db         *sql.DB
	conn       *sql.Conn
	opts       BridgeStoreOptions
	closed     bool
	host       HostIdentity
	serve      ServeConfig
	devices    map[string]PairedDevice
	watermarks map[string]uint64
	reads      atomic.Int64
	writes     atomic.Int64
	opens      atomic.Int64
}

var bridgeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// OpenBridgeStore takes the full filename, normally <state-dir>/remote-bridge.sqlite.
func OpenBridgeStore(path string, opts BridgeStoreOptions) (_ *BridgeStore, err error) {
	if path == "" {
		return nil, errors.New("wsremote: empty bridge store path")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	s := &BridgeStore{opts: opts, devices: map[string]PairedDevice{}, watermarks: map[string]uint64{}}
	s.opens.Add(1)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = errors.Join(restrictBridgeFiles(path), file.Close())
	if err != nil {
		return nil, err
	}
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
	for _, stmt := range []string{
		"PRAGMA busy_timeout=5000", "PRAGMA locking_mode=EXCLUSIVE",
		"PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL",
	} {
		s.writes.Add(1)
		if _, err = s.conn.ExecContext(context.Background(), stmt); err != nil {
			return nil, err
		}
	}
	var version int
	s.reads.Add(1)
	if err = s.conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if version > 1 {
		return nil, fmt.Errorf("wsremote: unsupported bridge schema %d", version)
	}
	if version == 0 {
		if err = s.delta(func(tx *sql.Tx) error {
			_, e := tx.Exec(bridgeSchema)
			return e
		}); err != nil {
			return nil, err
		}
	}
	if err = s.restoreBridge(); err != nil {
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
PRAGMA user_version=1;
`

func (s *BridgeStore) restoreBridge() error {
	ctx := context.Background()
	s.reads.Add(1)
	var created string
	err := s.conn.QueryRowContext(ctx, "SELECT host_id,host_name,public_key,private_key,created_at FROM bridge_host WHERE singleton=1").Scan(
		&s.host.HostID, &s.host.HostName, &s.host.PublicKey, &s.host.PrivateKey, &created)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	s.host.CreatedAt = parseStamp(created)
	s.reads.Add(1)
	err = s.conn.QueryRowContext(ctx, "SELECT transport_kind,relay_url,host_id,host_token,pending_host_token FROM bridge_serve WHERE singleton=1").Scan(
		&s.serve.TransportKind, &s.serve.RelayURL, &s.serve.HostID, &s.serve.HostToken, &s.serve.PendingHostToken)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(ctx, "SELECT device_id,slot_id,label,kind,public_key,slot_token,push_json,paired_at,last_seen_at FROM bridge_devices")
	if err != nil {
		return err
	}
	for rows.Next() {
		var d PairedDevice
		var push, paired, seen string
		if err = rows.Scan(&d.DeviceID, &d.SlotID, &d.Label, &d.Kind, &d.PublicKey, &d.SlotToken, &push, &paired, &seen); err != nil {
			break
		}
		var p persistedDevicePush
		if err = json.Unmarshal([]byte(push), &p); err != nil {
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
		if _, e := tx.Exec("INSERT INTO bridge_host VALUES(1,?,?,?,?,?)", h.HostID, h.HostName, h.PublicKey, h.PrivateKey, stamp(h.CreatedAt)); e != nil {
			return e
		}
		return writeBridgeConfig(tx, c)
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

func writeBridgeConfig(tx *sql.Tx, c ServeConfig) error {
	_, err := tx.Exec(`INSERT INTO bridge_serve VALUES(1,?,?,?,?,?) ON CONFLICT(singleton) DO UPDATE SET
 transport_kind=excluded.transport_kind,relay_url=excluded.relay_url,host_id=excluded.host_id,
 host_token=excluded.host_token,pending_host_token=excluded.pending_host_token`,
		c.TransportKind, c.RelayURL, c.HostID, c.HostToken, c.PendingHostToken)
	return err
}

func (s *BridgeStore) setConfigLocked(c ServeConfig) error {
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
	if err := s.delta(func(tx *sql.Tx) error { return writeBridgeConfig(tx, c) }); err != nil {
		return err
	}
	s.serve = c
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
	if s.serve.PendingHostToken == "" {
		return errors.New("wsremote: no pending host token")
	}
	if kind != TransportCFOAuth && kind != TransportDirectRelayWS {
		return errors.New("wsremote: pending token requires a remote transport")
	}
	c := s.serve
	c.TransportKind, c.RelayURL, c.HostToken = kind, relayURL, c.PendingHostToken
	c.PendingHostToken = ""
	return s.setConfigLocked(c)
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
		_, e := tx.Exec(`INSERT INTO bridge_devices VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(device_id) DO UPDATE SET
 slot_id=excluded.slot_id,label=excluded.label,kind=excluded.kind,public_key=excluded.public_key,
 slot_token=excluded.slot_token,push_json=excluded.push_json,paired_at=excluded.paired_at,last_seen_at=excluded.last_seen_at`,
			d.DeviceID, d.SlotID, d.Label, d.Kind, d.PublicKey, d.SlotToken, string(push), stamp(d.PairedAt), stamp(d.LastSeenAt))
		return e
	})
	if err == nil {
		s.devices[d.DeviceID] = d
	}
	return err
}

func (s *BridgeStore) DeleteDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if _, ok := s.devices[id]; !ok {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec("DELETE FROM bridge_devices WHERE device_id=?", id)
		return e
	}); err != nil {
		return err
	}
	delete(s.devices, id)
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
