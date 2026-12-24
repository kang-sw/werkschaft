package wsremote

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Relay migration is Type 2 mutable state, restored once alongside the core
// bridge tables. The retained host_token is a sealed column (bridge_secrets.go).
const bridgeMigrationSchema = `
CREATE TABLE IF NOT EXISTS bridge_legacy_relay (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), relay_url TEXT NOT NULL,
 host_token TEXT NOT NULL, started_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS bridge_moved_slots (slot_id TEXT PRIMARY KEY);
`

type legacyRelay struct {
	RelayURL, HostToken string
	StartedAt           time.Time
}

func (legacyRelay) String() string     { return "legacyRelay{credentials redacted}" }
func (l legacyRelay) GoString() string { return l.String() }

type MigrationDevice struct {
	DeviceID string `json:"device_id"`
	Label    string `json:"label"`
	SlotID   string `json:"slot_id"`
}

type AccountMigrationStatus struct {
	LegacyRelayURL string            `json:"legacy_relay_url"`
	Unmoved        []MigrationDevice `json:"unmoved"`
	WindowOpen     bool              `json:"window_open"`
}

func hostScopedSlot(slot string) bool { return !strings.HasPrefix(slot, "acct-") }

func (s *BridgeStore) restoreMigration() error {
	s.movedSlots = map[string]bool{}
	s.reads.Add(1)
	var at string
	var token []byte
	err := s.conn.QueryRowContext(context.Background(), "SELECT relay_url,host_token,started_at FROM bridge_legacy_relay WHERE singleton=1").Scan(&s.legacyRelay.RelayURL, &token, &at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if s.legacyRelay.HostToken, err = s.openText("bridge_legacy_relay", "host_token", bridgeSingletonRow, token); err != nil {
		return err
	}
	s.legacyRelay.StartedAt = parseStamp(at)
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(context.Background(), "SELECT slot_id FROM bridge_moved_slots")
	if err != nil {
		return err
	}
	for rows.Next() {
		var slot string
		if err = rows.Scan(&slot); err != nil {
			break
		}
		s.movedSlots[slot] = true
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *BridgeStore) legacy() legacyRelay {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.legacyRelay
}

func (s *BridgeStore) slotMoved(slot string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.movedSlots[slot]
}

// Retain credentials before enrollment stages a new token or activation replaces
// ServeConfig. A failed enrollment can retry without rewriting the retained row.
func (s *BridgeStore) beginRelayMove() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	c := s.serve
	if (s.account.State != "none" && s.account.State != "" && s.account.State != "unclaimed") ||
		(c.TransportKind != TransportCFOAuth && c.TransportKind != TransportDirectRelayWS) || c.HostToken == "" {
		return &account.Error{Code: "move_not_available"}
	}
	if s.legacyRelay.RelayURL != "" {
		if s.legacyRelay.RelayURL == c.RelayURL && s.legacyRelay.HostToken == c.HostToken {
			return nil
		}
		return &account.Error{Code: "move_not_available"}
	}
	l := legacyRelay{c.RelayURL, c.HostToken, s.opts.Now()}
	if err := s.delta(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM bridge_moved_slots"); err != nil {
			return err
		}
		token, err := s.sealText("bridge_legacy_relay", "host_token", bridgeSingletonRow, l.HostToken)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO bridge_legacy_relay VALUES(1,?,?,?)", l.RelayURL, token, stamp(l.StartedAt))
		return err
	}); err != nil {
		return err
	}
	s.legacyRelay, s.movedSlots = l, map[string]bool{}
	return nil
}

func (s *BridgeStore) markSlotMoved(slot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.legacyRelay.RelayURL == "" || s.movedSlots[slot] || !hostScopedSlot(slot) {
		return nil
	}
	known := false
	for _, d := range s.devices {
		if d.SlotID == slot {
			known = true
			break
		}
	}
	if !known {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT OR IGNORE INTO bridge_moved_slots VALUES(?)", slot)
		return err
	}); err != nil {
		return err
	}
	s.movedSlots[slot] = true
	return nil
}

func (s *BridgeStore) endRelayMove() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.legacyRelay.RelayURL == "" && len(s.movedSlots) == 0 {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM bridge_legacy_relay; DELETE FROM bridge_moved_slots;")
		return err
	}); err != nil {
		return err
	}
	s.legacyRelay, s.movedSlots = legacyRelay{}, map[string]bool{}
	return nil
}

func (s *BridgeStore) migrationStatus() *AccountMigrationStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.legacyRelay.RelayURL == "" {
		return nil
	}
	out := &AccountMigrationStatus{LegacyRelayURL: s.legacyRelay.RelayURL, WindowOpen: true, Unmoved: []MigrationDevice{}}
	// ListDevices also sorts; release-free copying here avoids recursive locking.
	for _, d := range s.devices {
		if hostScopedSlot(d.SlotID) && !s.movedSlots[d.SlotID] {
			out.Unmoved = append(out.Unmoved, MigrationDevice{d.DeviceID, d.Label, d.SlotID})
		}
	}
	sort.Slice(out.Unmoved, func(i, j int) bool { return out.Unmoved[i].DeviceID < out.Unmoved[j].DeviceID })
	return out
}
