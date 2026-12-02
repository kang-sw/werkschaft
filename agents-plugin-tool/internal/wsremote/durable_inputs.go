package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

type inputKey struct{ session, input string }
type stagedInput struct {
	handles   []string
	submitted bool
}

func (s *Store) restoreInputs() error {
	s.inputs = map[inputKey]stagedInput{}
	rows, err := s.conn.QueryContext(context.Background(), "SELECT session_reply_id,input_id,handles_json,submitted FROM remote_inputs")
	if err != nil {
		return err
	}
	for rows.Next() {
		var k inputKey
		var in stagedInput
		var raw string
		if err = rows.Scan(&k.session, &k.input, &raw, &in.submitted); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(raw), &in.handles); err != nil {
			break
		}
		s.inputs[k] = in
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

// StageInput is a delta only for real remote DM attribution. Old unsubmitted
// entries for this session are orphans of a failed prepared-record commit:
// the runner stages at most one durable input at a time.
func (s *Store) StageInput(session, input string, handles []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	var valid []string
	for _, h := range handles {
		p, err := s.validatePeer(session, h)
		if err == nil && p.ConvKind == DirectMessage && !slices.Contains(valid, h) {
			valid = append(valid, h)
		}
	}
	k := inputKey{session, input}
	if len(valid) == 0 {
		return nil
	}
	if old, ok := s.inputs[k]; ok {
		if !slices.Equal(old.handles, valid) {
			return refusal(InvalidRequest, "durable input attribution changed")
		}
		return nil
	}
	raw, _ := json.Marshal(valid)
	if err := s.write(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM remote_inputs WHERE session_reply_id=? AND submitted=0", session); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO remote_inputs(session_reply_id,input_id,handles_json) VALUES(?,?,?)", session, input, string(raw))
		return err
	}, nil); err != nil {
		return err
	}
	for key, in := range s.inputs {
		if key.session == session && !in.submitted {
			delete(s.inputs, key)
		}
	}
	s.inputs[k] = stagedInput{handles: valid}
	return nil
}

// SubmittedInput runs only after the model accepts this recoverable input.
// Repeated submission preserves replies already sent during the logical turn.
func (s *Store) SubmittedInput(session, input string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	k := inputKey{session, input}
	in, ok := s.inputs[k]
	if !ok {
		return nil
	}
	if !in.submitted {
		if err := s.write(func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE remote_inputs SET submitted=1 WHERE session_reply_id=? AND input_id=?", session, input)
			return err
		}, nil); err != nil {
			return err
		}
		in.submitted = true
		s.inputs[k] = in
	}
	for _, h := range in.handles {
		p, err := s.validatePeer(session, h)
		if err != nil || p.ConvKind != DirectMessage {
			continue
		}
		if s.turns[session] == nil {
			s.turns[session] = map[string]bool{}
		}
		if _, ok := s.turns[session][h]; !ok {
			s.turns[session][h] = false
		}
	}
	return nil
}
func (s *Store) DiscardInput(session, input string) error {
	return s.dropInputs(session, input, false)
}
func (s *Store) FinishInputs(session string) error {
	return s.dropInputs(session, "", true)
}
func (s *Store) dropInputs(session, input string, submittedOnly bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	var keys []inputKey
	for k, in := range s.inputs {
		if k.session == session && (submittedOnly && in.submitted || !submittedOnly && k.input == input) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if err := s.write(func(tx *sql.Tx) error {
		for _, k := range keys {
			if _, err := tx.Exec("DELETE FROM remote_inputs WHERE session_reply_id=? AND input_id=?", k.session, k.input); err != nil {
				return err
			}
		}
		return nil
	}, nil); err != nil {
		return err
	}
	for _, k := range keys {
		delete(s.inputs, k)
	}
	return nil
}
