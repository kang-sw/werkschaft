package wswhiteboard

import (
	"container/list"
	"database/sql"
	"encoding/json"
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

// PanelPriorMeta holds lightweight prior-revision metadata without body text.
type PanelPriorMeta struct {
	EntryID  string
	HasPrior bool
	Mockup   bool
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
	panelPriorMetaCacheMaxEntries = 4096
	panelPriorMetaCacheMaxBytes   = 1 << 20
	panelPriorMetaCacheOverhead   = 128

	panelPriorBodyCacheMaxEntries = 512
	panelPriorBodyCacheMaxBytes   = 2 << 20
	panelPriorBodyCacheOverhead   = 128

	// SQLite variable ceiling margin for panel_id / entry_id IN (?,...).
	panelPriorMaxSQLParams = 500
)

type panelPriorLRUEntry[K comparable, V any] struct {
	key  K
	val  V
	cost int
}

type panelPriorLRU[K comparable, V any] struct {
	maxEntries int
	maxBytes   int
	bytes      int
	ll         *list.List // front = most recently used
	items      map[K]*list.Element
}

func newPanelPriorLRU[K comparable, V any](maxEntries, maxBytes int) *panelPriorLRU[K, V] {
	if maxEntries < 0 {
		maxEntries = 0
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &panelPriorLRU[K, V]{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[K]*list.Element),
	}
}

func (c *panelPriorLRU[K, V]) size() (entries, bytes int) {
	return len(c.items), c.bytes
}

func (c *panelPriorLRU[K, V]) getLocked(key K) (V, bool) {
	el, ok := c.items[key]
	if !ok {
		var zero V
		return zero, false
	}
	c.ll.MoveToFront(el)
	return el.Value.(*panelPriorLRUEntry[K, V]).val, true
}

func (c *panelPriorLRU[K, V]) putLocked(key K, val V, cost int) {
	if c.maxEntries <= 0 || c.maxBytes <= 0 || cost > c.maxBytes {
		return
	}
	if el, ok := c.items[key]; ok {
		c.removeLocked(el)
	}
	for len(c.items) >= c.maxEntries || c.bytes+cost > c.maxBytes {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeLocked(back)
	}
	e := &panelPriorLRUEntry[K, V]{key: key, val: val, cost: cost}
	c.items[key] = c.ll.PushFront(e)
	c.bytes += cost
}

func (c *panelPriorLRU[K, V]) removeLocked(el *list.Element) {
	e := el.Value.(*panelPriorLRUEntry[K, V])
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.bytes -= e.cost
}

// boardPanelPriorLookup holds one board generation's bounded LRU caches for
// cold SQLite prior-revision lookups, or points directly at the immutable
// full-memory State once loaded. Lightweight metadata (metaCache) is decoupled
// from full body text (bodyCache) so large panel bodies never evict metadata.
// Every method requires b.mu.
type boardPanelPriorLookup struct {
	generation int
	maxID      int
	state      *State
	metaCache  *panelPriorLRU[PanelPriorRequest, PanelPriorMeta]
	bodyCache  *panelPriorLRU[string, string]
}

func newBoardPanelPriorLookup(generation, maxID, metaEntries, metaBytes, bodyEntries, bodyBytes int) *boardPanelPriorLookup {
	return &boardPanelPriorLookup{
		generation: generation,
		maxID:      maxID,
		metaCache:  newPanelPriorLRU[PanelPriorRequest, PanelPriorMeta](metaEntries, metaBytes),
		bodyCache:  newPanelPriorLRU[string, string](bodyEntries, bodyBytes),
	}
}

func panelPriorMetaCost(req PanelPriorRequest, meta PanelPriorMeta) int {
	return panelPriorMetaCacheOverhead +
		len(req.Topic) + len(req.PanelID) + len(req.EntryID) + len(meta.EntryID)
}

func panelPriorBodyCost(entryID, body string) int {
	return panelPriorBodyCacheOverhead + len(entryID) + len(body)
}

func (c *boardPanelPriorLookup) getMetaLocked(req PanelPriorRequest) (PanelPriorMeta, bool) {
	return c.metaCache.getLocked(req)
}

func (c *boardPanelPriorLookup) putMetaLocked(req PanelPriorRequest, meta PanelPriorMeta) {
	cost := panelPriorMetaCost(req, meta)
	storedKey := PanelPriorRequest{
		Topic:   strings.Clone(req.Topic),
		PanelID: strings.Clone(req.PanelID),
		EntryID: strings.Clone(req.EntryID),
	}
	storedMeta := PanelPriorMeta{
		EntryID:  strings.Clone(meta.EntryID),
		HasPrior: meta.HasPrior,
		Mockup:   meta.Mockup,
	}
	c.metaCache.putLocked(storedKey, storedMeta, cost)
}

func (c *boardPanelPriorLookup) getBodyLocked(entryID string) (string, bool) {
	return c.bodyCache.getLocked(entryID)
}

func (c *boardPanelPriorLookup) putBodyLocked(entryID, body string) {
	cost := panelPriorBodyCost(entryID, body)
	c.bodyCache.putLocked(strings.Clone(entryID), strings.Clone(body), cost)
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
	if curSeq <= 0 || curSeq > state.EntrySeq {
		return PanelPriorRevision{}
	}
	doc := folderDoc(state, req.Topic)
	if doc == nil {
		return PanelPriorRevision{}
	}
	return findPanelPriorInEntries(doc.Entries, req.PanelID, curSeq)
}

func (b *BoardDB) ensurePanelPriorLookupLocked() *boardPanelPriorLookup {
	if b.panelPriorLookup == nil || b.panelPriorLookup.generation != b.generation {
		lookup := newBoardPanelPriorLookup(
			b.generation,
			b.state.EntrySeq,
			panelPriorMetaCacheMaxEntries,
			panelPriorMetaCacheMaxBytes,
			panelPriorBodyCacheMaxEntries,
			panelPriorBodyCacheMaxBytes,
		)
		if b.full {
			lookup.state = b.state
		}
		b.panelPriorLookup = lookup
	}
	return b.panelPriorLookup
}

func (b *BoardDB) attachPanelPriorLookupsLocked(p *BoardDisplayProjection) {
	p.priorLookup, p.priorMetaLookup = b.generationPanelPriorLookupsLocked()
}

func (b *BoardDB) generationPanelPriorLookupsLocked() (full, meta PanelPriorLookup) {
	lookup := b.ensurePanelPriorLookupLocked()
	full = func(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
		if len(reqs) == 0 {
			return nil
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.resolvePanelPriorsLocked(lookup, reqs)
	}
	meta = func(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
		if len(reqs) == 0 {
			return nil
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.resolvePanelPriorMetaLocked(lookup, reqs)
	}
	return full, meta
}

// LookupPanelPriorMeta resolves lightweight prior-revision metadata (EntryID,
// HasPrior, Mockup) without reading panel bodies from SQLite on cold boards.
func (b *BoardDB) LookupPanelPriorMeta(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if b == nil || len(reqs) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	lookup := b.ensurePanelPriorLookupLocked()
	return b.resolvePanelPriorMetaLocked(lookup, reqs)
}

// LookupPanelPriors resolves the immediately preceding immutable revision for
// each requested (Topic, PanelID, EntryID) tuple at the current generation.
// On cold boards, uncached metadata and body reads are batched separately.
func (b *BoardDB) LookupPanelPriors(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if b == nil || len(reqs) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	lookup := b.ensurePanelPriorLookupLocked()
	return b.resolvePanelPriorsLocked(lookup, reqs)
}

type pendingPanelPrior struct {
	req    PanelPriorRequest
	curSeq int
}

func (b *BoardDB) resolvePanelPriorsInStateLocked(lookup *boardPanelPriorLookup, reqs []PanelPriorRequest, includeText bool) map[PanelPriorRequest]PanelPriorRevision {
	out := make(map[PanelPriorRequest]PanelPriorRevision, len(reqs))
	var docs map[string][]Entry
	if len(reqs) > 1 {
		docs = make(map[string][]Entry, len(reqs))
	}
	for _, req := range reqs {
		if _, done := out[req]; done {
			continue
		}
		curSeq := folderNumber(req.EntryID, "e")
		if req.Topic == "" || req.PanelID == "" || curSeq <= 0 || curSeq > lookup.maxID {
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
		rev := findPanelPriorInEntries(entries, req.PanelID, curSeq)
		if !includeText {
			rev.Text = ""
		}
		out[req] = rev
	}
	return out
}

func (b *BoardDB) resolvePanelPriorMetaMapLocked(lookup *boardPanelPriorLookup, reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorMeta {
	metas := make(map[PanelPriorRequest]PanelPriorMeta, len(reqs))
	var byTopic map[string][]pendingPanelPrior
	for _, req := range reqs {
		if _, done := metas[req]; done {
			continue
		}
		curSeq := folderNumber(req.EntryID, "e")
		if req.Topic == "" || req.PanelID == "" || curSeq <= 0 || curSeq > lookup.maxID {
			metas[req] = PanelPriorMeta{}
			continue
		}
		if meta, ok := lookup.getMetaLocked(req); ok {
			metas[req] = meta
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
		return metas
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
				meta := PanelPriorMeta{}
				lookup.putMetaLocked(item.req, meta)
				metas[item.req] = meta
			}
			continue
		}
		b.queryPanelPriorMetaTopicLocked(lookup, topic, dir, pending, metas)
	}
	return metas
}

func (b *BoardDB) resolvePanelPriorMetaLocked(lookup *boardPanelPriorLookup, reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if lookup.state != nil {
		return b.resolvePanelPriorsInStateLocked(lookup, reqs, false)
	}
	metas := b.resolvePanelPriorMetaMapLocked(lookup, reqs)
	out := make(map[PanelPriorRequest]PanelPriorRevision, len(metas))
	for req, meta := range metas {
		out[req] = PanelPriorRevision{
			EntryID:  meta.EntryID,
			HasPrior: meta.HasPrior,
			Mockup:   meta.Mockup,
		}
	}
	return out
}

func (b *BoardDB) resolvePanelPriorsLocked(lookup *boardPanelPriorLookup, reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
	if lookup.state != nil {
		return b.resolvePanelPriorsInStateLocked(lookup, reqs, true)
	}
	metas := b.resolvePanelPriorMetaMapLocked(lookup, reqs)
	out := make(map[PanelPriorRequest]PanelPriorRevision, len(metas))

	bodies := make(map[string]string)
	var missingBodyIDs []string
	var seenMissing map[string]struct{}
	for _, meta := range metas {
		if !meta.HasPrior || meta.Mockup || meta.EntryID == "" {
			continue
		}
		if body, ok := lookup.getBodyLocked(meta.EntryID); ok {
			bodies[meta.EntryID] = body
			continue
		}
		if b.closed || b.generation != lookup.generation {
			continue
		}
		if seenMissing == nil {
			seenMissing = make(map[string]struct{})
		}
		if _, dup := seenMissing[meta.EntryID]; dup {
			continue
		}
		seenMissing[meta.EntryID] = struct{}{}
		missingBodyIDs = append(missingBodyIDs, meta.EntryID)
	}

	if len(missingBodyIDs) > 0 {
		slices.Sort(missingBodyIDs)
		b.queryPanelPriorBodiesLocked(lookup, missingBodyIDs, bodies)
	}

	for req, meta := range metas {
		if !meta.HasPrior || meta.Mockup || meta.EntryID == "" {
			out[req] = PanelPriorRevision{
				EntryID:  meta.EntryID,
				HasPrior: meta.HasPrior,
				Mockup:   meta.Mockup,
			}
			continue
		}
		body, ok := bodies[meta.EntryID]
		if !ok {
			// Omit requests whose body read failed or was unavailable.
			continue
		}
		out[req] = PanelPriorRevision{
			EntryID:  meta.EntryID,
			Text:     body,
			HasPrior: true,
			Mockup:   false,
		}
	}
	return out
}

func (b *BoardDB) queryPanelPriorMetaTopicLocked(lookup *boardPanelPriorLookup, topic, dir string, pending []pendingPanelPrior, out map[PanelPriorRequest]PanelPriorMeta) {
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
		query := `SELECT e.entry_id, e.entry_seq, e.entry_json` +
			` FROM entries e` +
			` WHERE e.topic_dir = ? AND e.entry_seq < ?` +
			` AND json_extract(CAST(e.entry_json AS TEXT), '$.kind') = 'panel'` +
			` AND json_extract(CAST(e.entry_json AS TEXT), '$.panel_id') IN (` + placeholders + `)` +
			` ORDER BY e.entry_seq DESC`
		args := make([]any, 0, 2+len(chunk))
		args = append(args, dir, maxCurSeq)
		for _, pid := range chunk {
			args = append(args, pid)
		}

		b.observe("panel-prior-meta-lookup")
		scanned := 0
		rows, err := b.db.Query(query, args...)
		if err != nil {
			b.observeRows("panel-prior-meta-lookup", 0)
			b.logf("whiteboard panel prior lookup %s: %v", topic, err)
			continue
		}

		failed := false
		for rows.Next() {
			var entryID string
			var entrySeq int
			var data []byte
			if err := rows.Scan(&entryID, &entrySeq, &data); err != nil {
				b.logf("whiteboard panel prior lookup %s: %v", topic, err)
				failed = true
				break
			}
			scanned++
			var entry Entry
			if err := json.Unmarshal(data, &entry); err != nil {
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
			meta := PanelPriorMeta{
				EntryID:  entry.ID,
				HasPrior: true,
				Mockup:   entry.Mockup != nil,
			}
			i := 0
			for i < len(items) && items[i].curSeq > entrySeq {
				req := items[i].req
				lookup.putMetaLocked(req, meta)
				out[req] = meta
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
		b.observeRows("panel-prior-meta-lookup", scanned)

		if failed {
			// Do not cache unsatisfied requests as HasPrior: false on DB errors.
			continue
		}
		for _, items := range chunkSet {
			for _, item := range items {
				meta := PanelPriorMeta{}
				lookup.putMetaLocked(item.req, meta)
				out[item.req] = meta
			}
		}
	}
}

func (b *BoardDB) queryPanelPriorBodiesLocked(lookup *boardPanelPriorLookup, entryIDs []string, out map[string]string) {
	for start := 0; start < len(entryIDs); start += panelPriorMaxSQLParams {
		chunk := entryIDs[start:min(start+panelPriorMaxSQLParams, len(entryIDs))]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		query := `SELECT e.entry_id, e.entry_json, p.body` +
			` FROM entries e LEFT JOIN panels p ON p.entry_id = e.entry_id` +
			` WHERE e.entry_id IN (` + placeholders + `)`
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}

		b.observe("panel-prior-body-lookup")
		scanned := 0
		rows, err := b.db.Query(query, args...)
		if err != nil {
			b.observeRows("panel-prior-body-lookup", 0)
			b.logf("whiteboard panel prior body lookup: %v", err)
			continue
		}

		batch := make(map[string]string, len(chunk))
		failed := false
		for rows.Next() {
			var entryID string
			var data []byte
			var panelBody sql.NullString
			if err := rows.Scan(&entryID, &data, &panelBody); err != nil {
				b.logf("whiteboard panel prior body lookup: %v", err)
				failed = true
				break
			}
			scanned++
			entry, err := decodeBoardEntry(data, panelBody)
			if err != nil {
				b.logf("whiteboard panel prior body lookup: %v", err)
				failed = true
				break
			}
			if entry.ID == "" {
				entry.ID = entryID
			}
			batch[entry.ID] = entry.Text
		}
		if !failed {
			if err := rows.Err(); err != nil {
				b.logf("whiteboard panel prior body lookup: %v", err)
				failed = true
			}
		}
		_ = rows.Close()
		b.observeRows("panel-prior-body-lookup", scanned)

		if failed {
			// Do not cache partial body results on DB errors.
			continue
		}
		for id, body := range batch {
			lookup.putBodyLocked(id, body)
			out[id] = body
		}
	}
}
