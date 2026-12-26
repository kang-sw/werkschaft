package wswhiteboard

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// dashboardAnswerRevisionPrefix distinguishes an owner answer arrival from
// ordinary system activity. The suffix is a JSON-encoded durable inbox ID.
const dashboardAnswerRevisionPrefix = "Dashboard answer received: "

// RecordDashboardAnswer records an inbox answer once in the board's immutable
// stream. A missing or empty board needs no marker: it has no topics to nudge.
// The inbox ID must be stable across retries and is scoped to this board.
func (f FolderStore) RecordDashboardAnswer(inboxID string, now time.Time) error {
	if strings.TrimSpace(inboxID) == "" {
		return fmt.Errorf("whiteboard: empty dashboard answer ID")
	}
	present := false
	for _, name := range []string{"meta.json", "pending.json", "committed.json"} {
		if _, err := wsstate.Stat(filepath.Join(f.Dir, name)); err == nil {
			present = true
			break
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if !present {
		return nil
	}
	encoded, _ := json.Marshal(inboxID)
	marker := dashboardAnswerRevisionPrefix + string(encoded)
	return f.withLock(false, func() error {
		before, meta, err := f.load(nil)
		if err != nil || before == nil {
			return err
		}
		work := before.clone()
		if !recordDashboardAnswer(work, marker, now) {
			return nil
		}
		intent, err := f.plan(meta, before, work)
		if err != nil {
			return err
		}
		return f.commit(intent)
	})
}

// RecordDashboardAnswer records an inbox answer once, like FolderStore's, and
// stamps the topics it answered as active at now in the marker's transaction:
// the topics of items (board item IDs as the dashboard sends them, "03") and
// topics (topic names). Unknown IDs and names are ignored. An answer that
// records no marker, because it was already recorded or predates the board's
// load, stamps nothing.
func (b *BoardDB) RecordDashboardAnswer(inboxID string, now time.Time, items, topics []string) error {
	if strings.TrimSpace(inboxID) == "" {
		return fmt.Errorf("whiteboard: empty dashboard answer ID")
	}
	encoded, _ := json.Marshal(inboxID)
	marker := dashboardAnswerRevisionPrefix + string(encoded)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return fmt.Errorf("whiteboard board DB is closed")
	}
	if err := b.ensureFullLocked(); err != nil {
		return err
	}
	if b.state == nil {
		return nil
	}
	work := b.state.cloneCoW()
	if !recordDashboardAnswer(work, marker, now) {
		return nil
	}
	answered := b.state.answeredTopics(items, topics)
	return b.commitLocked(work, nil, false, func(tx *sql.Tx, dirs map[string]string) (func(), error) {
		return b.stampTopicUserLocked(tx, dirs, answered, now)
	})
}

// answeredTopics resolves a dashboard answer's item IDs and topic names to
// known topic keys.
func (s *State) answeredTopics(items, topics []string) []string {
	var out []string
	for _, raw := range items {
		id, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		for i := range s.Items {
			if s.Items[i].ID == id {
				out = append(out, s.Items[i].Topic)
				break
			}
		}
	}
	for _, name := range topics {
		if key := s.resolveTopic(name); s.topicKnown(key) {
			out = append(out, key)
		}
	}
	return out
}

func recordDashboardAnswer(work *State, marker string, now time.Time) bool {
	if loaded, err := time.Parse(time.RFC3339Nano, work.LoadedAt); err == nil && now.UnixMilli() < loaded.UnixMilli() {
		return false
	}
	for _, doc := range work.Topics {
		for _, entry := range doc.Entries {
			if entry.Kind == EntrySystem && entry.Text == marker {
				return false
			}
		}
	}
	if len(work.Topics) == 0 {
		return false
	}
	work.appendEntry(work.Topics[0].Name, Entry{Kind: EntrySystem, Text: marker}, now)
	return true
}
