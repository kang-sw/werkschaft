package wswhiteboard

import (
	"container/list"
	"database/sql"
	"slices"
	"sort"
	"strings"
)

// PanelPriorRequest identifies one panel revision whose immediately preceding
// immutable revision in the same (Topic, PanelID) stream should be resolved.
type PanelPriorRequest struct {
	Topic   string
	PanelID string
	EntryID string
}

// PanelPriorRevision is the resolved immediately preceding revision of a panel.
// HasPrior is false when no earlier revision exists (new panel), the topic is
// missing, or the request identity is invalid.
type PanelPriorRevision struct {
	EntryID  string
	Text     string
	HasPrior bool
	Mockup   bool
}

// PanelPriorLookup resolves a batch of panel prior-revision requests bound to
// a single projection generation. Implementations must be safe for concurrent
// calls.
type PanelPriorLookup func(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision

const (
	panelPriorCacheMaxEntries = 512
	panelPriorCacheMaxBytes   = 2 << 20
	panelPriorCacheOverhead   = 256
	// SQLite variable ceiling margin for panel_id IN (?,...).
	panelPriorMaxSQLParams = 500
)

type boardPanelPriorCacheEntry struct {
	key  PanelPriorRequest
	rev  PanelPriorRevision
	cost int
}

// boardPanelPriorLookup holds one board generation's bounded LRU cache for
// cold SQLite prior-revision lookups, or points directly at the immutable
// full-memory State once loaded. Every method requires b.mu.
type boardPanelPriorLookup struct {
	generation int
	state      *State
	maxEntries int
	maxBytes   int
	bytes      int
	ll         *list.List // front = most recently used
	items      map[PanelPriorRequest]*list.Element
}

func newBoardPanelPriorLookup(generation int, maxEntries, maxBytes int) *boardPanelPriorLookup {
	if maxEntries < 0 {
		maxEntries = 0
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &boardPanelPriorLookup{
		generation: generation,
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[PanelPriorRequest]*list.Element),
	}
}

func panelPriorCacheCost(req PanelPriorRequest, rev PanelPriorRevision) int {
	return panelPriorCacheOverhead +
		len(req.Topic) + len(req.PanelID) + len(req.EntryID) +
		len(rev.EntryID) + len(rev.Text)
}

func (c *boardPanelPriorLookup) size() (entries, bytes int) {
	return len(c.items), c.bytes
}

func (c *boardPanelPriorLookup) getLocked(req PanelPriorRequest) (PanelPriorRevision, bool) {
	el, ok := c.items[req]
	if !ok {
		return PanelPriorRevision{}, false
	}
	c.ll.MoveToFront(el)
	return el.Value.(*boardPanelPriorCacheEntry).rev, true
}

func (c *boardPanelPriorLookup) putLocked(req PanelPriorRequest, rev PanelPriorRevision) {
	cost := panelPriorCacheCost(req, rev)
	if c.maxEntries <= 0 || c.maxBytes <= 0 || cost > c.maxBytes {
		return
	}
	storedKey := PanelPriorRequest{
		Topic:   strings.Clone(req.Topic),
		PanelID: strings.Clone(req.PanelID),
		EntryID: strings.Clone(req.EntryID),
	}
	storedRev := PanelPriorRevision{
		EntryID:  strings.Clone(rev.EntryID),
		Text:     strings.Clone(rev.Text),
		HasPrior: rev.HasPrior,
		Mockup:   rev.Mockup,
	}
	if el, ok := c.items[storedKey]; ok {
		c.removeLocked(el)
	}
	for len(c.items) >= c.maxEntries || c.bytes+cost > c.maxBytes {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeLocked(back)
	}
	e := &boardPanelPriorCacheEntry{key: storedKey, rev: storedRev, cost: cost}
	c.items[storedKey] = c.ll.PushFront(e)
	c.bytes += cost
}

func (c *boardPanelPriorLookup) removeLocked(el *list.Element) {
	e := el.Value.(*boardPanelPriorCacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.bytes -= e.cost
}

func findPanelPriorInEntries(entries []Entry, panelID string, curSeq int) PanelPriorRevision {
	n := len(entries)
	if n == 0 || panelID == "" || curSeq <= 0 {
		return PanelPriorRevision{}
	}
	hi := sort.Search(n, func(i int) bool {
		return folderNumber(entries[i].ID, "e") >= curSeq
	})
	for i := hi - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == EntryPanel && e.PanelID == panelID {
			return PanelPriorRevision{
				EntryID:  e.ID,
				Text:     e.Text,
				HasPrior: true,
				Mockup:   e.Mockup != nil,
			}
		}
	}
	return PanelPriorRevision{}
}

func findPanelPriorInState(state *State, req PanelPriorRequest) PanelPriorRevision {
	if state == nil || req.Topic == "" || req.PanelID == "" {
		return PanelPriorRevision{}
	}
	curSeq := folderNumber(req.EntryID, "e")
	if curSeq <= 0 {
		return PanelPriorRevision{}
	}
	doc := folderDoc(state, req.Topic)
	if doc == nil {
		return PanelPriorRevision{}
	}
	return findPanelPriorInEntries(doc.Entries, req.PanelID, curSeq)
}

func (b *BoardDB) generationPanelPriorLookupLocked() PanelPriorLookup {
	if b.panelPriorLookup == nil || b.panelPriorLookup.generation != b.generation {
		lookup := newBoardPanelPriorLookup(b.generation, panelPriorCacheMaxEntries, panelPriorCacheMaxBytes)
		if b.full {
			lookup.state = b.state
		}
		b.panelPriorLookup = lookup
	}
	lookup := b.panelPriorLookup
	return func(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
		if len(reqs) == 0 {
			return nil
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.resolvePanelPriorsLocked(lookup, reqs)
	}
}

// LookupPanelPriors resolves the immediately preceding immutable revision for
// each requested (Topic, PanelID, EntryID) tuple at the current generation.
// On cold boards, uncached requests are batched into one SQLite query per topic.
func (b *BoardDB) LookupPanelPriors(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if b == nil || len(reqs) == 0 {
		return nil
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	lookup := b.generationPanelPriorLookupLocked()
	b.mu.Unlock()
	return lookup(reqs)
}

type pendingPanelPrior struct {
	req    PanelPriorRequest
	curSeq int
}

func (b *BoardDB) resolvePanelPriorsLocked(lookup *boardPanelPriorLookup, reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	out := make(map[PanelPriorRequest]PanelPriorRevision, len(reqs))
	if lookup.state != nil {
		// Full-memory fast path: resolve directly from immutable TopicDoc.Entries.
		var docs map[string][]Entry
		if len(reqs) > 1 {
			docs = make(map[string][]Entry, len(reqs))
		}
		for _, req := range reqs {
			if _, done := out[req]; done {
				continue
			}
			curSeq := folderNumber(req.EntryID, "e")
			if req.Topic == "" || req.PanelID == "" || curSeq <= 0 {
				out[req] = PanelPriorRevision{}
				continue
			}
			var entries []Entry
			if docs != nil {
				var ok bool
				entries, ok = docs[req.Topic]
				if !ok {
					if doc := folderDoc(lookup.state, req.Topic); doc != nil {
						entries = doc.Entries
					}
					docs[req.Topic] = entries
				}
			} else if doc := folderDoc(lookup.state, req.Topic); doc != nil {
				entries = doc.Entries
			}
			out[req] = findPanelPriorInEntries(entries, req.PanelID, curSeq)
		}
		return out
	}

	var byTopic map[string][]pendingPanelPrior
	for _, req := range reqs {
		if _, done := out[req]; done {
			continue
		}
		curSeq := folderNumber(req.EntryID, "e")
		if req.Topic == "" || req.PanelID == "" || curSeq <= 0 {
			out[req] = PanelPriorRevision{}
			continue
		}
		if rev, ok := lookup.getLocked(req); ok {
			out[req] = rev
			continue
		}
		if b.closed || b.generation != lookup.generation {
			continue
		}
		if byTopic == nil {
			byTopic = make(map[string][]pendingPanelPrior)
		}
		byTopic[req.Topic] = append(byTopic[req.Topic], pendingPanelPrior{req: req, curSeq: curSeq})
	}
	if len(byTopic) == 0 {
		return out
	}

	topics := make([]string, 0, len(byTopic))
	for topic := range byTopic {
		topics = append(topics, topic)
	}
	slices.Sort(topics)

	for _, topic := range topics {
		pending := byTopic[topic]
		dir, ok := b.topicDirs[topic]
		if !ok {
			// Missing topic is an expected fallback; stay silent and cache it.
			for _, item := range pending {
				rev := PanelPriorRevision{}
				lookup.putLocked(item.req, rev)
				out[item.req] = rev
			}
			continue
		}
		b.queryPanelPriorsTopicLocked(lookup, topic, dir, pending, out)
	}
	return out
}

func (b *BoardDB) queryPanelPriorsTopicLocked(lookup *boardPanelPriorLookup, topic, dir string, pending []pendingPanelPrior, out map[PanelPriorRequest]PanelPriorRevision) {
	byPanel := make(map[string][]pendingPanelPrior, len(pending))
	for _, item := range pending {
		byPanel[item.req.PanelID] = append(byPanel[item.req.PanelID], item)
	}
	panelIDs := make([]string, 0, len(byPanel))
	for pid, items := range byPanel {
		// Sort descending by curSeq so rows arriving DESC satisfy items from index 0.
		slices.SortFunc(items, func(a, c pendingPanelPrior) int {
			return c.curSeq - a.curSeq
		})
		byPanel[pid] = items
		panelIDs = append(panelIDs, pid)
	}
	slices.Sort(panelIDs)

	for start := 0; start < len(panelIDs); start += panelPriorMaxSQLParams {
		chunk := panelIDs[start:min(start+panelPriorMaxSQLParams, len(panelIDs))]
		chunkSet := make(map[string][]pendingPanelPrior, len(chunk))
		maxCurSeq := 0
		remaining := 0
		for _, pid := range chunk {
			items := byPanel[pid]
			chunkSet[pid] = items
			if items[0].curSeq > maxCurSeq {
				maxCurSeq = items[0].curSeq
			}
			remaining += len(items)
		}
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		query := `SELECT e.entry_id, e.entry_seq, e.entry_json, p.body` +
			` FROM entries e LEFT JOIN panels p ON p.entry_id = e.entry_id` +
			` WHERE e.topic_dir = ? AND e.entry_seq < ?` +
			` AND json_extract(CAST(e.entry_json AS TEXT), '$.kind') = 'panel'` +
			` AND json_extract(CAST(e.entry_json AS TEXT), '$.panel_id') IN (` + placeholders + `)` +
			` ORDER BY e.entry_seq DESC`
		args := make([]any, 0, 2+len(chunk))
		args = append(args, dir, maxCurSeq)
		for _, pid := range chunk {
			args = append(args, pid)
		}

		b.observe("panel-prior-lookup")
		scanned := 0
		rows, err := b.db.Query(query, args...)
		if err != nil {
			b.observeRows("panel-prior-lookup", 0)
			b.logf("whiteboard panel prior lookup %s: %v", topic, err)
			continue
		}

		failed := false
		for rows.Next() {
			var entryID string
			var entrySeq int
			var data []byte
			var panelBody sql.NullString
			if err := rows.Scan(&entryID, &entrySeq, &data, &panelBody); err != nil {
				b.logf("whiteboard panel prior lookup %s: %v", topic, err)
				failed = true
				break
			}
			scanned++
			entry, err := decodeBoardEntry(data, panelBody)
			if err != nil {
				b.logf("whiteboard panel prior lookup %s: %v", topic, err)
				failed = true
				break
			}
			if entry.Kind != EntryPanel {
				continue
			}
			items := chunkSet[entry.PanelID]
			if len(items) == 0 || items[0].curSeq <= entrySeq {
				continue
			}
			if entry.ID == "" {
				entry.ID = entryID
			}
			rev := PanelPriorRevision{
				EntryID:  entry.ID,
				Text:     entry.Text,
				HasPrior: true,
				Mockup:   entry.Mockup != nil,
			}
			i := 0
			for i < len(items) && items[i].curSeq > entrySeq {
				req := items[i].req
				lookup.putLocked(req, rev)
				out[req] = rev
				remaining--
				i++
			}
			chunkSet[entry.PanelID] = items[i:]
			if remaining == 0 {
				break
			}
		}
		if !failed && remaining > 0 {
			if err := rows.Err(); err != nil {
				b.logf("whiteboard panel prior lookup %s: %v", topic, err)
				failed = true
			}
		}
		_ = rows.Close()
		b.observeRows("panel-prior-lookup", scanned)

		if failed {
			// Do not cache unsatisfied requests as HasPrior: false on DB errors.
			continue
		}
		for _, items := range chunkSet {
			for _, item := range items {
				rev := PanelPriorRevision{}
				lookup.putLocked(item.req, rev)
				out[item.req] = rev
			}
		}
	}
}
