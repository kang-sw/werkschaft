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
//
// The callback receives a fully detached deep copy of the board: it may edit
// any field in place, return an error, or retain the pointer past return, and
// none of that can reach the committed board, its snapshots, projections or
// lookups. Rewrites of existing entries fail append-only validation.
func (b *BoardDB) Update(fn func(*State) error) error {
	return b.UpdateWithBundles(func(s *State) ([]MockupBundle, error) {
		return nil, fn(s)
	})
}

// UpdateWithBundles applies one in-memory mutation and commits any new rows
// plus accompanying mockup snapshot bundles in the same transaction. Like
// Update, the callback receives a fully detached deep copy.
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
	// Unrestricted callbacks may rewrite anything in place, so they never see
	// committed backing.
	work := b.state.clone()
	bundles, err := fn(work)
	if err != nil {
		return err
	}
	return b.commitLocked(work, bundles, true)
}

// updateLockedCoW is updateLocked for controlled internal callers that only
// append entries or replace metadata, never edit an existing entry in place,
// and never retain the working copy: it skips both deep copies.
func (b *BoardDB) updateLockedCoW(fn func(*State) error) error {
	if err := b.ensureFullLocked(); err != nil {
		return err
	}
	work := b.state.cloneCoW()
	if err := fn(work); err != nil {
		return err
	}
	return b.commitLocked(work, nil, false)
}

// ApplyInputContext is the committed board's input-stamping evidence for a
// command batch's fresh entries: the batch's render sequence and, over the
// prior entries, whether any carries inputs, each carried inputs payload
// (immutable copies) and the highest inputs floor.
type ApplyInputContext struct {
	Seq            int
	PriorHasInputs bool
	PriorInputs    []string
	PriorFloor     string
}

// Apply runs one command batch (package Apply) against the committed board
// and commits the result in one transaction, without deep-copying the board:
// the batch appends onto capacity-clipped shared entry slices. A refused batch
// (problems with no accepted command, or an unpartitioned input) commits
// nothing and reports committed false with a nil error. A batch whose only
// accepted commands are wb:snooze writes those topic exceptions and nothing
// else: the board and its revision stay as they are.
//
// afterApply, when non-nil and the batch appended entries, receives detached
// copies of those fresh entries in entry-ID order and may edit their fields;
// the edited copies are committed in place of the originals. It must keep
// every entry's ID, and its error aborts the batch.
func (b *BoardDB) Apply(commands string, env Env, afterApply func(ctx ApplyInputContext, fresh []Entry) error) (Outcome, []string, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return Outcome{}, nil, false, fmt.Errorf("whiteboard board DB is closed")
	}
	if err := b.ensureFullLocked(); err != nil {
		return Outcome{}, nil, false, err
	}
	if b.state == nil {
		return Outcome{}, nil, false, fmt.Errorf("whiteboard board DB has no state")
	}
	beforeEntry := b.state.EntrySeq
	heldBefore := b.heldIDsLocked()
	work, out, problems := applyWork(b.state, commands, env)
	if work == nil || (len(problems) > 0 && (out.Accepted == 0 || out.Unpartitioned)) {
		return out, problems, false, nil
	}
	if out.snoozeOnly {
		if err := b.commitSnoozesLocked(&out); err != nil {
			return out, problems, false, err
		}
		return out, problems, true, nil
	}
	if afterApply != nil {
		if err := b.stampFreshLocked(work, beforeEntry, afterApply); err != nil {
			return out, problems, false, err
		}
		// Inputs are stamped only now, so the missing-about warning is read here.
		out.Warnings = append(out.Warnings, ReplyAboutWarnings(work, beforeEntry)...)
	}
	var snoozed []TopicSnooze
	if err := b.commitLocked(work, out.MockupBundles, false, func(tx *sql.Tx, dirs map[string]string) (func(), error) {
		rows, changed, err := b.snoozeRowsLocked(out.snoozes, work, dirs)
		if err != nil {
			return nil, err
		}
		snoozed = changed
		return b.putTopicHygieneLocked(tx, rows)
	}); err != nil {
		return out, problems, false, err
	}
	out.recordSnoozes(snoozed)
	b.addRubberStampNudgeLocked(&out, env)
	if len(heldBefore) > 0 {
		b.applyHoldOutcomeLocked(&out, heldBefore)
	}
	return out, problems, true, nil
}

