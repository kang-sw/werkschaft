package wswhiteboard

import (
	"context"
	"database/sql"
)

type boardSearchEntry struct {
	entry  Entry
	data   []byte
	body   sql.NullString
	seq    int
	hidden bool
	embed  string
}

func (b *BoardDB) boardSearchEntriesLocked(ctx context.Context, topicIndex, before int) ([]boardSearchEntry, error) {
	doc := &b.state.Topics[topicIndex]
	var out []boardSearchEntry
	size := 0
	decorate := func(row *boardSearchEntry, id string) {
		if b.display == nil {
			return
		}
		if s := b.display.Topics[doc.Name]; s != nil {
			row.hidden = s.Facts.Stream.Replies[id].Paired
			row.embed = s.Facts.Stream.Embeds[id]
		}
	}
	if b.full {
		_, hi := memoryEntryBounds(doc.Entries, 0, before)
		for i := hi - 1; i >= 0 && len(out) < boardSearchBatchRecords; i-- {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			e := doc.Entries[i]
			n := len(e.Text) + len(e.Recap) + len(e.ID) + len(e.PanelID) + len(e.PanelName) + len(e.At) + len(e.Kind) + len(e.Role) + len(e.About) + len(e.TopicState) + len(e.BoardNotice) + len(e.AgentEvent) + len(e.TopicRelation) + len(e.WaitingOn) + len(e.UnblockedReceipt) + len(e.Inputs)
			if len(out) > 0 && size+n > boardSearchBatchBytes {
				break
			}
			// Only immutable scalar fields used by the reader leave the ownership lock.
			e.Inputs, e.TopicState, e.BoardNotice, e.AgentEvent, e.TopicRelation, e.WaitingOn, e.UnblockedReceipt = nil, nil, nil, nil, nil, nil, nil
			// renderableEntry needs the small revision-marker evidence.
			e.BoardNotice = doc.Entries[i].BoardNotice
			e.unknown, e.Mockup = nil, nil
			row := boardSearchEntry{entry: e, seq: folderNumber(e.ID, "e")}
			decorate(&row, e.ID)
			out = append(out, row)
			size += n
			if size >= boardSearchBatchBytes {
				break
			}
		}
		return out, nil
	}
	// Measure lengths before fetching bodies. No substring rereads, no second
	// connection, and an oversized record is fetched alone. The request context
	// never reaches the SQLite driver: cancelling modernc queries can poison the
	// shared exclusive handle. Cancellation is checked between bounded steps.
	query := "SELECT e.entry_seq,length(e.entry_json)+coalesce(length(CAST(p.body AS BLOB)),0) FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id WHERE e.topic_dir=?"
	args := []any{b.topicDirs[doc.Name]}
	if before > 0 {
		query += " AND e.entry_seq<?"
		args = append(args, before)
	}
	rows, err := b.db.Query(query+" ORDER BY e.entry_seq DESC LIMIT 64", args...)
	if err != nil {
		return nil, err
	}
	low, high := 0, 0
	count := 0
	for rows.Next() {
		if err = ctx.Err(); err != nil {
			break
		}
		var seq, n int
		if err = rows.Scan(&seq, &n); err != nil {
			break
		}
		if count > 0 && size+n > boardSearchBatchBytes {
			break
		}
		if high == 0 {
			high = seq
		}
		low = seq
		count++
		size += n
		if size >= boardSearchBatchBytes {
			break
		}
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr := rows.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if count == 0 {
		return nil, nil
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	rows, err = b.db.Query("SELECT e.entry_seq,e.entry_id,e.entry_json,p.body FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id WHERE e.topic_dir=? AND e.entry_seq>=? AND e.entry_seq<=? ORDER BY e.entry_seq DESC", b.topicDirs[doc.Name], low, high)
	if err != nil {
		return nil, err
	}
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
		out = append(out, row)
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr = rows.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return out, nil
}

func (row boardSearchEntry) decode() (Entry, error) {
	if row.data != nil {
		return decodeBoardEntry(row.data, row.body)
	}
	return row.entry, nil
}

// Each paired reply occupies one separate extraction batch.
func (b *BoardDB) boardSearchReplyLocked(id string) (boardSearchEntry, error) {
	if b.full {
		target, ok := findEntryInState(b.state, id)
		if ok {
			return boardSearchEntry{entry: Entry{ID: target.Entry.ID, Text: target.Entry.Text}}, nil
		}
		return boardSearchEntry{}, sql.ErrNoRows
	}
	var row boardSearchEntry
	err := b.db.QueryRow(boardEntrySelect+" WHERE e.entry_id=?", id).Scan(&row.data, &row.body)
	return row, err
}
