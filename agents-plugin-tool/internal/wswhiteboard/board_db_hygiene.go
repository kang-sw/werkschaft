// Rotting-topic hygiene records: the per-lead 6-hour check window, and each
// topic's pin/snooze exception and last dashboard activity. They live beside
// item_holds: older binaries ignore both tables, writes never advance the
// board generation or Revision(), and a row counts only while its loaded_at
// equals the board's LoadedAt, so an archive load by an older binary cannot
// attach an old row to a new board.
package wswhiteboard

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// hygieneInterval is both how long a topic must be idle before it can be
	// listed and the least time between two checks for one reply ID.
	hygieneInterval = 6 * time.Hour
	// hygieneMaxTopics caps the topics one notice names, longest idle first.
	hygieneMaxTopics = 10
	// hygieneSnoozeMin and hygieneSnoozeMax bound a timed wb:snooze.
	hygieneSnoozeMin = 6 * time.Hour
	hygieneSnoozeMax = 90 * 24 * time.Hour
	// hygienePinned is the stored snooze value with no expiry; any other
	// non-empty value is the RFC3339Nano UTC expiry.
	hygienePinned = "pinned"
)

// HygieneWindowOpen reports whether a notice sent at sent still holds back the
// next one at now.
func HygieneWindowOpen(sent, now time.Time) bool {
	return !sent.After(now) && sent.Add(hygieneInterval).After(now)
}

const hygieneReceiptsDDL = `CREATE TABLE IF NOT EXISTS hygiene_receipts (
		reply_id TEXT PRIMARY KEY,
		sent_at TEXT NOT NULL,
		loaded_at TEXT NOT NULL
	)`

const topicHygieneDDL = `CREATE TABLE IF NOT EXISTS topic_hygiene (
		topic_dir TEXT PRIMARY KEY,
		loaded_at TEXT NOT NULL,
		snooze TEXT NOT NULL,
		user_at TEXT NOT NULL
	)`

// HygienePlan is one hygiene evaluation for a reply ID. It never reports
// hourly, overdue or unblocked work; those stay with PeekNotify and Notify.
type HygienePlan struct {
	// Next is the earliest future time a check could become due: the end of
	// the receipt window, a candidate reaching the idle age, or a snooze
	// expiry. Zero when nothing scheduled can make a check due.
	Next time.Time
	// Message is the notice body, "" when no notice is due now.
	Message string
	// Tickets reports that an idle, unsnoozed open topic waits only on a
	// linked ticket closing, which no board revision announces: the caller
	// keeps its periodic ticket re-check for this board.
	Tickets bool
}

// Due reports whether a notice should be delivered now.
func (p HygienePlan) Due() bool { return p.Message != "" }

// hygieneReceipt is one reply ID's last check, the start of its window.
type hygieneReceipt struct{ SentAt, LoadedAt string }

// topicHygieneRow is one topic's exception and last dashboard activity. Snooze
// is "", hygienePinned or an expiry; UserAt is "" until the user acts.
type topicHygieneRow struct{ LoadedAt, Snooze, UserAt string }

// hygieneWrite writes hygiene rows inside a board transaction, given the
// committed topic dirs, and returns the step that publishes the in-memory
// mirror once the transaction has committed. The step is never nil.
type hygieneWrite func(tx *sql.Tx, dirs map[string]string) (publish func(), err error)

// HygieneRevision advances on every committed hold, snooze or dashboard
// activity change. Those writes leave Revision() alone, so a caller caching a
// PeekHygiene result keys it on both.
func (b *BoardDB) HygieneRevision() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hygieneRev
}

// topicHygieneLocked returns dir's row, or a blank one when it has none or its
// row belongs to a board replaced since.
func (b *BoardDB) topicHygieneLocked(dir string) topicHygieneRow {
	if row, ok := b.topicHygiene[dir]; ok && row.LoadedAt == b.state.LoadedAt {
		return row
	}
	return topicHygieneRow{LoadedAt: b.state.LoadedAt}
}

