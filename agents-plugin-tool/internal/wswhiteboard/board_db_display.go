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
// Format 8 makes a stored topic recap (<wb:topic recap>) win over the latest
// log/panel summary as the topic's head text. The same unreleased format also
// drops format 6's latest logs: every log folds ((8405)), so none is selected.
// Format 9 adds each topic's entry-derived last activity time (ActivityAt).
// Format 10 adds the canonical whole-history latest-message entry target.
// Format 11 adds immutable whole-history creation/reopen order coordinates.
// Format 12 widens live tail anchors to the contiguous foldable tail after
// the newest non-foldable entry (stopping at owner-input headers / DisplayTail).
const summaryFormat = 12

type boardDisplayRead struct {
	projection *BoardDisplayProjection
	generation uint64
	held       []int
}

type boardDisplayStamp struct{ Generation, Format int }
type topicDisplaySummary struct {
	TailRows []timelineShell `json:"-"`
	Entries  []Entry         `json:"-"`
	Facts    topicFacts
	Range    map[string]rangeEntryFact `json:"-"` // Warm-only; persisted as separate entry-keyed rows.
	// indexPanels is BoardIndex's budget-bounded newest-first panel prefix,
	// derived from the immutable Facts above; indexPanelTotal counts every
	// distinct panel so omissions stay exact. Warm-only.
	indexPanels      []IndexPanel `json:"-"`
	indexPanelTotal  int          `json:"-"`
	indexPanelsReady bool         `json:"-"`
	IDs              []string
	References       ReferenceLookup
}
type boardDisplayCache struct {
	Topics     map[string]*topicDisplaySummary `json:"-"`
	References ReferenceLookup
	ImagePaths []string
	// BoardIndex memos, warm-only and never persisted. Every mutation or
	// archive replacement publishes a fresh cache, so a memo can never
	// outlive the generation it was built from: one restore (nil-touched)
	// projection plus one last touched selection, each holding detached
	// masters that BoardIndex clones on the way out.
	indexBase       *BoardIndex `json:"-"`
	indexTouchedKey []string    `json:"-"`
	indexTouched    *BoardIndex `json:"-"`
	// indexHoldRev is the holdRev the memos were built under; hold writes
	// keep this cache, so a mismatch drops the memos (items carry Held).
	indexHoldRev uint64 `json:"-"`
	// indexRubberStampRev is the same for rubberStampRev (topics carry
	// RubberStamp).
	indexRubberStampRev uint64 `json:"-"`
}

type seqInputOverride struct {
	headers []inputHeader
	present bool
}

// preparedDisplay stages one write's display and index changes; nothing in
// it reaches BoardDB before tx.Commit().
type preparedDisplay struct {
	display    *boardDisplayCache
	crossDirty map[string]bool
	// resetIndexes drops the committed input/batch indexes after commit.
	resetIndexes bool
	// fullSummaryReset rebuilt every summary with no prior (DELETE-all write).
	fullSummaryReset bool
	// inputDeltas: per topic, Seq headers stamped by its appended suffix.
	inputDeltas  map[string]map[int][]inputHeader
	seqOverrides map[int]seqInputOverride
	// addedSeqs: per topic, new batch Seqs above batchSeqFloor.
	addedSeqs     map[string][]int
	newIndexedLen map[string]int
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
	return buildBoardDisplayWithFacts(state, prior, changed, nil, inputs...)
}

// collectTopicFactsLocked collects facts for state. Only the full committed
// b.state under b.mu may reuse cached parsed events; any other state (work
// clone, subset, detached) derives facts from that argument. Never loads
// history: a non-full state keeps the caller's lazy behaviour.
func (b *BoardDB) collectTopicFactsLocked(state *State) map[string]topicFacts {
	if state == nil {
		return nil
	}
	if b != nil && state == b.state && b.full {
		return collectTopicFactsFromParsed(state, b.stateEventsCacheLocked())
	}
	return collectTopicFacts(state)
}