// applyHoldOutcomeLocked reconciles a committed batch's outcome with the
// in-memory holds (no SQLite read): user-held asks leave the stale-ask
// reminder, and every patched item held before the batch reports whether
// its hold survived the commit.
func (b *BoardDB) applyHoldOutcomeLocked(out *Outcome, heldBefore []int) {
	heldAfter := b.heldIDsLocked()
	if len(heldAfter) > 0 && len(out.PreExistingOpenAsks) > 0 {
		kept := out.PreExistingOpenAsks[:0]
		for _, topic := range out.PreExistingOpenAsks {
			items := topic.Items[:0]
			for _, item := range topic.Items {
				if _, held := slices.BinarySearch(heldAfter, item.ID); !held {
					items = append(items, item)
				}
			}
			if len(items) > 0 {
				topic.Items = items
				kept = append(kept, topic)
			}
		}
		if len(kept) == 0 {
			kept = nil
		}
		out.PreExistingOpenAsks = kept
	}
	var open map[int]bool
	for _, id := range out.patched {
		if _, wasHeld := slices.BinarySearch(heldBefore, id); !wasHeld {
			continue
		}
		if slices.ContainsFunc(out.HeldPatches, func(h HeldPatch) bool { return h.ID == id }) {
			continue
		}
		if open == nil {
			open = make(map[int]bool, len(b.state.Items))
			for _, item := range b.state.Items {
				open[item.ID] = item.Status == StatusOpen
			}
		}
		_, kept := slices.BinarySearch(heldAfter, id)
		out.HeldPatches = append(out.HeldPatches, HeldPatch{ID: id, Kept: kept, Open: open[id]})
	}
	slices.SortFunc(out.HeldPatches, func(a, c HeldPatch) int { return a.ID - c.ID })
}

type entryLoc struct{ topic, entry, seq int }

// stampFreshLocked hands work's entries newer than beforeEntry to afterApply
// and writes the edited copies back into work's batch-owned topic slices.
func (b *BoardDB) stampFreshLocked(work *State, beforeEntry int, afterApply func(ApplyInputContext, []Entry) error) error {
	var locs []entryLoc
	for ti := range work.Topics {
		entries := work.Topics[ti].Entries
		// Entries are ID-ordered within a topic, so fresh ones form its tail.
		for ei := len(entries) - 1; ei >= 0; ei-- {
			seq := folderNumber(entries[ei].ID, "e")
			if seq <= beforeEntry {
				break
			}
			locs = append(locs, entryLoc{ti, ei, seq})
		}
	}
	if len(locs) == 0 {
		return nil
	}
	slices.SortFunc(locs, func(a, c entryLoc) int { return a.seq - c.seq })
	ctx := ApplyInputContext{Seq: work.Seq}
	for _, doc := range b.state.Topics {
		for i := range doc.Entries {
			e := &doc.Entries[i]
			if e.Inputs != nil {
				ctx.PriorHasInputs = true
				ctx.PriorInputs = append(ctx.PriorInputs, string(e.Inputs))
			}
			if e.InputsFloor > ctx.PriorFloor {
				ctx.PriorFloor = e.InputsFloor
			}
		}
	}
	fresh := make([]Entry, len(locs))
	for k, loc := range locs {
		fresh[k] = work.Topics[loc.topic].Entries[loc.entry].clone()
	}
	if err := afterApply(ctx, fresh); err != nil {
		return err
	}
	if len(fresh) != len(locs) {
		return fmt.Errorf("whiteboard: apply stamping changed the fresh entry count from %d to %d", len(locs), len(fresh))
	}
	for k, loc := range locs {
		if id := work.Topics[loc.topic].Entries[loc.entry].ID; fresh[k].ID != id {
			return fmt.Errorf("whiteboard: apply stamping changed entry %s to %q", id, fresh[k].ID)
		}
	}
	committed := make(map[*Entry]bool, len(b.state.Topics))
	for i := range b.state.Topics {
		if entries := b.state.Topics[i].Entries; len(entries) > 0 {
			committed[&entries[0]] = true
		}
	}
	for k, loc := range locs {
		doc := &work.Topics[loc.topic]
		// Appends onto clipped CoW slices reallocate, so a topic holding fresh
		// entries normally owns its backing; detach defensively otherwise.
		if committed[&doc.Entries[0]] {
			doc.MutableEntries()
		}
		doc.Entries[loc.entry] = fresh[k].clone()
	}
	return nil
}

