// Board database snapshots and updates.
package wswhiteboard

import (
	"bytes"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
)

// State returns a detached copy of the complete in-memory board.
func (b *BoardDB) Snapshot() (*State, uint64) {
	b.observe("state-snapshot")
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureFullLocked(); err != nil {
		b.logf("whiteboard snapshot: %v", err)
		return nil, uint64(b.generation)
	}
	if b.state == nil {
		return nil, uint64(b.generation)
	}
	return b.state.clone(), uint64(b.generation)
}

func (b *BoardDB) Revision() uint64 { b.mu.Lock(); defer b.mu.Unlock(); return uint64(b.generation) }

// Instance identifies this open board for the process lifetime: a reopened or
// recreated board gets a new one, so Instance with Revision names one content
// state, which a reader can key on without cloning the state (Snapshot).
func (b *BoardDB) Instance() uint64 { return b.instance }

func (b *BoardDB) State() *State {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureFullLocked(); err != nil {
		b.logf("whiteboard state: %v", err)
		return nil
	}
	if b.state == nil {
		return nil
	}
	return b.state.clone()
}

// Update applies one in-memory mutation and commits only changed rows in one
// transaction. A byte-for-byte unchanged State opens no transaction.
func (b *BoardDB) Update(fn func(*State) error) error {
	return b.UpdateWithBundles(func(s *State) ([]MockupBundle, error) {
		return nil, fn(s)
	})
}

// UpdateWithBundles applies one in-memory mutation and commits any new rows
// plus accompanying mockup snapshot bundles in the same transaction.
func (b *BoardDB) UpdateWithBundles(fn func(*State) ([]MockupBundle, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return fmt.Errorf("whiteboard board DB is closed")
	}
	return b.updateLockedWithBundles(fn)
}

func (b *BoardDB) updateLocked(fn func(*State) error) error {
	return b.updateLockedWithBundles(func(s *State) ([]MockupBundle, error) {
		return nil, fn(s)
	})
}

