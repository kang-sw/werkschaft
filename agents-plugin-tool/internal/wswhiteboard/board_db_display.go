package wswhiteboard

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// Type 4 derived data. No foreign keys or triggers: older schema-1 writers
// ignore this table. Their generation bump invalidates its single stamp.
const boardDisplayDDL = `CREATE TABLE IF NOT EXISTS display_summary (topic_dir TEXT PRIMARY KEY, payload BLOB NOT NULL)`

// Bump whenever the selected facts or their interpretation changes.
// Format 5 rebuilds format-4 caches so the last renderable entry is anchored
// and selected even when hidden raw entries push it outside the tail.
// Format 6 adds each topic's whole-history latest logs for Fold Bar B.
// Format 7 adds whole-history reply/panel pairing facts.
const summaryFormat = 7

type boardDisplayRead struct {
	projection *BoardDisplayProjection
	generation uint64
	held       []int
}

type boardDisplayStamp struct{ Generation, Format int }
type topicDisplaySummary struct {
	TailRows   []timelineShell `json:"-"`
	Entries    []Entry         `json:"-"`
	Facts      topicFacts
	Range      map[string]rangeEntryFact `json:"-"` // Warm-only; persisted as separate entry-keyed rows.
	IDs        []string
	References ReferenceLookup
}
type boardDisplayCache struct {
	Topics      map[string]*topicDisplaySummary `json:"-"`
	inputTopics map[string]map[int][]inputHeader
	References  ReferenceLookup
	ImagePaths  []string
}

func (b *BoardDB) observe(stage string) {
	if b.opts.Observe != nil {
		b.opts.Observe(stage)
	}
}
func (b *BoardDB) observeRows(stage string, n int) {
	if b.opts.ObserveRows != nil {
		b.opts.ObserveRows(stage, n)
	}
}

func boardMetadata(state *State) State {
	meta := *state
	meta.Topics = make([]TopicDoc, len(state.Topics))
	for i, doc := range state.Topics {
		doc.Entries = nil
		meta.Topics[i] = doc
	}
	return *meta.clone()
}

// Only changed topics fold history. Unchanged summaries and entry payloads are
// immutable and can be shared across generations. Cross-topic batch headers
// come from the resident input index once history has been loaded for a write.
func buildBoardDisplay(state *State, prior *boardDisplayCache, changed map[string]bool, inputs ...map[int][]inputHeader) *boardDisplayCache {
	meta := boardMetadata(state)
	subset := meta
	subset.Topics = nil
	for _, doc := range state.Topics {
		if prior == nil || changed[doc.Name] || prior.Topics[doc.Name] == nil || prior.Topics[doc.Name].Range == nil {
			subset.Topics = append(subset.Topics, doc)
		}
	}
	p := ProjectState(subset, DisplayTail)
	rangeFacts := collectTopicFacts(&subset)
	out := &boardDisplayCache{Topics: map[string]*topicDisplaySummary{}, References: NewReferenceLookup(&meta)}
	selected := map[string]displayTopic{}
	for _, topic := range p.topics {
		selected[topic.Metadata.Name] = topic
	}
	paths := map[string]bool{}
	for _, path := range FileImagePaths(&meta) {
		paths[path] = true
	}
	for _, name := range folderKeys(state) {
		var summary *topicDisplaySummary
		if prior != nil && !changed[name] && prior.Topics[name] != nil && prior.Topics[name].Range != nil {
			summary = prior.Topics[name]
		}
		if summary == nil {
			topic := selected[name]
			f := topic.Facts
			if len(inputs) > 0 {
				f.Inputs = map[int][]inputHeader{}
				for _, e := range topic.Entries {
					if h, ok := inputs[0][e.Seq]; ok {
						f.Inputs[e.Seq] = h
					}
				}
			}
			full := rangeFacts[name]
			if len(inputs) > 0 {
				full.Inputs = inputs[0]
			}
			var entries []Entry
			if doc := folderDoc(state, name); doc != nil {
				entries = doc.Entries
			}
			summary = &topicDisplaySummary{Entries: topic.Entries, Facts: f, Range: buildRangeFacts(full, entries), References: ReferenceLookup{}, TailRows: timelineShells(entries)}
			for _, e := range topic.Entries {
				summary.IDs = append(summary.IDs, e.ID)
			}
			// NewReferenceLookup must see full history for panel aliases and the latest
			// topic summary; entry references remain independent point reads.
			refState := meta
			refState.Items = nil
			refState.Topics = nil
			if doc := folderDoc(state, name); doc != nil {
				refState.Topics = []TopicDoc{*doc}
			}
			for key, ref := range NewReferenceLookup(&refState) {
				if ref.Kind != "e" {
					summary.References[key] = ref
				}
			}
		}
		out.Topics[name] = summary
		for key, ref := range summary.References {
			out.References[key] = ref
		}
		for _, path := range summary.Facts.ImagePaths {
			paths[path] = true
		}
	}
	for path := range paths {
		out.ImagePaths = append(out.ImagePaths, path)
	}
	slices.Sort(out.ImagePaths)
	return out
}

