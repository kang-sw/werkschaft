// Rotting-topic hygiene records: the per-lead 6-hour check window, and each
// topic's pin/snooze exception and last dashboard activity. They live beside
// item_holds: older binaries ignore both tables, writes never advance the
// board generation or Revision(), and a row counts only while its loaded_at
// equals the board's LoadedAt, so an archive load by an older binary cannot
// attach an old row to a new board.
package wswhiteboard

import "time"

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
