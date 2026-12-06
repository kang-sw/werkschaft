package wsremoterelay

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// PendingEnrollment retains the original expiry across identical reposts.
type PendingEnrollment struct {
	EnrollmentID string    `json:"enrollment_id"`
	ExpiresAt    time.Time `json:"expires_at"`
	HostID       string    `json:"host_id"`
	HostLabel    string    `json:"host_label"`
	X25519Pub    string    `json:"x25519_pub"`
	Ed25519Pub   string    `json:"ed25519_pub"`
	TokenHash    string    `json:"token_hash"`
}

// SlotGrant is opaque to the relay; only its routing metadata is inspected.
type SlotGrant struct {
	GrantID  string `json:"grant_id"`
	HostID   string `json:"host_id"`
	DeviceID string `json:"device_id"`
	SlotID   string `json:"slot_id"`
	Nonce    string `json:"nonce"`
	Sealed   string `json:"sealed"`
}
type RequestNonce struct {
	DeviceID string
	Nonce    string
	At       time.Time
}

// DirectoryState is a recovery snapshot. All values are owned by the caller.
type DirectoryState struct {
	RootPub     string
	Entries     []account.Entry
	Enrollments []PendingEnrollment
	Grants      []SlotGrant
	Nonces      []RequestNonce
}
type HostSlot struct{ Host, Slot string }

// DirectoryChange is a single durable delta. A roster append and the resulting
// slot/queue/grant removals share one commit; watermarks are never removed.
type DirectoryChange struct {
	RootPub           string
	Entry             *account.Entry
	Enrollments       []PendingEnrollment
	DeleteEnrollments []string
	Grants            []SlotGrant
	DeleteGrants      []HostSlot // Host = host ID, Slot = device ID
	Nonces            []RequestNonce
	DeleteNonces      []HostSlot // Host = device ID, Slot = nonce
	RevokeHosts       []string
	RevokeSlots       []HostSlot
	RevokeSlotIDs     []string
}

// Root pins, enrollments, grants and nonces are Type 2 small mutable state;
// the roster is Type 4 structured history queried by sequence and issuer.
// Both use the held SQLite connection and delta commits beside v1 queues.
const directorySchema = `
 CREATE TABLE IF NOT EXISTS relay_account_records (
 kind TEXT NOT NULL, id TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS relay_account_roster (seq INTEGER PRIMARY KEY, value TEXT NOT NULL);
`

func isDirectoryKey(k recordKey) bool        { return strings.HasPrefix(k.kind, "account_") }
func directoryKey(kind, id string) recordKey { return recordKey{"account_" + kind, "", "", id} }
func compositeID(a, b string) string         { return a + "/" + b }

