// Per-topic rubber-stamp: the user's standing approval mode and the words that
// granted it. Rows live in topic_rubber_stamp, never in State, so archives,
// clones and Revision() know nothing of them and older binaries ignore them.
// The table has no foreign key: an older binary's archive load deletes topics
// without knowing about it. A stored row counts only while its loaded_at equals
// the board's LoadedAt; the resident map holds only rows that count.
package wswhiteboard

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

const topicRubberStampDDL = `CREATE TABLE IF NOT EXISTS topic_rubber_stamp (
		topic_dir TEXT PRIMARY KEY,
		loaded_at TEXT NOT NULL,
		quote TEXT NOT NULL,
		entry_id TEXT NOT NULL DEFAULT ''
	)`

// Reason codes of a StagedActionFailure. All but stagedStore are permanent.
const (
	stagedInvalid = "invalid"
	stagedStale   = "stale"
	stagedMissing = "missing"
	stagedClosed  = "closed"
	stagedStore   = "store"
)

// rubberStampAskClasses are the ask classes a rubber-stamp lets the lead settle.
var rubberStampAskClasses = []string{ClassPolicy, ClassTechnical, ClassAnnounced}

// rubberStampRow is one topic's stored ON state. entryID names the inbox entry
// that turned it on last: the receipt HasStagedReceipt reads. offPending marks
// an accepted OFF whose write failed: the row is still stored, but grants
// nothing until that OFF is stored or a later ON replaces it. It lives only in
// memory.
type rubberStampRow struct {
	quote      string
	entryID    string
	offPending bool
}

// HasStagedReceipt reports whether the board holds the ON of entryID for a's
// topic in a's board incarnation, so that a replay can settle an ON whose
// result a crash hid. Only the last ON of a topic has a receipt, and storing an
// OFF removes it. It is unavailable, not absent, when the board cannot tell.
func (b *BoardDB) HasStagedReceipt(entryID string, a wsinbox.StagedAction) (committed, available bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.state == nil {
		return false, false
	}
	if entryID == "" || a.Kind != wsinbox.ActionTopicRubberStamp || a.On == nil || !*a.On || a.Incarnation != b.state.LoadedAt {
		return false, true
	}
	return b.rubberStamps[b.topicDirs[b.state.resolveTopic(a.Topic)]].entryID == entryID, true
}

// MaskRubberStamps sets whether every stamp of the board is withheld from the
// lead, because an accepted OFF may exist that nobody could read. The stored
// rows and RubberStampTopics stay as they are. The mask lives only in memory.
func (b *BoardDB) MaskRubberStamps(masked bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rubberStampsMasked == masked {
		return
	}
	b.rubberStampsMasked = masked
	for _, row := range b.rubberStamps {
		if !row.offPending {
			b.rubberStampRev++
			return
		}
	}
}

// HasRubberStampBefore reports whether a stored ON is older than entryID, so
// that an unreadable entry of that ID may have revoked it. A board that cannot
// tell reports true.
func (b *BoardDB) HasRubberStampBefore(entryID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.state == nil {
		return true
	}
	for _, row := range b.rubberStamps {
		if row.entryID < entryID {
			return true
		}
	}
	return false
}

// ApplyStagedActions commits one accepted entry's actions as desired states,
// in order and in one transaction, and reports each action that did not apply.
// A refused action does not hold back the others. An action that changes
// nothing opens no transaction. A non-nil error is the store failure behind
// every "store" reason; nothing was written then, and each OFF in it is
// Retrying and already withdraws the topic's authority in memory.
func (b *BoardDB) ApplyStagedActions(d wsinbox.StagedDelivery) ([]wsinbox.StagedActionFailure, error) {
	reasons := make([]string, len(d.Actions))
	// Admission is kept through commit and taken before b.mu, as in
	// UserCloseTopic. The gate admits one token, so the first one it admits
	// decides for the whole entry.
	var unlock func()
	token := ""
	for i, a := range d.Actions {
		if a.Kind != wsinbox.ActionTopicRubberStamp || a.On == nil || strings.TrimSpace(a.Topic) == "" {
			reasons[i] = stagedInvalid
			continue
		}
		if unlock == nil {
			if release, ok := LockBoardIncarnation(b.dir, a.Incarnation); ok {
				unlock, token = release, a.Incarnation
			}
		}
		if unlock == nil || a.Incarnation != token {
			reasons[i] = stagedStale
		}
	}
	var err error
	if unlock != nil {
		defer unlock()
		b.mu.Lock()
		defer b.mu.Unlock()
		err = b.applyRubberStampsLocked(d, token, reasons)
	}
	var failures []wsinbox.StagedActionFailure
	for i, a := range d.Actions {
		if reasons[i] == "" {
			continue
		}
		on := a.On != nil && *a.On
		failures = append(failures, wsinbox.StagedActionFailure{
			EntryID: d.EntryID, Topic: a.Topic, On: on, Reason: reasons[i],
			Retrying: reasons[i] == stagedStore && !on,
		})
	}
	return failures, err
}