func (b *BoardDB) updateLockedWithBundles(fn func(*State) ([]MockupBundle, error)) error {
	if err := b.ensureFullLocked(); err != nil {
		return err
	}
	work := b.state.cloneCoW()
	bundles, err := fn(work)
	if err != nil {
		return err
	}
	work.MetadataRevision = max(work.MetadataRevision, b.state.MetadataRevision)
	if work.StaleNudgeRevision == "" {
		work.StaleNudgeRevision = b.state.StaleNudgeRevision
	}
	if len(bundles) == 0 && b.state.Seq == work.Seq && b.state.EntrySeq == work.EntrySeq && reflect.DeepEqual(b.state, work) {
		return nil
	}
	// Preserve the existing detached-callback contract (mcp/whiteboard_store.go
	// retains record.Whiteboard past fn) before sharing selected payloads with
	// the immutable projection and generation lookup.
	work = work.clone()
	beforeRows, afterRows, changedTopics, err := boardRowsDelta(b.state, work, b.topicDirs, b.nextTopic)
	if err != nil {
		return err
	}
	display := b.prepareDisplayLocked(work, changedTopics)
	bundleMap := mockupBundleMap(bundles)
	if err := b.hit("transaction-begin"); err != nil {
		return err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	nextRevisionSlot := 1
	if b.revisionSlot == 1 {
		nextRevisionSlot = 2
	}
	clearAllHolds, clearHoldIDs := boardHoldClears(b.state, work, b.holds)
	insertedBundles, err := boardWriteDelta(tx, beforeRows, afterRows, b.generation+1, b.importedGeneration, nextRevisionSlot, b.state, work, bundleMap)
	if err != nil {
		return err
	}
	if err := boardApplyHoldClears(tx, clearAllHolds, clearHoldIDs); err != nil {
		return err
	}
	if err := writeBoardDisplay(tx, display, b.display, afterRows.Dirs, b.generation+1); err != nil {
		return err
	}
	if err := b.hit("transaction-before-commit"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if work.MetadataRevision != b.state.MetadataRevision || work.StaleNudgeRevision != b.state.StaleNudgeRevision {
		b.revisionSlot = nextRevisionSlot
	}
	if clearAllHolds {
		b.holds = map[int]boardItemHold{}
	} else {
		for _, id := range clearHoldIDs {
			delete(b.holds, id)
		}
	}
	b.generation++
	b.nextTopic = afterRows.NextTopic
	b.topicDirs = afterRows.Dirs
	b.topicDirsRev++
	b.stateEventsCache = nil
	b.noticePlans = nil
	if b.entryLookup != nil && b.entryLookup.state == nil {
		b.entryLookup.state = b.state
	}
	b.state = work
	b.display, b.displayProjection = display, nil
	b.displayRead.Store(nil)
	b.inputTopics = display.inputTopics
	for _, bundle := range insertedBundles {
		b.mockups[bundle.EntryID] = bundle.SHA256
		b.mockupRoots[bundle.EntryID] = bundle.RootFile
		b.mockupSizes[bundle.EntryID] = int64(len(bundle.Zip))
	}
	b.armCheckpointLocked()
	return nil
}

func boardWriteDelta(tx *sql.Tx, before, after boardDBRows, generation, imported, revisionSlot int, beforeState, afterState *State, bundles map[string]MockupBundle) ([]MockupBundle, error) {
	for dir, old := range before.Topics {
		if _, ok := after.Topics[dir]; !ok {
			if old.EntryCount != 0 || len(old.Entries) != 0 {
				return nil, fmt.Errorf("whiteboard: cannot remove topic entry history")
			}
			if _, err := tx.Exec(`DELETE FROM topics WHERE topic_dir=?`, dir); err != nil {
				return nil, err
			}
		}
	}
	var insertedBundles []MockupBundle
	for _, row := range after.Topics {
		if row.MetaChanged {
			if _, err := tx.Exec(`INSERT INTO topics(topic_dir,topic_key,position,topic_json) VALUES(?,?,?,?) ON CONFLICT(topic_dir) DO UPDATE SET topic_key=excluded.topic_key,position=excluded.position,topic_json=excluded.topic_json`, row.Dir, row.Key, row.Position, row.Data); err != nil {
				return nil, err
			}
		}
		for _, entry := range row.Entries {
			if entry.Seq <= beforeState.EntrySeq {
				return nil, fmt.Errorf("whiteboard: new entry reuses sequence %q", entry.ID)
			}
			if _, err := tx.Exec(`INSERT INTO entries(entry_id,entry_seq,topic_dir,entry_json) VALUES(?,?,?,?)`, entry.ID, entry.Seq, row.Dir, entry.Data); err != nil {
				return nil, err
			}
			if entry.PanelBody != nil {
				if _, err := tx.Exec(`INSERT INTO panels(entry_id,body) VALUES(?,?)`, entry.ID, *entry.PanelBody); err != nil {
					return nil, err
				}
			}
			if bundle, ok := bundles[entry.ID]; ok {
				if _, err := tx.Exec(
					`INSERT INTO mockup_bundles(entry_id,root_file,sha256,bundle,byte_size,file_count,created_at) VALUES(?,?,?,?,?,?,?)`,
					entry.ID, bundle.RootFile, bundle.SHA256, bundle.Zip, bundle.ByteSize, bundle.FileCount, bundle.CreatedAt,
				); err != nil {
					return nil, err
				}
				insertedBundles = append(insertedBundles, bundle)
			}
		}
	}
	if afterState.EntrySeq < beforeState.EntrySeq || afterState.PanelCounter < beforeState.PanelCounter {
		return nil, fmt.Errorf("whiteboard: entry/panel counters cannot decrease")
	}
	if _, err := tx.Exec(`UPDATE board_meta SET generation=?,imported_generation=?,next_topic=?,state_json=?,item_order_json=? WHERE id=1`, generation, imported, after.NextTopic, after.State, after.ItemOrder); err != nil {
		return nil, err
	}
	if afterState.MetadataRevision != beforeState.MetadataRevision || afterState.StaleNudgeRevision != beforeState.StaleNudgeRevision {
		if _, err := tx.Exec(`INSERT INTO revision_receipts(slot,generation,metadata_revision,stale_nudge_revision) VALUES(?,?,?,?) ON CONFLICT(slot) DO UPDATE SET generation=excluded.generation,metadata_revision=excluded.metadata_revision,stale_nudge_revision=excluded.stale_nudge_revision`, revisionSlot, generation, afterState.MetadataRevision, afterState.StaleNudgeRevision); err != nil {
			return nil, err
		}
	}
	if afterState.LoadedAt != "" && afterState.LoadedAt != beforeState.LoadedAt {
		if _, err := tx.Exec(`INSERT INTO load_floors(generation,loaded_at) VALUES(?,?)`, generation, afterState.LoadedAt); err != nil {
			return nil, err
		}
	}
	return insertedBundles, nil
}

func entriesEqual(a, b Entry) bool {
	if a.ID != b.ID || a.Kind != b.Kind || a.PanelID != b.PanelID ||
		a.PanelName != b.PanelName || a.LegacyContent != b.LegacyContent ||
		a.ItemID != b.ItemID || a.Recap != b.Recap || a.Text != b.Text ||
		a.Role != b.Role || a.About != b.About || a.ForPanel != b.ForPanel ||
		a.ForEntry != b.ForEntry || a.At != b.At || a.Imported != b.Imported ||
		a.InputsFloor != b.InputsFloor || a.Seq != b.Seq || a.AnswerSentAt != b.AnswerSentAt {
		return false
	}
	if !bytes.Equal(a.TopicState, b.TopicState) ||
		!bytes.Equal(a.TopicRelation, b.TopicRelation) ||
		!bytes.Equal(a.AgentEvent, b.AgentEvent) ||
		!bytes.Equal(a.BoardNotice, b.BoardNotice) ||
		!bytes.Equal(a.WaitingOn, b.WaitingOn) ||
		!bytes.Equal(a.UnblockedReceipt, b.UnblockedReceipt) ||
		!bytes.Equal(a.Inputs, b.Inputs) {
		return false
	}
	if (a.Mockup == nil) != (b.Mockup == nil) {
		return false
	}
	if a.Mockup != nil && *a.Mockup != *b.Mockup {
		return false
	}
	if len(a.unknown) != len(b.unknown) {
		return false
	}
	for k, v := range a.unknown {
		bv, ok := b.unknown[k]
		if !ok || !bytes.Equal(v, bv) {
			return false
		}
	}
	return true
}

func buildTopicMeta(state *State, key string, itemsByTopic map[string][]Item) (boardDBTopic, []Entry) {
	topic := boardDBTopic{
		Closed: slices.Contains(state.ClosedTopics, key),
		Items:  itemsByTopic[key],
	}
	if label, ok := state.Labels[key]; ok {
		topic.Label = &label
	}
	if result, ok := state.CloseResults[key]; ok {
		topic.CloseResult = &result
	}
	var entries []Entry
	if doc := folderDoc(state, key); doc != nil {
		cp := *doc
		entries = cp.Entries
		cp.Entries = nil
		topic.Doc = &cp
	}
	return topic, entries
}

// boardRowsDelta computes only the changed topics and newly appended entries
// between committed state before and candidate state after, avoiding O(N)
// JSON marshaling of unchanged historical entries and topics on every write.
func boardRowsDelta(before, after *State, known map[string]string, nextTopic int) (boardDBRows, boardDBRows, map[string]bool, error) {
	beforeRows := boardDBRows{Topics: map[string]boardDBTopicRow{}, Dirs: map[string]string{}, NextTopic: nextTopic}
	type oldTopicMeta struct {
		key      string
		position int
		meta     boardDBTopic
	}
	type oldEntryRef struct {
		dir   string
		entry Entry
	}
	oldItems := make(map[string][]Item, len(known))
	for _, item := range before.Items {
		oldItems[item.Topic] = append(oldItems[item.Topic], item)
	}
	oldTopics := make(map[string]oldTopicMeta, len(known))
	oldEntries := map[string]oldEntryRef{}
	beforeKeys := folderKeys(before)
	beforeUsed := make(map[string]bool, len(beforeKeys))
	for pos, key := range beforeKeys {
		dir := known[key]
		if dir == "" {
			beforeRows.NextTopic++
			dir = fmt.Sprintf("t%d", beforeRows.NextTopic)
		}
		if !folderDirID(dir) || beforeUsed[dir] {
			return beforeRows, boardDBRows{}, nil, fmt.Errorf("whiteboard: invalid or duplicate topic mapping")
		}
		beforeUsed[dir] = true
		beforeRows.Dirs[key] = dir
		meta, entries := buildTopicMeta(before, key, oldItems)
		oldTopics[dir] = oldTopicMeta{key: key, position: pos, meta: meta}
		beforeRows.Topics[dir] = boardDBTopicRow{Dir: dir, Key: key, Position: pos, EntryCount: len(entries)}
		for _, e := range entries {
			oldEntries[e.ID] = oldEntryRef{dir: dir, entry: e}
		}
	}

	afterRows := boardDBRows{Topics: map[string]boardDBTopicRow{}, Dirs: map[string]string{}, NextTopic: nextTopic}
	global := *after
	global.Items, global.Topics, global.Labels, global.CloseResults = nil, nil, nil, nil
	afterRows.State = folderJSON(&global)
	order := make([]int, 0, len(after.Items))
	newItems := make(map[string][]Item, len(after.Topics))
	for _, item := range after.Items {
		order = append(order, item.ID)
		newItems[item.Topic] = append(newItems[item.Topic], item)
	}
	afterRows.ItemOrder = folderJSON(order)

	keys := folderKeys(after)
	used := make(map[string]bool, len(keys))
	entryIDs := make(map[string]bool, len(oldEntries)+4)
	seenOld := 0
	panelOwners := map[string]string{}
	changedTopics := map[string]bool{}
	for pos, key := range keys {
		dir := ""
		for oldKey, oldDir := range known {
			if !used[oldDir] && !slices.Contains(keys, oldKey) && before.topicKnown(oldKey) && folderSameTopic(before, after, oldKey, key) {
				dir = oldDir
				break
			}
		}
		if dir == "" {
			dir = known[key]
		}
		if dir == "" {
			afterRows.NextTopic++
			dir = fmt.Sprintf("t%d", afterRows.NextTopic)
		}
		if !folderDirID(dir) || used[dir] {
			return beforeRows, afterRows, nil, fmt.Errorf("whiteboard: invalid or duplicate topic mapping")
		}
		used[dir] = true
		afterRows.Dirs[key] = dir

		meta, entries := buildTopicMeta(after, key, newItems)
		oldT, existedTopic := oldTopics[dir]
		metaChanged := !existedTopic || oldT.key != key || oldT.position != pos || !reflect.DeepEqual(oldT.meta, meta)
		row := boardDBTopicRow{Dir: dir, Key: key, Position: pos, MetaChanged: metaChanged, EntryCount: len(entries)}
		if metaChanged {
			row.Data = folderJSON(meta)
			changedTopics[key] = true
		}

		last := 0
		for _, entry := range entries {
			seq := folderNumber(entry.ID, "e")
			if seq <= last || seq > after.EntrySeq || entryIDs[entry.ID] {
				return beforeRows, afterRows, nil, fmt.Errorf("whiteboard: invalid entry sequence %q", entry.ID)
			}
			last = seq
			entryIDs[entry.ID] = true
			if err := folderValidEntry(entry, after.PanelCounter); err != nil {
				return beforeRows, afterRows, nil, err
			}
			if entry.Kind == EntryPanel {
				if owner := panelOwners[entry.PanelID]; owner != "" && owner != key {
					return beforeRows, afterRows, nil, fmt.Errorf("whiteboard: panel %s belongs to multiple topics", entry.PanelID)
				}
				panelOwners[entry.PanelID] = key
			}
			if prior, existed := oldEntries[entry.ID]; existed {
				if prior.dir != dir || !entriesEqual(prior.entry, entry) {
					return beforeRows, afterRows, nil, fmt.Errorf("whiteboard topic %q: entries are append-only", key)
				}
				seenOld++
				continue
			}
			if seq <= before.EntrySeq {
				return beforeRows, afterRows, nil, fmt.Errorf("whiteboard: new entry reuses sequence %q", entry.ID)
			}
			er := boardDBEntryRow{Seq: seq, ID: entry.ID, TopicDir: dir}
			if entry.Kind == EntryPanel {
				body := entry.Text
				er.PanelBody = &body
				entry.Text = ""
			}
			er.Data = folderJSON(entry)
			row.Entries = append(row.Entries, er)
			changedTopics[key] = true
		}
		afterRows.Topics[dir] = row
	}
	if seenOld != len(oldEntries) {
		for id := range oldEntries {
			if !entryIDs[id] {
				return beforeRows, afterRows, nil, fmt.Errorf("whiteboard: entries are append-only; missing %s", id)
			}
		}
	}
	return beforeRows, afterRows, changedTopics, nil
}

func boardRows(state *State, known map[string]string, nextTopic int, before *State) (boardDBRows, error) {
	rows := boardDBRows{Topics: map[string]boardDBTopicRow{}, Dirs: map[string]string{}, NextTopic: nextTopic}
	global := *state
	global.Items, global.Topics, global.Labels, global.CloseResults = nil, nil, nil, nil
	rows.State = folderJSON(&global)
	order := make([]int, 0, len(state.Items))
	for _, item := range state.Items {
		order = append(order, item.ID)
	}
	rows.ItemOrder = folderJSON(order)
	keys := folderKeys(state)
	used := map[string]bool{}
	entryIDs := map[string]bool{}
	panelOwners := map[string]string{}
	for pos, key := range keys {
		dir := ""
		if before != nil {
			for oldKey, oldDir := range known {
				if !used[oldDir] && !slices.Contains(keys, oldKey) && before.topicKnown(oldKey) && folderSameTopic(before, state, oldKey, key) {
					dir = oldDir
					break
				}
			}
		}
		if dir == "" {
			dir = known[key]
		}
		if dir == "" {
			rows.NextTopic++
			dir = fmt.Sprintf("t%d", rows.NextTopic)
		}
		if !folderDirID(dir) || used[dir] {
			return rows, fmt.Errorf("whiteboard: invalid or duplicate topic mapping")
		}
		used[dir] = true
		rows.Dirs[key] = dir
		topic := boardDBTopic{Closed: slices.Contains(state.ClosedTopics, key)}
		if label, ok := state.Labels[key]; ok {
			topic.Label = &label
		}
		if result, ok := state.CloseResults[key]; ok {
			topic.CloseResult = &result
		}
		for _, item := range state.Items {
			if item.Topic == key {
				topic.Items = append(topic.Items, item)
			}
		}
		var entries []Entry
		if doc := folderDoc(state, key); doc != nil {
			copy := *doc
			entries = copy.Entries
			copy.Entries = nil
			topic.Doc = &copy
		}
		row := boardDBTopicRow{Dir: dir, Key: key, Position: pos, Data: folderJSON(topic)}
		last := 0
		for _, entry := range entries {
			seq := folderNumber(entry.ID, "e")
			if seq <= last || seq > state.EntrySeq || entryIDs[entry.ID] {
				return rows, fmt.Errorf("whiteboard: invalid entry sequence %q", entry.ID)
			}
			last = seq
			entryIDs[entry.ID] = true
			if err := folderValidEntry(entry, state.PanelCounter); err != nil {
				return rows, err
			}
			if entry.Kind == EntryPanel {
				if owner := panelOwners[entry.PanelID]; owner != "" && owner != key {
					return rows, fmt.Errorf("whiteboard: panel %s belongs to multiple topics", entry.PanelID)
				}
				panelOwners[entry.PanelID] = key
			}
			er := boardDBEntryRow{Seq: seq, ID: entry.ID, TopicDir: dir}
			if entry.Kind == EntryPanel {
				body := entry.Text
				er.PanelBody = &body
				entry.Text = ""
			}
			er.Data = folderJSON(entry)
			row.Entries = append(row.Entries, er)
		}
		rows.Topics[dir] = row
	}
	return rows, nil
}
