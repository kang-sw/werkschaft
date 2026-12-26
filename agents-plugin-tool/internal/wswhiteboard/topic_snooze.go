// The wb:snooze command: a topic's pinned or timed exception from the
// rotting-topic check. It lives in topic_hygiene, never in State, so a batch
// of nothing else leaves the board generation, log and nudges alone.
package wswhiteboard

import (
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// TopicSnooze is one topic's committed exception. Until is "pinned", an
// RFC3339Nano UTC expiry, or "" when the exception was cleared.
type TopicSnooze struct{ Topic, Until string }

func (s TopicSnooze) String() string {
	switch s.Until {
	case "":
		return s.Topic + " (cleared)"
	case hygienePinned:
		return s.Topic + " (pinned)"
	}
	return s.Topic + " (until " + s.Until + ")"
}

// snoozePlan is what a batch's accepted commands leave each topic's exception
// at, one element per topic in first-touch order. The store writes it with, or
// for a snooze-only batch instead of, the board commit.
type snoozePlan []TopicSnooze

func (p *snoozePlan) set(topic, until string) {
	for i := range *p {
		if (*p)[i].Topic == topic {
			(*p)[i].Until = until
			return
		}
	}
	*p = append(*p, TopicSnooze{topic, until})
}

// rename follows an adopted topic to its new key.
func (p snoozePlan) rename(from, to string) {
	for i := range p {
		if p[i].Topic == from {
			p[i].Topic = to
		}
	}
}

// parseSnooze reads a wb:snooze for value into the stored exception: "" for
// none, hygienePinned, or the expiry counted from now.
func parseSnooze(p *problems, cmd command, now time.Time) (string, bool) {
	value, _ := cmd.Attr("for")
	switch value {
	case "none":
		return "", true
	case hygienePinned:
		return hygienePinned, true
	}
	unit := time.Duration(0)
	digits := value
	if text, ok := strings.CutSuffix(value, "h"); ok {
		digits, unit = text, time.Hour
	} else if text, ok := strings.CutSuffix(value, "d"); ok {
		digits, unit = text, 24*time.Hour
	}
	n, err := strconv.Atoi(digits)
	// The upper bound is checked before multiplying, so no count can wrap.
	if unit == 0 || err != nil || strings.ContainsFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) ||
		n > int(hygieneSnoozeMax/unit) || time.Duration(n)*unit < hygieneSnoozeMin {
		p.Add("%s: required: whole hours or days from %dh to %dd (72h, 14d), pinned, or none; got %q", cmd.At("for"), int(hygieneSnoozeMin/time.Hour), int(hygieneSnoozeMax/(24*time.Hour)), value)
		return "", false
	}
	until, ok := stateTimestamp(now.Add(time.Duration(n) * unit))
	if !ok {
		p.Add("%s: server time is outside UTC RFC3339Nano bounds", cmd.Label())
	}
	return until, ok
}

// applySnooze validates one wb:snooze and returns its stored value. It changes
// no board state; the caller plans the value once the command is accepted.
func applySnooze(p *problems, work *State, cmd command, topicOf topicResolver, now time.Time) string {
	topic, topicOK := topicOf(cmd)
	until, ok := parseSnooze(p, cmd, now)
	if !topicOK || !ok {
		return ""
	}
	if !work.topicKnown(topic) || work.topicClosed(topic) {
		p.Add("%s: snooze requires a known open topic %q; accepted content or item activity must create/reopen it first", cmd.Label(), topic)
	}
	return until
}

// snoozeRowsLocked resolves plan against the committed rows for a board whose
// topics are state and dirs. Unchanged exceptions are left out, as are topics
// closed in state, whose exception the close itself removes.
func (b *BoardDB) snoozeRowsLocked(plan snoozePlan, state *State, dirs map[string]string) (map[string]topicHygieneRow, []TopicSnooze, error) {
	rows := map[string]topicHygieneRow{}
	var changed []TopicSnooze
	for _, s := range plan {
		if state.topicClosed(s.Topic) {
			continue
		}
		dir, ok := dirs[s.Topic]
		if !ok {
			return nil, nil, fmt.Errorf("whiteboard: no stored topic %q to snooze", s.Topic)
		}
		row := b.topicHygieneLocked(dir)
		if row.Snooze == s.Until {
			continue
		}
		row.Snooze = s.Until
		rows[dir] = row
		changed = append(changed, s)
	}
	return rows, changed, nil
}

// clearClosedSnoozesLocked removes the exception of every topic closed in
// work, whoever closed it, keeping the user's last activity.
func (b *BoardDB) clearClosedSnoozesLocked(tx *sql.Tx, work *State, dirs map[string]string) (func(), error) {
	rows := map[string]topicHygieneRow{}
	// A replaced board starts with no rows; its old ones no longer count.
	if len(b.topicHygiene) > 0 && work.LoadedAt == b.state.LoadedAt {
		for _, topic := range work.ClosedTopics {
			dir, ok := dirs[topic]
			if !ok {
				continue
			}
			if row := b.topicHygieneLocked(dir); row.Snooze != "" {
				row.Snooze = ""
				rows[dir] = row
			}
		}
	}
	return b.putTopicHygieneLocked(tx, rows)
}

// commitSnoozesLocked writes a snooze-only batch in its own transaction: the
// generation, Revision and every board projection stay as they are.
func (b *BoardDB) commitSnoozesLocked(out *Outcome) error {
	rows, changed, err := b.snoozeRowsLocked(out.snoozes, b.state, b.topicDirs)
	if err != nil || len(rows) == 0 {
		return err
	}
	if err := b.hit("transaction-begin"); err != nil {
		return err
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	publish, err := b.putTopicHygieneLocked(tx, rows)
	if err != nil {
		return err
	}
	if err := b.hit("transaction-before-commit"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	publish()
	b.armCheckpointLocked()
	out.recordSnoozes(changed)
	return nil
}

// recordSnoozes reports the exceptions a commit changed.
func (o *Outcome) recordSnoozes(changed []TopicSnooze) {
	o.Snoozes = changed
	for _, s := range changed {
		o.Summaries = append(o.Summaries, "topic snooze: "+s.String())
	}
}

// ActiveSnoozes returns each open topic's exception in force at now, by topic
// key: "pinned" or the expiry. Nil when there is none.
func (b *BoardDB) ActiveSnoozes(now time.Time) map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == nil || len(b.topicHygiene) == 0 {
		return nil
	}
	var out map[string]string
	for topic, dir := range b.topicDirs {
		until := b.topicHygieneLocked(dir).Snooze
		if until == "" || slices.Contains(b.state.ClosedTopics, topic) {
			continue
		}
		if until != hygienePinned {
			if at, err := time.Parse(time.RFC3339Nano, until); err != nil || !at.After(now) {
				continue
			}
		}
		if out == nil {
			out = map[string]string{}
		}
		out[topic] = until
	}
	return out
}