// buildBoardDisplayLocked rebuilds the full display from committed b.state.
// Caller holds b.mu. Uncommitted/subset builds use buildBoardDisplay, which
// derives facts from its own state argument.
func (b *BoardDB) buildBoardDisplayLocked() *boardDisplayCache {
	return buildBoardDisplayWithFacts(b.state, nil, nil, b.collectTopicFactsLocked(b.state))
}

// buildBoardDisplayWithFacts is buildBoardDisplay with pre-collected facts.
// Supplied facts must be derived from state itself (the committed path
// passes full-state facts and rebuilds every topic); nil derives facts
// from the subset being built, sharing one collection between the
// projection fold and the range facts.
func buildBoardDisplayWithFacts(state *State, prior *boardDisplayCache, changed map[string]bool, supplied map[string]topicFacts, inputs ...map[int][]inputHeader) *boardDisplayCache {
	meta := boardMetadata(state)
	subset := meta
	subset.Topics = nil
	for _, doc := range state.Topics {
		if prior == nil || changed[doc.Name] || prior.Topics[doc.Name] == nil || prior.Topics[doc.Name].Range == nil {
			subset.Topics = append(subset.Topics, doc)
		}
	}
	rangeFacts := supplied
	if rangeFacts == nil {
		if len(inputs) > 0 {
			rangeFacts = collectTopicFactsWithInputs(&subset, inputs[0])
		} else {
			rangeFacts = collectTopicFacts(&subset)
		}
	}
	topics, _ := selectDisplayTopics(subset, DisplayTail, rangeFacts, nil)
	out := &boardDisplayCache{Topics: map[string]*topicDisplaySummary{}, References: NewReferenceLookup(&meta)}
	selected := map[string]displayTopic{}
	for _, topic := range topics {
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
					if _, done := f.Inputs[e.Seq]; done {
						continue
					}
					if h, ok := inputs[0][e.Seq]; ok {
						f.Inputs[e.Seq] = cloneInputHeaders(h)
					}
				}
			}
			full := rangeFacts[name]
			if len(inputs) > 0 {
				// Read-only local override: buildRangeFacts clones every
				// header it retains, and this copy is discarded after the
				// call, so the override graph needs no clone here.
				full.Inputs = inputs[0]
			}
			var entries []Entry
			doc := docsByName[name]
			if doc != nil {
				entries = doc.Entries
			}
			summary = &topicDisplaySummary{Entries: topic.Entries, Facts: f, Range: buildRangeFacts(full, entries), TailRows: timelineShells(entries)}
			for _, e := range topic.Entries {
				summary.IDs = append(summary.IDs, e.ID)
			}
			// Panel aliases and the topic summary still require full history.
			refState := meta
			refState.Items = nil
			refState.Topics = nil
			if doc != nil {
				refState.Topics = []TopicDoc{*doc}
			}
			summary.References = newNonEntryReferenceLookup(&refState)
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
	next := b.buildBoardDisplayLocked()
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
	b.invalidateNoticeRevisionLocked()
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
	b.resetInputIndexesLocked()
	// Revisions are reassigned lazily from the next ordered key walk; the
	// monotonic topicRevSeq keeps them distinct from every retired value.
	b.topicEntryRev = nil
	b.topicItemsRev = nil
}

// resetInputIndexesLocked drops every committed input/batch index. The next
// write reseeds them from committed State.
func (b *BoardDB) resetInputIndexesLocked() {
	b.inputTopics = nil
	b.mergedInputs = nil
	b.batchSeqTopics = nil
	b.topicBatchSeqs = nil
	b.topicIndexedLen = nil
	b.batchSeqFloor = 0
	b.batchSeqBytes = 0
}

// resetTopicRevsForKeysLocked assigns fresh revisions to every ordered key.
func (b *BoardDB) resetTopicRevsForKeysLocked(keys []string) {
	b.topicEntryRev = make(map[string]uint64, len(keys))
	b.topicItemsRev = make(map[string]uint64, len(keys))
	b.ensureTopicRevsForKeysLocked(keys)
}

