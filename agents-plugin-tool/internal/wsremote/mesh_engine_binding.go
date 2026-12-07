package wsremote

import (
	"context"
	"database/sql"
	"errors"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Type 2 binding metadata fences crashes between the two databases. Epochs
// change with account membership, including leave/rejoin of the same account.
const meshBindingSchema = `CREATE TABLE IF NOT EXISTS bridge_mesh_binding (
 id INTEGER PRIMARY KEY CHECK(id=1), epoch INTEGER NOT NULL, account_id TEXT NOT NULL,
 relay_url TEXT NOT NULL, updated_at TEXT NOT NULL);`

type meshBinding struct {
	Epoch               uint64
	AccountID, RelayURL string
}

func meshBindingChanged(old, next accountStored) bool {
	return (old.State == "member") != (next.State == "member") ||
		old.AccountID != next.AccountID || old.RelayURL != next.RelayURL
}

func (s *BridgeStore) restoreMeshBinding() error {
	s.reads.Add(1)
	err := s.conn.QueryRowContext(context.Background(), "SELECT epoch,account_id,relay_url FROM bridge_mesh_binding WHERE id=1").Scan(&s.mesh.binding.Epoch, &s.mesh.binding.AccountID, &s.mesh.binding.RelayURL)
	if errors.Is(err, sql.ErrNoRows) {
		if s.account.AccountID != "" {
			s.mesh.binding = meshBinding{1, s.account.AccountID, s.account.RelayURL}
			return s.delta(func(tx *sql.Tx) error {
				_, err := tx.Exec("INSERT INTO bridge_mesh_binding VALUES(1,?,?,?,?)", s.mesh.binding.Epoch, s.mesh.binding.AccountID, s.mesh.binding.RelayURL, stamp(s.opts.Now()))
				return err
			})
		}
		return nil
	}
	return err
}

func (s *BridgeStore) meshBinding() meshBinding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mesh.binding
}

func (s *BridgeStore) meshAccountSnapshot() (accountStored, meshBinding) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneAccountState(s.account), s.mesh.binding
}

func (s *BridgeStore) writeMeshBinding(tx *sql.Tx, a accountStored) error {
	if !meshBindingChanged(s.account, a) {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO bridge_mesh_binding VALUES(1,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
 epoch=excluded.epoch,account_id=excluded.account_id,relay_url=excluded.relay_url,updated_at=excluded.updated_at`,
		s.mesh.binding.Epoch+1, a.AccountID, a.RelayURL, stamp(s.opts.Now()))
	if err == nil {
		_, err = tx.Exec("DELETE FROM bridge_mesh_pause; DELETE FROM bridge_mesh_cursors; DELETE FROM bridge_mesh_directory; DELETE FROM mesh_peer_capabilities;")
	}
	return err
}

func (s *BridgeStore) publishMeshBinding(a accountStored) {
	if !meshBindingChanged(s.account, a) {
		return
	}
	s.mesh.binding = meshBinding{s.mesh.binding.Epoch + 1, a.AccountID, a.RelayURL}
	s.mesh.pause, s.mesh.pauseRow = nil, false
	s.mesh.cursors = map[string]uint64{}
	s.mesh.directory = map[string]MeshPeerDirectory{}
	s.peerFeatures = map[string][]string{}
}

// Last applied epoch/generation is read once, then kept in memory. Its writes
// follow discard, so a crash before the marker merely repeats an empty discard.
func (s *Store) restoreMeshEngine() error {
	_, err := s.conn.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS remote_mesh_engine (
 id INTEGER PRIMARY KEY CHECK(id=1), epoch INTEGER NOT NULL, pause_seq INTEGER NOT NULL);`)
	if err != nil {
		return err
	}
	err = s.conn.QueryRowContext(context.Background(), "SELECT epoch,pause_seq FROM remote_mesh_engine WHERE id=1").Scan(&s.mesh.epoch, &s.mesh.pauseSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (s *Store) meshEngineMarker() (uint64, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mesh.epoch, s.mesh.pauseSeq
}

func (s *Store) setMeshEngineMarker(epoch, pauseSeq uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.mesh.epoch == epoch && s.mesh.pauseSeq == pauseSeq {
		return nil
	}
	err := s.meshWrite(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO remote_mesh_engine VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET epoch=excluded.epoch,pause_seq=excluded.pause_seq`, epoch, pauseSeq)
		return err
	}, nil, false)
	if err == nil {
		s.mesh.epoch, s.mesh.pauseSeq = epoch, pauseSeq
	}
	return err
}

// The account observer does no I/O and never waits for the engine actor. In
// particular, Sync can hold AccountManager.op while the actor awaits its result.
func (e *MeshEngine) accountChanged() {
	old := e.gate.Load()
	if old != nil && e.bridge.opts.Store.meshBinding() != old.binding {
		next := *old
		next.available = false
		e.gate.Store(&next)
		e.publishEmptyPeerFeatures()
	}
	signalBridge(e.wake)
}

func meshAccountError(code string) error { return &account.Error{Code: code} }

func (s *Store) MeshStore() *Store { return s }
