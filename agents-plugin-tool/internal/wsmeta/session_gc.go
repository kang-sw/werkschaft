package wsmeta

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// SessionGCRecords reads common protection records and durable membership for
// at most 64 candidate IDs. Missing IDs are omitted. Holder cursors only overlay
// holder_seq, which GC does not use, so they are deliberately not loaded.
// Any error invalidates both results; callers must fail closed.
func (s *Store) SessionGCRecords(ctx context.Context, ids []string) (map[string]json.RawMessage, map[string]bool, error) {
	if len(ids) > 64 {
		return nil, nil, fmt.Errorf("wsmeta: session GC batch exceeds 64 IDs")
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		if err := validReplyID(id); err != nil {
			return nil, nil, err
		}
		args[i] = id
	}
	type parts struct {
		snapshot []byte
		deltas   [][]byte
	}
	var records map[string]*parts
	var durableIDs map[string]bool
	err := s.read(ctx, func(q querier) error {
		// A busy retry must discard every partial result of its previous attempt.
		records = make(map[string]*parts)
		durableIDs = make(map[string]bool)
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
		readRows := func(query string, scan func(scanner) error) error {
			rows, err := q.QueryContext(ctx, query, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				if err := scan(rows); err != nil {
					return err
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
			return rows.Close()
		}
		if err := readRows("SELECT reply_id, snapshot_json FROM agent_records WHERE reply_id IN "+in, func(row scanner) error {
			var id string
			p := &parts{}
			if err := row.Scan(&id, &p.snapshot); err != nil {
				return err
			}
			records[id] = p
			return nil
		}); err != nil {
			return err
		}
		if err := readRows("SELECT reply_id, patch_json FROM agent_record_deltas WHERE reply_id IN "+in+" ORDER BY reply_id, seq", func(row scanner) error {
			var id string
			var delta []byte
			if err := row.Scan(&id, &delta); err != nil {
				return err
			}
			if p := records[id]; p != nil {
				p.deltas = append(p.deltas, delta)
			}
			return nil
		}); err != nil {
			return err
		}
		return readRows("SELECT reply_id FROM durable_agent_records WHERE reply_id IN "+in, func(row scanner) error {
			var id string
			if err := row.Scan(&id); err != nil {
				return err
			}
			durableIDs[id] = true
			return nil
		})
	})
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]json.RawMessage, len(records))
	// Decode and merge after releasing the shared metadata connection lock.
	for id, p := range records {
		raw := p.snapshot
		if len(p.deltas) != 0 {
			raw, err = mergeRecord(p.snapshot, p.deltas, nil)
		} else {
			_, err = object(raw)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("wsmeta: session GC record %s: %w", id, err)
		}
		out[id] = raw
	}
	return out, durableIDs, nil
}
