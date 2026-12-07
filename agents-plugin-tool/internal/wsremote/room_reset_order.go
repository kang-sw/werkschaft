package wsremote

import "context"

// Earlier development databases had only the sequence column. Add the causal
// identity columns at startup; old binaries ignore this companion table.
func (s *Store) ensureRoomResetOrder() error {
	rows, err := s.conn.QueryContext(context.Background(), "PRAGMA table_info(remote_room_reset_order)")
	if err != nil {
		return err
	}
	columns := map[string]bool{}
	for rows.Next() {
		var index, required, primary int
		var name, kind string
		var value any
		if err := rows.Scan(&index, &name, &kind, &required, &value, &primary); err != nil {
			rows.Close()
			return err
		}
		columns[name] = true
	}
	err = rows.Err()
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	for _, name := range []string{"reset_event_id", "prev_reset_event_id"} {
		if !columns[name] {
			if _, err := s.conn.ExecContext(context.Background(), "ALTER TABLE remote_room_reset_order ADD COLUMN "+name+" TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
	}
	return nil
}
