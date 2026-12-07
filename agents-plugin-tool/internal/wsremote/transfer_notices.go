package wsremote

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

// A separate additive queue is necessary: older mesh notice readers interpret
// an unknown kind as account_left and retire it. They never touch this table.
const transferNoticesSchema = `
CREATE TABLE IF NOT EXISTS remote_transfer_notices(
 id TEXT PRIMARY KEY, session_reply_id TEXT NOT NULL, text TEXT NOT NULL,
 created_at TEXT NOT NULL, posted INTEGER NOT NULL DEFAULT 0);
`

type transferNoticeRecord struct {
	ID, SessionReplyID, Text string
	CreatedAt                time.Time
	Posted                   bool
}

func (s *Store) restoreTransferNotices() error {
	s.transferNotices = map[string]transferNoticeRecord{}
	if _, err := s.conn.ExecContext(context.Background(), transferNoticesSchema); err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(context.Background(), "SELECT id,session_reply_id,text,created_at,posted FROM remote_transfer_notices")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n transferNoticeRecord
		var created string
		if err = rows.Scan(&n.ID, &n.SessionReplyID, &n.Text, &created, &n.Posted); err != nil {
			return err
		}
		n.CreatedAt = parseStamp(created)
		s.transferNotices[n.ID] = n
	}
	return rows.Err()
}
func (s *Store) pendingTransferNotices() []transferNoticeRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]transferNoticeRecord, 0, len(s.transferNotices))
	for _, n := range s.transferNotices {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (s *Store) checkpointTransferNotice(id string, posted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	n, ok := s.transferNotices[id]
	if !ok {
		return nil
	}
	err := s.meshWrite(func(tx *sql.Tx) error {
		if posted {
			_, err := tx.Exec("UPDATE remote_transfer_notices SET posted=1 WHERE id=?", id)
			return err
		}
		_, err := tx.Exec("DELETE FROM remote_transfer_notices WHERE id=?", id)
		return err
	}, nil, false)
	if err == nil {
		if posted {
			n.Posted = true
			s.transferNotices[id] = n
		} else {
			delete(s.transferNotices, id)
		}
	}
	return err
}
func (b *Bridge) retryTransferNotices(s *Store) error {
	sink := b.opts.MeshNotices
	if sink == nil {
		sink = meshSystemNotices{}
	}
	var result error
	for _, n := range s.pendingTransferNotices() {
		if !n.Posted {
			if err := sink.Post(n.ID, n.SessionReplyID, n.Text, n.CreatedAt); err != nil {
				result = errors.Join(result, err)
				continue
			}
			if err := s.checkpointTransferNotice(n.ID, true); err != nil {
				result = errors.Join(result, err)
				continue
			}
		}
		if err := sink.Finalize(n.ID); err != nil {
			result = errors.Join(result, err)
			continue
		}
		result = errors.Join(result, s.checkpointTransferNotice(n.ID, false))
	}
	return result
}
