// Board database mockup-bundle retention.
package wswhiteboard

// mockup_bundles is the only board table that is pruned. entries and panels
// stay append-only and immutable: a pruned bundle leaves its panel entry (and
// its Mockup digest) in place, the page renders the "Mockup snapshot
// unavailable" fallback with the panel text, and the mockup route answers 404.
// Pruning runs only from idle maintenance (backgroundCheckpoint) or an explicit
// PruneMockups call; Update, Snapshot and the mockup read never prune, so no
// GC file I/O joins an interactive call. Each batch is one short transaction
// under b.mu and the lock is released between batches.

import (
	"encoding/json"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// MockupKeepPerPanel is how many newest bundles of one (topic, panel) are
	// kept regardless of age while the topic is open.
	MockupKeepPerPanel = 2
	// MockupSupersededMaxAge is how old a superseded open-topic bundle must be
	// before it is pruned.
	MockupSupersededMaxAge = 7 * 24 * time.Hour
	// MockupClosedMaxAge is how long after a topic's close its bundles stay.
	MockupClosedMaxAge = 14 * 24 * time.Hour
	// BoardDBBudgetBytes is the default per-board SQLite budget. Its env
	// override exists for tests and tuning.
	BoardDBBudgetBytes int64 = 256 << 20
	// BoardDBBudgetEnv overrides BoardDBBudgetBytes (a positive byte count).
	BoardDBBudgetEnv = "WS_WHITEBOARD_BOARD_BUDGET_BYTES"

	// mockupPruneBatch bounds the rows one transaction deletes, so b.mu is
	// never held for a long prune.
	mockupPruneBatch = 8
)

func (b *BoardDB) nowLocked() time.Time {
	if b.opts.Now != nil {
		return b.opts.Now()
	}
	return time.Now()
}

func (b *BoardDB) budgetBytes() int64 {
	if b.opts.MockupBudgetBytes > 0 {
		return b.opts.MockupBudgetBytes
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(BoardDBBudgetEnv)), 10, 64); err == nil && v > 0 {
		return v
	}
	return BoardDBBudgetBytes
}

type mockupCandidate struct {
	id       string
	at       time.Time
	closedAt time.Time
	size     int64
	closed   bool
	rank     int // 0 is the newest bundle of its (topic, panel)
}

// liveBytesLocked is the board file's live size: allocated pages less free
// pages. Deleted bundle pages return to the free list and are reused by later
// writes, so the file itself does not grow past the budget.
func (b *BoardDB) liveBytesLocked() (int64, error) {
	var pages, free, size int64
	if err := b.db.QueryRow(`PRAGMA page_count`).Scan(&pages); err != nil {
		return 0, err
	}
	if err := b.db.QueryRow(`PRAGMA freelist_count`).Scan(&free); err != nil {
		return 0, err
	}
	if err := b.db.QueryRow(`PRAGMA page_size`).Scan(&size); err != nil {
		return 0, err
	}
	return (pages - free) * size, nil
}

// topicClosedAt is when topic was last closed: the latest "Topic closed."
// event, else its newest entry (a board imported without the event).
func topicClosedAt(doc *TopicDoc) time.Time {
	var fallback time.Time
	for i := len(doc.Entries) - 1; i >= 0; i-- {
		e := doc.Entries[i]
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			continue
		}
		if fallback.IsZero() {
			fallback = at
		}
		if e.Kind == EntrySystem && strings.HasPrefix(e.Text, "Topic closed") {
			return at
		}
	}
	return fallback
}

// topicClosedAtDBLocked finds the close timestamp of a closed topic from SQLite
// without hydrating the entire board into memory.
func (b *BoardDB) topicClosedAtDBLocked(topicDir string) (time.Time, error) {
	rows, err := b.db.Query(`SELECT entry_json FROM entries WHERE topic_dir=? AND entry_json LIKE '%"kind":"system"%' ORDER BY entry_seq DESC`, topicDir)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return time.Time{}, err
		}
		var e Entry
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if e.Kind == EntrySystem && strings.HasPrefix(e.Text, "Topic closed") {
			if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
				return at, nil
			}
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, err
	}
	// Fallback: latest entry with a parseable timestamp.
	frows, err := b.db.Query(`SELECT entry_json FROM entries WHERE topic_dir=? ORDER BY entry_seq DESC LIMIT 8`, topicDir)
	if err != nil {
		return time.Time{}, err
	}
	defer frows.Close()
	for frows.Next() {
		var raw []byte
		if err := frows.Scan(&raw); err != nil {
			return time.Time{}, err
		}
		var e Entry
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
			return at, nil
		}
	}
	return time.Time{}, frows.Err()
}

