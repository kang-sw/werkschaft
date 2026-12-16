package wswhiteboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type boardSearchEntry struct {
	entry  Entry
	data   []byte
	body   sql.NullString
	seq    int
	hidden bool
	embed  string
}

// Board-owned committed entries are immutable. Drop unneeded reference fields;
// retain notice evidence because both receipt and revision visibility use it.
func boardSearchResident(e Entry) boardSearchEntry {
	e.Inputs, e.TopicState, e.AgentEvent, e.TopicRelation, e.WaitingOn, e.UnblockedReceipt = nil, nil, nil, nil, nil, nil
	e.unknown, e.Mockup = nil, nil
	return boardSearchEntry{entry: e, seq: folderNumber(e.ID, "e")}
}

func boardSearchEntryBytes(e Entry) int {
	return len(e.Text) + len(e.Recap) + len(e.ID) + len(e.PanelID) + len(e.PanelName) + len(e.At) + len(e.Kind) + len(e.Role) + len(e.About) + len(e.TopicState) + len(e.BoardNotice) + len(e.AgentEvent) + len(e.TopicRelation) + len(e.WaitingOn) + len(e.UnblockedReceipt) + len(e.Inputs)
}

func boardSearchResidentAt(entries []Entry, seq int) (Entry, bool) {
	_, i := memoryEntryBounds(entries, 0, seq)
	if i < len(entries) && folderNumber(entries[i].ID, "e") == seq {
		return entries[i], true
	}
	return Entry{}, false
}

