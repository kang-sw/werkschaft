// Board database item holds (daemon-persisted user deferral state, visible
// read-only in whiteboard.query without agent nudges). Older binaries ignore item_holds
// and never overwrite it.
package wswhiteboard

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
)

// ErrHoldItemNotFound reports a hold mutation targeting an unknown item ID.
var ErrHoldItemNotFound = errors.New("whiteboard: hold item not found")

// ErrHoldItemNotOpen reports a hold mutation targeting a non-open item ID.
var ErrHoldItemNotOpen = errors.New("whiteboard: hold item is not open")

// OpenHoldBound pins a Hold all write to the scope the user confirmed: Count
// is the number of open, not-yet-held items in scope the confirm counted,
// and MaxID, when positive, the highest item ID the page knew.
type OpenHoldBound struct {
	Count int
	MaxID int
}

// OpenHoldMismatchError reports a bounded Hold all whose scope no longer
// matches its bound; nothing was written. Count and MaxID describe the
// scope's current open, not-yet-held items (MaxID 0 when there are none).
type OpenHoldMismatchError struct {
	Count int
	MaxID int
}

func (e *OpenHoldMismatchError) Error() string {
	return fmt.Sprintf("whiteboard: open hold scope changed (%d unheld, max id %d)", e.Count, e.MaxID)
}

type boardItemHold struct {
	LoadedAt string
	Changed  int
}

// HeldIDs returns the sorted list of currently held open item IDs from memory.
func (b *BoardDB) HeldIDs() []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.heldIDsLocked()
}

// SnapshotWithHolds returns a detached State copy, current board revision, and
// sorted held open item IDs under a single lock acquisition.
func (b *BoardDB) SnapshotWithHolds() (*State, uint64, []int) {
	b.observe("state-snapshot")
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureFullLocked(); err != nil {
		b.logf("whiteboard snapshot with holds: %v", err)
		return nil, uint64(b.generation), nil
	}
	if b.state == nil {
		return nil, uint64(b.generation), nil
	}
	return b.state.clone(), uint64(b.generation), b.heldIDsLocked()
}

// SetHold explicitly sets or clears the hold for one open item ID (policy,
// check, or ack) and returns the board's current sorted held ID list. It
// writes only item_holds, and the item's topic activity in topic_hygiene, in a
// single WAL transaction without rewriting board_meta/topics or advancing
// Revision(), so agent nudges never fire. An unchanged hold writes nothing.
func (b *BoardDB) SetHold(itemID int, held bool) ([]int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.state == nil {
		return nil, ErrHoldItemNotFound
	}
	var target *Item
	for i := range b.state.Items {
		if b.state.Items[i].ID == itemID {
			target = &b.state.Items[i]
			break
		}
	}
	if target == nil {
		return nil, ErrHoldItemNotFound
	}
	if target.Status != StatusOpen {
		return nil, ErrHoldItemNotOpen
	}
	if b.holds == nil {
		b.holds = map[int]boardItemHold{}
	}
	if held {
		want := boardItemHold{LoadedAt: b.state.LoadedAt, Changed: target.Changed}
		if cur, ok := b.holds[itemID]; ok && cur == want {
			return b.heldIDsLocked(), nil
		}
		tx, err := b.db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`INSERT INTO item_holds(item_id,loaded_at,item_changed) VALUES(?,?,?) ON CONFLICT(item_id) DO UPDATE SET loaded_at=excluded.loaded_at,item_changed=excluded.item_changed`, itemID, want.LoadedAt, want.Changed); err != nil {
			return nil, err
		}
		stamp, err := b.stampTopicUserLocked(tx, b.topicDirs, []string{target.Topic}, b.nowLocked())
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		b.holds[itemID] = want
		b.holdRev++
		b.hygieneRev++
		stamp()
		b.displayRead.Store(nil)
		b.displayProjection = nil
		b.armCheckpointLocked()
		return b.heldIDsLocked(), nil
	}
	if _, ok := b.holds[itemID]; !ok {
		return b.heldIDsLocked(), nil
	}
	tx, err := b.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM item_holds WHERE item_id=?`, itemID); err != nil {
		return nil, err
	}
	stamp, err := b.stampTopicUserLocked(tx, b.topicDirs, []string{target.Topic}, b.nowLocked())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	delete(b.holds, itemID)
	b.holdRev++
	b.hygieneRev++
	stamp()
	b.displayRead.Store(nil)
	b.displayProjection = nil
	b.armCheckpointLocked()
	return b.heldIDsLocked(), nil
}

func (b *BoardDB) heldIDsLocked() []int {
	if b.state == nil || len(b.holds) == 0 {
		return nil
	}
	var ids []int
	for _, item := range b.state.Items {
		if item.Status != StatusOpen {
			continue
		}
		h, ok := b.holds[item.ID]
		if ok && h.LoadedAt == b.state.LoadedAt && h.Changed == item.Changed {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Ints(ids)
	return ids
}

// loadHoldsLocked reads item_holds into memory and prunes any rows whose
// loaded_at or item_changed no longer matches an open item in b.state
// (e.g., after a write by an older binary that ignores item_holds).
func (b *BoardDB) loadHoldsLocked() error {
	b.holds = map[int]boardItemHold{}
	b.holdRev++
	if b.state == nil {
		return nil
	}
	openByID := make(map[int]Item, len(b.state.Items))
	for _, item := range b.state.Items {
		if item.Status == StatusOpen {
			openByID[item.ID] = item
		}
	}
	rows, err := b.db.Query(`SELECT item_id,loaded_at,item_changed FROM item_holds`)
	if err != nil {
		return err
	}
	var stale []int
	for rows.Next() {
		var id, changed int
		var loadedAt string
		if err := rows.Scan(&id, &loadedAt, &changed); err != nil {
			rows.Close()
			return err
		}
		item, ok := openByID[id]
		if ok && loadedAt == b.state.LoadedAt && changed == item.Changed {
			b.holds[id] = boardItemHold{LoadedAt: loadedAt, Changed: changed}
		} else {
			stale = append(stale, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(stale) == 0 {
		return nil
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range stale {
		if _, err := tx.Exec(`DELETE FROM item_holds WHERE item_id=?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// boardHoldRebind moves a kept hold onto an item's new Changed mark.