func (s *MemoryStore) loadDirectory() error {
	if _, err := s.db.Exec(directorySchema); err != nil {
		return err
	}
	rows, err := s.db.Query("SELECT kind,id,value FROM relay_account_records")
	if err != nil {
		return err
	}
	for rows.Next() {
		var kind, id, v string
		if err = rows.Scan(&kind, &id, &v); err != nil {
			break
		}
		s.records[directoryKey(kind, id)] = v
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr := rows.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	rows, err = s.db.Query("SELECT seq,value FROM relay_account_roster ORDER BY seq")
	if err != nil {
		return err
	}
	for rows.Next() {
		var seq uint64
		var v string
		if err = rows.Scan(&seq, &v); err != nil {
			break
		}
		s.records[directoryKey("entry", fmt.Sprint(seq))] = v
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr = rows.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func writeDirectoryRow(tx *sql.Tx, k recordKey, v *string) error {
	if k.kind == "account_entry" {
		// Entries are immutable; an exact no-op was removed by commit already.
		if v == nil {
			return errors.New("cannot delete roster entry")
		}
		_, err := tx.Exec("INSERT INTO relay_account_roster(seq,value) VALUES(?,?)", k.id, *v)
		return err
	}
	kind := strings.TrimPrefix(k.kind, "account_")
	if v == nil {
		_, err := tx.Exec("DELETE FROM relay_account_records WHERE kind=? AND id=?", kind, k.id)
		return err
	}
	_, err := tx.Exec("INSERT INTO relay_account_records(kind,id,value) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET value=excluded.value", kind, k.id, *v)
	return err
}

func (s *MemoryStore) Directory() (DirectoryState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out DirectoryState
	if s.closed {
		return out, ErrClosed
	}
	for k, v := range s.records {
		if !isDirectoryKey(k) {
			continue
		}
		var dst any
		switch k.kind {
		case "account_root":
			dst = &out.RootPub
		case "account_entry":
			var e account.Entry
			if err := json.Unmarshal([]byte(v), &e); err != nil {
				return out, err
			}
			out.Entries = append(out.Entries, e)
			continue
		case "account_enrollment":
			var e PendingEnrollment
			if err := json.Unmarshal([]byte(v), &e); err != nil {
				return out, err
			}
			out.Enrollments = append(out.Enrollments, e)
			continue
		case "account_grant":
			var g SlotGrant
			if err := json.Unmarshal([]byte(v), &g); err != nil {
				return out, err
			}
			out.Grants = append(out.Grants, g)
			continue
		case "account_nonce":
			var n RequestNonce
			if err := json.Unmarshal([]byte(v), &n); err != nil {
				return out, err
			}
			out.Nonces = append(out.Nonces, n)
			continue
		default:
			return out, fmt.Errorf("unknown directory record kind %q", k.kind)
		}
		if err := json.Unmarshal([]byte(v), dst); err != nil {
			return out, err
		}
	}
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Seq < out.Entries[j].Seq })
	return out, nil
}

func (s *MemoryStore) CommitDirectory(d DirectoryChange) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := map[recordKey]*string{}
	if d.RootPub != "" {
		k := directoryKey("root", "root")
		if old, ok := s.records[k]; ok && old != encode(d.RootPub) {
			return errors.New("root already pinned")
		}
		changes[k] = value(encode(d.RootPub))
	}
	if d.Entry != nil {
		k := directoryKey("entry", fmt.Sprint(d.Entry.Seq))
		v := encode(d.Entry)
		if old, ok := s.records[k]; ok && old != v {
			return errors.New("roster entry immutable")
		}
		changes[k] = value(v)
	}
	for _, e := range d.Enrollments {
		changes[directoryKey("enrollment", e.EnrollmentID)] = value(encode(e))
	}
	for _, id := range d.DeleteEnrollments {
		changes[directoryKey("enrollment", id)] = nil
	}
	for _, g := range d.Grants {
		changes[directoryKey("grant", compositeID(g.HostID, g.DeviceID))] = value(encode(g))
	}
	for _, k := range d.DeleteGrants {
		changes[directoryKey("grant", compositeID(k.Host, k.Slot))] = nil
	}
	for _, n := range d.Nonces {
		changes[directoryKey("nonce", compositeID(n.DeviceID, n.Nonce))] = value(encode(n))
	}
	for _, k := range d.DeleteNonces {
		changes[directoryKey("nonce", compositeID(k.Host, k.Slot))] = nil
	}
	hosts := map[string]bool{}
	slots := map[deviceKey]bool{}
	slotIDs := map[string]bool{}
	for _, id := range d.RevokeSlotIDs {
		slotIDs[id] = true
	}
	for _, h := range d.RevokeHosts {
		hosts[h] = true
	}
	for _, k := range d.RevokeSlots {
		slots[deviceKey{k.Host, k.Slot}] = true
	}
	remaining := map[queueKey][]Envelope{}
	if len(hosts) > 0 || len(slots) > 0 || len(slotIDs) > 0 {
		for h, rows := range s.slots {
			for id := range rows {
				if hosts[h] || slots[deviceKey{h, id}] || slotIDs[id] {
					changes[recordKey{"slot", h, "", id}] = nil
				}
			}
		}
		for k, q := range s.queues {
			live := make([]Envelope, 0, len(q.envelopes))
			for _, e := range q.envelopes {
				if !hosts[k.host] && !slots[deviceKey{k.host, e.SlotID}] && !slotIDs[e.SlotID] {
					live = append(live, e)
				}
			}
			if len(live) != len(q.envelopes) {
				pruneChanges(k, q.envelopes, live, changes)
				remaining[k] = live
			}
		}
	}
	purged := s.meshPurgeChanges(false, hosts, changes)
	if err := s.commit(changes); err != nil {
		return err
	}
	s.publishMeshPurge(purged)
	for k, live := range remaining {
		s.queues[k].envelopes = live
	}
	return nil
}