// commitLocked normalizes work's receipts, skips a byte-for-byte unchanged
// board, and otherwise commits work as the new board. detach deep-copies work
// after the unchanged check, for a work the callback may still reference:
// the committed State then shares selected payloads with the immutable
// projection and generation lookup.
//
// Each hygiene write runs inside the same transaction and publishes its
// in-memory mirror only after the commit. An unchanged board commits nothing,
// so a hygiene write must accompany a work that differs from the board. A
// topic closed in work loses its snooze and rubber-stamp here; a hygiene write
// builds on the committed rows, so it must leave the row of a topic closed in
// work alone.
func (b *BoardDB) commitLocked(work *State, bundles []MockupBundle, detach bool, hygiene ...hygieneWrite) error {
	work.MetadataRevision = max(work.MetadataRevision, b.state.MetadataRevision)
	if work.StaleNudgeRevision == "" {
		work.StaleNudgeRevision = b.state.StaleNudgeRevision
	}
	if len(bundles) == 0 && b.state.Seq == work.Seq && b.state.EntrySeq == work.EntrySeq && reflect.DeepEqual(b.state, work) {
		return nil
	}
	if detach {
		work = work.clone()
	}
	beforeRows, afterRows, delta, err := boardRowsDelta(b.state, work, b.topicDirs, b.nextTopic, detach, b.ensurePanelOwnersLocked())
	if err != nil {
		return err
	}
	prepared := b.prepareDisplayLocked(work, delta)
	// Only a full summary reset rewrites every display_summary row; any other
	// write, structural or not, skips rows whose summary pointer is unchanged.
	priorDisplay := b.display
	if prepared.fullSummaryReset {
		priorDisplay = nil
	}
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
	clearAllHolds, clearHoldIDs, holdRebinds := boardHoldClears(b.state, work, b.holds)
	insertedBundles, err := boardWriteDelta(tx, beforeRows, afterRows, b.generation+1, b.importedGeneration, nextRevisionSlot, b.state, work, bundleMap)
	if err != nil {
		return err
	}
	if err := boardApplyHoldClears(tx, clearAllHolds, clearHoldIDs, holdRebinds); err != nil {
		return err
	}
	if err := writeBoardDisplay(tx, prepared.display, priorDisplay, afterRows.Dirs, b.generation+1); err != nil {
		return err
	}
	clearClosed, err := b.clearClosedSnoozesLocked(tx, work, afterRows.Dirs)
	if err != nil {
		return err
	}
	clearStamps, err := b.clearRubberStampsLocked(tx, work, afterRows.Dirs)
	if err != nil {
		return err
	}
	publishHygiene := append(make([]func(), 0, len(hygiene)+2), clearClosed, clearStamps)
	for _, write := range hygiene {
		publish, err := write(tx, afterRows.Dirs)
		if err != nil {
			return err
		}
		publishHygiene = append(publishHygiene, publish)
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
		for _, r := range holdRebinds {
			h := b.holds[r.ID]
			h.Changed = r.Changed
			b.holds[r.ID] = h
		}
	}
	// A rebind leaves the held set unchanged, so holdRev stays: the patched
	// item's topic already invalidates through its items revision, and a bump
	// would needlessly drop every other topic's cached timeline view.
	if clearAllHolds || len(clearHoldIDs) > 0 {
		b.holdRev++
		b.hygieneRev++
	}
	for _, publish := range publishHygiene {
		publish()
	}
	b.generation++
	b.nextTopic = afterRows.NextTopic
	b.topicDirs = afterRows.Dirs
	b.topicDirsRev++
	if b.panelOwners != nil && len(delta.panelOwnerUpdates) > 0 {
		for panelID, topicKey := range delta.panelOwnerUpdates {
			b.panelOwners[panelID] = topicKey
		}
	}
	b.stateEventsCache = nil
	b.noticePlans = nil
	if b.entryLookup != nil && b.entryLookup.state == nil {
		b.entryLookup.state = b.state
	}
	if b.panelPriorLookup != nil && b.panelPriorLookup.state == nil {
		b.panelPriorLookup.state = b.state
	}
	// A commit is authority-neutral only when the delta appended nothing but
	// revision-excluded, marker-free entries and every non-entry revision
	// component is unchanged; anything else bumps the authority generation.
	priorState := b.state
	neutralCommit := delta.neutralAppends && boardRevisionFieldsUnchanged(priorState, work)
	b.state = work
	if neutralCommit {
		b.advanceNoticeRevisionOnNeutralCommitLocked(priorState, work)
	} else {
		b.invalidateNoticeRevisionLocked()
	}
	// Indexes change only after a successful commit.
	if prepared.resetIndexes {
		b.resetInputIndexesLocked()
	} else {
		b.applyPreparedInputIndexesLocked(prepared)
	}
	if delta.structural {
		// Decision (3865): structural changes rebuild the published projection.
		b.dirtyDisplayFull = true
		b.prevDisplayProjection = nil
		b.dirtyDisplayTopics = nil
		b.resetTopicRevsForKeysLocked(delta.afterKeys)
	} else {
		if b.dirtyDisplayTopics == nil {
			b.dirtyDisplayTopics = map[string]bool{}
		}
		for name := range delta.changedTopics {
			b.dirtyDisplayTopics[name] = true
		}
		for name := range prepared.crossDirty {
			b.dirtyDisplayTopics[name] = true
		}
		if b.topicEntryRev == nil || b.topicItemsRev == nil {
			b.ensureTopicRevsForKeysLocked(delta.afterKeys)
		} else {
			for name := range delta.changedEntryOrMetaTopics {
				b.bumpTopicRevLocked(name, true, delta.changedItemTopics[name])
			}
			for name := range prepared.crossDirty {
				if !delta.changedEntryOrMetaTopics[name] {
					b.bumpTopicRevLocked(name, true, delta.changedItemTopics[name])
				}
			}
			for name := range delta.changedItemTopics {
				if !delta.changedEntryOrMetaTopics[name] && !prepared.crossDirty[name] {
					b.bumpTopicRevLocked(name, false, true)
				}
			}
		}
	}
	b.display, b.displayProjection = prepared.display, nil
	b.displayRead.Store(nil)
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

type boardDeltaChanges struct {
	changedTopics            map[string]bool
	changedItemTopics        map[string]bool
	changedEntryOrMetaTopics map[string]bool
	// summaryTopics is changedTopics minus position-only moves: the topics
	// whose persisted display summary must be rebuilt.
	summaryTopics map[string]bool
	structural    bool
	// appendOnly marks a structural change that only appends new topics after
	// an unchanged ordered key and topic-name prefix.
	appendOnly bool
	// neutralAppends is true while every entry appended by this delta is
	// excluded from boardRevision and is not a revision marker. The delta's
	// append-only validation has already proven pre-existing entries
	// unchanged when commitLocked consults it.
	neutralAppends bool
	// afterKeys is folderKeys(after), computed once per write.
	afterKeys []string
	// panelOwnerUpdates records panelID -> topicKey additions and renames to
	// fold into BoardDB.panelOwners only after tx.Commit() succeeds.
	panelOwnerUpdates map[string]string
}

func (b *BoardDB) ensurePanelOwnersLocked() map[string]string {
	if b.panelOwners != nil {
		return b.panelOwners
	}
	b.panelOwners = buildPanelOwners(b.state)
	return b.panelOwners
}

func buildPanelOwners(state *State) map[string]string {
	owners := map[string]string{}
	if state == nil {
		return owners
	}
	for i := range state.Topics {
		doc := &state.Topics[i]
		for j := range doc.Entries {
			e := &doc.Entries[j]
			if e.Kind == EntryPanel && e.PanelID != "" {
				owners[e.PanelID] = doc.Name
			}
		}
	}
	return owners
}

func bodyTimeProofEqual(a, b *BodyTimeProof) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Version == b.Version &&
		a.At == b.At &&
		a.Changed == b.Changed &&
		a.Digest == b.Digest &&
		(a.raw == nil) == (b.raw == nil) &&
		bytes.Equal(a.raw, b.raw)
}