// applyRubberStampsLocked applies the actions that have no reason yet and
// fills in the reason of each one that fails.
func (b *BoardDB) applyRubberStampsLocked(d wsinbox.StagedDelivery, token string, reasons []string) error {
	if b.closed || b.state == nil {
		for i := range reasons {
			if reasons[i] == "" {
				reasons[i] = stagedStore
			}
		}
		return fmt.Errorf("whiteboard board DB unavailable")
	}
	dirs := make([]string, len(d.Actions))
	want := map[string]rubberStampRow{} // by topic dir, the zero row for OFF
	for i, a := range d.Actions {
		if reasons[i] != "" {
			continue
		}
		key := b.state.resolveTopic(a.Topic)
		dir := b.topicDirs[key]
		switch {
		case token != b.state.LoadedAt:
			reasons[i] = stagedStale
		case dir == "" || !b.state.topicKnown(key):
			reasons[i] = stagedMissing
		case b.state.topicClosed(key):
			reasons[i] = stagedClosed
		default:
			dirs[i], want[dir] = dir, rubberStampRow{}
			if *a.On {
				quote := d.Quote
				if quote == "" {
					quote = a.RequestLine()
				}
				want[dir] = rubberStampRow{quote: quote, entryID: d.EntryID}
			}
		}
	}
	// changed holds the topics not yet in their desired state; its value
	// reports whether getting there needs a write.
	changed := map[string]bool{}
	writes := false
	for dir, next := range want {
		if row := b.rubberStamps[dir]; row != next {
			row.offPending = false // never stored
			changed[dir] = row != next
			writes = writes || changed[dir]
		}
	}
	if writes {
		if err := b.writeRubberStampsLocked(want, changed); err != nil {
			marked := false
			for i, dir := range dirs {
				if _, ok := changed[dir]; dir == "" || !ok {
					continue
				}
				if *d.Actions[i].On {
					reasons[i] = stagedStore
				} else if row, stored := b.rubberStamps[dir]; stored {
					reasons[i] = stagedStore
					marked = marked || !row.offPending
					row.offPending = true
					b.rubberStamps[dir] = row
				}
			}
			if marked {
				b.rubberStampRev++
			}
			return err
		}
		b.armCheckpointLocked()
	}
	marked := false
	for dir := range changed {
		row, stored := b.rubberStamps[dir]
		if want[dir].quote == "" {
			delete(b.rubberStamps, dir)
			marked = true
			continue
		}
		if b.rubberStamps == nil {
			b.rubberStamps = map[string]rubberStampRow{}
		}
		b.rubberStamps[dir] = want[dir]
		marked = marked || !stored || row.offPending
	}
	if marked {
		b.rubberStampRev++
	}
	return nil
}

// writeRubberStampsLocked stores the wanted row of every topic changed marks
// for writing, in one transaction.
func (b *BoardDB) writeRubberStampsLocked(want map[string]rubberStampRow, changed map[string]bool) error {
	if err := b.hit("transaction-begin"); err != nil {
		return err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for dir, write := range changed {
		if !write {
			continue
		}
		if next := want[dir]; next.quote == "" {
			_, err = tx.Exec(`DELETE FROM topic_rubber_stamp WHERE topic_dir=?`, dir)
		} else {
			_, err = tx.Exec(`INSERT OR REPLACE INTO topic_rubber_stamp(topic_dir,loaded_at,quote,entry_id) VALUES(?,?,?,?)`, dir, b.state.LoadedAt, next.quote, next.entryID)
		}
		if err != nil {
			return err
		}
	}
	if err := b.hit("transaction-before-commit"); err != nil {
		return err
	}
	return tx.Commit()
}

// rubberStampQuoteLocked returns the standing quote for a topic key, "" when
// the topic is OFF, an accepted OFF still waits for its write, or the board's
// stamps are masked. Everything the lead sees of a stamp goes through it.
func (b *BoardDB) rubberStampQuoteLocked(topic string) string {
	row := b.rubberStamps[b.topicDirs[topic]]
	if b.rubberStampsMasked || row.offPending {
		return ""
	}
	return row.quote
}

// addRubberStampNudgeLocked hands each new ask on a rubber-stamp topic back to
// the lead, with the standing quote. It reads the committed board, so an ask
// the batch also settled, or a stamp its close cleared, raises nothing. A
// check always waits for the user. Only LeadNudges and Info carry the lines:
// an executor prints neither, and must not settle the ask itself.
func (b *BoardDB) addRubberStampNudgeLocked(out *Outcome, env Env) {
	if env.SkipLeadNudges || env.StatusAuthor != "" || len(b.rubberStamps) == 0 || b.rubberStampsMasked {
		return
	}
	var topics []string
	asks := map[string][]string{}
	for _, id := range out.IDs {
		i := b.state.index(id)
		if i < 0 {
			continue
		}
		item := b.state.Items[i]
		if item.Status != StatusOpen || !slices.Contains(rubberStampAskClasses, item.Class) || b.rubberStampQuoteLocked(item.Topic) == "" {
			continue
		}
		if asks[item.Topic] == nil {
			topics = append(topics, item.Topic)
		}
		asks[item.Topic] = append(asks[item.Topic], FormatID(id))
	}
	if len(topics) == 0 {
		return
	}
	lines := make([]string, len(topics))
	for i, topic := range topics {
		lines[i] = fmt.Sprintf("Topic %q is on rubber-stamp, and %s now waits there. Settle it yourself if it is low-risk, as an assumed answer with the user's standing quote %q; leave release, destructive or irreversible, compatibility-breaking, approval-boundary and other risky decisions to the user.", topic, strings.Join(asks[topic], ", "), b.rubberStampQuoteLocked(topic))
	}
	out.LeadNudges = append(out.LeadNudges, lines...)
	// First, because a host appends to the structural warnings Info ends with.
	out.Info = joinInfo(strings.Join(lines, "\n"), out.Info)
}

// RubberStampQuotes returns the standing quote of every topic the lead may act
// on, by topic key: stored ON topics without an OFF waiting for its write, and
// none while they are masked.
func (b *BoardDB) RubberStampQuotes() map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]string{}
	if len(b.rubberStamps) == 0 || b.rubberStampsMasked {
		return out
	}
	for topic := range b.topicDirs {
		if quote := b.rubberStampQuoteLocked(topic); quote != "" {
			out[topic] = quote
		}
	}
	return out
}