type boardHoldRebind struct {
	ID      int
	Changed int
}

// boardHoldClears determines, in the same transaction as a board state
// mutation, which item holds are deleted and which are rebound. All holds
// clear when LoadedAt changed; a hold clears when its item vanished or left
// StatusOpen, or when the edit re-asked it (ReaskedAt/Asked advanced: reopen,
// retitle, class or options change). A hold whose open item changed only in
// non-question fields (recommendation, rationale, links) is rebound to the
// item's new Changed mark and stays held.
func boardHoldClears(beforeState, afterState *State, holds map[int]boardItemHold) (clearAll bool, clearIDs []int, rebinds []boardHoldRebind) {
	if len(holds) == 0 {
		return afterState.LoadedAt != beforeState.LoadedAt, nil, nil
	}
	if afterState.LoadedAt != beforeState.LoadedAt {
		return true, nil, nil
	}
	afterByID := make(map[int]Item, len(afterState.Items))
	for _, item := range afterState.Items {
		afterByID[item.ID] = item
	}
	var beforeByID map[int]Item
	for id, h := range holds {
		item, ok := afterByID[id]
		if !ok || item.Status != StatusOpen || h.LoadedAt != afterState.LoadedAt {
			clearIDs = append(clearIDs, id)
			continue
		}
		if item.Changed == h.Changed {
			continue
		}
		if beforeByID == nil {
			beforeByID = make(map[int]Item, len(beforeState.Items))
			for _, prev := range beforeState.Items {
				beforeByID[prev.ID] = prev
			}
		}
		prev, ok := beforeByID[id]
		if ok && prev.Status == StatusOpen && prev.Changed == h.Changed &&
			prev.ReaskedAt == item.ReaskedAt && prev.Asked == item.Asked {
			rebinds = append(rebinds, boardHoldRebind{ID: id, Changed: item.Changed})
			continue
		}
		clearIDs = append(clearIDs, id)
	}
	sort.Ints(clearIDs)
	slices.SortFunc(rebinds, func(a, b boardHoldRebind) int { return a.ID - b.ID })
	return false, clearIDs, rebinds
}

func boardApplyHoldClears(tx *sql.Tx, clearAll bool, clearIDs []int, rebinds []boardHoldRebind) error {
	if clearAll {
		_, err := tx.Exec(`DELETE FROM item_holds`)
		return err
	}
	for _, id := range clearIDs {
		if _, err := tx.Exec(`DELETE FROM item_holds WHERE item_id=?`, id); err != nil {
			return err
		}
	}
	for _, r := range rebinds {
		if _, err := tx.Exec(`UPDATE item_holds SET item_changed=? WHERE item_id=?`, r.Changed, r.ID); err != nil {
			return err
		}
	}
	return nil
}

