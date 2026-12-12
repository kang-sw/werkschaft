package wswhiteboard

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
)

const boardEntrySelect = `SELECT e.entry_json,p.body FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id`

type boardEntryLookup struct {
	generation int
	maxID      int
	state      *State
	cached     map[string]EntryTarget
	seen       map[string]bool
}

// findEntryInState locates an immutable entry by its durable eN ID using binary
// search over each topic's strictly ascending entry sequence.
func findEntryInState(state *State, id string) (EntryTarget, bool) {
	if state == nil {
		return EntryTarget{}, false
	}
	seq := folderNumber(id, "e")
	if seq <= 0 || seq > state.EntrySeq {
		return EntryTarget{}, false
	}
	for _, doc := range state.Topics {
		n := len(doc.Entries)
		if n == 0 {
			continue
		}
		if folderNumber(doc.Entries[0].ID, "e") > seq || folderNumber(doc.Entries[n-1].ID, "e") < seq {
			continue
		}
		idx := sort.Search(n, func(i int) bool {
			return folderNumber(doc.Entries[i].ID, "e") >= seq
		})
		if idx < n && doc.Entries[idx].ID == id {
			return EntryTarget{doc.Name, doc.Entries[idx]}, true
		}
	}
	return EntryTarget{}, false
}

func (b *BoardDB) generationLookupLocked() EntryLookup {
	if b.entryLookup == nil || b.entryLookup.generation != b.generation {
		lookup := &boardEntryLookup{generation: b.generation, maxID: b.state.EntrySeq, cached: map[string]EntryTarget{}, seen: map[string]bool{}}
		if b.full {
			lookup.state = b.state
		}
		b.entryLookup = lookup
	}
	lookup := b.entryLookup
	return func(ids []string) map[string]EntryTarget {
		b.mu.Lock()
		defer b.mu.Unlock()
		out := make(map[string]EntryTarget, len(ids))
		for _, id := range ids {
			if folderNumber(id, "e") > lookup.maxID {
				continue
			}
			if lookup.state != nil {
				if target, ok := findEntryInState(lookup.state, id); ok {
					out[id] = target
				}
			} else {
				if !lookup.seen[id] && !b.closed && b.generation == lookup.generation {
					target, ok, err := b.lookupEntryLocked(id)
					if err != nil {
						b.logf("whiteboard entry lookup %s: %v", id, err)
						continue
					}
					lookup.seen[id] = true
					if ok {
						lookup.cached[id] = target
					}
				}
				if target, ok := lookup.cached[id]; ok {
					out[id] = target
				}
			}
		}
		return out
	}
}

// LookupEntries resolves durable entry IDs with generation-local point caches.
// Returned payloads are immutable, like DisplayProjection's selected entries.
func (b *BoardDB) LookupEntries(ids []string) map[string]EntryTarget {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	lookup := b.generationLookupLocked()
	b.mu.Unlock()
	return lookup(ids)
}

func (b *BoardDB) lookupEntryLocked(id string) (EntryTarget, bool, error) {
	if b.full {
		target, ok := findEntryInState(b.state, id)
		return target, ok, nil
	}
	if b.entryLookup != nil && b.entryLookup.generation == b.generation && b.entryLookup.seen[id] {
		target, ok := b.entryLookup.cached[id]
		return target, ok, nil
	}
	var data []byte
	var body sql.NullString
	var topic string
	err := b.db.QueryRow(`SELECT e.entry_json,p.body,t.topic_key FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id JOIN topics t ON t.topic_dir=e.topic_dir WHERE e.entry_id=?`, id).Scan(&data, &body, &topic)
	n := 0
	if err == nil {
		n = 1
	}
	b.observeRows("entry-point-read", n)
	if errors.Is(err, sql.ErrNoRows) {
		return EntryTarget{}, false, nil
	}
	if err != nil {
		return EntryTarget{}, false, err
	}
	entry, err := decodeBoardEntry(data, body)
	if err != nil {
		return EntryTarget{}, false, err
	}
	target := EntryTarget{topic, entry}
	if b.entryLookup != nil && b.entryLookup.generation == b.generation {
		b.entryLookup.seen[id], b.entryLookup.cached[id] = true, target
	}
	return target, true, nil
}

func decodeBoardEntry(data []byte, panel sql.NullString) (Entry, error) {
	var entry Entry
	if err := json.Unmarshal(data, &entry); err != nil {
		return entry, err
	}
	if entry.Kind == EntryPanel {
		if !panel.Valid {
			return entry, fmt.Errorf("whiteboard board DB panel %s: body missing", entry.ID)
		}
		entry.Text = panel.String
	}
	return entry, nil
}