// RubberStampTopics returns the sorted keys of the topics stored as ON,
// including one whose accepted OFF still waits for its write and masked ones.
func (b *BoardDB) RubberStampTopics() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.rubberStamps) == 0 {
		return nil
	}
	var out []string
	for topic, dir := range b.topicDirs {
		if _, ok := b.rubberStamps[dir]; ok {
			out = append(out, topic)
		}
	}
	slices.Sort(out)
	return out
}

// clearRubberStampsLocked removes, in a board commit's transaction, the row of
// every topic work closes or drops, or every row when work replaces the board.
// The returned step publishes the removal after the commit.
func (b *BoardDB) clearRubberStampsLocked(tx *sql.Tx, work *State, dirs map[string]string) (func(), error) {
	if len(b.rubberStamps) == 0 {
		return func() {}, nil
	}
	topics := make(map[string]string, len(dirs))
	for topic, dir := range dirs {
		topics[dir] = topic
	}
	var gone []string
	for dir := range b.rubberStamps {
		topic, ok := topics[dir]
		if !ok || work.LoadedAt != b.state.LoadedAt || work.topicClosed(topic) || closedSince(folderDoc(work, topic), b.state.EntrySeq) {
			gone = append(gone, dir)
		}
	}
	for _, dir := range gone {
		if _, err := tx.Exec(`DELETE FROM topic_rubber_stamp WHERE topic_dir=?`, dir); err != nil {
			return nil, err
		}
	}
	return func() {
		for _, dir := range gone {
			delete(b.rubberStamps, dir)
		}
		if len(gone) > 0 {
			b.rubberStampRev++
		}
	}, nil
}

// closedSince reports whether doc was closed by an entry after seq, even if a
// later one reopened it: only a close appends a state reset.
func closedSince(doc *TopicDoc, seq int) bool {
	if doc == nil {
		return false
	}
	for i := len(doc.Entries) - 1; i >= 0 && folderNumber(doc.Entries[i].ID, "e") > seq; i-- {
		if len(doc.Entries[i].TopicState) == 0 {
			continue
		}
		if r, code := parseTopicState(doc.Entries[i]); code == "" && r.Op == "reset" {
			return true
		}
	}
	return false
}

// loadRubberStampsLocked reads the stored rows into memory and prunes those of
// a replaced board, a missing topic or a closed one: an older binary replaces
// boards and closes topics without touching this table.
func (b *BoardDB) loadRubberStampsLocked() error {
	open := make(map[string]bool, len(b.topicDirs))
	for topic, dir := range b.topicDirs {
		open[dir] = true
		if b.state.topicClosed(topic) {
			open[dir] = false
		}
	}
	rows, err := b.db.Query(`SELECT topic_dir,loaded_at,quote,entry_id FROM topic_rubber_stamp`)
	if err != nil {
		return err
	}
	stamps := map[string]rubberStampRow{}
	var stale []string
	for rows.Next() {
		var dir, loadedAt, quote, entryID string
		if err := rows.Scan(&dir, &loadedAt, &quote, &entryID); err != nil {
			rows.Close()
			return err
		}
		if open[dir] && loadedAt == b.state.LoadedAt && quote != "" {
			stamps[dir] = rubberStampRow{quote: quote, entryID: entryID}
		} else {
			stale = append(stale, dir)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(stamps) > 0 || len(b.rubberStamps) > 0 {
		b.rubberStampRev++
	}
	b.rubberStamps = stamps
	if len(stale) == 0 {
		return nil
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, dir := range stale {
		if _, err := tx.Exec(`DELETE FROM topic_rubber_stamp WHERE topic_dir=?`, dir); err != nil {
			return err
		}
	}
	return tx.Commit()
}
