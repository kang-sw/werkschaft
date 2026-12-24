package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func testBridgeStore(t *testing.T) *BridgeStore {
	t.Helper()
	s, err := openFixtureBridgeStore(t, filepath.Join(t.TempDir(), BridgeDBName), BridgeStoreOptions{DefaultHostName: "test PC"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func testPairedDevice(t *testing.T, id string) PairedDevice {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return PairedDevice{DeviceID: id, SlotID: id, Label: "phone", Kind: "pwa", PublicKey: key.PublicKey().Bytes(),
		SlotToken: "slot-secret", Push: &DevicePushRecord{Endpoint: "https://push.example/send", P256DH: "p256dh",
			Auth: "push-auth", VAPIDPublicKey: "vapid-public", VAPIDPrivateKey: "vapid-private"},
		PairedAt: time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC), LastSeenAt: time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)}
}

func TestBridgeStorePersistenceAndPermissions(t *testing.T) {
	folder := "space #? folder"
	if runtime.GOOS == "windows" {
		folder = "space #% folder"
	}
	path := filepath.Join(t.TempDir(), folder, BridgeDBName)
	at := time.Date(2026, 12, 2, 1, 2, 3, 4, time.UTC)
	opts := BridgeStoreOptions{DefaultHostName: "initial", Now: func() time.Time { return at }}
	s, err := openFixtureBridgeStore(t, path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	host := s.HostIdentity()
	if !regexp.MustCompile(`^[a-z0-9_-]{8,64}$`).MatchString(host.HostID) || host.HostName != "initial" || !host.CreatedAt.Equal(at) {
		t.Fatal("unexpected host identity")
	}
	key, err := ecdh.X25519().NewPrivateKey(host.PrivateKey)
	if err != nil || !bytes.Equal(key.PublicKey().Bytes(), host.PublicKey) {
		t.Fatal("host identity does not contain a valid matching X25519 keypair")
	}
	if err = s.SetHostName("renamed PC"); err != nil {
		t.Fatal(err)
	}
	device := testPairedDevice(t, "dev-phone")
	if err = s.UpsertDevice(device); err != nil {
		t.Fatal(err)
	}
	if err = s.SetWatermark("relay-after", math.MaxUint64); err != nil {
		t.Fatal(err)
	}
	cfg := ServeConfig{TransportKind: TransportDirectRelayWS, RelayURL: "wss://relay.example", HostID: host.HostID, HostToken: "active-token"}
	if err = s.SetServeConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err = s.SetPendingHostToken("pending-token"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			info, e := os.Stat(path + suffix)
			if os.IsNotExist(e) && suffix != "" {
				continue
			}
			if e != nil {
				t.Fatal(e)
			}
			if info.Mode().Perm() != 0600 {
				t.Fatalf("bridge%s mode %o", suffix, info.Mode().Perm())
			}
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{DefaultHostName: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	host.HostName = "renamed PC"
	if !reflect.DeepEqual(s.HostIdentity(), host) {
		t.Fatal("persisted host identity changed")
	}
	if got, ok := s.Device(device.DeviceID); !ok || !reflect.DeepEqual(got, device) {
		t.Fatal("device keys, credentials, or metadata failed to restore")
	}
	if s.Watermark("relay-after") != math.MaxUint64 {
		t.Fatal("watermark lost full uint64 precision")
	}
	cfg.PendingHostToken = "pending-token"
	if s.ServeConfig() != cfg {
		t.Fatal("serve config did not restore")
	}
	if err = s.PromotePendingHostToken(TransportCFOAuth, "https://worker.example"); err != nil {
		t.Fatal(err)
	}
	cfg.TransportKind, cfg.RelayURL, cfg.HostToken, cfg.PendingHostToken = TransportCFOAuth, "https://worker.example", "pending-token", ""
	if s.ServeConfig() != cfg {
		t.Fatal("pending token promotion was not atomic")
	}
	if err = s.DeleteDevice(device.DeviceID); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.ServeConfig() != cfg || len(s.ListDevices()) != 0 {
		t.Fatal("promoted token or device removal failed to persist")
	}
}

// bridgeV1Schema is the core schema exactly as v1 (0.56.x) binaries create it.
func bridgeV1Schema(t testing.TB) string {
	t.Helper()
	v1 := strings.Replace(bridgeSchema, "PRAGMA user_version=2;", "PRAGMA user_version=1;", 1)
	if v1 == bridgeSchema {
		t.Fatal("bridgeSchema no longer sets user_version 2")
	}
	return v1
}

func TestBridgeStoreV1UpgradeAddsCFTableForLegacyWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(bridgeV1Schema(t)); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	// A v1 binary's host row and its exact six-value positional serve write,
	// both made before the first upgrade.
	private := bytes.Repeat([]byte{7}, 32)
	if _, err = db.Exec("INSERT INTO bridge_host VALUES(1,?,?,?,?,?)", "legacy-host", "legacy", bytes.Repeat([]byte{1}, 32), private, "2026-12-06T00:00:00Z"); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO bridge_serve VALUES(1,?,?,?,?,?) ON CONFLICT(singleton) DO UPDATE SET
 transport_kind=excluded.transport_kind,relay_url=excluded.relay_url,host_id=excluded.host_id,
 host_token=excluded.host_token,pending_host_token=excluded.pending_host_token`,
		TransportLocalOnly, "", "legacy-host", "", "legacy-pending")
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		store, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := store.CFDeployMetadata(); got != (CFDeployMetadata{}) {
			_ = store.Close()
			t.Fatalf("legacy store unexpectedly restored metadata: %+v", got)
		}
		got, host := store.ServeConfig(), store.HostIdentity()
		if err = store.Close(); err != nil {
			t.Fatal(err)
		}
		if got.PendingHostToken != "legacy-pending" || got.HostID != "legacy-host" {
			t.Fatalf("open %d: legacy positional write did not survive the upgrade", i)
		}
		if host.HostID != "legacy-host" || !bytes.Equal(host.PrivateKey, private) {
			t.Fatalf("open %d: legacy host key did not survive the upgrade", i)
		}
	}
	var version int
	db, err = sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != bridgeSchemaVersion {
		t.Fatalf("schema version after the v1 upgrade: %d", version)
	}
	var pending, sealedKey []byte
	if err = db.QueryRow("SELECT pending_host_token FROM bridge_serve WHERE singleton=1").Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT private_key FROM bridge_host WHERE singleton=1").Scan(&sealedKey); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(pending, []byte("legacy-pending")) || bytes.Contains(sealedKey, private) {
		t.Fatal("upgrade left a plaintext secret in its column")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM bridge_cf_deploy").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("empty metadata table has %d rows", count)
	}
}

func TestBridgeStoreCFMetadataPromotionDisconnectAndReset(t *testing.T) {
	s := testBridgeStore(t)
	host := s.HostIdentity()
	metadata := CFDeployMetadata{WorkerName: "ws-relay-worker", AccountID: "account-1", PendingRelayURL: "https://worker.example", UpdatedAt: time.Date(2026, 12, 3, 1, 2, 3, 0, time.UTC)}
	if err := s.SetCFDeployMetadata(metadata); err != nil {
		t.Fatal(err)
	}
	if got := s.CFDeployMetadata(); got != metadata {
		t.Fatalf("metadata cache mismatch: got %+v want %+v", got, metadata)
	}
	if err := s.SetServeConfig(ServeConfig{TransportKind: TransportCFOAuth, RelayURL: "https://active.example", HostID: host.HostID, HostToken: "cf-token"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DisconnectServeConfig(); err != nil {
		t.Fatal(err)
	}
	cfg := s.ServeConfig()
	if cfg.TransportKind != TransportLocalOnly || cfg.RelayURL != "" || cfg.HostToken != "" || cfg.PendingHostToken != "cf-token" {
		t.Fatalf("disconnect did not isolate active credentials: %+v", cfg)
	}
	got := s.CFDeployMetadata()
	if got.PendingRelayURL != "https://active.example" || !got.CFOwnedDevices || got.WorkerName != metadata.WorkerName || got.AccountID != metadata.AccountID {
		t.Fatalf("disconnect did not stash CF credentials/ownership: %+v", got)
	}
	if err := s.PromotePendingHostToken(TransportCFOAuth, "https://verified.example"); err != nil {
		t.Fatal(err)
	}
	got = s.CFDeployMetadata()
	if got.PendingRelayURL != "" || !got.CFOwnedDevices {
		t.Fatalf("promotion was not atomic in metadata: %+v", got)
	}
	if err := s.ClearCFOwnedDevices(); err != nil {
		t.Fatal(err)
	}
	if s.CFDeployMetadata().CFOwnedDevices {
		t.Fatal("ownership was not cleared")
	}
	if err := s.SetServeConfig(ServeConfig{TransportKind: TransportDirectRelayWS, RelayURL: "https://direct.example", HostID: host.HostID, HostToken: "direct-token"}); err != nil {
		t.Fatal(err)
	}
	if s.CFDeployMetadata().CFOwnedDevices {
		t.Fatal("direct relay acquired CF ownership")
	}
	if err := s.DisconnectServeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := s.CFDeployMetadata(); got.WorkerName != metadata.WorkerName || got.AccountID != metadata.AccountID || got.CFOwnedDevices || got.PendingRelayURL != "" {
		t.Fatalf("direct disconnect did not retain safe CF metadata: %+v", got)
	}
	if err := s.SetCFDeployMetadata(metadata); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetAfterCFTeardown(true); err != nil {
		t.Fatal(err)
	}
	if s.CFDeployMetadata() != (CFDeployMetadata{}) || s.ServeConfig().TransportKind != TransportLocalOnly {
		t.Fatalf("teardown reset incomplete: metadata=%+v config=%+v", s.CFDeployMetadata(), s.ServeConfig())
	}
}

func TestBridgeStoreDisconnectPreservesPendingCFState(t *testing.T) {
	s := testBridgeStore(t)
	host := s.HostIdentity()
	meta := CFDeployMetadata{WorkerName: "worker", AccountID: "account", PendingRelayURL: "https://pending.example", CFOwnedDevices: true}
	if err := s.SetCFDeployMetadata(meta); err != nil {
		t.Fatal(err)
	}
	if err := s.SetServeConfig(ServeConfig{TransportKind: TransportLocalOnly, HostID: host.HostID, PendingHostToken: "pending-token"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DisconnectServeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := s.ServeConfig(); got.PendingHostToken != "pending-token" {
		t.Fatalf("repeated local disconnect discarded pending token: %+v", got)
	}
	if got := s.CFDeployMetadata(); got != meta {
		t.Fatalf("repeated local disconnect discarded pending metadata: %+v", got)
	}
	if err := s.SetServeConfig(ServeConfig{TransportKind: TransportDirectRelayWS, HostID: host.HostID, RelayURL: "https://direct.example", HostToken: "direct-token", PendingHostToken: "pending-token"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DisconnectServeConfig(); err != nil {
		t.Fatal(err)
	}
	if got := s.ServeConfig(); got.PendingHostToken != "pending-token" {
		t.Fatalf("direct disconnect discarded pending token: %+v", got)
	}
	got := s.CFDeployMetadata()
	if got.WorkerName != meta.WorkerName || got.AccountID != meta.AccountID || got.PendingRelayURL != meta.PendingRelayURL || got.CFOwnedDevices {
		t.Fatalf("direct disconnect did not retain safe CF metadata: %+v", got)
	}
}

func TestBridgeStoreZeroMetadataTimestampReopensAsZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetCFDeployMetadata(CFDeployMetadata{WorkerName: "worker"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.CFDeployMetadata(); !got.UpdatedAt.IsZero() {
		t.Fatalf("zero metadata timestamp changed on reopen: %v", got.UpdatedAt)
	}
}

func TestBridgeStoreMemoryReadsAndIdempotence(t *testing.T) {
	s := testBridgeStore(t)
	d := testPairedDevice(t, "dev-phone")
	if err := s.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWatermark("cursor", 41); err != nil {
		t.Fatal(err)
	}
	before := s.Counters()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				s.HostIdentity()
				s.ServeConfig()
				s.Device("dev-phone")
				s.ListDevices()
				s.Watermark("cursor")
			}
		}()
	}
	wg.Wait()
	if after := s.Counters(); after != before {
		t.Fatalf("cached reads performed I/O: before %+v after %+v", before, after)
	}
	for _, mutate := range []func() error{
		func() error { return s.SetWatermark("cursor", 41) },
		func() error { return s.SetWatermark("missing", 0) },
		func() error { return s.SetHostName(s.HostIdentity().HostName) },
		func() error { return s.SetServeConfig(s.ServeConfig()) },
		func() error { return s.SetPendingHostToken("") },
		func() error { return s.UpsertDevice(d) },
		func() error { return s.DeleteDevice("missing") },
	} {
		if err := mutate(); err != nil {
			t.Fatal(err)
		}
	}
	if after := s.Counters(); after != before {
		t.Fatalf("unchanged mutations performed I/O: before %+v after %+v", before, after)
	}
	if err := s.SetWatermark("cursor", 42); err != nil {
		t.Fatal(err)
	}
	if after := s.Counters(); after.SQLWrites != before.SQLWrites+1 || after.SQLReads != before.SQLReads || after.FileOpens != before.FileOpens {
		t.Fatalf("one cursor delta should commit once without reads/opens: before %+v after %+v", before, after)
	}
	t.Logf("800 cached read groups: SQL reads=0, SQL writes=0, file opens=0; unchanged cursor: writes=0; changed cursor: commits=1, reads=0, opens=0")
}

func TestBridgeStoreReturnsIndependentSnapshots(t *testing.T) {
	s := testBridgeStore(t)
	host := s.HostIdentity()
	public, private := append([]byte(nil), host.PublicKey...), append([]byte(nil), host.PrivateKey...)
	host.PublicKey[0] ^= 0xff
	host.PrivateKey[0] ^= 0xff
	if next := s.HostIdentity(); !bytes.Equal(next.PublicKey, public) || !bytes.Equal(next.PrivateKey, private) {
		t.Fatal("host getter aliases cached keys")
	}
	d := testPairedDevice(t, "dev-phone")
	if err := s.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	original := clonePairedDevice(d)
	d.PublicKey[0] ^= 0xff
	d.Push.Auth = "mutated input"
	got, _ := s.Device(d.DeviceID)
	if !reflect.DeepEqual(got, original) {
		t.Fatal("device setter aliases input")
	}
	got.PublicKey[0] ^= 0xff
	got.Push.Auth = "mutated getter"
	listed := s.ListDevices()
	listed[0].PublicKey[0] ^= 0xff
	listed[0].Push.Auth = "mutated list"
	if got, _ = s.Device(d.DeviceID); !reflect.DeepEqual(got, original) {
		t.Fatal("device getter aliases cache")
	}
}

func TestBridgeStoreFailedCommitKeepsRAM(t *testing.T) {
	s := testBridgeStore(t)
	if err := s.SetPendingHostToken("candidate"); err != nil {
		t.Fatal(err)
	}
	before := s.ServeConfig()
	if _, err := s.conn.ExecContext(context.Background(), `CREATE TRIGGER refuse_config BEFORE UPDATE ON bridge_serve BEGIN SELECT RAISE(ABORT, 'fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.PromotePendingHostToken(TransportCFOAuth, "https://worker.example"); err == nil {
		t.Fatal("expected injected transaction failure")
	}
	if s.ServeConfig() != before {
		t.Fatal("failed transaction published new active credentials")
	}
	if _, err := s.conn.ExecContext(context.Background(), "DROP TRIGGER refuse_config"); err != nil {
		t.Fatal(err)
	}
	if err := s.PromotePendingHostToken(TransportCFOAuth, "https://worker.example"); err != nil {
		t.Fatal(err)
	}
	d := testPairedDevice(t, "dev-phone")
	if err := s.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	other := testPairedDevice(t, "dev-other")
	other.SlotID = d.SlotID
	if err := s.UpsertDevice(other); err == nil {
		t.Fatal("duplicate relay slot must fail")
	}
	if _, ok := s.Device(other.DeviceID); ok {
		t.Fatal("failed insert published device")
	}
}

func TestBridgeStoreMailboxSidecarUntouched(t *testing.T) {
	dir := t.TempDir()
	mailbox, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = mailbox.Close(); err != nil {
		t.Fatal(err)
	}
	mailPath := filepath.Join(dir, DBName)
	before, err := os.ReadFile(mailPath)
	if err != nil {
		t.Fatal(err)
	}
	s, err := openFixtureBridgeStore(t, filepath.Join(dir, BridgeDBName), BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetPendingHostToken("new-bridge-secret"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetWatermark("remote", 123); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(mailPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("bridge touched remote-mailbox.sqlite")
	}
	// The mailbox keeps version 1; only the bridge sidecar is sealed at 2.
	for path, want := range map[string]int{mailPath: 1, filepath.Join(dir, BridgeDBName): bridgeSchemaVersion} {
		db, e := sql.Open("sqlite", wssqlite.FileURI(path))
		if e != nil {
			t.Fatal(e)
		}
		var version int
		e = db.QueryRow("PRAGMA user_version").Scan(&version)
		closeErr := db.Close()
		if e != nil || closeErr != nil || version != want {
			t.Fatalf("sidecar schema: version=%d query=%v close=%v", version, e, closeErr)
		}
	}
}

func TestBridgeStoreSecretsAndValidation(t *testing.T) {
	s := testBridgeStore(t)
	d := testPairedDevice(t, "dev-phone")
	host := s.HostIdentity()
	cfg := ServeConfig{TransportKind: TransportCFOAuth, HostID: host.HostID, RelayURL: "wss://relay.example", HostToken: "active-token", PendingHostToken: "pending-token"}
	for _, value := range []any{host, cfg, *d.Push, d} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"active-token", "pending-token", "push-auth", "vapid-private", "slot-secret"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatal("JSON exposed credentials")
			}
		}
	}
	for _, value := range []any{host, cfg, *d.Push} {
		if strings.Contains(fmt.Sprint(value), "active-token") || strings.Contains(fmt.Sprint(value), "push-auth") || !strings.Contains(fmt.Sprint(value), "redacted") {
			t.Fatal("String exposes credentials")
		}
	}
	for _, cfg := range []ServeConfig{
		{TransportKind: "unknown"},
		{TransportKind: TransportLocalOnly, HostID: "other-host"},
		{TransportKind: TransportDirectRelayWS, RelayURL: "http://192.168.1.1", HostToken: "token"},
		{TransportKind: TransportDirectRelayWS, RelayURL: "https://relay.example"},
	} {
		if err := s.SetServeConfig(cfg); err == nil {
			t.Fatal("invalid serve config accepted")
		}
	}
	if err := s.PromotePendingHostToken(TransportCFOAuth, "https://relay.example"); err == nil {
		t.Fatal("promotion without pending token accepted")
	}
	for _, invalid := range []PairedDevice{
		{DeviceID: LocalDrawerClientID, PublicKey: d.PublicKey},
		{DeviceID: "bad/id", PublicKey: d.PublicKey},
		{DeviceID: "dev-bad", PublicKey: []byte{1}},
	} {
		if err := s.UpsertDevice(invalid); err == nil {
			t.Fatal("invalid device accepted")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWatermark("x", 0); err != ErrClosed {
		t.Fatalf("closed mutation: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal("close not idempotent")
	}
}