func (b *BoardDB) queryEntriesLocked(stage, query string, args ...any) ([]Entry, error) {
	rows, err := b.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []Entry
	decoded := 0
	defer func() { b.observeRows(stage, decoded) }()
	for rows.Next() {
		var data []byte
		var panel sql.NullString
		if err := rows.Scan(&data, &panel); err != nil {
			return nil, err
		}
		entry, err := decodeBoardEntry(data, panel)
		if err != nil {
			return nil, err
		}
		decoded++
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// TopicEntryRange uses exclusive durable eN bounds (zero means unbounded).
// newest takes the limit rows nearest before; otherwise rows nearest after.
// Output is always chronological. A nonpositive limit returns no entries.
func (b *BoardDB) TopicEntryRange(topic string, after, before, limit int, newest bool) ([]Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.topicEntryRangeLocked(topic, after, before, limit, newest)
}
func (b *BoardDB) topicEntryRangeLocked(topic string, after, before, limit int, newest bool) ([]Entry, error) {
	if b.closed {
		return nil, fmt.Errorf("whiteboard board DB is closed")
	}
	if limit <= 0 {
		return nil, nil
	}
	// Count raw seek calls in both storage modes without treating resident
	// copies as SQLite row decodes.
	b.observe("entry-range-read")
	if b.full {
		var entries []Entry
		if doc := folderDoc(b.state, topic); doc != nil {
			lo, hi := memoryEntryBounds(doc.Entries, after, before)
			if newest {
				lo = max(lo, hi-limit)
			} else {
				hi = min(hi, lo+limit)
			}
			if hi > lo {
				entries = slices.Clone(doc.Entries[lo:hi])
			}
		}
		return entries, nil
	}
	dir, ok := b.topicDirs[topic]
	if !ok {
		return nil, nil
	}
	query, args := topicEntryBounds(dir, after, before)
	order := " ASC"
	if newest {
		order = " DESC"
	}
	args = append(args, limit)
	entries, err := b.queryEntriesLocked("entry-range-read", boardEntrySelect+query+" ORDER BY e.entry_seq"+order+" LIMIT ?", args...)
	if newest {
		slices.Reverse(entries)
	}
	return entries, err
}

func topicEntryBounds(dir string, after, before int) (string, []any) {
	query, args := " WHERE e.topic_dir=?", []any{dir}
	if after != 0 {
		query += " AND e.entry_seq>?"
		args = append(args, after)
	}
	if before != 0 {
		query += " AND e.entry_seq<?"
		args = append(args, before)
	}
	return query, args
}

// CountTopicEntries counts raw entries inside the same exclusive bounds.
func (b *BoardDB) CountTopicEntries(topic string, after, before int) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.full {
		if doc := folderDoc(b.state, topic); doc != nil {
			lo, hi := memoryEntryBounds(doc.Entries, after, before)
			return hi - lo, nil
		}
		return 0, nil
	}
	dir, ok := b.topicDirs[topic]
	if !ok {
		return 0, nil
	}
	bounds, args := topicEntryBounds(dir, after, before)
	var n int
	err := b.db.QueryRow("SELECT COUNT(*) FROM entries e"+bounds, args...).Scan(&n)
	return n, err
}

// TopicEntries loads one topic's complete history, preserving partial mode for
// every other topic. Returned entries and nested payloads are immutable.
func (b *BoardDB) TopicEntries(topic string) ([]Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.full {
		if doc := folderDoc(b.state, topic); doc != nil {
			return slices.Clone(doc.Entries), nil
		}
		return nil, nil
	}
	dir, ok := b.topicDirs[topic]
	if !ok {
		return nil, nil
	}
	return b.queryEntriesLocked("topic-entries-read", boardEntrySelect+" WHERE e.topic_dir=? ORDER BY e.entry_seq", dir)
}

// TopicMetadata returns owned board metadata with no topic entry payloads.
// It allows history consumers to combine TopicEntries or TopicEntryRange with
// the requested topics without taking a complete Snapshot.
func (b *BoardDB) TopicMetadata() (*State, uint64, []int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == nil {
		return nil, uint64(b.generation), nil
	}
	meta := boardMetadata(b.state)
	return &meta, uint64(b.generation), b.heldIDsLocked()
}

func memoryEntryBounds(entries []Entry, after, before int) (int, int) {
	lo, hi := 0, len(entries)
	if after != 0 {
		lo = sort.Search(len(entries), func(i int) bool { return folderNumber(entries[i].ID, "e") > after })
	}
	if before != 0 {
		hi = sort.Search(len(entries), func(i int) bool { return folderNumber(entries[i].ID, "e") >= before })
	}
	return min(lo, hi), hi
}
