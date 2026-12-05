package wsremote

import "database/sql"

// TransferRemoteBinding moves only a still-enabled binding and removes the old
// row in one Type 2 SQLite WAL commit. SetBinding shares mu, so an OFF before
// this check cannot be replaced by a stale snapshot.
func (s *Store) TransferRemoteBinding(prior, next string) error {
	if !validSession(prior) || !validSession(next) || prior == next {
		return refusal(InvalidRequest, "distinct valid session reply IDs required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	// A repeated migration must not create a forwarding cycle.
	if s.bindingTargetLocked(next) == prior {
		return refusal(InvalidRequest, "binding transfer cycle")
	}
	mode := s.binding(prior)
	_, exists := s.bindings[prior]
	r := BindingRecord{SessionReplyID: next, Mode: RemoteBound, UpdatedAt: s.opts.Now()}
	if exists {
		if err := s.write(func(tx *sql.Tx) error {
			if mode == RemoteBound {
				if _, err := tx.Exec("INSERT INTO remote_bindings VALUES(?,?,?) ON CONFLICT(session_reply_id) DO UPDATE SET mode=excluded.mode,updated_at=excluded.updated_at", next, r.Mode, stamp(r.UpdatedAt)); err != nil {
					return err
				}
			}
			_, err := tx.Exec("DELETE FROM remote_bindings WHERE session_reply_id=?", prior)
			return err
		}, nil); err != nil {
			return err
		}
		if mode == RemoteBound {
			s.bindings[next] = r
		}
		delete(s.bindings, prior)
	}
	if s.bindingTargets == nil {
		s.bindingTargets = map[string]string{}
	}
	s.bindingTargets[prior] = next
	return nil
}

// BindingTarget resolves only transient handoff aliases. They are not stored:
// restart recovery uses the surviving binding row and retained Brain metadata.
func (s *Store) BindingTarget(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bindingTargetLocked(id)
}

func (s *Store) bindingTargetLocked(id string) string {
	for s.bindingTargets[id] != "" {
		id = s.bindingTargets[id]
	}
	return id
}
