package wsremote

import (
	"context"
	"database/sql"
	"errors"
)

// Slot grants are Type 2 small mutable state. Startup restores the RAM map;
// each issuance commits only its device and grant rows on the held connection.
// Keeping user_version at 1 lets older binaries preserve this unknown table.
const bridgeSlotGrantSchema = `
CREATE TABLE IF NOT EXISTS bridge_slot_grants (
 slot_id TEXT PRIMARY KEY, device_id TEXT NOT NULL, grant_id TEXT NOT NULL,
 nonce TEXT NOT NULL, posted INTEGER NOT NULL);
`

type slotGrantRow struct {
	SlotID, DeviceID, GrantID, Nonce string
	Posted                           bool
}

func (s *BridgeStore) restoreSlotGrants() error {
	s.slotGrants = make(map[string]slotGrantRow)
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(context.Background(), "SELECT slot_id,device_id,grant_id,nonce,posted FROM bridge_slot_grants")
	if err != nil {
		return err
	}
	for rows.Next() {
		var g slotGrantRow
		if err = rows.Scan(&g.SlotID, &g.DeviceID, &g.GrantID, &g.Nonce, &g.Posted); err != nil {
			break
		}
		s.slotGrants[g.SlotID] = g
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *BridgeStore) slotGrant(slot string) (slotGrantRow, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.slotGrants[slot]
	return g, ok
}

// The caller supplies a fresh, validated account device. Device credentials and
// posted=false become durable together, before any relay mutation.
func (s *BridgeStore) stageSlotGrant(d PairedDevice, g slotGrantRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if old, ok := s.devices[d.DeviceID]; ok {
		d.Push, d.PairedAt, d.LastSeenAt = old.Push, old.PairedAt, old.LastSeenAt
		if old.Kind == "pwa" || old.Kind == "desktop" {
			d.Kind = old.Kind
		}
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO bridge_devices VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(device_id) DO UPDATE SET
 slot_id=excluded.slot_id,label=excluded.label,kind=excluded.kind,public_key=excluded.public_key,
 slot_token=excluded.slot_token`,
			d.DeviceID, d.SlotID, d.Label, d.Kind, d.PublicKey, d.SlotToken, "{}", stamp(d.PairedAt), stamp(d.LastSeenAt))
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO bridge_slot_grants VALUES(?,?,?,?,?) ON CONFLICT(slot_id) DO UPDATE SET
 device_id=excluded.device_id,grant_id=excluded.grant_id,nonce=excluded.nonce,posted=excluded.posted`,
			g.SlotID, g.DeviceID, g.GrantID, g.Nonce, g.Posted)
		return err
	}); err != nil {
		return err
	}
	s.devices[d.DeviceID] = clonePairedDevice(d)
	s.slotGrants[g.SlotID] = g
	s.notifyCapabilitiesChangedLocked()
	return nil
}

func (s *BridgeStore) markSlotGrantPosted(g slotGrantRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	current, ok := s.slotGrants[g.SlotID]
	// A concurrent pairing/unpair may have replaced or deleted this issuance.
	if !ok || current != g || current.Posted {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE bridge_slot_grants SET posted=1 WHERE slot_id=?", g.SlotID)
		return err
	}); err != nil {
		return err
	}
	g.Posted = true
	s.slotGrants[g.SlotID] = g
	return nil
}

func (s *BridgeStore) deleteSlotGrant(slot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if _, ok := s.slotGrants[slot]; !ok {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM bridge_slot_grants WHERE slot_id=?", slot)
		return err
	}); err != nil {
		return err
	}
	delete(s.slotGrants, slot)
	return nil
}