func writeBoardDisplay(tx *sql.Tx, next, prior *boardDisplayCache, dirs map[string]string, generation int) error {
	// A full rebuild owns every disposable key, including sparse facts whose
	// entry IDs survive an archive replacement but no longer have facts.
	// Clear before stamping, in the same transaction as the authority write.
	if prior == nil {
		if _, err := tx.Exec(`DELETE FROM display_summary`); err != nil {
			return err
		}
	}
	// Incremental cleanup also handles topic renames and removed entries.
	if _, err := tx.Exec(`DELETE FROM display_summary WHERE topic_dir NOT GLOB '$range:*' AND topic_dir NOT GLOB '$tail:*' AND topic_dir NOT IN ('', '$stamp') AND topic_dir NOT IN (SELECT topic_dir FROM topics)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM display_summary WHERE topic_dir GLOB '$range:*' AND substr(topic_dir,8) NOT IN (SELECT entry_id FROM entries)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM display_summary WHERE topic_dir GLOB '$tail:*' AND substr(topic_dir,7) NOT IN (SELECT topic_dir FROM topics)`); err != nil {
		return err
	}
	put := func(key string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO display_summary(topic_dir,payload) VALUES(?,?) ON CONFLICT(topic_dir) DO UPDATE SET payload=excluded.payload`, key, raw)
		return err
	}
	for name, summary := range next.Topics {
		if prior != nil && prior.Topics[name] == summary {
			continue
		}
		var old map[string]rangeEntryFact
		if prior != nil && prior.Topics[name] != nil {
			old = prior.Topics[name].Range
		}
		if err := writeRangeFacts(tx, summary.Range, old); err != nil {
			return err
		}
		if prior == nil || prior.Topics[name] == nil || !reflect.DeepEqual(summary.TailRows, prior.Topics[name].TailRows) {
			if err := put(tailShellPrefix+dirs[name], summary.TailRows); err != nil {
				return err
			}
		}
		if err := put(dirs[name], summary); err != nil {
			return err
		}
	}
	if prior == nil || !reflect.DeepEqual(next.References, prior.References) || !slices.Equal(next.ImagePaths, prior.ImagePaths) {
		if err := put("", next); err != nil {
			return err
		}
	}
	return put("$stamp", boardDisplayStamp{generation, summaryFormat})
}

func (b *BoardDB) openDisplayLocked() error {
	if err := b.loadMode(false); err != nil {
		return err
	}
	valid, err := b.readDisplayLocked()
	if err != nil {
		return err
	}
	if valid {
		return nil
	}
	b.observe("display-summary-rebuild")
	if err := b.ensureFullLocked(); err != nil {
		return err
	}
	next := buildBoardDisplay(b.state, nil, nil)
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeBoardDisplay(tx, next, nil, b.topicDirs, b.generation); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	b.display = next
	return nil
}

func (b *BoardDB) readDisplayLocked() (bool, error) {
	var stamp boardDisplayStamp
	var raw []byte
	if err := b.db.QueryRow(`SELECT payload FROM display_summary WHERE topic_dir='$stamp'`).Scan(&raw); err == sql.ErrNoRows {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if json.Unmarshal(raw, &stamp) != nil || stamp != (boardDisplayStamp{b.generation, summaryFormat}) {
		return false, nil
	}
	next := &boardDisplayCache{Topics: map[string]*topicDisplaySummary{}}
	rows, err := b.db.Query(`SELECT topic_dir,payload FROM display_summary WHERE topic_dir='' OR topic_dir IN (SELECT topic_dir FROM topics)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	names := map[string]string{}
	for name, dir := range b.topicDirs {
		names[dir] = name
	}
	board := false
	for rows.Next() {
		var dir string
		if err := rows.Scan(&dir, &raw); err != nil {
			return false, err
		}
		if dir == "" {
			if json.Unmarshal(raw, next) != nil {
				return false, nil
			}
			board = true
		} else if name, ok := names[dir]; ok {
			var summary topicDisplaySummary
			if json.Unmarshal(raw, &summary) != nil {
				return false, nil
			}
			next.Topics[name] = &summary
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if !board || len(next.Topics) != len(b.topicDirs) {
		return false, nil
	}
	b.display = next
	return true, nil
}

// ensureFullLocked is the only partial-to-complete transition. It publishes
// entries after every query succeeds; errors leave the partial state intact.
func (b *BoardDB) ensureFullLocked() error {
	if b.full || b.state == nil {
		return nil
	}
	if b.closed {
		return fmt.Errorf("whiteboard board DB is closed")
	}
	b.observe("entries-full-load")
	topics := slices.Clone(b.state.Topics)
	for name, dir := range b.topicDirs {
		entries, err := b.queryEntriesLocked("entries-full-load", `SELECT e.entry_json,p.body FROM entries e LEFT JOIN panels p ON p.entry_id=e.entry_id WHERE e.topic_dir=? ORDER BY e.entry_seq`, dir)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(topics, func(t TopicDoc) bool { return t.Name == name })
		if i >= 0 {
			topics[i].Entries = entries
		} else if len(entries) > 0 {
			return fmt.Errorf("whiteboard board DB topic %s: entries without content mapping", dir)
		}
	}
	b.state.Topics = topics
	b.full = true
	// Explicit full-load callers also warm the range facts once; subsequent
	// resident range reads need no SQLite even if this was a cold open.
	b.warmRangeFactsLocked()
	// Previously published lookups retain this immutable generation across an
	// update or archive replacement. The full state already owns these payloads.
	b.entryIndex = entryTargets(b.state)
	if b.entryLookup != nil {
		b.entryLookup.full = b.entryIndex
	}
	return nil
}

func (b *BoardDB) prepareDisplayLocked(work *State, before, after boardDBRows) *boardDisplayCache {
	changed := map[string]bool{}
	for dir, row := range after.Topics {
		old, ok := before.Topics[dir]
		if !ok || !reflect.DeepEqual(row, old) {
			changed[row.Key] = true
		}
	}
	if b.display == nil {
		return buildBoardDisplay(work, nil, nil)
	}
	if b.inputTopics == nil {
		b.inputTopics = map[string]map[int][]inputHeader{}
		for _, doc := range b.state.Topics {
			b.inputTopics[doc.Name] = boardInputs(&State{Topics: []TopicDoc{doc}})
		}
	}
	// Build a new index so a failed transaction cannot poison later writes.
	inputTopics := map[string]map[int][]inputHeader{}
	inputs := map[int][]inputHeader{}
	for _, doc := range work.Topics {
		bySeq := b.inputTopics[doc.Name]
		if changed[doc.Name] || bySeq == nil {
			bySeq = boardInputs(&State{Topics: []TopicDoc{doc}})
		}
		inputTopics[doc.Name] = bySeq
		for seq, headers := range bySeq {
			inputs[seq] = headers
		}
	}
	next := buildBoardDisplay(work, b.display, changed, inputs)
	next.inputTopics = inputTopics
	// A new batch can first carry input evidence in another topic. Propagate
	// those selected headers without folding any untouched topic's history.
	for name, summary := range next.Topics {
		h := map[int][]inputHeader{}
		for seq := range summary.Facts.Timeline.FirstBatch {
			if v, ok := inputs[seq]; ok {
				h[seq] = v
			}
		}
		rangeFacts := refreshRangeInputs(summary.Range, inputs)
		if !reflect.DeepEqual(h, summary.Facts.Inputs) || !reflect.DeepEqual(rangeFacts, summary.Range) {
			copy := *summary
			copy.Facts.Inputs = h
			copy.Range = rangeFacts
			next.Topics[name] = &copy
		}
	}
	return next
}

// DisplayProjection returns an immutable default-tail projection, its board
// generation, and held IDs. An unchanged generation and holds set reuse it
// without SQL, file reads, or complete-history folds. Errors are returned by
// DisplayProjectionErr for callers that can surface recovery failures.
func (b *BoardDB) DisplayProjection() (*BoardDisplayProjection, uint64, []int) {
	p, gen, held, _ := b.DisplayProjectionErr()
	return p, gen, held
}
func (b *BoardDB) DisplayProjectionErr() (*BoardDisplayProjection, uint64, []int, error) {
	if read := b.displayRead.Load(); read != nil {
		return read.projection, read.generation, slices.Clone(read.held), nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.displayProjectionLocked(nil)
}

// DisplayTopics projects just the named topics with the same board-wide
// metadata, references and image dependencies. It never selects other topics'
// entries. TopicEntries and TopicEntryRange supply explicit history slices.
func (b *BoardDB) DisplayTopics(names []string) (*BoardDisplayProjection, uint64, []int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.displayProjectionLocked(names)
}

func (b *BoardDB) displayProjectionLocked(names []string) (*BoardDisplayProjection, uint64, []int, error) {
	gen, held := uint64(b.generation), b.heldIDsLocked()
	if b.closed {
		return nil, gen, held, fmt.Errorf("whiteboard board DB is closed")
	}
	if names == nil && b.displayProjection != nil && slices.Equal(held, b.displayHeld) {
		return b.displayProjection, gen, held, nil
	}
	if b.display == nil {
		b.display = buildBoardDisplay(b.state, nil, nil)
	}
	meta := boardMetadata(b.state)
	keys := folderKeys(&meta)
	lookup := b.generationLookupLocked()
	var topics []displayTopic
	for _, name := range keys {
		if names != nil && !slices.Contains(names, name) {
			continue
		}
		summary := b.display.Topics[name]
		entries, err := b.displayEntriesLocked(name, summary)
		if err != nil {
			return nil, gen, held, err
		}
		doc := TopicDoc{Name: name}
		if d := folderDoc(&meta, name); d != nil {
			doc = *d
		}
		topics = append(topics, displayTopic{doc, entries, summary.Facts})
	}
	p := newDisplayProjection(meta, topics, b.display.References, lookup, slices.Clone(held), DisplayTail, b.display.ImagePaths)
	if names == nil {
		b.displayProjection, b.displayHeld = p, slices.Clone(held)
		b.displayRead.Store(&boardDisplayRead{p, gen, slices.Clone(held)})
	}
	return p, gen, held, nil
}

func (b *BoardDB) displayEntriesLocked(name string, summary *topicDisplaySummary) ([]Entry, error) {
	if summary == nil {
		return nil, fmt.Errorf("whiteboard display summary missing topic %q", name)
	}
	if summary.Entries != nil || len(summary.IDs) == 0 {
		return summary.Entries, nil
	}
	if b.full {
		var out []Entry
		for _, id := range summary.IDs {
			target, ok, err := b.lookupEntryLocked(id)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, target.Entry)
			}
		}
		summary.Entries = out
		return out, nil
	}
	entries, err := b.topicEntryRangeLocked(name, 0, 0, DisplayTail, true)
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, e := range entries {
		present[e.ID] = true
	}
	for _, id := range summary.IDs {
		if !present[id] {
			target, ok, err := b.lookupEntryLocked(id)
			if err != nil {
				return nil, err
			}
			if ok && target.Topic == name {
				entries = append(entries, target.Entry)
			}
		}
	}
	slices.SortFunc(entries, func(a, c Entry) int { return folderNumber(a.ID, "e") - folderNumber(c.ID, "e") })
	summary.Entries = entries
	return entries, nil
}
