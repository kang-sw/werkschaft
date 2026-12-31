package mcp

import (
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
)

var _ wsagent.RouterBoardIndexProvider = (*WhiteboardStores)(nil)

// Only a resident slot retains classifier metadata. Closed recovery mirrors
// deliberately carry no text, so lookup can never revive an evicted board.
type whiteboardRouterIndex struct {
	instance, revision, holds, rubberStamps uint64
	json                                    string
}

// RouterBoardIndex reads the last published open-topic summary without board
// admission, SQLite access, or an idle-lease renewal. It takes no slot/board
// lock, including when an admitted writer is busy.
func (s *WhiteboardStores) RouterBoardIndex(leadReplyID string) string {
	if s == nil || leadReplyID == "" {
		return ""
	}
	dir := s.boardDirForReplyID(leadReplyID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ""
	}
	if slot := s.slots[dir]; slot != nil {
		if index := slot.routerIndex.Load(); index != nil {
			return index.json
		}
	}
	return ""
}

// The raw scrub key stays under slot.mu, outside the shared publication.
// A keyless admission retains the last known key; learning a key invalidates
// the generic-scrubbed snapshot even when the board itself has not changed.
func (s *whiteboardSlot) setRouterIndexKey(key string) {
	if key != "" && key != s.routerIndexKey {
		s.routerIndexKey = key
		s.routerIndex.Store(nil)
	}
}

// publishRouterIndex runs with slot.mu held, before taking the store lock.
// Revision checks avoid cloning, scrubbing and encoding on unchanged uses.
func (s *whiteboardSlot) publishRouterIndex() {
	if s.board == nil {
		s.routerIndex.Store(nil)
		return
	}
	instance := s.board.Instance()
	revision, holds, stamps := s.board.BoardIndexRevisions()
	previous := s.routerIndex.Load()
	if previous != nil && previous.instance == instance && previous.revision == revision &&
		previous.holds == holds && previous.rubberStamps == stamps {
		return
	}
	if previous != nil && previous.instance != instance {
		s.routerIndex.Store(nil)
	}
	next := &whiteboardRouterIndex{
		instance: instance, revision: revision, holds: holds, rubberStamps: stamps,
	}
	index := s.board.BoardIndex(nil)
	if len(index.Topics) != 0 {
		// Scrub the detached strings before the shared JSON allocator measures
		// them. Only topic metadata and open-item IDs/holds enter summaries;
		// panels, item prose, agent links and approval quotes never enter JSON.
		for i := range index.Topics {
			topic := &index.Topics[i]
			topic.Topic = wscompact.Scrub(topic.Topic, s.routerIndexKey)
			topic.Title = wscompact.Scrub(topic.Title, s.routerIndexKey)
			topic.State = wscompact.Scrub(topic.State, s.routerIndexKey)
			topic.Panels, topic.Agents = nil, nil
			topic.OmittedPanels, topic.OmittedAgents = 0, 0
			for j := range topic.OpenItems {
				topic.OpenItems[j].Kind, topic.OpenItems[j].Title = "", ""
			}
		}
		snapshot := executeBoardIndex(index, nil)
		if len(snapshot.OtherOpen) != 0 {
			encoded, err := json.Marshal(snapshot)
			if err == nil {
				next.json = string(encoded)
			}
		}
	}
	s.routerIndex.Store(next)
}