// putTopicHygieneLocked writes whole rows by topic dir and returns their
// publish step, which advances HygieneRevision when there is any row.
func (b *BoardDB) putTopicHygieneLocked(tx *sql.Tx, rows map[string]topicHygieneRow) (func(), error) {
	for dir, row := range rows {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO topic_hygiene(topic_dir,loaded_at,snooze,user_at) VALUES(?,?,?,?)`, dir, row.LoadedAt, row.Snooze, row.UserAt); err != nil {
			return nil, err
		}
	}
	return func() {
		if len(rows) == 0 {
			return
		}
		if b.topicHygiene == nil {
			b.topicHygiene = make(map[string]topicHygieneRow, len(rows))
		}
		for dir, row := range rows {
			b.topicHygiene[dir] = row
		}
		b.hygieneRev++
	}, nil
}

// stampTopicUserLocked records a dashboard action at the given time on each
// named topic. It never moves a topic's time backwards.
func (b *BoardDB) stampTopicUserLocked(tx *sql.Tx, dirs map[string]string, topics []string, at time.Time) (func(), error) {
	stamp, ok := stateTimestamp(at)
	if !ok {
		return func() {}, nil
	}
	rows := map[string]topicHygieneRow{}
	for _, topic := range topics {
		dir, ok := dirs[topic]
		if !ok {
			continue
		}
		row := b.topicHygieneLocked(dir)
		if prior, err := time.Parse(time.RFC3339Nano, row.UserAt); err == nil && !at.After(prior) {
			continue
		}
		row.UserAt = stamp
		rows[dir] = row
	}
	return b.putTopicHygieneLocked(tx, rows)
}

// hygieneWindowEndLocked returns when reply's current window ends, or the zero
// time when it has none. A receipt stamped after now is clock skew: it opens
// no window, so it cannot suppress checks until real time catches up.
func (b *BoardDB) hygieneWindowEndLocked(reply string, now time.Time) time.Time {
	receipt, ok := b.hygieneReceipts[reply]
	if !ok || receipt.LoadedAt != b.state.LoadedAt {
		return time.Time{}
	}
	sent, err := time.Parse(time.RFC3339Nano, receipt.SentAt)
	if err != nil || sent.After(now) {
		return time.Time{}
	}
	if end := sent.Add(hygieneInterval); end.After(now) {
		return end
	}
	return time.Time{}
}

// RecordHygieneReceipt starts reply's next window at now. It writes only
// hygiene_receipts, so neither Revision() nor HygieneRevision() moves.
func (b *BoardDB) RecordHygieneReceipt(reply string, now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.state == nil {
		return fmt.Errorf("whiteboard board DB unavailable")
	}
	return b.recordHygieneReceiptLocked(reply, now)
}

// SettleHygieneReceipt stores the receipt a notice sent at sent still owes. It
// writes nothing while a window is open at now: that receipt is a later
// delivery's, whose window must not shrink to the older send.
func (b *BoardDB) SettleHygieneReceipt(reply string, sent, now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.state == nil {
		return fmt.Errorf("whiteboard board DB unavailable")
	}
	if !b.hygieneWindowEndLocked(reply, now).IsZero() {
		return nil
	}
	return b.recordHygieneReceiptLocked(reply, sent)
}

func (b *BoardDB) recordHygieneReceiptLocked(reply string, now time.Time) error {
	if strings.TrimSpace(reply) == "" {
		return fmt.Errorf("whiteboard: empty hygiene reply ID")
	}
	sent, ok := stateTimestamp(now)
	if !ok {
		return fmt.Errorf("whiteboard: invalid hygiene receipt time")
	}
	// An elapsed receipt means the same as none, so replies that stopped
	// checking leave no rows behind.
	var elapsed []string
	for id, receipt := range b.hygieneReceipts {
		at, err := time.Parse(time.RFC3339Nano, receipt.SentAt)
		if id != reply && (err != nil || receipt.LoadedAt != b.state.LoadedAt || !now.Before(at.Add(hygieneInterval))) {
			elapsed = append(elapsed, id)
		}
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range elapsed {
		if _, err := tx.Exec(`DELETE FROM hygiene_receipts WHERE reply_id=?`, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO hygiene_receipts(reply_id,sent_at,loaded_at) VALUES(?,?,?)`, reply, sent, b.state.LoadedAt); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, id := range elapsed {
		delete(b.hygieneReceipts, id)
	}
	if b.hygieneReceipts == nil {
		b.hygieneReceipts = map[string]hygieneReceipt{}
	}
	b.hygieneReceipts[reply] = hygieneReceipt{SentAt: sent, LoadedAt: b.state.LoadedAt}
	b.armCheckpointLocked()
	return nil
}

// loadHygieneLocked reads both hygiene tables into memory and prunes rows that
// belong to a replaced board or, for topics, to a topic dir that is gone.
func (b *BoardDB) loadHygieneLocked() error {
	receipts, topics := map[string]hygieneReceipt{}, map[string]topicHygieneRow{}
	var staleReplies, staleDirs []string
	rows, err := b.db.Query(`SELECT reply_id,sent_at,loaded_at FROM hygiene_receipts`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var reply string
		var receipt hygieneReceipt
		if err := rows.Scan(&reply, &receipt.SentAt, &receipt.LoadedAt); err != nil {
			rows.Close()
			return err
		}
		if receipt.LoadedAt == b.state.LoadedAt {
			receipts[reply] = receipt
		} else {
			staleReplies = append(staleReplies, reply)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	known := make(map[string]bool, len(b.topicDirs))
	for _, dir := range b.topicDirs {
		known[dir] = true
	}
	rows, err = b.db.Query(`SELECT topic_dir,loaded_at,snooze,user_at FROM topic_hygiene`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var dir string
		var row topicHygieneRow
		if err := rows.Scan(&dir, &row.LoadedAt, &row.Snooze, &row.UserAt); err != nil {
			rows.Close()
			return err
		}
		if known[dir] && row.LoadedAt == b.state.LoadedAt {
			topics[dir] = row
		} else {
			staleDirs = append(staleDirs, dir)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	b.hygieneReceipts, b.topicHygiene = receipts, topics
	b.hygieneRev++
	if len(staleReplies) == 0 && len(staleDirs) == 0 {
		return nil
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, reply := range staleReplies {
		if _, err := tx.Exec(`DELETE FROM hygiene_receipts WHERE reply_id=?`, reply); err != nil {
			return err
		}
	}
	for _, dir := range staleDirs {
		if _, err := tx.Exec(`DELETE FROM topic_hygiene WHERE topic_dir=?`, dir); err != nil {
			return err
		}
	}
	return tx.Commit()
}
