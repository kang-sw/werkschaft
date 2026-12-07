package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strconv"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Mesh state is Type 2 small mutable state. The held bridge connection commits
// row deltas before publishing cache changes. Older readers ignore these tables.
const bridgeMeshSchema = `
CREATE TABLE IF NOT EXISTS bridge_mesh_config (
 id INTEGER PRIMARY KEY CHECK(id=1), mesh_enabled INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_mesh_pause (
 id INTEGER PRIMARY KEY CHECK(id=1), account_id TEXT NOT NULL, pause_seq INTEGER NOT NULL,
 paused INTEGER NOT NULL, record_json TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_mesh_cursors (src_host_id TEXT PRIMARY KEY, last_seq TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_mesh_directory (
 host_id TEXT PRIMARY KEY, host_label TEXT NOT NULL, entries_json TEXT NOT NULL, updated_at TEXT NOT NULL);
`

type MeshPeerDirectory struct {
	HostID    string
	HostLabel string
	Entries   []SessionDirectoryEntry
	UpdatedAt time.Time
}
type bridgeMeshState struct {
	binding   meshBinding
	enabled   bool
	pause     *account.SignedMeshPause
	pauseRow  bool
	cursors   map[string]uint64
	directory map[string]MeshPeerDirectory
}

func (s *BridgeStore) restoreMesh(boundAccountID string) error {
	s.mesh = bridgeMeshState{cursors: map[string]uint64{}, directory: map[string]MeshPeerDirectory{}}
	if err := s.restoreMeshBinding(); err != nil {
		return err
	}
	ctx := context.Background()
	s.reads.Add(1)
	err := s.conn.QueryRowContext(ctx, "SELECT mesh_enabled FROM bridge_mesh_config WHERE id=1").Scan(&s.mesh.enabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	s.reads.Add(1)
	var accountID, raw string
	var seq uint64
	var paused bool
	err = s.conn.QueryRowContext(ctx, "SELECT account_id,pause_seq,paused,record_json FROM bridge_mesh_pause WHERE id=1").Scan(&accountID, &seq, &paused, &raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	s.mesh.pauseRow = err == nil
	// A previous account's generation must never block this binding's pause.
	if err == nil && accountID == boundAccountID && boundAccountID != "" {
		var pause account.SignedMeshPause
		if json.Unmarshal([]byte(raw), &pause) != nil || pause.Record.AccountID != accountID || pause.Record.PauseSeq != seq || pause.Record.Paused != paused {
			return errors.New("wsremote: invalid held mesh pause")
		}
		s.mesh.pause = &pause
	}
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(ctx, "SELECT src_host_id,last_seq FROM bridge_mesh_cursors")
	if err != nil {
		return err
	}
	for rows.Next() {
		var host, sequence string
		if err = rows.Scan(&host, &sequence); err != nil {
			break
		}
		var seq uint64
		seq, err = strconv.ParseUint(sequence, 10, 64)
		if err != nil {
			break
		}
		s.mesh.cursors[host] = seq
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	s.reads.Add(1)
	rows, err = s.conn.QueryContext(ctx, "SELECT host_id,host_label,entries_json,updated_at FROM bridge_mesh_directory")
	if err != nil {
		return err
	}
	for rows.Next() {
		var peer MeshPeerDirectory
		var entries, at string
		if err = rows.Scan(&peer.HostID, &peer.HostLabel, &entries, &at); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(entries), &peer.Entries); err != nil {
			break
		}
		if !validMeshEntries(peer.Entries) {
			err = errMeshPayload
			break
		}
		peer.UpdatedAt = parseStamp(at)
		s.mesh.directory[peer.HostID] = peer
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *BridgeStore) MeshEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mesh.enabled
}
func (s *BridgeStore) SetMeshEnabled(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.mesh.enabled == enabled {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO bridge_mesh_config VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET
   mesh_enabled=excluded.mesh_enabled,updated_at=excluded.updated_at`, enabled, stamp(s.opts.Now()))
		return err
	}); err != nil {
		return err
	}
	s.mesh.enabled = enabled
	return nil
}

// HeldMeshPause also guards callers during an in-process binding change.
func (s *BridgeStore) HeldMeshPause(boundAccountID string) (account.SignedMeshPause, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.mesh.pause == nil || s.mesh.pause.Record.AccountID != boundAccountID {
		return account.SignedMeshPause{}, false
	}
	return *s.mesh.pause, true
}

// SetHeldMeshPause stores a record already verified by the engine's roster.
// Replayed or stale generations are no-ops; authentication remains the caller's job.
func (s *BridgeStore) SetHeldMeshPause(boundAccountID string, pause account.SignedMeshPause) error {
	return s.setHeldMeshPause(boundAccountID, pause, nil)
}
func (s *BridgeStore) setHeldMeshPause(boundAccountID string, pause account.SignedMeshPause, expected *meshBinding) error {
	if pause.Record.AccountID != boundAccountID {
		return errors.New("wsremote: mesh pause account mismatch")
	}
	raw, err := json.Marshal(pause)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if expected != nil && s.mesh.binding != *expected {
		return meshAccountError("not_member")
	}
	if s.mesh.pause != nil && s.mesh.pause.Record.AccountID == boundAccountID && pause.Record.PauseSeq <= s.mesh.pause.Record.PauseSeq {
		return nil
	}
	if err = s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO bridge_mesh_pause VALUES(1,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
   account_id=excluded.account_id,pause_seq=excluded.pause_seq,paused=excluded.paused,
   record_json=excluded.record_json,updated_at=excluded.updated_at`, boundAccountID, pause.Record.PauseSeq, pause.Record.Paused, string(raw), stamp(s.opts.Now()))
		return e
	}); err != nil {
		return err
	}
	s.mesh.pause = &pause
	s.mesh.pauseRow = true
	return nil
}

