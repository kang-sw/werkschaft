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

// mockupEntrySource visits entries newest first, stopping when visit returns
// false. Cold reads stream entry metadata only; panel bodies stay on disk.
type mockupEntrySource func(bundlesOnly bool, visit func(Entry) bool) error

// mockupEntriesLocked serves hydrated history only. Cold selection is batched.
func (b *BoardDB) mockupEntriesLocked(key string) mockupEntrySource {
	return func(bundlesOnly bool, visit func(Entry) bool) error {
		if b.full {
			if doc := folderDoc(b.state, key); doc != nil {
				for i := len(doc.Entries) - 1; i >= 0; i-- {
					e := doc.Entries[i]
					if bundlesOnly {
						if _, ok := b.mockups[e.ID]; !ok {
							continue
						}
					}
					if !visit(e) {
						break
					}
				}
			}
			return nil
		}
		return nil

	}
}

// topicClosedAt uses the latest valid close event in append order, falling
// back to the newest parseable entry for imported topics without that event.
func topicClosedAt(source mockupEntrySource) (time.Time, error) {
	var fallback, closedAt time.Time
	err := source(false, func(e Entry) bool {
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			return true
		}
		if fallback.IsZero() {
			fallback = at
		}
		if e.Kind == EntrySystem && strings.HasPrefix(e.Text, "Topic closed") {
			closedAt = at
			return false
		}
		return true
	})
	if closedAt.IsZero() {
		closedAt = fallback
	}
	return closedAt, err
}

// mockupCandidates uses the same timestamp and per-topic panel ranking rules
// for both sources. Only bundles still present participate in ranking.
func (b *BoardDB) mockupCandidates(source mockupEntrySource, closed bool, now time.Time) ([]*mockupCandidate, error) {
	var out []*mockupCandidate
	ranks := map[string]int{}
	err := source(true, func(e Entry) bool {
		if e.Kind != EntryPanel || e.Mockup == nil {
			return true
		}
		if _, ok := b.mockups[e.ID]; !ok {
			return true
		}
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			at = now // an unreadable stamp is never old
		}
		out = append(out, &mockupCandidate{id: e.ID, at: at, closed: closed, size: b.mockupSizes[e.ID], rank: ranks[e.PanelID]})
		ranks[e.PanelID]++
		return true
	})
	if err != nil {
		return nil, err
	}
	// Topics without remaining bundles need no historical close-time scan.
	if closed && len(out) > 0 {
		closedAt, err := topicClosedAt(source)
		if err != nil {
			return nil, err
		}
		for _, c := range out {
			c.closedAt = closedAt
		}
	}
	return out, err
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
	sources, err := b.mockupSourcesLocked()
	if err != nil {
		return nil, err
	}
	var cands []*mockupCandidate
	for _, key := range folderKeys(b.state) {
		if sources[key] == nil {
			continue
		}
		candidates, err := b.mockupCandidates(sources[key], slices.Contains(b.state.ClosedTopics, key), now)
		if err != nil {
			return nil, err
		}
		cands = append(cands, candidates...)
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

// mockupSourcesLocked uses two bulk queries regardless of historical topic
// count. Only topics with remaining bundles need close metadata, and no
// unrelated panel history is hydrated. The shared candidate rules still parse
// timestamps in Go, including imported malformed/pretty-printed entries.
func (b *BoardDB) mockupSourcesLocked() (map[string]mockupEntrySource, error) {
	sources := map[string]mockupEntrySource{}
	if b.full {
		for _, key := range folderKeys(b.state) {
			if b.topicDirs[key] != "" {
				sources[key] = b.mockupEntriesLocked(key)
			}
		}
		return sources, nil
	}
	if b.opts.Observe != nil {
		b.opts.Observe("mockup-bundles-query")
	}
	rows, err := b.db.Query(`SELECT e.topic_dir,e.entry_json FROM entries e JOIN mockup_bundles m ON m.entry_id=e.entry_id ORDER BY e.topic_dir,e.entry_seq DESC`)
	if err != nil {
		return nil, err
	}
	bundles := map[string][]Entry{}
	for rows.Next() {
		var dir string
		var raw []byte
		if err = rows.Scan(&dir, &raw); err != nil {
			break
		}
		var e Entry
		if json.Unmarshal(raw, &e) == nil {
			bundles[dir] = append(bundles[dir], e)
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return nil, err
	}
	var closedDirs []string
	for _, key := range b.state.ClosedTopics {
		if dir := b.topicDirs[key]; len(bundles[dir]) > 0 {
			closedDirs = append(closedDirs, dir)
		}
	}
	// Keep only the newest valid timestamp and latest valid close per topic,
	// rather than retaining closed history in memory.
	fallback, closed := map[string]Entry{}, map[string]Entry{}
	if len(closedDirs) > 0 {
		rawDirs, _ := json.Marshal(closedDirs)
		if b.opts.Observe != nil {
			b.opts.Observe("mockup-close-query")
		}
		rows, err = b.db.Query(`SELECT topic_dir,entry_json FROM entries WHERE topic_dir IN (SELECT value FROM json_each(?)) ORDER BY topic_dir,entry_seq DESC`, string(rawDirs))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var dir string
			var raw []byte
			if err = rows.Scan(&dir, &raw); err != nil {
				break
			}
			if _, ok := closed[dir]; ok {
				continue
			}
			var e Entry
			if json.Unmarshal(raw, &e) != nil {
				continue
			}
			if _, parseErr := time.Parse(time.RFC3339Nano, e.At); parseErr != nil {
				continue
			}
			if _, ok := fallback[dir]; !ok {
				fallback[dir] = Entry{At: e.At}
			}
			if e.Kind == EntrySystem && strings.HasPrefix(e.Text, "Topic closed") {
				closed[dir] = Entry{At: e.At}
			}
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	for _, key := range folderKeys(b.state) {
		dir := b.topicDirs[key]
		entries := bundles[dir]
		if len(entries) == 0 {
			continue
		}
		stamp, ok := closed[dir]
		if !ok {
			stamp = fallback[dir]
		}
		sources[key] = func(bundlesOnly bool, visit func(Entry) bool) error {
			if bundlesOnly {
				for _, e := range entries {
					if !visit(e) {
						break
					}
				}
			} else if stamp.At != "" {
				visit(stamp)
			}
			return nil
		}
	}
	return sources, nil
}
