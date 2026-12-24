package wsremote

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/kang-sw/devenv/internal/wsprivfile"
	"github.com/kang-sw/devenv/internal/wssecret"
)

// Remote-bridge secrets are sealed field by field at rest from user_version 2.
// Each non-empty secret is one wssecret sealed BLOB whose AAD binds its table,
// column and row identity, so a value copied into another column or row fails
// authentication. Empty strings and NULL encode absence and stay as stored.
// bridge_pairing_scope.code is only ever looked up by a presented code, so it
// persists as its keyed digest and is never sealed or read back. Secrets are
// opened once by the restore pass and served from RAM afterwards.
const bridgeSchemaVersion = 2

const (
	bridgeAADPrefix    = "werkschaft/remote-bridge/v2\x00"
	bridgeSingletonRow = "singleton"
)

// bridgeSealedColumns lists every sealed column with the column naming its row
// identity; an empty identity marks a singleton table.
var bridgeSealedColumns = []struct{ table, column, identity string }{
	{"bridge_host", "private_key", ""},
	{"bridge_serve", "host_token", ""},
	{"bridge_serve", "pending_host_token", ""},
	{"bridge_devices", "slot_token", "device_id"},
	{"bridge_devices", "push_json", "device_id"},
	{"bridge_account", "value", ""},
	{"bridge_account_keys", "approver_private", ""},
	{"bridge_account_keys", "root_private", ""},
	{"bridge_account_keys", "bootstrap_token", ""},
	{"bridge_account_bootstrap_installed", "token", ""},
	{"bridge_legacy_relay", "host_token", ""},
	{"bridge_slot_grants", "grant_id", "slot_id"},
	{"bridge_slot_grants", "nonce", "slot_id"},
}

func bridgeAAD(table, column, row string) []byte {
	aad := make([]byte, 0, len(bridgeAADPrefix)+len(table)+len(column)+len(row)+2)
	aad = append(aad, bridgeAADPrefix...)
	aad = append(append(aad, table...), 0)
	aad = append(append(aad, column...), 0)
	return append(aad, row...)
}

// sealText returns the stored form of a string secret: "" stays "" (TEXT),
// anything else becomes a sealed BLOB.
func (s *BridgeStore) sealText(table, column, row, value string) (any, error) {
	if value == "" {
		return "", nil
	}
	return s.sealer.Seal([]byte(value), bridgeAAD(table, column, row))
}

// sealBlob is sealText for byte secrets; absence stays a zero-length BLOB so a
// NOT NULL column never receives NULL.
func (s *BridgeStore) sealBlob(table, column, row string, value []byte) (any, error) {
	if len(value) == 0 {
		return []byte{}, nil
	}
	return s.sealer.Seal(value, bridgeAAD(table, column, row))
}

// openBlob reverses sealBlob. Absence is returned exactly as the driver
// scanned it. Errors name the column only, never its bytes.
func (s *BridgeStore) openBlob(table, column, row string, raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	plain, err := s.sealer.Open(raw, bridgeAAD(table, column, row))
	if err != nil {
		return nil, fmt.Errorf("wsremote: open sealed %s.%s: %w", table, column, err)
	}
	return plain, nil
}

func (s *BridgeStore) openText(table, column, row string, raw []byte) (string, error) {
	plain, err := s.openBlob(table, column, row, raw)
	return string(plain), err
}

// pairingKey is the persisted and in-memory key of a pairing code.
func (s *BridgeStore) pairingKey(code string) string {
	return hex.EncodeToString(s.lookup.LookupMAC([]byte(code)))
}

// readySecrets resolves the cached sealers before anything is written. Only
// a fresh or v1 store may mint the keyring (it is about to seal its host key);
// a sealed store never mints, so a lost keyring fails closed instead.
func (s *BridgeStore) readySecrets(version int) error {
	if s.sealer != nil {
		return nil
	}
	k := s.opts.Secrets
	if version < bridgeSchemaVersion {
		if err := k.EnsureFor(wssecret.StoreBridge); err != nil {
			return err
		}
	}
	sealer, err := k.Sealer(wssecret.PurposeBridge)
	if err != nil {
		return err
	}
	lookup, err := k.Sealer(wssecret.PurposeBridgeLookup)
	if err != nil {
		return err
	}
	s.sealer, s.lookup = sealer, lookup
	return nil
}

// checkBridgeKey opens the sealed host key of a v2 store, so a foreign or
// damaged keyring is refused before the open writes anything. The plaintext
// is kept for restoreBridge, so the key is decrypted once per open.
func (s *BridgeStore) checkBridgeKey() error {
	var raw []byte
	s.reads.Add(1)
	err := s.conn.QueryRowContext(context.Background(), "SELECT private_key FROM bridge_host WHERE singleton=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.hostPlain, err = s.openBlob("bridge_host", "private_key", bridgeSingletonRow, raw)
	s.hostPlainOK = err == nil
	return err
}

// prepareBridgeFiles creates every absent sidecar owner-only, then restricts
// all three files, so SQLite never creates one with default permissions.
func prepareBridgeFiles(path string) error {
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := createPrivateFile(path + suffix); err != nil {
			return err
		}
	}
	return restrictBridgeFiles(path)
}

