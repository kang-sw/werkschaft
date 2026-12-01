package wswhiteboard

import (
	"errors"
	"fmt"
	"time"
)

// ErrBoardIncarnation reports a request for a board replaced by a load.
var ErrBoardIncarnation = errors.New("whiteboard: board incarnation changed")

// ErrTopicNotFound reports a request targeting an unknown topic.
var ErrTopicNotFound = errors.New("whiteboard: topic not found")

// UserCloseResult identifies the committed topic and board revision.
type UserCloseResult struct {
	Changed     bool   `json:"changed"`
	Topic       string `json:"topic"`
	Label       string `json:"label"`
	Incarnation string `json:"incarnation"`
	Revision    uint64 `json:"revision"`
}

// UserCloseTopic closes a topic by key or label without agent-authored input.
// The exact incarnation (including an empty one) is checked under the same
// lock as the mutation. An already closed topic writes nothing. Changed
// state, withdrawal history, and hold clearing share one WAL transaction.
func (b *BoardDB) UserCloseTopic(topic, incarnation string, now time.Time) (UserCloseResult, error) {
	// Keep admission through commit, before taking b.mu: LoadArchive marks
	// the gate loading before acquiring b.mu to replace the board.
	unlock, ok := LockBoardIncarnation(b.dir, incarnation)
	if !ok {
		return UserCloseResult{}, ErrBoardIncarnation
	}
	defer unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return UserCloseResult{}, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.state == nil {
		return UserCloseResult{}, ErrTopicNotFound
	}
	if incarnation != b.state.LoadedAt {
		return UserCloseResult{}, ErrBoardIncarnation
	}
	key := b.state.resolveTopic(topic)
	if !b.state.topicKnown(key) {
		return UserCloseResult{}, ErrTopicNotFound
	}
	result := UserCloseResult{Topic: key, Label: b.state.TopicLabel(key), Incarnation: b.state.LoadedAt, Revision: uint64(b.generation)}
	if b.state.topicClosed(key) {
		return result, nil
	}
	if err := b.updateLocked(func(work *State) error {
		work.Seq++
		work.closeTopic(key, "", "Topic closed by user.", work.Seq, now)
		work.MetadataRevision++ // close metadata advances just as it does in Apply
		work.stampChanges(work.Seq, now)
		return nil
	}); err != nil {
		return UserCloseResult{}, err
	}
	result.Changed = true
	result.Revision = uint64(b.generation)
	return result, nil
}
