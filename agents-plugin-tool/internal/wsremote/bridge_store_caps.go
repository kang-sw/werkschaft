package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Device and peer capabilities are Type 2 small mutable state. Startup restores
// both maps once; mutations commit one delta WAL transaction before RAM.
const bridgeCapabilitiesSchema = `
CREATE TABLE IF NOT EXISTS remote_device_capabilities (
 slot_id TEXT PRIMARY KEY, features_json TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS mesh_peer_capabilities (
 host_id TEXT PRIMARY KEY, features_json TEXT NOT NULL, updated_at TEXT NOT NULL);
`

const roomSyncFeature = "room_sync"

func validDeviceSlotID(slot string) bool {
	return bridgeIDPattern.MatchString(slot) && slot != LocalDrawerClientID
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func hasString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *BridgeStore) notifyCapabilitiesChangedLocked() {
	if s.capabilitiesChanged != nil {
		s.capabilitiesChanged()
	}
}

func (s *BridgeStore) restoreCapabilities() error {
	s.deviceFeatures = map[string][]string{}
	s.peerFeatures = map[string][]string{}
	ctx := context.Background()

	s.reads.Add(1)
	rows, err := s.conn.QueryContext(ctx, "SELECT slot_id,features_json FROM remote_device_capabilities")
	if err != nil {
		return err
	}
	for rows.Next() {
		var slot, raw string
		if err = rows.Scan(&slot, &raw); err != nil {
			break
		}
		var features []string
		if err = json.Unmarshal([]byte(raw), &features); err != nil {
			break
		}
		if !validDeviceSlotID(slot) || !validRoomFeatures(features) {
			err = errMeshPayload
			break
		}
		if len(features) > 0 {
			s.deviceFeatures[slot] = features
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}

	s.reads.Add(1)
	rows, err = s.conn.QueryContext(ctx, "SELECT host_id,features_json FROM mesh_peer_capabilities")
	if err != nil {
		return err
	}
	for rows.Next() {
		var host, raw string
		if err = rows.Scan(&host, &raw); err != nil {
			break
		}
		var features []string
		if err = json.Unmarshal([]byte(raw), &features); err != nil {
			break
		}
		if !meshHostPattern.MatchString(host) || !validRoomFeatures(features) {
			err = errMeshPayload
			break
		}
		if len(features) > 0 {
			s.peerFeatures[host] = features
		}
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *BridgeStore) DeviceFeatures(slot string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneStringSlice(s.deviceFeatures[slot])
}

func (s *BridgeStore) SetDeviceFeatures(slot string, features []string) (bool, error) {
	if !validDeviceSlotID(slot) || !validRoomFeatures(features) {
		return false, errMeshPayload
	}
	next := cloneStringSlice(features)
	var raw string
	if len(next) > 0 {
		b, err := json.Marshal(next)
		if err != nil {
			return false, err
		}
		raw = string(b)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, ErrClosed
	}
	old, exists := s.deviceFeatures[slot]
	if len(next) == 0 {
		if !exists {
			return false, nil
		}
		if err := s.delta(func(tx *sql.Tx) error {
			_, e := tx.Exec("DELETE FROM remote_device_capabilities WHERE slot_id=?", slot)
			return e
		}); err != nil {
			return false, err
		}
		delete(s.deviceFeatures, slot)
		s.notifyCapabilitiesChangedLocked()
		return false, nil
	}
	if exists && stringSlicesEqual(old, next) {
		return false, nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO remote_device_capabilities VALUES(?,?,?) ON CONFLICT(slot_id) DO UPDATE SET
   features_json=excluded.features_json,updated_at=excluded.updated_at`,
			slot, raw, stamp(s.opts.Now()))
		return e
	}); err != nil {
		return false, err
	}
	gainedRoomSync := hasString(next, roomSyncFeature) && !hasString(old, roomSyncFeature)
	s.deviceFeatures[slot] = next
	s.notifyCapabilitiesChangedLocked()
	return gainedRoomSync, nil
}

func (s *BridgeStore) DeleteDeviceFeatures(slot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if _, ok := s.deviceFeatures[slot]; !ok {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec("DELETE FROM remote_device_capabilities WHERE slot_id=?", slot)
		return e
	}); err != nil {
		return err
	}
	delete(s.deviceFeatures, slot)
	s.notifyCapabilitiesChangedLocked()
	return nil
}

func (s *BridgeStore) PeerFeatures() map[string][]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string][]string, len(s.peerFeatures))
	for host, feats := range s.peerFeatures {
		out[host] = cloneStringSlice(feats)
	}
	return out
}

func (s *BridgeStore) PeerHostFeatures(host string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneStringSlice(s.peerFeatures[host])
}

func (s *BridgeStore) SetPeerFeatures(host string, features []string) error {
	return s.setPeerFeatures(host, features, nil)
}

func (s *BridgeStore) ClearPeerFeatures(host string) error {
	return s.clearPeerFeatures(host, nil)
}

func (s *BridgeStore) clearPeerFeatures(host string, expected *meshBinding) error {
	return s.setPeerFeatures(host, nil, expected)
}

func (s *BridgeStore) setPeerFeatures(host string, features []string, expected *meshBinding) error {
	if !meshHostPattern.MatchString(host) || !validRoomFeatures(features) {
		return errMeshPayload
	}
	next := cloneStringSlice(features)
	var raw string
	if len(next) > 0 {
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if expected != nil && s.mesh.binding != *expected {
		return meshAccountError("not_member")
	}
	old, exists := s.peerFeatures[host]
	if len(next) == 0 {
		if !exists {
			return nil
		}
		if err := s.delta(func(tx *sql.Tx) error {
			_, e := tx.Exec("DELETE FROM mesh_peer_capabilities WHERE host_id=?", host)
			return e
		}); err != nil {
			return err
		}
		delete(s.peerFeatures, host)
		return nil
	}
	if exists && stringSlicesEqual(old, next) {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, e := tx.Exec(`INSERT INTO mesh_peer_capabilities VALUES(?,?,?) ON CONFLICT(host_id) DO UPDATE SET
   features_json=excluded.features_json,updated_at=excluded.updated_at`,
			host, raw, stamp(s.opts.Now()))
		return e
	}); err != nil {
		return err
	}
	s.peerFeatures[host] = next
	return nil
}