func topicDocMetaEqual(a, b *TopicDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a == b {
		return true
	}
	return a.Name == b.Name &&
		a.Body == b.Body &&
		a.Changed == b.Changed &&
		a.ChangedAt == b.ChangedAt &&
		a.Recap == b.Recap &&
		a.RecapChanged == b.RecapChanged &&
		a.RecapAt == b.RecapAt &&
		(a.Marks == nil) == (b.Marks == nil) &&
		slices.Equal(a.Marks, b.Marks) &&
		(a.Tickets == nil) == (b.Tickets == nil) &&
		slices.Equal(a.Tickets, b.Tickets) &&
		bodyTimeProofEqual(a.BodyTimeProof, b.BodyTimeProof)
}

func itemEqual(a, b Item) bool {
	return a.ID == b.ID &&
		a.Class == b.Class &&
		a.Topic == b.Topic &&
		a.Title == b.Title &&
		a.Recommendation == b.Recommendation &&
		a.Rationale == b.Rationale &&
		a.Status == b.Status &&
		a.Answer == b.Answer &&
		a.AnswerQuote == b.AnswerQuote &&
		a.AnsweredAt == b.AnsweredAt &&
		a.Changed == b.Changed &&
		a.ChangedAt == b.ChangedAt &&
		a.Settled == b.Settled &&
		a.ReaskedAt == b.ReaskedAt &&
		a.Asked == b.Asked &&
		(a.Options == nil) == (b.Options == nil) &&
		slices.Equal(a.Options, b.Options) &&
		(a.Links == nil) == (b.Links == nil) &&
		slices.Equal(a.Links, b.Links)
}

