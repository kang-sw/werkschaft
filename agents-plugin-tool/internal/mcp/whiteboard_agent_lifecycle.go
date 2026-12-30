package mcp

import (
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Validation and lifecycle routing share the conversation ParentRef walker.
func (s *Server) relatableAgent(key string, update *boardIntentUpdate) func(string) bool {
	return func(id string) bool {
		if s == nil {
			return false
		}
		var get func(string) (wsagent.State, error)
		switch {
		case s.agents != nil:
			get = s.agents.Lineage
		case update != nil && update.locked && update.execution.route == nil && !s.routerExplore &&
			update.execution.boardKey == key && s.recordReader != nil:
			// Only after update.admit verified the bound executor. Forwarding
			// workers have no agent host. Records supply ancestry, never authority.
			get = func(id string) (wsagent.State, error) {
				rec, ok := s.recordReader.RecordByReplyID(id)
				if !ok || id == "" || rec.ReplyID != id {
					return wsagent.State{}, errors.New("missing agent lineage")
				}
				return wsagent.State{ID: rec.ReplyID, Parent: rec.Parent}, nil
			}
		default:
			return false
		}
		st, err := get(id)
		return err == nil && wsagent.SpawnLead(st, get) == wsmailbox.ReplyID(key)
	}
}

func (s *WhiteboardStores) indexRelatedAgents(dir, root, key string, board *wswhiteboard.BoardDB) {
	if s == nil || board == nil {
		return
	}
	ids := board.RelatedAgents()
	related := make(map[string]bool, len(ids))
	for _, id := range ids {
		related[id] = true
	}
	s.mu.Lock()
	if s.agentRelations == nil {
		s.agentRelations = map[string]map[string]bool{}
	}
	if key == "" {
		for id := range s.agentRelations[dir] {
			if previous, ok := s.agentBoards[id][dir]; ok && previous.key != "" {
				key = previous.key
				break
			}
		}
	}
	for id := range s.agentRelations[dir] {
		delete(s.agentBoards[id], dir)
	}
	s.agentRelations[dir] = related
	if s.agentBoards == nil {
		s.agentBoards = map[string]map[string]whiteboardAgentDestination{}
	}
	for id := range related {
		if s.agentBoards[id] == nil {
			s.agentBoards[id] = map[string]whiteboardAgentDestination{}
		}
		s.agentBoards[id][dir] = whiteboardAgentDestination{root: root, key: key, lead: filepath.Base(dir)}
	}
	s.mu.Unlock()
}

func (s *WhiteboardStores) agentRelated(root, key, id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.agentRelations[s.boardDirForKey(key)][id]
}

type whiteboardAgentDelta struct {
	root, key string
	event     wswhiteboard.AgentEvent
	at        time.Time
}

type whiteboardAgentQueue struct {
	mu         sync.Mutex
	pending    []whiteboardAgentDelta
	stopped    bool
	wake, done chan struct{}
	server     *Server
}

func newWhiteboardAgentQueue(s *Server) *whiteboardAgentQueue {
	q := &whiteboardAgentQueue{wake: make(chan struct{}, 1), done: make(chan struct{}), server: s}
	go q.run()
	return q
}

func (q *whiteboardAgentQueue) enqueue(d whiteboardAgentDelta) {
	q.mu.Lock()
	if !q.stopped {
		q.pending = append(q.pending, d)
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *whiteboardAgentQueue) run() {
	defer close(q.done)
	for {
		<-q.wake
		q.mu.Lock()
		batch, stopped := q.pending, q.stopped
		q.pending = nil
		q.mu.Unlock()
		for _, d := range batch {
			q.server.applyWhiteboardAgent(d)
		}
		if stopped {
			return
		}
	}
}

func (q *whiteboardAgentQueue) close() {
	q.mu.Lock()
	q.stopped = true
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	<-q.done
}

func (s *Server) queueWhiteboardAgent(st wsagent.State, lead string) {
	if s == nil || s.sessions == nil || s.sessions.boards == nil || st.Transition == nil || s.whiteboardAgentQueue == nil {
		return
	}
	for _, target := range s.sessions.boards.relatedAgentBoards(lead, st.ID) {
		key, root := target.key, target.root
		if key == "" {
			key = s.agentBoardKey(lead)
		}
		if key == "" {
			continue
		}
		t := st.Transition
		s.whiteboardAgentQueue.enqueue(whiteboardAgentDelta{root: root, key: key, at: t.At, event: wswhiteboard.AgentEvent{
			ReplyID: st.ID, Kind: t.Kind, HolderID: t.HolderID, TurnStartSeq: t.TurnStartSeq, OpenGen: t.OpenGen,
		}})
	}
}

func (s *Server) applyWhiteboardAgent(d whiteboardAgentDelta) {
	if s == nil || s.sessions == nil || s.sessions.boards == nil {
		return
	}
	if !s.sessions.boards.agentRelated(d.root, d.key, d.event.ReplyID) {
		return
	}
	err := s.sessions.boards.use(d.root, d.key, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil {
			return nil
		}
		return slot.board.RecordAgentLifecycle(d.event, d.at)
	})
	if err != nil {
		s.debugEvent("whiteboard.agent_lifecycle_error", map[string]any{"agent": d.event.ReplyID, "error": err.Error()})
	}
}

type whiteboardAgentDestination struct{ root, key, lead string }

func (s *WhiteboardStores) relatedAgentBoards(lead, id string) []whiteboardAgentDestination {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	var out []whiteboardAgentDestination
	for _, target := range s.agentBoards[id] {
		if target.lead == lead {
			out = append(out, target)
		}
	}
	return out
}

func (s *Server) agentBoardKey(lead string) string {
	if s == nil {
		return ""
	}
	if reader := s.agentRecordReader(); reader != nil {
		if rec, ok := reader.RecordByReplyID(lead); ok && rec.WSKey != "" {
			return rec.WSKey
		}
	}
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	for key, ls := range s.live.sessions {
		if ls.replyID == lead {
			return key
		}
	}
	return ""
}