// ensureTopicRevsForKeysLocked assigns revisions only to keys that lack one.
// Callers pass the ordered keys they already computed.
func (b *BoardDB) ensureTopicRevsForKeysLocked(keys []string) {
	if b.topicEntryRev == nil {
		b.topicEntryRev = make(map[string]uint64, len(keys))
	}
	if b.topicItemsRev == nil {
		b.topicItemsRev = make(map[string]uint64, len(keys))
	}
	for _, name := range keys {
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

// bumpTopicRevLocked advances one dirty topic's selected revisions and
// initializes a missing counterpart so no published revision reads as zero.
func (b *BoardDB) bumpTopicRevLocked(name string, entry, items bool) {
	if entry || b.topicEntryRev[name] == 0 {
		b.topicRevSeq++
		b.topicEntryRev[name] = b.topicRevSeq
	}
	if items || b.topicItemsRev[name] == 0 {
		b.topicRevSeq++
		b.topicItemsRev[name] = b.topicRevSeq
	}
}

// Hard bounds of the batch-Seq membership index (batchSeqTopics plus its
// topicBatchSeqs reverse). Evicted batches fall at or below batchSeqFloor and
// resolve their members from resident State, so invalidation stays exact.
const (
	maxBatchSeqIndexSeqs  = 256
	maxBatchSeqIndexBytes = 64 * 1024
)

// Residency estimates: one batch Seq key, and one (Seq, topic) membership
// held in both directions.
const batchSeqKeyBytes = 64

func batchSeqMemberBytes(name string) int { return 2 * (len(name) + 32) }

// scanTopicSuffix folds entries' stamped input headers (a later entry wins a
// Seq, as boardInputs does) and lists the distinct positive batch Seqs above
// floor in first-appearance order.
func scanTopicSuffix(entries []Entry, floor int) (map[int][]inputHeader, []int) {
	var inputs map[int][]inputHeader
	var seqs []int
	var seen map[int]bool
	for i := range entries {
		e := &entries[i]
		if e.Seq <= 0 {
			continue
		}
		if len(e.Inputs) > 0 {
			var headers []inputHeader
			if json.Unmarshal(e.Inputs, &headers) == nil {
				if inputs == nil {
					inputs = map[int][]inputHeader{}
				}
				inputs[e.Seq] = headers
			}
		}
		if e.Seq > floor && !seen[e.Seq] {
			if seen == nil {
				seen = map[int]bool{}
			}
			seen[e.Seq] = true
			seqs = append(seqs, e.Seq)
		}
	}
	return inputs, seqs
}

// initInputIndexesLocked seeds the indexes once from committed b.state. It
// reads only committed data, so a later rollback of the triggering write
// leaves them valid.
func (b *BoardDB) initInputIndexesLocked() {
	b.inputTopics = make(map[string]map[int][]inputHeader, len(b.state.Topics))
	b.mergedInputs = map[int][]inputHeader{}
	b.batchSeqTopics = map[int]map[string]bool{}
	b.topicBatchSeqs = make(map[string]map[int]bool, len(b.state.Topics))
	b.topicIndexedLen = make(map[string]int, len(b.state.Topics))
	b.batchSeqFloor, b.batchSeqBytes = 0, 0
	for i := range b.state.Topics {
		doc := &b.state.Topics[i]
		inputs, seqs := scanTopicSuffix(doc.Entries, 0)
		b.inputTopics[doc.Name] = inputs
		for seq, headers := range inputs {
			b.mergedInputs[seq] = headers
		}
		for _, seq := range seqs {
			b.addBatchSeqLocked(seq, doc.Name)
		}
		b.topicIndexedLen[doc.Name] = len(doc.Entries)
	}
	b.evictBatchSeqsLocked()
}

func (b *BoardDB) addBatchSeqLocked(seq int, name string) {
	topics := b.batchSeqTopics[seq]
	if topics == nil {
		topics = map[string]bool{}
		b.batchSeqTopics[seq] = topics
		b.batchSeqBytes += batchSeqKeyBytes
	}
	if topics[name] {
		return
	}
	topics[name] = true
	seqs := b.topicBatchSeqs[name]
	if seqs == nil {
		seqs = map[int]bool{}
		b.topicBatchSeqs[name] = seqs
	}
	seqs[seq] = true
	b.batchSeqBytes += batchSeqMemberBytes(name)
}

// evictBatchSeqsLocked retires the smallest batch Seqs until both bounds
// hold, advancing batchSeqFloor past each retired Seq.
func (b *BoardDB) evictBatchSeqsLocked() {
	if len(b.batchSeqTopics) <= maxBatchSeqIndexSeqs && b.batchSeqBytes <= maxBatchSeqIndexBytes {
		return
	}
	order := make([]int, 0, len(b.batchSeqTopics))
	for seq := range b.batchSeqTopics {
		order = append(order, seq)
	}
	slices.Sort(order)
	for _, seq := range order {
		if len(b.batchSeqTopics) <= maxBatchSeqIndexSeqs && b.batchSeqBytes <= maxBatchSeqIndexBytes {
			break
		}
		for name := range b.batchSeqTopics[seq] {
			if seqs := b.topicBatchSeqs[name]; seqs != nil {
				delete(seqs, seq)
				if len(seqs) == 0 {
					delete(b.topicBatchSeqs, name)
				}
			}
			b.batchSeqBytes -= batchSeqMemberBytes(name)
		}
		delete(b.batchSeqTopics, seq)
		b.batchSeqBytes -= batchSeqKeyBytes
		b.batchSeqFloor = max(b.batchSeqFloor, seq)
	}
}

// applyPreparedInputIndexesLocked publishes a prepared write's index deltas.
// Call it only after tx.Commit().
func (b *BoardDB) applyPreparedInputIndexesLocked(prepared preparedDisplay) {
	for name, delta := range prepared.inputDeltas {
		bySeq := b.inputTopics[name]
		if bySeq == nil {
			bySeq = make(map[int][]inputHeader, len(delta))
			b.inputTopics[name] = bySeq
		}
		for seq, headers := range delta {
			bySeq[seq] = headers
		}
	}
	for seq, ov := range prepared.seqOverrides {
		if ov.present {
			b.mergedInputs[seq] = ov.headers
		} else {
			delete(b.mergedInputs, seq)
		}
	}
	for name, n := range prepared.newIndexedLen {
		b.topicIndexedLen[name] = n
	}
	for name, seqs := range prepared.addedSeqs {
		for _, seq := range seqs {
			if seq > b.batchSeqFloor {
				b.addBatchSeqLocked(seq, name)
			}
		}
	}
	b.evictBatchSeqsLocked()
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

func summaryRebuilt(prior *boardDisplayCache, changed map[string]bool, name string) bool {
	return changed[name] || prior.Topics[name] == nil || prior.Topics[name].Range == nil
}

// refreshCrossDirtyLocked propagates selected input headers ONLY to untouched
// topics sharing an affected batch Seq, copying each summary it changes and
// retargeting its live tail anchors/spans when owner-input boundaries change.
func (b *BoardDB) refreshCrossDirtyLocked(next *boardDisplayCache, work *State, candidates map[string]bool, lookupInput func(int) ([]inputHeader, bool)) map[string]bool {
	var actual map[string]bool
	var docsByName map[string]*TopicDoc
	var itemsByTopic map[string]map[int]Item
	for name := range candidates {
		summary := next.Topics[name]
		if summary == nil {
			continue
		}
		h := map[int][]inputHeader{}
		for seq := range summary.Facts.Timeline.FirstBatch {
			if v, ok := lookupInput(seq); ok {
				h[seq] = cloneInputHeaders(v)
			}
		}
		rangeFacts := refreshRangeInputsLookup(summary.Range, lookupInput)
		if !inputHeaderMapsEqual(h, summary.Facts.Inputs) || !reflect.DeepEqual(rangeFacts, summary.Range) {
			cp := *summary
			cp.Facts.Inputs = h
			cp.Range = rangeFacts
			if work != nil {
				if docsByName == nil {
					docsByName = make(map[string]*TopicDoc, len(work.Topics))
					for i := range work.Topics {
						docsByName[work.Topics[i].Name] = &work.Topics[i]
					}
					itemsByTopic = map[string]map[int]Item{}
					for _, item := range work.Items {
						byID := itemsByTopic[item.Topic]
						if byID == nil {
							byID = map[int]Item{}
							itemsByTopic[item.Topic] = byID
						}
						byID[item.ID] = item
					}
				}
				if doc := docsByName[name]; doc != nil {
					shells := summary.TailRows
					if shells == nil {
						if b != nil && b.db != nil {
							if loaded, err := b.tailShellsLocked(name, summary); err == nil {
								shells = loaded
							}
						}
						if shells == nil {
							shells = timelineShells(doc.Entries)
							if shells == nil {
								shells = []timelineShell{}
							}
						}
					}
					cp.TailRows = shells
					cp.Facts.Timeline = retargetTimeline(cp.Facts.Timeline, shells, doc.Entries, DisplayTail, cp.Facts.Stream, h, itemsByTopic[name])
				}
			}
			next.Topics[name] = &cp
			if actual == nil {
				actual = map[string]bool{}
			}
			actual[name] = true
		}
	}
	return actual
}

// prepareDisplayLocked derives the next persisted display summaries without
// mutating committed indexes. Only an absent cache or a LoadedAt change
// rebuilds every summary; structural topic changes keep unchanged summary
// pointers so writeBoardDisplay skips their rows. The published projection
// is invalidated separately by the caller.
func (b *BoardDB) prepareDisplayLocked(work *State, delta boardDeltaChanges) preparedDisplay {
	if b.display == nil || work.LoadedAt != b.state.LoadedAt {
		return preparedDisplay{
			display:          buildBoardDisplay(work, nil, nil),
			resetIndexes:     true,
			fullSummaryReset: true,
		}
	}
	if b.inputTopics == nil || b.mergedInputs == nil || b.batchSeqTopics == nil || b.topicBatchSeqs == nil || b.topicIndexedLen == nil {
		b.initInputIndexesLocked()
	}
	changed := delta.summaryTopics
	if delta.structural && !delta.appendOnly {
		return b.prepareRestructuredDisplayLocked(work, changed)
	}

	inputDeltas := map[string]map[int][]inputHeader{}
	addedSeqs := map[string][]int{}
	newIndexedLen := map[string]int{}
	affectedSeqs := map[int]bool{}
	rebuiltTopics := map[string]bool{}
	for i := range work.Topics {
		doc := &work.Topics[i]
		name := doc.Name
		if summaryRebuilt(b.display, changed, name) {
			rebuiltTopics[name] = true
		}
		prevLen, indexed := b.topicIndexedLen[name]
		if indexed && len(doc.Entries) == prevLen {
			continue
		}
		if indexed && len(doc.Entries) < prevLen {
			// Append-only validation forbids this; stay exact regardless.
			return b.prepareRestructuredDisplayLocked(work, changed)
		}
		if !indexed {
			prevLen = 0
		}
		// Only the appended suffix can add input headers or batch members.
		inputs, seqs := scanTopicSuffix(doc.Entries[prevLen:], b.batchSeqFloor)
		newIndexedLen[name] = len(doc.Entries)
		if len(seqs) > 0 {
			addedSeqs[name] = seqs
		}
		if len(inputs) > 0 {
			old := b.inputTopics[name]
			for seq, headers := range inputs {
				if oldH, ok := old[seq]; !ok || !reflect.DeepEqual(oldH, headers) {
					affectedSeqs[seq] = true
				}
			}
			inputDeltas[name] = inputs
		}
	}

	var seqOverrides map[int]seqInputOverride
	var candidateCrossDirty map[string]bool
	if len(affectedSeqs) > 0 {
		topicIndex := make(map[string]int, len(work.Topics))
		for i := range work.Topics {
			topicIndex[work.Topics[i].Name] = i
		}
		// Members of this write's new batches.
		addedBySeq := map[int][]string{}
		for name, seqs := range addedSeqs {
			for _, seq := range seqs {
				if affectedSeqs[seq] {
					addedBySeq[seq] = append(addedBySeq[seq], name)
				}
			}
		}
		// Evicted batches resolve members from resident State (exact).
		var floorMembers map[int][]string
		for seq := range affectedSeqs {
			if seq <= b.batchSeqFloor {
				if floorMembers == nil {
					floorMembers = map[int][]string{}
				}
				floorMembers[seq] = nil
			}
		}
		if floorMembers != nil {
			for i := range work.Topics {
				doc := &work.Topics[i]
				var hit map[int]bool
				for j := range doc.Entries {
					seq := doc.Entries[j].Seq
					if _, ok := floorMembers[seq]; !ok || hit[seq] {
						continue
					}
					if hit == nil {
						hit = map[int]bool{}
					}
					hit[seq] = true
					floorMembers[seq] = append(floorMembers[seq], doc.Name)
				}
			}
		}
		members := func(seq int, visit func(string)) {
			if seq <= b.batchSeqFloor {
				for _, t := range floorMembers[seq] {
					visit(t)
				}
				return
			}
			for t := range b.batchSeqTopics[seq] {
				visit(t)
			}
			for _, t := range addedBySeq[seq] {
				visit(t)
			}
		}
		topicInput := func(t string, seq int) ([]inputHeader, bool) {
			if h, ok := inputDeltas[t][seq]; ok {
				return h, true
			}
			h, ok := b.inputTopics[t][seq]
			return h, ok
		}
		seqOverrides = make(map[int]seqInputOverride, len(affectedSeqs))
		for seq := range affectedSeqs {
			var winner []inputHeader
			bestIdx := -1
			members(seq, func(t string) {
				idx, ok := topicIndex[t]
				if !ok || idx <= bestIdx {
					return
				}
				if h, ok := topicInput(t, seq); ok {
					bestIdx = idx
					winner = h
				}
			})
			ov := seqInputOverride{headers: winner, present: bestIdx >= 0}
			seqOverrides[seq] = ov
			prevH, prevPresent := b.mergedInputs[seq]
			if ov.present != prevPresent || !reflect.DeepEqual(ov.headers, prevH) {
				members(seq, func(t string) {
					if !rebuiltTopics[t] {
						if candidateCrossDirty == nil {
							candidateCrossDirty = map[string]bool{}
						}
						candidateCrossDirty[t] = true
					}
				})
			}
		}
	}

	lookupInput := func(seq int) ([]inputHeader, bool) {
		if ov, ok := seqOverrides[seq]; ok {
			return ov.headers, ov.present
		}
		v, ok := b.mergedInputs[seq]
		return v, ok
	}

	var inputsForChanged map[int][]inputHeader
	if len(affectedSeqs) == 0 {
		// Read-only reuse of committed merged inputs avoids copying across all topics.
		inputsForChanged = b.mergedInputs
	} else {
		// Rebuilt topics' own entries name every Seq they render, including
		// batches already evicted below batchSeqFloor.
		inputsForChanged = map[int][]inputHeader{}
		for i := range work.Topics {
			doc := &work.Topics[i]
			if !rebuiltTopics[doc.Name] {
				continue
			}
			for j := range doc.Entries {
				seq := doc.Entries[j].Seq
				if seq <= 0 {
					continue
				}
				if _, done := inputsForChanged[seq]; done {
					continue
				}
				if h, ok := lookupInput(seq); ok {
					inputsForChanged[seq] = h
				}
			}
		}
	}

	next := buildBoardDisplay(work, b.display, changed, inputsForChanged)
	return preparedDisplay{
		display:       next,
		crossDirty:    b.refreshCrossDirtyLocked(next, work, candidateCrossDirty, lookupInput),
		inputDeltas:   inputDeltas,
		seqOverrides:  seqOverrides,
		addedSeqs:     addedSeqs,
		newIndexedLen: newIndexedLen,
	}
}

// prepareRestructuredDisplayLocked handles topic delete, rename and reorder
// under an unchanged LoadedAt. It keeps every unchanged summary pointer,
// recomputes the board-wide batch winners (topic order decides ties) and
// refreshes only topics whose batch winner actually moved. Indexes are
// reset after commit.
func (b *BoardDB) prepareRestructuredDisplayLocked(work *State, changed map[string]bool) preparedDisplay {
	merged := map[int][]inputHeader{}
	for i := range work.Topics {
		doc := &work.Topics[i]
		var bySeq map[int][]inputHeader
		if n, ok := b.topicIndexedLen[doc.Name]; ok && n == len(doc.Entries) {
			bySeq = b.inputTopics[doc.Name]
		} else {
			bySeq, _ = scanTopicSuffix(doc.Entries, 0)
		}
		for seq, headers := range bySeq {
			merged[seq] = headers
		}
	}
	affected := map[int]bool{}
	for seq, headers := range merged {
		if old, ok := b.mergedInputs[seq]; !ok || !reflect.DeepEqual(old, headers) {
			affected[seq] = true
		}
	}
	for seq := range b.mergedInputs {
		if _, ok := merged[seq]; !ok {
			affected[seq] = true
		}
	}
	var candidates map[string]bool
	if len(affected) > 0 {
		for i := range work.Topics {
			doc := &work.Topics[i]
			if summaryRebuilt(b.display, changed, doc.Name) {
				continue
			}
			for j := range doc.Entries {
				if affected[doc.Entries[j].Seq] {
					if candidates == nil {
						candidates = map[string]bool{}
					}
					candidates[doc.Name] = true
					break
				}
			}
		}
	}
	lookupInput := func(seq int) ([]inputHeader, bool) {
		h, ok := merged[seq]
		return h, ok
	}
	next := buildBoardDisplay(work, b.display, changed, merged)
	return preparedDisplay{
		display:      next,
		crossDirty:   b.refreshCrossDirtyLocked(next, work, candidates, lookupInput),
		resetIndexes: true,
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
		b.display = b.buildBoardDisplayLocked()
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
	b.ensureTopicRevsForKeysLocked(keys)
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
		topics = append(topics, displayTopic{Metadata: doc, Entries: entries, Facts: cloneTopicFacts(summary.Facts)})
		topicRevs[name] = topicRevision{
			entryRev: b.topicEntryRev[name],
			itemsRev: b.topicItemsRev[name],
		}
		b.displayTopicRebuilds++
	}
	p := newDisplayProjection(meta, topics, b.display.References, lookup, slices.Clone(held), DisplayTail, b.display.ImagePaths)
	p.topicRevs = topicRevs
	p.holdRev = b.holdRev
	p.epoch = projectionEpochSeq.Add(1)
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
	resetRevs := false
	if b.display == nil {
		b.display = b.buildBoardDisplayLocked()
		b.dirtyDisplayFull = true
		b.prevDisplayProjection = nil
		b.dirtyDisplayTopics = nil
		resetRevs = true
	}
	meta := boardMetadata(b.state)
	metaByName := make(map[string]TopicDoc, len(meta.Topics))
	for _, doc := range meta.Topics {
		metaByName[doc.Name] = doc
	}
	keys := folderKeys(&meta)
	lookup := b.generationLookupLocked()
	if resetRevs {
		b.resetTopicRevsForKeysLocked(keys)
	} else {
		b.ensureTopicRevsForKeysLocked(keys)
	}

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
		topics[i] = displayTopic{Metadata: doc, Entries: entries, Facts: cloneTopicFacts(summary.Facts)}
		b.displayTopicRebuilds++
	}

	topicRevs := make(map[string]topicRevision, len(keys))
	for _, name := range keys {
		topicRevs[name] = topicRevision{
			entryRev: b.topicEntryRev[name],
			itemsRev: b.topicItemsRev[name],
		}
	}
	nextTimelineCache, nextTimelineLocs := harvestTimelineCache(prev, &meta, topicRevs, b.holdRev)

	p := newDisplayProjection(meta, topics, b.display.References, lookup, slices.Clone(held), DisplayTail, b.display.ImagePaths)
	p.topicRevs = topicRevs
	p.holdRev = b.holdRev
	p.epoch = projectionEpochSeq.Add(1)
	p.setTimelineBase(nextTimelineCache)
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
