package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
)

// Type 2 state, mirrored in RAM. Snapshot bytes are Type 5 files.
const transfersSchema = `
CREATE TABLE IF NOT EXISTS remote_file_transfers(
 transfer_id TEXT PRIMARY KEY, route TEXT NOT NULL, sender_host TEXT NOT NULL,
 sender_session TEXT NOT NULL, handle TEXT NOT NULL, conv_id TEXT NOT NULL,
 recipients_json TEXT NOT NULL, message_text TEXT NOT NULL, attachments_json TEXT NOT NULL,
 status TEXT NOT NULL, reason TEXT NOT NULL, decided_by TEXT NOT NULL,
 created_at TEXT NOT NULL, expires_at TEXT NOT NULL, updated_at TEXT NOT NULL);
`

type transferAttachment struct {
	AttachID     string `json:"attach_id"`
	SnapshotPath string `json:"snapshot_path"`
	SHA256       string `json:"sha256"`
	Size         int64  `json:"size"`
	Mime         string `json:"mime"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	ThumbB64     string `json:"thumb_b64"`
}

func (a transferAttachment) snapshot() wsattach.Snapshot {
	return wsattach.Snapshot{Path: a.SnapshotPath, SHA256: a.SHA256, Size: a.Size, Mime: a.Mime, Kind: a.Kind, Name: a.Name, ThumbB64: a.ThumbB64}
}

type transferRecord struct {
	ID, Route, SenderHost, SenderSession, Handle, ConvID, RoomTitle string
	Recipients                                                      []TransferRecipient
	Text                                                            string
	Attachments                                                     []transferAttachment
	Status, Reason, DecidedBy                                       string
	Skipped                                                         []TransferSkipped // transient release result; status/notice persist it atomically
	CreatedAt, ExpiresAt, UpdatedAt                                 time.Time
}

func (s *Store) transferDir(id string) string { return filepath.Join(s.dir, "transfers", id) }
func (s *Store) restoreTransfers() error {
	s.transfers = map[string]transferRecord{}
	s.transferCleanup = map[string]bool{}
	s.transferWake = make(chan struct{}, 1)
	s.transferFlights = map[string]bool{}
	if _, err := s.conn.ExecContext(context.Background(), transfersSchema); err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(context.Background(), "SELECT transfer_id,route,sender_host,sender_session,handle,conv_id,recipients_json,message_text,attachments_json,status,reason,decided_by,created_at,expires_at,updated_at FROM remote_file_transfers")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t transferRecord
		var rs, as, created, expires, updated string
		if err = rows.Scan(&t.ID, &t.Route, &t.SenderHost, &t.SenderSession, &t.Handle, &t.ConvID, &rs, &t.Text, &as, &t.Status, &t.Reason, &t.DecidedBy, &created, &expires, &updated); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(rs), &t.Recipients); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(as), &t.Attachments); err != nil {
			return err
		}
		t.CreatedAt, t.ExpiresAt, t.UpdatedAt = parseStamp(created), parseStamp(expires), parseStamp(updated)
		s.transfers[t.ID] = t
		if transferTerminal(t.Status) {
			s.transferCleanup[t.ID] = true
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if err := s.restoreRoomTransferResults(); err != nil {
		return err
	}
	return s.restoreTransferNotices()
}
func (s *Store) attachmentOwnerSlots() []RoomOwnerSlot {
	if s.attachments.AttachOwnerSlots == nil {
		return nil
	}
	return filterRoomSlots(s.attachments.AttachOwnerSlots(), "")
}
func (s *Store) transferStatusRows(t transferRecord, slots []RoomOwnerSlot) ([]RoomSyncRow, error) {
	id, err := RandomEnvelopeID()
	if err != nil {
		return nil, err
	}
	skipped := t.Skipped
	if skipped == nil {
		skipped = []TransferSkipped{}
	}
	raw, err := json.Marshal(TransferApprovalStatus{1, "transfer_approval_status", id, t.ID, t.Status, t.DecidedBy, t.Reason, skipped, stamp(s.opts.Now())})
	if err != nil {
		return nil, err
	}
	return s.transferSyncRows(t, id, "transfer_approval_status", raw, slots), nil
}
func (s *Store) transferSyncRows(t transferRecord, id, kind string, raw []byte, slots []RoomOwnerSlot) []RoomSyncRow {
	rows := make([]RoomSyncRow, 0, len(slots))
	for _, slot := range slots {
		rows = append(rows, RoomSyncRow{DeviceID: slot.DeviceID, SlotID: slot.SlotID, EventID: id, ConvID: t.ConvID, Kind: kind, PayloadJSON: append(json.RawMessage(nil), raw...), CreatedAt: s.opts.Now()})
	}
	return rows
}
func transferTerminal(status string) bool {
	return status == "denied" || status == "expired" || status == "delivered" || status == "failed"
}
func transferNotice(t transferRecord) transferNoticeRecord {
	text := fmt.Sprintf("[ws transfer %s] %s: %s", t.ID, t.Status, t.Reason)
	if t.Status == "delivered" {
		text = fmt.Sprintf("[ws transfer %s] delivered: skipped=%d; stop_reason=%s", t.ID, len(t.Skipped), t.Reason)
		for _, r := range t.Skipped {
			text += "; " + r.HostID + "/" + r.SessionReplyID
		}
	}
	return transferNoticeRecord{ID: "transfer-" + t.ID, SessionReplyID: t.SenderSession, Text: text, CreatedAt: t.UpdatedAt}
}

// transferWriteLocked is the route transaction seam. A room release supplies
// its mesh/sync rows and SQL delta here, then publishes its room RAM delta only
// after success. Approval status and terminal notice share that same commit.
func (s *Store) transferWriteLocked(t transferRecord, mesh []MeshOutboxRow, syncRows []RoomSyncRow, delta func(*sql.Tx) error) error {
	// Approval rows share the room owner outbox and its account fence.
	if err := s.syncRoomBindingLocked(); err != nil {
		return err
	}
	t.UpdatedAt = s.opts.Now()
	prior, exists := s.transfers[t.ID]
	changed := exists && prior.Status != t.Status
	if changed {
		rows, err := s.transferStatusRows(t, s.attachmentOwnerSlots())
		if err != nil {
			return err
		}
		syncRows = append(syncRows, rows...)
	}
	recipients, err := json.Marshal(t.Recipients)
	if err != nil {
		return err
	}
	attachments, err := json.Marshal(t.Attachments)
	if err != nil {
		return err
	}
	notice := transferNotice(t)
	var added []RoomSyncRow
	err = s.meshWrite(func(tx *sql.Tx) error {
		if delta != nil {
			if e := delta(tx); e != nil {
				return e
			}
		}
		_, e := tx.Exec("INSERT INTO remote_file_transfers VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(transfer_id) DO UPDATE SET status=excluded.status,reason=excluded.reason,decided_by=excluded.decided_by,updated_at=excluded.updated_at", t.ID, t.Route, t.SenderHost, t.SenderSession, t.Handle, t.ConvID, string(recipients), t.Text, string(attachments), t.Status, t.Reason, t.DecidedBy, stamp(t.CreatedAt), stamp(t.ExpiresAt), stamp(t.UpdatedAt))
		if e != nil {
			return e
		}
		for _, r := range syncRows {
			r.Binding = s.rooms.binding
			res, e := tx.Exec("INSERT OR IGNORE INTO remote_room_sync_outbox(device_id,slot_id,event_id,conv_id,kind,payload_json,created_at) VALUES(?,?,?,?,?,?,?)", r.DeviceID, r.SlotID, r.EventID, r.ConvID, r.Kind, string(r.PayloadJSON), stamp(r.CreatedAt))
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n > 0 {
				r.Seq, e = res.LastInsertId()
				if e != nil {
					return e
				}
				added = append(added, r)
			}
		}
		if changed && transferTerminal(t.Status) {
			_, e = tx.Exec("INSERT OR IGNORE INTO remote_transfer_notices(id,session_reply_id,text,created_at) VALUES(?,?,?,?)", notice.ID, notice.SessionReplyID, notice.Text, stamp(notice.CreatedAt))
		}
		return e
	}, mesh, false)
	if err != nil {
		return err
	}
	s.transfers[t.ID] = t
	for _, r := range added {
		s.rooms.sync[r.Seq] = r
	}
	if len(added) > 0 {
		s.roomSignal()
	}
	if changed && transferTerminal(t.Status) {
		s.transferNotices[notice.ID] = notice
		s.transferCleanup[t.ID] = true
	}
	signalBridge(s.transferWake)
	return nil
}
func (s *Store) resendTransferStatusLocked(t transferRecord, slot RoomOwnerSlot) error {
	rows, err := s.transferStatusRows(t, []RoomOwnerSlot{slot})
	if err != nil {
		return err
	}
	return s.transferWriteLocked(t, nil, rows, nil)
}
func (s *Store) transferCapabilityLocked(recipients []TransferRecipient) error {
	c := s.attachments
	if c.BlobStore == nil || c.Capable == nil || !c.Capable() {
		return refusal(AttachmentUnavailable, "the relay has no blob storage")
	}
	if len(s.attachmentOwnerSlots()) == 0 {
		return refusal(AttachmentUnavailable, "no attachment owner device is available")
	}
	for _, r := range recipients {
		if s.rooms.context.PeerHasFeature == nil || !s.rooms.context.PeerHasFeature(r.HostID, "attachments") {
			return refusal(AttachmentUnavailable, "remote agent attachments are unavailable")
		}
	}
	return nil
}
func transferBound(t transferRecord, d TransferApprovalDecision) bool {
	if len(t.Attachments) != len(d.SHA256) || len(t.Recipients) != len(d.Recipients) {
		return false
	}
	for i, a := range t.Attachments {
		if a.SHA256 != d.SHA256[i] {
			return false
		}
	}
	set := map[string]bool{}
	for _, r := range t.Recipients {
		set[tuple(r.HostID, r.SessionReplyID)] = true
	}
	for _, r := range d.Recipients {
		if !set[tuple(r.HostID, r.SessionReplyID)] {
			return false
		}
		delete(set, tuple(r.HostID, r.SessionReplyID))
	}
	return len(set) == 0
}

// transferFailureReason never serializes underlying filesystem or HTTP errors.
func transferFailureReason(err error) string {
	if e, ok := err.(*Error); ok {
		return "release refused: " + string(e.Code)
	}
	return "attachment upload or preparation failed"
}
