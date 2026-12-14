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
	Topics     map[string]*topicDisplaySummary `json:"-"`
	References ReferenceLookup
	ImagePaths []string
}

type seqInputOverride struct {
	headers []inputHeader
	present bool
}

type preparedDisplay struct {
	display          *boardDisplayCache
	crossDirty       map[string]bool
	resetIndexes     bool
	updatedInputs    map[string]map[int][]inputHeader
	updatedTopicSeqs map[string]map[int]bool
	seqOverrides     map[int]seqInputOverride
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
	docsByName := make(map[string]*TopicDoc, len(state.Topics))
	for i := range state.Topics {
		docsByName[state.Topics[i].Name] = &state.Topics[i]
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
			doc := docsByName[name]
			if doc != nil {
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
			if doc != nil {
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
	b.stateEventsCache = nil
	b.noticePlans = nil
	b.noticeRevisionState = nil
	// Explicit full-load callers also warm the range facts once; subsequent
	// resident range reads need no SQLite even if this was a cold open.
	b.warmRangeFactsLocked()
	// Previously published lookups retain this immutable generation across an
	// update or archive replacement. The full state already owns these payloads.
	if b.entryLookup != nil {
		b.entryLookup.state = b.state
	}
	return nil
}

func (b *BoardDB) resetDisplayCachesLocked() {
	b.displayProjection = nil
	b.prevDisplayProjection = nil
	b.dirtyDisplayTopics = nil
	b.dirtyDisplayFull = true
	b.displayHeld = nil
	b.displayRead.Store(nil)
	b.inputTopics = nil
	b.mergedInputs = nil
	b.batchSeqTopics = nil
	b.topicBatchSeqs = nil
	b.resetTopicRevsLocked()
}

func (b *BoardDB) resetTopicRevsLocked() {
	b.topicEntryRev = nil
	b.topicItemsRev = nil
	b.ensureTopicRevsLocked()
}

func (b *BoardDB) ensureTopicRevsLocked() {
	if b.state == nil {
		return
	}
	if b.topicEntryRev == nil {
		b.topicEntryRev = map[string]uint64{}
	}
	if b.topicItemsRev == nil {
		b.topicItemsRev = map[string]uint64{}
	}
	for _, name := range folderKeys(b.state) {
		if b.topicEntryRev[name] == 0 {
			b.topicRevSeq++
			b.topicEntryRev[name] = b.topicRevSeq
		}
		if b.topicItemsRev[name] == 0 {
			b.topicRevSeq++
			b.topicItemsRev[name] = b.topicRevSeq
		}
	}
}

func (b *BoardDB) initInputIndexesLocked() {
	b.inputTopics = make(map[string]map[int][]inputHeader, len(b.state.Topics))
	b.mergedInputs = map[int][]inputHeader{}
	b.batchSeqTopics = map[int]map[string]bool{}
	b.topicBatchSeqs = make(map[string]map[int]bool, len(b.state.Topics))
	for _, doc := range b.state.Topics {
		bySeq := boardInputs(&State{Topics: []TopicDoc{doc}})
		b.inputTopics[doc.Name] = bySeq
		for seq, headers := range bySeq {
			b.mergedInputs[seq] = headers
		}
		var seqs map[int]bool
		for _, e := range doc.Entries {
			if e.Seq > 0 {
				if seqs == nil {
					seqs = map[int]bool{}
				}
				seqs[e.Seq] = true
				topics := b.batchSeqTopics[e.Seq]
				if topics == nil {
					topics = map[string]bool{}
					b.batchSeqTopics[e.Seq] = topics
				}
				topics[doc.Name] = true
			}
		}
		b.topicBatchSeqs[doc.Name] = seqs
	}
}

func (b *BoardDB) applyPreparedInputIndexesLocked(prepared preparedDisplay) {
	for name, bySeq := range prepared.updatedInputs {
		b.inputTopics[name] = bySeq
	}
	for seq, ov := range prepared.seqOverrides {
		if ov.present {
			b.mergedInputs[seq] = ov.headers
		} else {
			delete(b.mergedInputs, seq)
		}
	}
	for name, newSeqs := range prepared.updatedTopicSeqs {
		oldSeqs := b.topicBatchSeqs[name]
		for seq := range oldSeqs {
			if !newSeqs[seq] {
				if topics := b.batchSeqTopics[seq]; topics != nil {
					delete(topics, name)
					if len(topics) == 0 {
						delete(b.batchSeqTopics, seq)
					}
				}
			}
		}
		for seq := range newSeqs {
			if !oldSeqs[seq] {
				topics := b.batchSeqTopics[seq]
				if topics == nil {
					topics = map[string]bool{}
					b.batchSeqTopics[seq] = topics
				}
				topics[name] = true
			}
		}
		b.topicBatchSeqs[name] = newSeqs
	}
}

func inputHeaderMapsEqual(a, b map[int][]inputHeader) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func (b *BoardDB) prepareDisplayLocked(work *State, changed map[string]bool, structural bool) preparedDisplay {
	if b.display == nil || structural {
		return preparedDisplay{
			display:      buildBoardDisplay(work, nil, nil),
			resetIndexes: true,
		}
	}
	// Seed committed-state indexes once from already-committed b.state; safe
	// even if this transaction later rolls back. Never mutate committed entries
	// in place before tx.Commit().
	if b.inputTopics == nil || b.mergedInputs == nil || b.batchSeqTopics == nil || b.topicBatchSeqs == nil {
		b.initInputIndexesLocked()
	}
	updatedInputs := map[string]map[int][]inputHeader{}
	updatedTopicSeqs := map[string]map[int]bool{}
	affectedSeqs := map[int]bool{}
	rebuiltTopics := map[string]bool{}

	for _, doc := range work.Topics {
		name := doc.Name
		if changed[name] || b.display.Topics[name] == nil || b.display.Topics[name].Range == nil {
			rebuiltTopics[name] = true
		}
		if !changed[name] && b.inputTopics[name] != nil {
			continue
		}
		newBySeq := boardInputs(&State{Topics: []TopicDoc{doc}})
		updatedInputs[name] = newBySeq

		var newSeqs map[int]bool
		for _, e := range doc.Entries {
			if e.Seq > 0 {
				if newSeqs == nil {
					newSeqs = map[int]bool{}
				}
				newSeqs[e.Seq] = true
			}
		}
		updatedTopicSeqs[name] = newSeqs

		oldBySeq := b.inputTopics[name]
		for seq, oldH := range oldBySeq {
			if newH, ok := newBySeq[seq]; !ok || !reflect.DeepEqual(oldH, newH) {
				affectedSeqs[seq] = true
			}
		}
		for seq, newH := range newBySeq {
			if oldH, ok := oldBySeq[seq]; !ok || !reflect.DeepEqual(oldH, newH) {
				affectedSeqs[seq] = true
			}
		}
	}

	var seqOverrides map[int]seqInputOverride
	var candidateCrossDirty map[string]bool
	if len(affectedSeqs) > 0 {
		topicIndex := make(map[string]int, len(work.Topics))
		for i, doc := range work.Topics {
			topicIndex[doc.Name] = i
		}
		seqOverrides = make(map[int]seqInputOverride, len(affectedSeqs))
		for seq := range affectedSeqs {
			var winner []inputHeader
			bestIdx := -1
			consider := func(t string) {
				idx, ok := topicIndex[t]
				if !ok || idx <= bestIdx {
					return
				}
				var bySeq map[int][]inputHeader
				if u, isUpdated := updatedInputs[t]; isUpdated {
					bySeq = u
				} else {
					bySeq = b.inputTopics[t]
				}
				if h, ok := bySeq[seq]; ok {
					bestIdx = idx
					winner = h
				}
			}
			for t := range b.batchSeqTopics[seq] {
				consider(t)
			}
			for t := range updatedInputs {
				consider(t)
			}
			ov := seqInputOverride{headers: winner, present: bestIdx >= 0}
			seqOverrides[seq] = ov

			prevH, prevPresent := b.mergedInputs[seq]
			if ov.present != prevPresent || !reflect.DeepEqual(ov.headers, prevH) {
				for topic := range b.batchSeqTopics[seq] {
					if !changed[topic] {
						if candidateCrossDirty == nil {
							candidateCrossDirty = map[string]bool{}
						}
						candidateCrossDirty[topic] = true
					}
				}
			}
		}
	}

	lookupInput := func(seq int) ([]inputHeader, bool) {
		if seqOverrides != nil {
			if ov, ok := seqOverrides[seq]; ok {
				return ov.headers, ov.present
			}
		}
		v, ok := b.mergedInputs[seq]
		return v, ok
	}

	var inputsForChanged map[int][]inputHeader
	if len(affectedSeqs) == 0 {
		// Read-only reuse of committed merged inputs avoids copying across all topics.
		inputsForChanged = b.mergedInputs
	} else {
		inputsForChanged = map[int][]inputHeader{}
		for name := range rebuiltTopics {
			seqs, isUpdated := updatedTopicSeqs[name]
			if !isUpdated {
				seqs = b.topicBatchSeqs[name]
			}
			for seq := range seqs {
				if h, ok := lookupInput(seq); ok {
					inputsForChanged[seq] = h
				}
			}
		}
	}

	next := buildBoardDisplay(work, b.display, changed, inputsForChanged)

	// A batch can first carry input evidence in another topic. Propagate those
	// selected headers ONLY to untouched topics sharing an affected batch Seq.
	var actualCrossDirty map[string]bool
	for name := range candidateCrossDirty {
		summary := next.Topics[name]
		if summary == nil {
			continue
		}
		h := map[int][]inputHeader{}
		for seq := range summary.Facts.Timeline.FirstBatch {
			if v, ok := lookupInput(seq); ok {
				h[seq] = v
			}
		}
		rangeFacts := refreshRangeInputsLookup(summary.Range, lookupInput)
		if !inputHeaderMapsEqual(h, summary.Facts.Inputs) || !reflect.DeepEqual(rangeFacts, summary.Range) {
			cp := *summary
			cp.Facts.Inputs = h
			cp.Range = rangeFacts
			next.Topics[name] = &cp
			if actualCrossDirty == nil {
				actualCrossDirty = map[string]bool{}
			}
			actualCrossDirty[name] = true
		}
	}
	return preparedDisplay{
		display:          next,
		crossDirty:       actualCrossDirty,
		updatedInputs:    updatedInputs,
		updatedTopicSeqs: updatedTopicSeqs,
		seqOverrides:     seqOverrides,
	}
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

func (b *BoardDB) displayTopicsColdLocked(names []string, gen uint64, held []int) (*BoardDisplayProjection, uint64, []int, error) {
	if b.display == nil {
		b.display = buildBoardDisplay(b.state, nil, nil)
	}
	meta := boardMetadata(b.state)
	metaByName := make(map[string]TopicDoc, len(meta.Topics))
	for _, doc := range meta.Topics {
		metaByName[doc.Name] = doc
	}
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	keys := folderKeys(&meta)
	lookup := b.generationLookupLocked()
	b.ensureTopicRevsLocked()
	var topics []displayTopic
	topicRevs := make(map[string]topicRevision, len(names))
	for _, name := range keys {
		if !wanted[name] {
			continue
		}
		summary := b.display.Topics[name]
		entries, err := b.displayEntriesLocked(name, summary)
		if err != nil {
			return nil, gen, held, err
		}
		doc, ok := metaByName[name]
		if !ok {
			doc = TopicDoc{Name: name}
		}
		topics = append(topics, displayTopic{Metadata: doc, Entries: entries, Facts: summary.Facts})
		topicRevs[name] = topicRevision{
			entryRev: b.topicEntryRev[name],
			itemsRev: b.topicItemsRev[name],
		}
		b.displayTopicRebuilds++
	}
	p := newDisplayProjection(meta, topics, b.display.References, lookup, slices.Clone(held), DisplayTail, b.display.ImagePaths)
	p.topicRevs = topicRevs
	p.holdRev = b.holdRev
	p.warm = &timelineWarmCache{}
	p.onTimelineCompute = func() { b.timelineViewComputes.Add(1) }
	return p, gen, held, nil
}

func (b *BoardDB) displayProjectionLocked(names []string) (*BoardDisplayProjection, uint64, []int, error) {
	gen, held := uint64(b.generation), b.heldIDsLocked()
	if b.closed {
		return nil, gen, held, fmt.Errorf("whiteboard board DB is closed")
	}
	if names == nil && b.displayProjection != nil && slices.Equal(held, b.displayHeld) {
		return b.displayProjection, gen, held, nil
	}
	if names != nil {
		if b.displayProjection != nil && slices.Equal(held, b.displayHeld) {
			return b.displayProjection.filterTopics(names), gen, held, nil
		}
		if b.prevDisplayProjection != nil && !b.dirtyDisplayFull {
			full, gen, held, err := b.displayProjectionLocked(nil)
			if err != nil {
				return nil, gen, held, err
			}
			return full.filterTopics(names), gen, held, nil
		}
		return b.displayTopicsColdLocked(names, gen, held)
	}
	if b.display == nil {
		b.display = buildBoardDisplay(b.state, nil, nil)
		b.dirtyDisplayFull = true
		b.prevDisplayProjection = nil
		b.dirtyDisplayTopics = nil
		b.resetTopicRevsLocked()
	}
	meta := boardMetadata(b.state)
	metaByName := make(map[string]TopicDoc, len(meta.Topics))
	for _, doc := range meta.Topics {
		metaByName[doc.Name] = doc
	}
	keys := folderKeys(&meta)
	lookup := b.generationLookupLocked()
	b.ensureTopicRevsLocked()

	prev := b.prevDisplayProjection
	incremental := prev != nil && !b.dirtyDisplayFull && len(prev.topics) == len(keys)
	if incremental {
		for i, name := range keys {
			if prev.topics[i].Metadata.Name != name {
				incremental = false
				break
			}
		}
	}

	topics := make([]displayTopic, len(keys))
	for i, name := range keys {
		if incremental && !b.dirtyDisplayTopics[name] {
			topics[i] = prev.topics[i]
			continue
		}
		summary := b.display.Topics[name]
		entries, err := b.displayEntriesLocked(name, summary)
		if err != nil {
			return nil, gen, held, err
		}
		doc, ok := metaByName[name]
		if !ok {
			doc = TopicDoc{Name: name}
		}
		topics[i] = displayTopic{Metadata: doc, Entries: entries, Facts: summary.Facts}
		b.displayTopicRebuilds++
	}

	topicRevs := make(map[string]topicRevision, len(keys))
	for _, name := range keys {
		topicRevs[name] = topicRevision{
			entryRev: b.topicEntryRev[name],
			itemsRev: b.topicItemsRev[name],
		}
	}
	nextTimelineCache, nextTimelineLocs := harvestTimelineCache(prev, topicRevs, b.holdRev)

	p := newDisplayProjection(meta, topics, b.display.References, lookup, slices.Clone(held), DisplayTail, b.display.ImagePaths)
	p.topicRevs = topicRevs
	p.holdRev = b.holdRev
	p.timelineCache = nextTimelineCache
	p.timelineLocs = nextTimelineLocs
	p.warm = &timelineWarmCache{}
	p.onTimelineCompute = func() { b.timelineViewComputes.Add(1) }

	b.displayProjection = p
	b.prevDisplayProjection = p
	b.dirtyDisplayTopics = nil
	b.dirtyDisplayFull = false
	b.displayHeld = slices.Clone(held)
	b.displayRead.Store(&boardDisplayRead{p, gen, slices.Clone(held)})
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