// mockupVictimsLocked lists, in prune order, the bundles retention removes now:
// closed topics past MockupClosedMaxAge, then open-topic superseded bundles past
// MockupSupersededMaxAge, then - only while the board is over its budget - the
// oldest closed-topic bundles, then the oldest superseded open-topic bundles.
// The newest bundle of an open panel is never a victim.
func (b *BoardDB) mockupVictimsLocked(now time.Time) ([]string, error) {
	if len(b.mockups) == 0 || b.state == nil {
		return nil, nil
	}
	var cands []*mockupCandidate
	if b.full {
		for _, key := range folderKeys(b.state) {
			doc := folderDoc(b.state, key)
			if doc == nil || b.topicDirs[key] == "" {
				continue
			}
			closed := slices.Contains(b.state.ClosedTopics, key)
			var closedAt time.Time
			if closed {
				closedAt = topicClosedAt(doc)
			}
			byPanel := map[string][]*mockupCandidate{}
			for _, e := range doc.Entries {
				if e.Kind != EntryPanel || e.Mockup == nil {
					continue
				}
				if _, ok := b.mockups[e.ID]; !ok {
					continue
				}
				at, err := time.Parse(time.RFC3339Nano, e.At)
				if err != nil {
					at = now // an unreadable stamp is never old
				}
				c := &mockupCandidate{id: e.ID, at: at, closed: closed, closedAt: closedAt, size: b.mockupSizes[e.ID]}
				byPanel[e.PanelID] = append(byPanel[e.PanelID], c)
				cands = append(cands, c)
			}
			for _, list := range byPanel {
				// Entry order is append order, so the last one is the newest.
				for i := range list {
					list[len(list)-1-i].rank = i
				}
			}
		}
	} else {
		// Query only the mockup bundle entries (without panel bodies) so idle
		// mockup GC never hydrates full board history into RAM on cold boards.
		rows, err := b.db.Query(`SELECT e.entry_json, t.topic_key, e.topic_dir FROM mockup_bundles m JOIN entries e ON e.entry_id=m.entry_id JOIN topics t ON t.topic_dir=e.topic_dir ORDER BY e.entry_seq`)
		if err != nil {
			return nil, err
		}
		type topicMockupRow struct {
			entry    Entry
			topicKey string
			topicDir string
		}
		var fetched []topicMockupRow
		for rows.Next() {
			var raw []byte
			var topicKey, topicDir string
			if err := rows.Scan(&raw, &topicKey, &topicDir); err != nil {
				rows.Close()
				return nil, err
			}
			var e Entry
			if err := json.Unmarshal(raw, &e); err != nil {
				continue
			}
			fetched = append(fetched, topicMockupRow{entry: e, topicKey: topicKey, topicDir: topicDir})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		closedAtCache := map[string]time.Time{}
		byTopicPanel := map[string]map[string][]*mockupCandidate{}
		for _, r := range fetched {
			e := r.entry
			if e.Kind != EntryPanel || e.Mockup == nil || b.topicDirs[r.topicKey] == "" {
				continue
			}
			if _, ok := b.mockups[e.ID]; !ok {
				continue
			}
			closed := slices.Contains(b.state.ClosedTopics, r.topicKey)
			var closedAt time.Time
			if closed {
				var ok bool
				if closedAt, ok = closedAtCache[r.topicDir]; !ok {
					var err error
					closedAt, err = b.topicClosedAtDBLocked(r.topicDir)
					if err != nil {
						return nil, err
					}
					closedAtCache[r.topicDir] = closedAt
				}
			}
			at, err := time.Parse(time.RFC3339Nano, e.At)
			if err != nil {
				at = now
			}
			c := &mockupCandidate{id: e.ID, at: at, closed: closed, closedAt: closedAt, size: b.mockupSizes[e.ID]}
			panels := byTopicPanel[r.topicKey]
			if panels == nil {
				panels = map[string][]*mockupCandidate{}
				byTopicPanel[r.topicKey] = panels
			}
			panels[e.PanelID] = append(panels[e.PanelID], c)
			cands = append(cands, c)
		}
		for _, panels := range byTopicPanel {
			for _, list := range panels {
				for i := range list {
					list[len(list)-1-i].rank = i
				}
			}
		}
	}
	chosen := map[string]bool{}
	var closedExpired, supersededExpired []*mockupCandidate
	for _, c := range cands {
		switch {
		case c.closed:
			if !c.closedAt.IsZero() && now.Sub(c.closedAt) > MockupClosedMaxAge {
				closedExpired = append(closedExpired, c)
			}
		case c.rank >= MockupKeepPerPanel && now.Sub(c.at) > MockupSupersededMaxAge:
			supersededExpired = append(supersededExpired, c)
		}
	}
	byAge := func(list []*mockupCandidate) {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.Before(list[j].at)
			}
			return list[i].id < list[j].id
		})
	}
	var out []string
	var freed int64
	take := func(list []*mockupCandidate) {
		byAge(list)
		for _, c := range list {
			if !chosen[c.id] {
				chosen[c.id] = true
				out = append(out, c.id)
				freed += c.size
			}
		}
	}
	take(closedExpired)
	take(supersededExpired)

	live, err := b.liveBytesLocked()
	if err != nil {
		return nil, err
	}
	excess := live - freed - b.budgetBytes()
	if excess <= 0 {
		return out, nil
	}
	var closedRest, supersededRest []*mockupCandidate
	for _, c := range cands {
		if chosen[c.id] {
			continue
		}
		if c.closed {
			closedRest = append(closedRest, c)
		} else if c.rank >= 1 {
			supersededRest = append(supersededRest, c)
		}
	}
	byAge(closedRest)
	byAge(supersededRest)
	for _, list := range [][]*mockupCandidate{closedRest, supersededRest} {
		for _, c := range list {
			if excess <= 0 {
				return out, nil
			}
			chosen[c.id] = true
			out = append(out, c.id)
			excess -= c.size
		}
	}
	return out, nil
}

