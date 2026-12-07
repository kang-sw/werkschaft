package wsremote

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

// PostMeshNotice posts a non-durable senderless notice and wakes mailbox readers.
func PostMeshNotice(session, text string, at time.Time) error {
	if err := (wsmailbox.Paths{}).Store().PostSystem(session, "remote-mesh", text, at); err != nil {
		return err
	}
	wswake.Mailbox.Wake()
	return nil
}

// MeshNoticeSink posts senderless remote-mesh notices idempotently by key.
// Finalize releases the witness after the engine durably marks the intent posted.
type MeshNoticeSink interface {
	Post(key, session, text string, at time.Time) error
	Finalize(key string) error
}

type meshSystemNotices struct{}

func (meshSystemNotices) Post(key, session, text string, at time.Time) error {
	if err := (wsmailbox.Paths{}).Store().PostSystemOnce(key, session, "remote-mesh", text, at); err != nil {
		return err
	}
	wswake.Mailbox.Wake()
	return nil
}
func (meshSystemNotices) Finalize(key string) error {
	return (wsmailbox.Paths{}).Store().FinalizeRemote(key)
}

type meshNotice struct {
	ID, SessionReplyID, Kind string
	Count                    int
	CreatedAt                time.Time
	Posted                   bool
}

func (s *Store) restoreMeshNotices() error {
	rows, err := s.conn.QueryContext(context.Background(), "SELECT id,session_reply_id,kind,count,created_at,posted FROM remote_mesh_notices")
	if err != nil {
		return err
	}
	for rows.Next() {
		var n meshNotice
		var created string
		if err = rows.Scan(&n.ID, &n.SessionReplyID, &n.Kind, &n.Count, &created, &n.Posted); err != nil {
			break
		}
		n.CreatedAt = parseStamp(created)
		s.mesh.notices[n.ID] = n
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

// meshDiscardIntents is called under Store.mu. One Type 3 queue row per
// affected session commits with the deletion, including accepted mail.
func (s *Store) meshDiscardIntents(rows []MeshOutboxRow, kind string) ([]meshNotice, error) {
	if kind == "" {
		return nil, nil
	}
	if kind != "pause_discard" && kind != "account_left" {
		return nil, fmt.Errorf("wsremote: invalid mesh discard notice kind")
	}
	counts := map[string]int{}
	for _, r := range rows {
		if isMeshMailKind(r.Kind) {
			counts[r.SessionReplyID]++
		}
	}
	notices := make([]meshNotice, 0, len(counts))
	for session, count := range counts {
		id, err := NewMeshMailID()
		if err != nil {
			return nil, err
		}
		notices = append(notices, meshNotice{ID: "mesh-notice-" + id, SessionReplyID: session, Kind: kind, Count: count, CreatedAt: s.opts.Now()})
	}
	return notices, nil
}

func (s *Store) pendingMeshNotices() []meshNotice {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]meshNotice, 0, len(s.mesh.notices))
	for _, n := range s.mesh.notices {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}
func (s *Store) markMeshNoticePosted(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	n, ok := s.mesh.notices[id]
	if !ok || n.Posted {
		return nil
	}
	if err := s.meshWrite(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE remote_mesh_notices SET posted=1 WHERE id=?", id)
		return err
	}, nil, false); err != nil {
		return err
	}
	n.Posted = true
	s.mesh.notices[id] = n
	return nil
}

func (s *Store) deleteMeshNotice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if _, ok := s.mesh.notices[id]; !ok {
		return nil
	}
	if err := s.meshWrite(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM remote_mesh_notices WHERE id=?", id)
		return err
	}, nil, false); err != nil {
		return err
	}
	delete(s.mesh.notices, id)
	return nil
}

// Retry is bounded by the pending snapshot and runs only at startup,
// reconnect, transitions and the existing one-second maintenance tick.
// An empty snapshot performs no SQL; failed posts leave the intent intact.
func (e *MeshEngine) retryNotices() {
	e.nextNoticeRetry = time.Now().Add(time.Second)
	sink := e.bridge.opts.MeshNotices
	if sink == nil {
		sink = meshSystemNotices{}
	}
	for _, n := range e.store.pendingMeshNotices() {
		text := fmt.Sprintf("[ws note: agent mesh stopped because this server left its account; %d outgoing mesh message(s) not yet confirmed were discarded.]", n.Count)
		if n.Kind == "pause_discard" {
			text = fmt.Sprintf("[ws note: agent mesh paused for this account; %d outgoing mesh message(s) not yet confirmed were discarded by mesh pause.]", n.Count)
		}
		if !n.Posted {
			if err := sink.Post(n.ID, n.SessionReplyID, text, n.CreatedAt); err != nil {
				e.bridge.warn("agent mesh system notice could not be posted; will retry")
				continue
			}
			if err := e.store.markMeshNoticePosted(n.ID); err != nil {
				e.bridge.warn("agent mesh system notice checkpoint failed; will retry")
				continue
			}
		}
		// The posted checkpoint survives both mailbox claims and a crash
		// between witness finalization and intent deletion.
		if err := sink.Finalize(n.ID); err != nil {
			e.bridge.warn("agent mesh system notice witness could not be finalized; will retry")
			continue
		}
		if err := e.store.deleteMeshNotice(n.ID); err != nil {
			e.bridge.warn("agent mesh system notice intent could not be retired; will retry")
		}
	}
}
