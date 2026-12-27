package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// curlSlotGrantsMember is the agent record member that lists a session's
// explicit-grant HTTP auth slot IDs (wsagent.Record.CurlSlotGrants).
const curlSlotGrantsMember = "curl_slot_grants"

// MaxCurlSlotGrantCandidatePage bounds one CurlSlotGrantCandidates page.
const MaxCurlSlotGrantCandidatePage = 256

// CurlSlotGrantDrop reports which rows DropCurlSlotGrant rewrote.
type CurlSlotGrantDrop struct {
	// Common is set when the assembled common record held the slot. Its
	// snapshot now has every delta folded in and Remaining as the member
	// (absent when Remaining is empty).
	Common    bool
	Remaining []string
	// Durable is set when the private durable record held the slot.
	Durable bool
}

func curlSlotNeedle(slot string) ([]byte, error) {
	if slot == "" {
		return nil, errors.New("wsmeta: empty curl slot id")
	}
	return json.Marshal(slot)
}

// CurlSlotGrantCandidates returns, in reply-id order, at most limit reply-ids
// greater than after whose common snapshot, any common delta, or private
// durable record contains slot as a JSON string. It is a superset for an
// explicit, rare slot deletion: the caller confirms each candidate with
// DropCurlSlotGrant, which reads only that row. Nothing is assembled or
// decoded here, and paging by after keeps each page bounded.
func (s *Store) CurlSlotGrantCandidates(ctx context.Context, slot, after string, limit int) ([]string, error) {
	needle, err := curlSlotNeedle(slot)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > MaxCurlSlotGrantCandidatePage {
		limit = MaxCurlSlotGrantCandidatePage
	}
	var out []string
	err = s.read(ctx, func(q querier) error {
		out = nil
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT reply_id FROM agent_records WHERE reply_id > ? AND instr(snapshot_json, ?) > 0
			UNION SELECT reply_id FROM agent_record_deltas WHERE reply_id > ? AND instr(patch_json, ?) > 0
			UNION SELECT reply_id FROM durable_agent_records WHERE reply_id > ? AND instr(record_json, ?) > 0
			ORDER BY reply_id LIMIT ?`, after, needle, after, needle, after, needle, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// curlSlotGrantsWithout returns m's grant list without slot and whether slot
// was present. A malformed member fails closed so the slot is never
// reported purged from a row that might still name it.
func curlSlotGrantsWithout(m map[string]json.RawMessage, slot string) ([]string, bool, error) {
	var grants []string
	if _, err := member(m, curlSlotGrantsMember, &grants); err != nil {
		return nil, false, err
	}
	if !slices.Contains(grants, slot) {
		return nil, false, nil
	}
	out := slices.DeleteFunc(grants, func(id string) bool { return id == slot })
	if len(out) == 0 {
		out = nil
	}
	return out, true, nil
}

// DropCurlSlotGrant removes slot from reply-id's grant list in its common
// record (snapshot plus deltas) and its private durable record in one durable
// transaction, preserving every other member. A changed common record is
// folded into its snapshot so no stale delta keeps naming the slot; holder
// cursors and session_gen are untouched. A row without the slot, or a
// missing row, is not written.
func (s *Store) DropCurlSlotGrant(ctx context.Context, replyID, slot string) (CurlSlotGrantDrop, error) {
	if err := validReplyID(replyID); err != nil {
		return CurlSlotGrantDrop{}, err
	}
	if _, err := curlSlotNeedle(slot); err != nil {
		return CurlSlotGrantDrop{}, err
	}
	var out CurlSlotGrantDrop
	err := s.write(ctx, durable, func(tx *sql.Tx) error {
		out = CurlSlotGrantDrop{}
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		snapshot, deltas, err := loadRecordParts(ctx, tx, replyID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			assembled, err := mergeRecord(snapshot, deltas, nil)
			if err != nil {
				return fmt.Errorf("wsmeta: agent record %s: %w", replyID, err)
			}
			m, err := object(assembled)
			if err != nil {
				return fmt.Errorf("wsmeta: agent record %s: %w", replyID, err)
			}
			remaining, held, err := curlSlotGrantsWithout(m, slot)
			if err != nil {
				return fmt.Errorf("wsmeta: agent record %s: %w", replyID, err)
			}
			if held {
				value := json.RawMessage(`null`)
				if remaining != nil {
					if value, err = json.Marshal(remaining); err != nil {
						return err
					}
				}
				patch, err := json.Marshal(map[string]json.RawMessage{curlSlotGrantsMember: value})
				if err != nil {
					return err
				}
				if err := s.compactRecord(ctx, tx, replyID, patch); err != nil {
					return err
				}
				out.Common, out.Remaining = true, remaining
			}
		}
		var private []byte
		err = tx.QueryRowContext(driverCtx(ctx), `SELECT record_json FROM durable_agent_records WHERE reply_id = ?`, replyID).Scan(&private)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		m, err := object(private)
		if err != nil {
			return fmt.Errorf("wsmeta: durable agent record %s: %w", replyID, err)
		}
		remaining, held, err := curlSlotGrantsWithout(m, slot)
		if err != nil {
			return fmt.Errorf("wsmeta: durable agent record %s: %w", replyID, err)
		}
		if !held {
			return nil
		}
		if remaining == nil {
			delete(m, curlSlotGrantsMember)
		} else if m[curlSlotGrantsMember], err = json.Marshal(remaining); err != nil {
			return err
		}
		rewritten, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `UPDATE durable_agent_records SET record_json = ? WHERE reply_id = ?`, rewritten, replyID); err != nil {
			return err
		}
		out.Durable = true
		return nil
	})
	if err != nil {
		return CurlSlotGrantDrop{}, err
	}
	return out, nil
}