func (b *BoardDB) boardSearchEntriesLocked(ctx context.Context, topicIndex, before int) ([]boardSearchEntry, error) {
	doc := &b.state.Topics[topicIndex]
	var resident []Entry
	if b.full {
		resident = doc.Entries
	} else if b.display != nil {
		if s := b.display.Topics[doc.Name]; s != nil {
			resident = s.Entries
		}
	}
	decorate := func(row *boardSearchEntry, id string) {
		if b.display != nil {
			if s := b.display.Topics[doc.Name]; s != nil {
				row.hidden = s.Facts.Stream.Replies[id].Paired
				row.embed = s.Facts.Stream.Embeds[id]
			}
		}
	}
	var out []boardSearchEntry
	size := 0
	if b.full {
		_, hi := memoryEntryBounds(resident, 0, before)
		for i := hi - 1; i >= 0 && len(out) < boardSearchBatchRecords; i-- {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			e := resident[i]
			n := boardSearchEntryBytes(e)
			if len(out) > 0 && size+n > boardSearchBatchBytes {
				break
			}
			row := boardSearchResident(e)
			decorate(&row, e.ID)
			out = append(out, row)
			size += n
			if size >= boardSearchBatchBytes {
				break
			}
		}
		return out, nil
	}
	// Read only identities first. A summary contains sparse older anchors as well
	// as a tail; neither numeric adjacency nor a held ID proves a gap is resident.
	// Fixed-size keyset preflights avoid a separate query for each sparse anchor.
	query := "SELECT entry_seq FROM entries WHERE topic_dir=?"
	args := []any{b.topicDirs[doc.Name]}
	if before > 0 {
		query += " AND entry_seq<?"
		args = append(args, before)
	}
	rows, err := b.db.Query(query+" ORDER BY entry_seq DESC LIMIT 64", args...)
	if err != nil {
		return nil, err
	}
	var candidates []boardSearchEntry
	cold := []any{}
	for rows.Next() {
		if err = ctx.Err(); err != nil {
			break
		}
		var seq int
		if err = rows.Scan(&seq); err != nil {
			break
		}
		row := boardSearchEntry{seq: seq}
		if e, ok := boardSearchResidentAt(resident, seq); ok {
			row = boardSearchResident(e)
		} else {
			cold = append(cold, seq)
		}
		candidates = append(candidates, row)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	// Never ask SQLite to measure or materialize a resident panel's large body.
	// Only missing rows participate in the length and payload queries.
	// octet_length reads stored byte counts without materializing overflow bodies
	// for candidates that the byte budget will leave to a later batch.
	lengths := map[int]int{}
	placeholders := func(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
	if len(cold) > 0 {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		rows, err = b.db.Query("SELECT e.entry_seq,octet_length(e.entry_json)+coalesce(octet_length(p.body),0) FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id WHERE e.entry_seq IN ("+placeholders(len(cold))+")", cold...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			if err = ctx.Err(); err != nil {
				break
			}
			var seq, n int
			if err = rows.Scan(&seq, &n); err != nil {
				break
			}
			lengths[seq] = n
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
	}
	cold = cold[:0]
	for _, row := range candidates {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		n := boardSearchEntryBytes(row.entry)
		if row.entry.ID == "" {
			var ok bool
			n, ok = lengths[row.seq]
			if !ok {
				return nil, sql.ErrNoRows
			}
		}
		if len(out) > 0 && size+n > boardSearchBatchBytes {
			break
		}
		if row.entry.ID == "" {
			cold = append(cold, row.seq)
		} else {
			decorate(&row, row.entry.ID)
		}
		out = append(out, row)
		size += n
		if size >= boardSearchBatchBytes {
			break
		}
	}
	if len(cold) == 0 {
		return out, nil
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	// Fetch each cold body once. No substring rereads, second connection, or
	// request context passed into modernc (interrupting it poisons the held DB).
	rows, err = b.db.Query("SELECT e.entry_seq,e.entry_id,e.entry_json,p.body FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id WHERE e.entry_seq IN ("+placeholders(len(cold))+") ORDER BY e.entry_seq DESC", cold...)
	if err != nil {
		return nil, err
	}
	at := 0
	for rows.Next() {
		if err = ctx.Err(); err != nil {
			break
		}
		var row boardSearchEntry
		var id string
		if err = rows.Scan(&row.seq, &id, &row.data, &row.body); err != nil {
			break
		}
		decorate(&row, id)
		for at < len(out) && out[at].seq != row.seq {
			at++
		}
		if at == len(out) {
			err = sql.ErrNoRows
			break
		}
		out[at] = row
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return nil, err
	}
	for _, row := range out {
		if row.entry.ID == "" && row.data == nil {
			return nil, sql.ErrNoRows
		}
	}
	return out, nil
}

func (row boardSearchEntry) decode() (Entry, error) {
	if row.data != nil {
		// Search reads immutable source but never round-trips it. Avoid Entry's
		// retention decoder (and its second full unknown-field unmarshal).
		// Keep ItemID, Text and BoardNotice for all renderableEntry filters.
		var projected struct {
			ID          string          `json:"id"`
			Kind        string          `json:"kind"`
			PanelID     string          `json:"panel_id"`
			ItemID      int             `json:"item_id"`
			Recap       string          `json:"recap"`
			Text        string          `json:"text"`
			At          string          `json:"at"`
			BoardNotice json.RawMessage `json:"board_notice"`
		}
		if err := json.Unmarshal(row.data, &projected); err != nil {
			return Entry{}, err
		}
		e := Entry{ID: projected.ID, Kind: projected.Kind, PanelID: projected.PanelID, ItemID: projected.ItemID, Recap: projected.Recap, Text: projected.Text, At: projected.At, BoardNotice: projected.BoardNotice}
		if e.Kind == EntryPanel {
			if !row.body.Valid {
				return e, fmt.Errorf("whiteboard board DB panel %s: body missing", e.ID)
			}
			e.Text = row.body.String
		}
		return e, nil
	}
	return row.entry, nil
}

// Each paired reply occupies one separate extraction batch. Search only its
// owning topic, and prefer the already-resident full or display selection.
func (b *BoardDB) boardSearchReplyLocked(topicIndex int, id string) (boardSearchEntry, error) {
	doc := &b.state.Topics[topicIndex]
	resident := doc.Entries
	if !b.full && b.display != nil {
		if s := b.display.Topics[doc.Name]; s != nil {
			resident = s.Entries
		}
	}
	if e, ok := boardSearchResidentAt(resident, folderNumber(id, "e")); ok {
		return boardSearchResident(e), nil
	}
	if b.full {
		return boardSearchEntry{}, sql.ErrNoRows
	}
	var row boardSearchEntry
	err := b.db.QueryRow(boardEntrySelect+" WHERE e.entry_id=? AND e.topic_dir=?", id, b.topicDirs[doc.Name]).Scan(&row.data, &row.body)
	return row, err
}