// SetHolds applies a user batch in one delta-only WAL transaction, without nudges.
func (b *BoardDB) SetHolds(itemIDs []int, held bool) (changedIDs []int, heldIDs []int, err error) {
	if b == nil {
		return nil, nil, fmt.Errorf("whiteboard board DB unavailable")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.db == nil || b.state == nil {
		return nil, nil, fmt.Errorf("whiteboard board DB unavailable")
	}
	return b.setHoldsLocked(itemIDs, held)
}

// SetOpenHolds holds every open item not yet held, of any class (policy,
// check, and technical/announced acks: the items a board's Hold all offers),
// limited to items whose topic stem is in topics when topics is non-empty.
// Unknown stems match nothing. It resolves the IDs and writes them under the
// same lock acquisition as SetHolds' transaction, so a concurrent board write
// cannot open or settle an item between the resolve and the hold. A non-nil
// bound must match the scope's open, not-yet-held items (count, and no ID
// above a positive MaxID); otherwise it writes nothing and returns an
// *OpenHoldMismatchError.
func (b *BoardDB) SetOpenHolds(topics []string, bound *OpenHoldBound) (changedIDs []int, heldIDs []int, err error) {
	if b == nil {
		return nil, nil, fmt.Errorf("whiteboard board DB unavailable")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.db == nil || b.state == nil {
		return nil, nil, fmt.Errorf("whiteboard board DB unavailable")
	}
	var only map[string]bool
	if len(topics) > 0 {
		only = make(map[string]bool, len(topics))
		for _, topic := range topics {
			only[topic] = true
		}
	}
	var ids []int
	unheld, maxID := 0, 0
	for _, item := range b.state.Items {
		if item.Status != StatusOpen || only != nil && !only[item.Topic] {
			continue
		}
		ids = append(ids, item.ID)
		if h, ok := b.holds[item.ID]; !ok || h.LoadedAt != b.state.LoadedAt || h.Changed != item.Changed {
			unheld++
			maxID = max(maxID, item.ID)
		}
	}
	if bound != nil && (unheld != bound.Count || bound.MaxID > 0 && maxID > bound.MaxID) {
		return nil, nil, &OpenHoldMismatchError{Count: unheld, MaxID: maxID}
	}
	return b.setHoldsLocked(ids, true)
}

func (b *BoardDB) setHoldsLocked(itemIDs []int, held bool) (changedIDs []int, heldIDs []int, err error) {
	openByID := make(map[int]Item)
	for _, item := range b.state.Items {
		if item.Status == StatusOpen {
			openByID[item.ID] = item
		}
	}
	seen := make(map[int]bool)
	for _, id := range itemIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		item, ok := openByID[id]
		if !ok {
			continue
		}
		prev, exists := b.holds[id]
		want := boardItemHold{LoadedAt: b.state.LoadedAt, Changed: item.Changed}
		if held && (!exists || prev != want) || !held && exists {
			changedIDs = append(changedIDs, id)
		}
	}
	slices.Sort(changedIDs)
	if len(changedIDs) == 0 {
		return nil, b.heldIDsLocked(), nil
	}
	tx, err := b.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	for _, id := range changedIDs {
		if held {
			_, err = tx.Exec(`INSERT OR REPLACE INTO item_holds(item_id,loaded_at,item_changed) VALUES(?,?,?)`, id, b.state.LoadedAt, openByID[id].Changed)
		} else {
			_, err = tx.Exec(`DELETE FROM item_holds WHERE item_id=?`, id)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	topics := make([]string, 0, len(changedIDs))
	for _, id := range changedIDs {
		topics = append(topics, openByID[id].Topic)
	}
	stamp, err := b.stampTopicUserLocked(tx, b.topicDirs, topics, b.nowLocked())
	if err != nil {
		return nil, nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	if b.holds == nil {
		b.holds = make(map[int]boardItemHold)
	}
	for _, id := range changedIDs {
		if held {
			b.holds[id] = boardItemHold{LoadedAt: b.state.LoadedAt, Changed: openByID[id].Changed}
		} else {
			delete(b.holds, id)
		}
	}
	b.holdRev++
	b.hygieneRev++
	stamp()
	b.displayRead.Store(nil)
	b.displayProjection = nil
	b.armCheckpointLocked()
	return changedIDs, b.heldIDsLocked(), nil
}