// createPrivateFile creates an absent file owner-only from its first moment;
// an existing file is left alone.
func createPrivateFile(path string) error {
	f, err := wsprivfile.CreateExclusive(path)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// bridgeMainAbsentOrEmpty reports whether the main file is missing or
// zero-byte. It refuses (wssecret.ErrMintRefused, files untouched) when a
// nonempty -wal sits beside such a main file: SQLite may discard that WAL
// before the version is readable, and minting would orphan its data. A
// populated main file costs this one stat only.
func bridgeMainAbsentOrEmpty(path string) (bool, error) {
	info, err := os.Stat(path)
	if err == nil && info.Size() > 0 {
		return false, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	wal, err := os.Stat(path + "-wal")
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if wal.Size() > 0 {
		return false, fmt.Errorf("%w: remote bridge store %s is missing or empty but its write-ahead log %s-wal holds %d bytes of "+
			"unmerged data; both files were left untouched and no keyring was created. Restore the bridge database from a backup "+
			"or from the machine that wrote it; only if that data is known to be disposable, move %s-wal aside yourself and restart "+
			"(you will need to sign in and re-pair)", wssecret.ErrMintRefused, path, path, wal.Size(), path)
	}
	return true, nil
}

// checkpointBridge folds the WAL into the main file and truncates it, so a
// committed header and the pre-migration page images do not linger there.
func (s *BridgeStore) checkpointBridge() error {
	var busy, frames, done int
	s.writes.Add(1)
	if err := s.conn.QueryRowContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("wsremote: bridge WAL checkpoint was blocked")
	}
	return nil
}

// upgradeBridge brings the schema current in one transaction: the fresh v2
// schema, the additive tables, and for v1 the sealing of every secret.
func (s *BridgeStore) upgradeBridge(version int) error {
	return s.delta(func(tx *sql.Tx) error {
		if version == 0 {
			if _, err := tx.Exec(bridgeSchema); err != nil {
				return err
			}
		}
		// Additive tables are created before sealing, so a v1 store from an
		// older binary that lacks some of them migrates in the same commit.
		if _, err := tx.Exec(bridgeCFDeploySchema + bridgePWASchema + bridgeAccountSchema + bridgePairingScopeSchema + bridgeSlotGrantSchema + bridgeMigrationSchema + bridgeMeshSchema + meshBindingSchema + bridgeCapabilitiesSchema + bridgePushPrefsSchema); err != nil {
			return err
		}
		if version == 1 {
			return s.sealBridgeV1(tx)
		}
		return nil
	})
}

type bridgePlainValue struct {
	rowid int64
	row   string
	value []byte
}

// sealBridgeV1 rewrites every plaintext secret of a v1 store and replaces each
// pairing code by its digest. The caller's transaction rolls all of it back on
// any failure, leaving user_version 1 and the plaintext rows intact.
func (s *BridgeStore) sealBridgeV1(tx *sql.Tx) error {
	for _, c := range bridgeSealedColumns {
		identity := "'" + bridgeSingletonRow + "'"
		if c.identity != "" {
			identity = c.identity
		}
		values, err := bridgeColumnValues(tx, "SELECT rowid,"+identity+","+c.column+" FROM "+c.table)
		if err != nil {
			return err
		}
		for _, v := range values {
			sealed, err := s.sealer.Seal(v.value, bridgeAAD(c.table, c.column, v.row))
			if err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE "+c.table+" SET "+c.column+"=? WHERE rowid=?", sealed, v.rowid); err != nil {
				return err
			}
		}
	}
	codes, err := bridgeColumnValues(tx, "SELECT rowid,'',code FROM bridge_pairing_scope")
	if err != nil {
		return err
	}
	for _, v := range codes {
		if _, err = tx.Exec("UPDATE bridge_pairing_scope SET code=? WHERE rowid=?", s.pairingKey(string(v.value)), v.rowid); err != nil {
			return err
		}
	}
	_, err = tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", bridgeSchemaVersion))
	return err
}

// bridgeColumnValues reads the non-empty values first, so no statement is
// open while the rows are rewritten.
func bridgeColumnValues(tx *sql.Tx, query string) ([]bridgePlainValue, error) {
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	var out []bridgePlainValue
	for rows.Next() {
		var v bridgePlainValue
		if err = rows.Scan(&v.rowid, &v.row, &v.value); err != nil {
			break
		}
		if len(v.value) > 0 {
			out = append(out, v)
		}
	}
	return out, errors.Join(err, rows.Err(), rows.Close())
}
