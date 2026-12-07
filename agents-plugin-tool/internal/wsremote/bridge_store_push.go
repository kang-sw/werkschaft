package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
)

// Push preferences are Type 2 small mutable state: restore once, then read RAM
// and commit only changed slot rows through the held SQLite connection.
const bridgePushPrefsSchema = `
CREATE TABLE IF NOT EXISTS remote_push_prefs (
 slot_id TEXT PRIMARY KEY, prefs_json TEXT NOT NULL, updated_at TEXT NOT NULL);
`

type DevicePushPrefs struct {
	PreviewMode  PushPreviewMode `json:"preview_mode"`
	MutedConvIDs []string        `json:"muted_conv_ids"`
}

type devicePushPrefsState struct {
	prefs DevicePushPrefs
	muted map[string]bool
}

func normalizePushPrefs(p DevicePushPrefs) (devicePushPrefsState, error) {
	switch p.PreviewMode {
	case PushPreviewFull, PushPreviewSenderOnly, PushPreviewGeneric:
	default:
		return devicePushPrefsState{}, errMeshPayload
	}
	if len(p.MutedConvIDs) > 1024 {
		return devicePushPrefsState{}, errMeshPayload
	}
	state := devicePushPrefsState{prefs: DevicePushPrefs{PreviewMode: p.PreviewMode}, muted: map[string]bool{}}
	for _, id := range p.MutedConvIDs {
		if id == "" || len(id) > 256 {
			return devicePushPrefsState{}, errMeshPayload
		}
		if !state.muted[id] {
			state.muted[id] = true
			state.prefs.MutedConvIDs = append(state.prefs.MutedConvIDs, id)
		}
	}
	sort.Strings(state.prefs.MutedConvIDs)
	return state, nil
}

func (s *BridgeStore) restorePushPrefs() error {
	s.pushPrefs = map[string]devicePushPrefsState{}
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(context.Background(), "SELECT slot_id,prefs_json FROM remote_push_prefs")
	if err != nil {
		return err
	}
	for rows.Next() {
		var slot, raw string
		if err = rows.Scan(&slot, &raw); err != nil {
			break
		}
		var prefs DevicePushPrefs
		if err = json.Unmarshal([]byte(raw), &prefs); err != nil {
			break
		}
		var state devicePushPrefsState
		if state, err = normalizePushPrefs(prefs); err != nil {
			break
		}
		s.pushPrefs[slot] = state
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *BridgeStore) PushPrefs(slotID string) (DevicePushPrefs, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, ok := s.pushPrefs[slotID]
	prefs := state.prefs
	prefs.MutedConvIDs = cloneStringSlice(prefs.MutedConvIDs)
	return prefs, ok
}

// Evaluation uses the cached set without copying the device's mute list.
func (s *BridgeStore) pushPreference(slotID, convID string) (PushPreviewMode, bool, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, ok := s.pushPrefs[slotID]
	return state.prefs.PreviewMode, state.muted[convID], ok
}

func (s *BridgeStore) SetPushPrefs(slotID string, prefs DevicePushPrefs) error {
	if !validDeviceSlotID(slotID) {
		return errMeshPayload
	}
	state, err := normalizePushPrefs(prefs)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(state.prefs)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	old, exists := s.pushPrefs[slotID]
	if exists && old.prefs.PreviewMode == state.prefs.PreviewMode &&
		stringSlicesEqual(old.prefs.MutedConvIDs, state.prefs.MutedConvIDs) {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO remote_push_prefs VALUES(?,?,?) ON CONFLICT(slot_id) DO UPDATE SET
   prefs_json=excluded.prefs_json,updated_at=excluded.updated_at`, slotID, string(raw), stamp(s.opts.Now()))
		return err
	}); err != nil {
		return err
	}
	s.pushPrefs[slotID] = state
	return nil
}