// PruneMockups applies the mockup_bundles retention policy and returns how
// many bundles it removed. It is for tests and explicit callers; interactive
// calls never reach it. entries and panels rows are never touched.
func (b *BoardDB) PruneMockups() (int, error) { return b.pruneMockups(false) }

// pruneMockups is PruneMockups. With checkIdle (idle maintenance), a pending
// idle deadline - an interactive update armed it after the pass began - stops
// the pass at the next batch boundary instead of contending on b.mu. The update
// that moved the deadline also armed the idle timer, so the remaining victims
// are taken by the next idle pass.
func (b *BoardDB) pruneMockups(checkIdle bool) (int, error) {
	total := 0
	var runErr error
	yielded := false
	for {
		n, interrupted, err := b.pruneMockupBatch(checkIdle)
		total += n
		if err != nil {
			runErr = err
			break
		}
		if interrupted {
			yielded = true
			break
		}
		if n == 0 {
			break
		}
	}
	if total == 0 {
		return 0, runErr
	}
	b.mu.Lock()
	if !b.closed && !yielded && !(checkIdle && time.Now().Before(b.checkpointDue)) {
		// Free pages are reused by later bundles; the checkpoint only folds the
		// WAL, so it never rewrites the database file.
		if _, err := b.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`); err != nil && runErr == nil {
			runErr = err
		}
	}
	notify := b.opts.OnMockupPrune
	dir := b.dir
	b.mu.Unlock()
	if notify != nil {
		notify(dir)
	}
	return total, runErr
}

// pruneMockupBatch removes at most mockupPruneBatch victims in one short
// transaction. interrupted is true when checkIdle found the board active again
// before it began.
func (b *BoardDB) pruneMockupBatch(checkIdle bool) (n int, interrupted bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, false, nil
	}
	if checkIdle && time.Now().Before(b.checkpointDue) {
		return 0, true, nil
	}
	victims, err := b.mockupVictimsLocked(b.nowLocked())
	if err != nil || len(victims) == 0 {
		return 0, false, err
	}
	if len(victims) > mockupPruneBatch {
		victims = victims[:mockupPruneBatch]
	}
	tx, err := b.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	for _, id := range victims {
		if _, err := tx.Exec(`DELETE FROM mockup_bundles WHERE entry_id=?`, id); err != nil {
			return 0, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	for _, id := range victims {
		delete(b.mockups, id)
		delete(b.mockupRoots, id)
		delete(b.mockupSizes, id)
	}
	if b.opts.Observe != nil {
		b.opts.Observe("mockup-prune")
	}
	return len(victims), false, nil
}