func itemsSliceEqual(a, b []Item) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !itemEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func collectTopicItems(items []Item, key string) []Item {
	var out []Item
	for i := range items {
		if items[i].Topic == key {
			out = append(out, items[i])
		}
	}
	return out
}

type boardDeltaOldTopic struct {
	key            string
	position       int
	doc            *TopicDoc
	items          []Item
	entries        []Entry
	label          string
	hasLabel       bool
	closeResult    string
	hasCloseResult bool
	closed         bool
}

func entryExistsInTopics(topics map[string]boardDeltaOldTopic, id string) bool {
	for _, t := range topics {
		for i := range t.entries {
			if t.entries[i].ID == id {
				return true
			}
		}
	}
	return false
}

// boardRowsDelta computes only the changed topics and newly appended entries
// between committed state before and candidate state after, avoiding O(N)
// historical entry map rebuilds and JSON marshaling on routine commits.
//
// When detach is false (controlled CoW commits from Apply / updateLockedCoW),
// untouched topics sharing backing entry slices skip entry scanning in O(1)
// and touched topics validate only their appended tail past before.EntrySeq.
// When detach is true (unrestricted Update / UpdateWithBundles), existing
// prefixes are verified in place against before's entries without allocating
// an O(N) oldEntries map. committedPanelOwners is a read-only view of
// committed panelID -> topicKey mappings (built from before if nil).
func boardRowsDelta(before, after *State, known map[string]string, nextTopic int, detach bool, committedPanelOwners map[string]string) (boardDBRows, boardDBRows, boardDeltaChanges, error) {
	beforeKeys := folderKeys(before)
	beforeRows := boardDBRows{
		Topics:    make(map[string]boardDBTopicRow, len(beforeKeys)),
		Dirs:      make(map[string]string, len(beforeKeys)),
		NextTopic: nextTopic,
	}
	var emptyDelta boardDeltaChanges
	if committedPanelOwners == nil {
		committedPanelOwners = buildPanelOwners(before)
	}

	itemsUnchanged := itemsSliceEqual(before.Items, after.Items)
	var oldItems map[string][]Item
	if !itemsUnchanged && len(before.Items) > 0 {
		oldItems = make(map[string][]Item, min(len(before.Items), max(len(beforeKeys), 1)))
		for _, item := range before.Items {
			oldItems[item.Topic] = append(oldItems[item.Topic], item)
		}
	}
	beforeDocs := make(map[string]*TopicDoc, len(before.Topics))
	for i := range before.Topics {
		beforeDocs[before.Topics[i].Name] = &before.Topics[i]
	}
	beforeClosed := make(map[string]bool, len(before.ClosedTopics))
	for _, name := range before.ClosedTopics {
		beforeClosed[name] = true
	}
	oldTopics := make(map[string]boardDeltaOldTopic, len(beforeKeys))
	beforeUsed := make(map[string]bool, len(beforeKeys))
	for pos, key := range beforeKeys {
		dir := known[key]
		if dir == "" {
			beforeRows.NextTopic++
			dir = fmt.Sprintf("t%d", beforeRows.NextTopic)
		}
		if !folderDirID(dir) || beforeUsed[dir] {
			return beforeRows, boardDBRows{}, emptyDelta, fmt.Errorf("whiteboard: invalid or duplicate topic mapping")
		}
		beforeUsed[dir] = true
		beforeRows.Dirs[key] = dir
		doc := beforeDocs[key]
		var entries []Entry
		if doc != nil {
			entries = doc.Entries
		}
		label, hasLabel := before.Labels[key]
		closeResult, hasCloseResult := before.CloseResults[key]
		oldTopics[dir] = boardDeltaOldTopic{
			key:            key,
			position:       pos,
			doc:            doc,
			items:          oldItems[key],
			entries:        entries,
			label:          label,
			hasLabel:       hasLabel,
			closeResult:    closeResult,
			hasCloseResult: hasCloseResult,
			closed:         beforeClosed[key],
		}
		beforeRows.Topics[dir] = boardDBTopicRow{Dir: dir, Key: key, Position: pos, EntryCount: len(entries)}
	}

	keys := folderKeys(after)
	afterRows := boardDBRows{
		Topics:    make(map[string]boardDBTopicRow, len(keys)),
		Dirs:      make(map[string]string, len(keys)),
		NextTopic: nextTopic,
	}
	global := *after
	global.Items, global.Topics, global.Labels, global.CloseResults = nil, nil, nil, nil
	afterRows.State = folderJSON(&global)
	order := make([]int, len(after.Items))
	var newItems map[string][]Item
	if !itemsUnchanged && len(after.Items) > 0 {
		newItems = make(map[string][]Item, min(len(after.Items), max(len(keys), 1)))
	}
	for i := range after.Items {
		order[i] = after.Items[i].ID
		if !itemsUnchanged {
			newItems[after.Items[i].Topic] = append(newItems[after.Items[i].Topic], after.Items[i])
		}
	}
	afterRows.ItemOrder = folderJSON(order)
	afterDocs := make(map[string]*TopicDoc, len(after.Topics))
	for i := range after.Topics {
		afterDocs[after.Topics[i].Name] = &after.Topics[i]
	}
	afterClosed := make(map[string]bool, len(after.ClosedTopics))
	for _, name := range after.ClosedTopics {
		afterClosed[name] = true
	}

	keySet := make(map[string]bool, len(keys))
	for _, k := range keys {
		keySet[k] = true
	}
	type knownTopic struct{ key, dir string }
	var goneKnown []knownTopic
	for oldKey, oldDir := range known {
		if !keySet[oldKey] && before.topicKnown(oldKey) {
			goneKnown = append(goneKnown, knownTopic{oldKey, oldDir})
		}
	}

	used := make(map[string]bool, len(keys))
	var newEntryIDs map[string]bool
	var newPanelOwners map[string]string
	var renamedFrom map[string]string
	currentPanelOwner := func(panelID string) string {
		if owner, ok := newPanelOwners[panelID]; ok {
			return owner
		}
		if owner, ok := committedPanelOwners[panelID]; ok {
			if renamed, wasRenamed := renamedFrom[owner]; wasRenamed {
				return renamed
			}
			return owner
		}
		return ""
	}
	countersShrunk := after.EntrySeq < before.EntrySeq || after.PanelCounter < before.PanelCounter

	delta := boardDeltaChanges{
		changedTopics:            map[string]bool{},
		changedItemTopics:        map[string]bool{},
		changedEntryOrMetaTopics: map[string]bool{},
		summaryTopics:            map[string]bool{},
		structural:               after.LoadedAt != before.LoadedAt || !slices.Equal(beforeKeys, keys) || len(before.Topics) != len(after.Topics),
		afterKeys:                keys,
		neutralAppends:           true,
	}
	if !delta.structural {
		for i := range before.Topics {
			if before.Topics[i].Name != after.Topics[i].Name {
				delta.structural = true
				break
			}
		}
	}
	if after.LoadedAt == before.LoadedAt && len(keys) >= len(beforeKeys) && slices.Equal(beforeKeys, keys[:len(beforeKeys)]) && len(after.Topics) >= len(before.Topics) {
		delta.appendOnly = true
		for i := range before.Topics {
			if before.Topics[i].Name != after.Topics[i].Name {
				delta.appendOnly = false
				break
			}
		}
	}
	metaItemScans := 0
	itemsForTopic := func(topic string) []Item {
		if !itemsUnchanged {
			return newItems[topic]
		}
		if len(after.Items) == 0 {
			return nil
		}
		if newItems != nil {
			return newItems[topic]
		}
		metaItemScans++
		if metaItemScans == 1 {
			return collectTopicItems(after.Items, topic)
		}
		newItems = make(map[string][]Item, min(len(after.Items), max(len(keys), 1)))
		for _, item := range after.Items {
			newItems[item.Topic] = append(newItems[item.Topic], item)
		}
		return newItems[topic]
	}
	for pos, key := range keys {
		dir := ""
		for _, old := range goneKnown {
			if !used[old.dir] && folderSameTopic(before, after, old.key, key) {
				dir = old.dir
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
			return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: invalid or duplicate topic mapping")
		}
		used[dir] = true
		afterRows.Dirs[key] = dir

		afterDoc := afterDocs[key]
		var afterEntries []Entry
		if afterDoc != nil {
			afterEntries = afterDoc.Entries
		}
		var afterItems []Item
		if !itemsUnchanged {
			afterItems = newItems[key]
		}
		afterIsClosed := afterClosed[key]
		afterLabel, afterHasLabel := after.Labels[key]
		afterCloseResult, afterHasCloseResult := after.CloseResults[key]

		oldT, existedTopic := oldTopics[dir]
		if !existedTopic || oldT.key != key || oldT.position != pos || (oldT.doc == nil) != (afterDoc == nil) {
			delta.structural = true
		}
		var itemsChanged bool
		if !existedTopic {
			itemsChanged = true
		} else if itemsUnchanged {
			if oldT.key != key {
				itemsChanged = !itemsSliceEqual(itemsForTopic(oldT.key), itemsForTopic(key))
			}
		} else {
			itemsChanged = !itemsSliceEqual(oldT.items, afterItems)
		}
		contentMetaChanged := !existedTopic || oldT.key != key ||
			oldT.closed != afterIsClosed ||
			oldT.hasLabel != afterHasLabel || oldT.label != afterLabel ||
			oldT.hasCloseResult != afterHasCloseResult || oldT.closeResult != afterCloseResult ||
			!topicDocMetaEqual(oldT.doc, afterDoc)
		nonItemMetaChanged := contentMetaChanged || oldT.position != pos
		metaChanged := itemsChanged || nonItemMetaChanged
		if itemsChanged || contentMetaChanged {
			delta.summaryTopics[key] = true
		}
		row := boardDBTopicRow{Dir: dir, Key: key, Position: pos, MetaChanged: metaChanged, EntryCount: len(afterEntries)}
		if metaChanged {
			if itemsUnchanged {
				afterItems = itemsForTopic(key)
			}
			meta := boardDBTopic{
				Closed: afterIsClosed,
				Items:  afterItems,
			}
			if afterHasLabel {
				meta.Label = &afterLabel
			}
			if afterHasCloseResult {
				meta.CloseResult = &afterCloseResult
			}
			if afterDoc != nil {
				cp := *afterDoc
				cp.Entries = nil
				meta.Doc = &cp
			}
			row.Data = folderJSON(meta)
			delta.changedTopics[key] = true
		}
		if itemsChanged {
			delta.changedItemTopics[key] = true
		}
		if nonItemMetaChanged {
			delta.changedEntryOrMetaTopics[key] = true
		}

		var beforeEntries []Entry
		if existedTopic {
			beforeEntries = oldT.entries
		}
		if existedTopic && oldT.key != key {
			if renamedFrom == nil {
				renamedFrom = map[string]string{}
			}
			renamedFrom[oldT.key] = key
			for i := range beforeEntries {
				if e := &beforeEntries[i]; e.Kind == EntryPanel && e.PanelID != "" {
					if newPanelOwners == nil {
						newPanelOwners = map[string]string{}
					}
					newPanelOwners[e.PanelID] = key
				}
			}
		}

		last := 0
		tailStart := 0
		if existedTopic {
			fastPrefix := false
			if !detach && !countersShrunk {
				if len(afterEntries) == len(beforeEntries) && (len(beforeEntries) == 0 || &beforeEntries[0] == &afterEntries[0]) {
					// Untouched CoW topic sharing committed backing slice: O(1) skip.
					tailStart = len(afterEntries)
					fastPrefix = true
				} else if len(afterEntries) > len(beforeEntries) {
					// Touched CoW topic: cloneCoW clips cap == len so append copies
					// the immutable prefix into a new backing array.
					if len(beforeEntries) == 0 {
						tailStart = 0
						fastPrefix = true
					} else if afterEntries[len(beforeEntries)-1].ID == beforeEntries[len(beforeEntries)-1].ID {
						last = folderNumber(beforeEntries[len(beforeEntries)-1].ID, "e")
						tailStart = len(beforeEntries)
						fastPrefix = true
					}
				}
			}
			if !fastPrefix {
				prefixLen := min(len(beforeEntries), len(afterEntries))
				for i := 0; i < prefixLen; i++ {
					entry := afterEntries[i]
					seq := folderNumber(entry.ID, "e")
					if seq <= last || seq > after.EntrySeq {
						return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: invalid entry sequence %q", entry.ID)
					}
					last = seq
					if err := folderValidEntry(entry, after.PanelCounter); err != nil {
						return beforeRows, afterRows, emptyDelta, err
					}
					if entry.ID != beforeEntries[i].ID || !entriesEqual(beforeEntries[i], entry) {
						return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard topic %q: entries are append-only", key)
					}
				}
				if len(afterEntries) < len(beforeEntries) {
					return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: entries are append-only; missing %s", beforeEntries[len(afterEntries)].ID)
				}
				tailStart = len(beforeEntries)
			}
		}

		for i := tailStart; i < len(afterEntries); i++ {
			entry := afterEntries[i]
			seq := folderNumber(entry.ID, "e")
			if seq <= last || seq > after.EntrySeq || newEntryIDs[entry.ID] {
				return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: invalid entry sequence %q", entry.ID)
			}
			last = seq
			if err := folderValidEntry(entry, after.PanelCounter); err != nil {
				return beforeRows, afterRows, emptyDelta, err
			}
			if seq <= before.EntrySeq {
				if entryExistsInTopics(oldTopics, entry.ID) {
					return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard topic %q: entries are append-only", key)
				}
				return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: new entry reuses sequence %q", entry.ID)
			}
			if newEntryIDs == nil {
				newEntryIDs = map[string]bool{}
			}
			newEntryIDs[entry.ID] = true
			if entry.Kind == EntryPanel {
				owner := currentPanelOwner(entry.PanelID)
				if owner != "" && owner != key {
					return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: panel %s belongs to multiple topics", entry.PanelID)
				}
				if owner != key {
					if newPanelOwners == nil {
						newPanelOwners = map[string]string{}
					}
					newPanelOwners[entry.PanelID] = key
				}
			}
			if boardRevisionAuthorityEntry(entry) || boardRevisionMarker(entry) {
				delta.neutralAppends = false
			}
			er := boardDBEntryRow{Seq: seq, ID: entry.ID, TopicDir: dir}
			if entry.Kind == EntryPanel {
				body := entry.Text
				er.PanelBody = &body
				entry.Text = ""
			}
			er.Data = folderJSON(entry)
			row.Entries = append(row.Entries, er)
			delta.changedTopics[key] = true
			delta.summaryTopics[key] = true
			delta.changedEntryOrMetaTopics[key] = true
		}
		afterRows.Topics[dir] = row
	}
	for dir, oldT := range oldTopics {
		if !used[dir] && len(oldT.entries) > 0 {
			return beforeRows, afterRows, emptyDelta, fmt.Errorf("whiteboard: entries are append-only; missing %s", oldT.entries[0].ID)
		}
	}
	delta.panelOwnerUpdates = newPanelOwners
	return beforeRows, afterRows, delta, nil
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

// FullHistoryLoaded reports whether this board has materialized full history.
func (b *BoardDB) FullHistoryLoaded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.full
}