func (s *BridgeStore) MeshCursors() map[string]uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]uint64, len(s.mesh.cursors))
	for host, seq := range s.mesh.cursors {
		out[host] = seq
	}
	return out
}
func (s *BridgeStore) AdvanceMeshCursor(srcHostID string, seq uint64) error {
	return s.advanceMeshCursor(srcHostID, seq, nil)
}
func (s *BridgeStore) advanceMeshCursor(srcHostID string, seq uint64, expected *meshBinding) error {
	if !meshHostPattern.MatchString(srcHostID) {
		return errors.New("wsremote: invalid mesh cursor host")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if expected != nil && s.mesh.binding != *expected {
		return meshAccountError("not_member")
	}
	if seq <= s.mesh.cursors[srcHostID] {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO bridge_mesh_cursors VALUES(?,?) ON CONFLICT(src_host_id) DO UPDATE SET last_seq=excluded.last_seq`, srcHostID, strconv.FormatUint(seq, 10))
		return e
	}); err != nil {
		return err
	}
	s.mesh.cursors[srcHostID] = seq
	return nil
}
func cloneMeshPeerDirectory(peer MeshPeerDirectory) MeshPeerDirectory {
	peer.Entries = append([]SessionDirectoryEntry{}, peer.Entries...)
	return peer
}
func (s *BridgeStore) MeshPeerDirectory(hostID string) (MeshPeerDirectory, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	peer, ok := s.mesh.directory[hostID]
	return cloneMeshPeerDirectory(peer), ok
}
func (s *BridgeStore) MeshPeerDirectories() []MeshPeerDirectory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]MeshPeerDirectory, 0, len(s.mesh.directory))
	for _, peer := range s.mesh.directory {
		out = append(out, cloneMeshPeerDirectory(peer))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	return out
}
func (s *BridgeStore) PutMeshPeerDirectory(peer MeshPeerDirectory) error {
	return s.putMeshPeerDirectory(peer, nil)
}
func (s *BridgeStore) putMeshPeerDirectory(peer MeshPeerDirectory, expected *meshBinding) error {
	if !meshHostPattern.MatchString(peer.HostID) || !validMeshEntries(peer.Entries) {
		return errMeshPayload
	}
	peer = cloneMeshPeerDirectory(peer)
	raw, err := json.Marshal(peer.Entries)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if expected != nil && s.mesh.binding != *expected {
		return meshAccountError("not_member")
	}
	if old, ok := s.mesh.directory[peer.HostID]; ok && old.HostLabel == peer.HostLabel && reflect.DeepEqual(old.Entries, peer.Entries) {
		return nil
	}
	peer.UpdatedAt = s.opts.Now()
	if err = s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO bridge_mesh_directory VALUES(?,?,?,?) ON CONFLICT(host_id) DO UPDATE SET
   host_label=excluded.host_label,entries_json=excluded.entries_json,updated_at=excluded.updated_at`,
			peer.HostID, peer.HostLabel, string(raw), stamp(peer.UpdatedAt))
		return e
	}); err != nil {
		return err
	}
	s.mesh.directory[peer.HostID] = peer
	return nil
}
func (s *BridgeStore) DeleteMeshPeerDirectory(hostID string) error {
	return s.deleteMeshPeerDirectory(hostID, nil)
}
func (s *BridgeStore) deleteMeshPeerDirectory(hostID string, expected *meshBinding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if expected != nil && s.mesh.binding != *expected {
		return meshAccountError("not_member")
	}
	_, hasDir := s.mesh.directory[hostID]
	_, hasCaps := s.peerFeatures[hostID]
	if !hasDir && !hasCaps {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		if _, e := tx.Exec("DELETE FROM bridge_mesh_directory WHERE host_id=?", hostID); e != nil {
			return e
		}
		_, e := tx.Exec("DELETE FROM mesh_peer_capabilities WHERE host_id=?", hostID)
		return e
	}); err != nil {
		return err
	}
	delete(s.mesh.directory, hostID)
	delete(s.peerFeatures, hostID)
	return nil
}

// ClearMeshAccountState commits one transaction and retains the host preference.
func (s *BridgeStore) ClearMeshAccountState() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if !s.mesh.pauseRow && len(s.mesh.cursors) == 0 && len(s.mesh.directory) == 0 && len(s.peerFeatures) == 0 {
		return nil
	}
	// Always delete the pause row, including a foreign-account row ignored on load.
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec("DELETE FROM bridge_mesh_pause; DELETE FROM bridge_mesh_cursors; DELETE FROM bridge_mesh_directory; DELETE FROM mesh_peer_capabilities;")
		return e
	}); err != nil {
		return err
	}
	s.mesh.pause = nil
	s.mesh.pauseRow = false
	s.mesh.cursors = map[string]uint64{}
	s.mesh.directory = map[string]MeshPeerDirectory{}
	s.peerFeatures = map[string][]string{}
	return nil
}
