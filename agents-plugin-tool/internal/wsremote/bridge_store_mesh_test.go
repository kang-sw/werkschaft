package wsremote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

const meshTestAccountID = "00112233445566778899aabbccddeeff"

func meshTestPause(t *testing.T, accountID string, seq uint64, paused bool) account.SignedMeshPause {
	t.Helper()
	p, err := account.SignMeshPause(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)),
		account.MeshPause{AccountID: accountID, PauseSeq: seq, Paused: paused, Issuer: "cert:" + strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func meshTestStore(t *testing.T) (*BridgeStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), BridgeDBName)
	s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{Now: func() time.Time { return time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, path
}
func seedBridgeMesh(t *testing.T, s *BridgeStore) {
	t.Helper()
	for _, err := range []error{
		s.SetMeshEnabled(true),
		s.SetHeldMeshPause(meshTestAccountID, meshTestPause(t, meshTestAccountID, 7, true)),
		s.AdvanceMeshCursor("host-alpha", math.MaxUint64),
		s.AdvanceMeshCursor("host-bravo", 8),
		s.PutMeshPeerDirectory(MeshPeerDirectory{HostID: "host-alpha", HostLabel: "Alpha", Entries: meshTestDirectory()}),
		s.PutMeshPeerDirectory(MeshPeerDirectory{HostID: "host-bravo", HostLabel: "Bravo", Entries: []SessionDirectoryEntry{}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
}
func TestBridgeStoreMeshPersistenceAndCachedReads(t *testing.T) {
	s, path := meshTestStore(t)
	if s.MeshEnabled() {
		t.Fatal("mesh default must be off")
	}
	// A bound account ID is enough for this storage fixture; roster verification
	// and membership lifecycle belong to the engine, not to the mesh tables.
	if err := s.saveAccount(accountStored{State: "enrolling", AccountID: meshTestAccountID}, nil); err != nil {
		t.Fatal(err)
	}
	seedBridgeMesh(t, s)
	before := s.Counters()
	for i := 0; i < 10; i++ {
		if !s.MeshEnabled() {
			t.Fatal("lost config")
		}
		p, ok := s.HeldMeshPause(meshTestAccountID)
		if !ok || p.Record.PauseSeq != 7 {
			t.Fatal("lost pause")
		}
		p.Record.PauseSeq = 99
		if _, ok = s.HeldMeshPause(strings.Repeat("b", 32)); ok {
			t.Fatal("foreign pause exposed")
		}
		cursors := s.MeshCursors()
		cursors["host-alpha"] = 0
		peer, ok := s.MeshPeerDirectory("host-alpha")
		if !ok {
			t.Fatal("lost directory")
		}
		peer.Entries[0].SessionLabel = "mutated"
		peers := s.MeshPeerDirectories()
		peers[0].Entries[0].SessionLabel = "changed"
		if err := s.SetMeshEnabled(true); err != nil {
			t.Fatal(err)
		}
		if err := s.AdvanceMeshCursor("host-alpha", 1); err != nil {
			t.Fatal(err)
		}
		if err := s.SetHeldMeshPause(meshTestAccountID, meshTestPause(t, meshTestAccountID, 6, false)); err != nil {
			t.Fatal(err)
		}
		if err := s.PutMeshPeerDirectory(MeshPeerDirectory{HostID: "host-alpha", HostLabel: "Alpha", Entries: meshTestDirectory()}); err != nil {
			t.Fatal(err)
		}
	}
	if s.Counters() != before {
		t.Fatal("cached reads or unchanged mutations performed I/O")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !reopened.MeshEnabled() || reopened.MeshCursors()["host-alpha"] != math.MaxUint64 {
		t.Fatal("config/cursors did not persist")
	}
	pause, ok := reopened.HeldMeshPause(meshTestAccountID)
	if !ok || pause.Record.PauseSeq != 7 || !pause.Record.Paused {
		t.Fatal("pause did not persist")
	}
	peer, ok := reopened.MeshPeerDirectory("host-alpha")
	if !ok || peer.Entries[0].SessionLabel != "Alpha" {
		t.Fatal("directory aliases or failed persistence")
	}
	if peers := reopened.MeshPeerDirectories(); len(peers) != 2 || peers[0].HostID != "host-alpha" {
		t.Fatal("directories not sorted")
	}
	if err = reopened.DeleteMeshPeerDirectory("host-bravo"); err != nil {
		t.Fatal(err)
	}
	if err = reopened.SetMeshEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err = reopened.Close(); err != nil {
		t.Fatal(err)
	}
	final, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer final.Close()
	if final.MeshEnabled() || len(final.MeshPeerDirectories()) != 1 {
		t.Fatal("delete/config persistence failed")
	}
}
func TestBridgeStoreMeshClearOneTransaction(t *testing.T) {
	s, _ := meshTestStore(t)
	seedBridgeMesh(t, s)
	before := s.Counters()
	// Fail the second delete after the pause delete. Both SQL and RAM must retain
	// every pre-clear row, proving the three deletes are one atomic transaction.
	if _, err := s.conn.ExecContext(context.Background(), `CREATE TRIGGER fail_mesh_clear BEFORE DELETE ON bridge_mesh_cursors BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearMeshAccountState(); err == nil {
		t.Fatal("clear failure not surfaced")
	}
	if s.Counters() != before {
		t.Fatal("failed clear counted as a commit")
	}
	if _, ok := s.HeldMeshPause(meshTestAccountID); !ok || len(s.MeshCursors()) != 2 || len(s.MeshPeerDirectories()) != 2 {
		t.Fatal("failed clear changed RAM")
	}
	for _, table := range []string{"bridge_mesh_pause", "bridge_mesh_cursors", "bridge_mesh_directory"} {
		var count int
		if err := s.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count == 0 {
			t.Fatal("partial SQL clear")
		}
	}
	if _, err := s.conn.ExecContext(context.Background(), "DROP TRIGGER fail_mesh_clear"); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearMeshAccountState(); err != nil {
		t.Fatal(err)
	}
	if s.Counters().SQLWrites != before.SQLWrites+1 {
		t.Fatal("clear was not one commit")
	}
	if _, ok := s.HeldMeshPause(meshTestAccountID); ok || len(s.MeshCursors()) != 0 || len(s.MeshPeerDirectories()) != 0 || !s.MeshEnabled() {
		t.Fatal("clear scope incorrect")
	}
	for _, table := range []string{"bridge_mesh_pause", "bridge_mesh_cursors", "bridge_mesh_directory"} {
		var count int
		if err := s.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatal("SQL clear incomplete")
		}
	}
	unchanged := s.Counters()
	if err := s.ClearMeshAccountState(); err != nil || s.Counters() != unchanged {
		t.Fatal("empty clear performed I/O")
	}
}
func TestBridgeStoreMeshIgnoresForeignPauseOnLoad(t *testing.T) {
	s, path := meshTestStore(t)
	seedBridgeMesh(t, s)
	other := strings.Repeat("b", 32)
	if err := s.saveAccount(accountStored{State: "enrolling", AccountID: other}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, ok := reopened.HeldMeshPause(other); ok || reopened.mesh.pause != nil {
		t.Fatal("foreign-account pause loaded")
	}
	if err = reopened.ClearMeshAccountState(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = reopened.conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM bridge_mesh_pause").Scan(&count); err != nil || count != 0 {
		t.Fatal("ignored foreign row survived account clear")
	}
	if err = reopened.SetHeldMeshPause(other, meshTestPause(t, other, 1, false)); err != nil {
		t.Fatal(err)
	}
	p, ok := reopened.HeldMeshPause(other)
	if !ok || p.Record.PauseSeq != 1 {
		t.Fatal("old generation blocked new account")
	}
	if err = reopened.SetHeldMeshPause(meshTestAccountID, p); err == nil {
		t.Fatal("mismatched pause accepted")
	}
}
func TestBridgeStoreMeshOlderReaderTablesUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), BridgeDBName)
	// The fixture is a true v1 store: the pre-mesh schema and positional writer.
	old, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec(bridgeV1Schema(t)); err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec("INSERT INTO bridge_host VALUES(1,?,?,?,?,?)", "host-legacy", "Legacy", bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), "2026-12-06T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec("INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)", TransportLocalOnly, "", "host-legacy", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec("INSERT INTO bridge_watermarks VALUES('legacy','42')"); err != nil {
		t.Fatal(err)
	}
	schemas := map[string]string{}
	rows, err := old.Query("SELECT name,sql FROM sqlite_master WHERE type='table'")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, ddl string
		if err = rows.Scan(&name, &ddl); err != nil {
			t.Fatal(err)
		}
		schemas[name] = ddl
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	host, serve := current.HostIdentity(), current.ServeConfig()
	if err = current.saveAccount(accountStored{State: "enrolling", AccountID: meshTestAccountID, RelayURL: "https://relay.example"}, nil); err != nil {
		t.Fatal(err)
	}
	seedBridgeMesh(t, current)
	tables := []string{"bridge_mesh_config", "bridge_mesh_pause", "bridge_mesh_cursors", "bridge_mesh_directory", "bridge_mesh_binding"}
	meshBefore := meshDowngradeRows(t, current.conn, tables...)
	if !reflect.DeepEqual(host, current.HostIdentity()) || serve != current.ServeConfig() || current.Watermark("legacy") != 42 {
		t.Fatal("mesh changed legacy data")
	}
	if err = current.Close(); err != nil {
		t.Fatal(err)
	}
	old, err = sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	// The upgrade sealed the store at v2, which v1 binaries refuse to open
	// (their `version > 1` guard); the legacy table shapes stay unchanged.
	var version int
	if err = old.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != bridgeSchemaVersion || version <= 1 {
		t.Fatalf("upgraded version=%d err=%v, want %d so v1 binaries refuse it", version, err, bridgeSchemaVersion)
	}
	for name, ddl := range schemas {
		var got string
		if err = old.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&got); err != nil || got != ddl {
			t.Fatal("legacy table shape changed")
		}
	}
	// A positional six-column serve write (empty tokens encode absence) neither
	// reads nor removes mesh rows.
	if _, err = old.Exec("INSERT OR REPLACE INTO bridge_serve VALUES(1,?,?,?,?,?)", TransportLocalOnly, "", "host-legacy", "", ""); err != nil {
		t.Fatal(err)
	}
	var enabled bool
	if err = old.QueryRow("SELECT mesh_enabled FROM bridge_mesh_config WHERE id=1").Scan(&enabled); err != nil || !enabled {
		t.Fatal("legacy write changed mesh preference")
	}
	var label, hostID string
	if err = old.QueryRow("SELECT host_id,host_name FROM bridge_host WHERE singleton=1").Scan(&hostID, &label); err != nil || label != "Legacy" || hostID != "host-legacy" {
		t.Fatal("legacy host changed")
	}
	if _, err = old.Exec("INSERT OR REPLACE INTO bridge_watermarks VALUES('legacy','43')"); err != nil {
		t.Fatal(err)
	}
	if got := meshDowngradeRows(t, old, tables...); !reflect.DeepEqual(got, meshBefore) {
		t.Fatal("older positional writers changed additive mesh tables")
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	newAgain, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer newAgain.Close()
	if newAgain.Watermark("legacy") != 43 || newAgain.meshBinding().Epoch != 1 {
		t.Fatal("old writes or new binding metadata did not survive reopen")
	}
	if got := meshDowngradeRows(t, newAgain.conn, tables...); !reflect.DeepEqual(got, meshBefore) {
		t.Fatal("re-upgrade changed retained mesh rows")
	}
}
func TestBridgeStoreMeshClosedAndInvalidWrites(t *testing.T) {
	s, _ := meshTestStore(t)
	if err := s.AdvanceMeshCursor("bad", 1); err == nil {
		t.Fatal("bad cursor host")
	}
	if err := s.PutMeshPeerDirectory(MeshPeerDirectory{HostID: "bad"}); err == nil {
		t.Fatal("bad peer host")
	}
	if err := s.PutMeshPeerDirectory(MeshPeerDirectory{HostID: "host-alpha", Entries: []SessionDirectoryEntry{{SessionReplyID: "bad", BindingMode: BindingMode("none")}}}); err == nil {
		t.Fatal("unbound directory")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.SetMeshEnabled(false), s.AdvanceMeshCursor("host-alpha", 0),
		s.SetHeldMeshPause(meshTestAccountID, meshTestPause(t, meshTestAccountID, 1, true)),
		s.PutMeshPeerDirectory(MeshPeerDirectory{HostID: "host-alpha", Entries: []SessionDirectoryEntry{}}),
		s.DeleteMeshPeerDirectory("host-alpha"), s.ClearMeshAccountState(),
	} {
		if err != ErrClosed {
			t.Fatal("closed store accepted write")
		}
	}
}
