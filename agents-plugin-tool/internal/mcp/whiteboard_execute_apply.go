package mcp

import (
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// An update is local to one MCP call. Never look up a successor request
// after waiting for board admission.
type boardIntentUpdate struct {
	execution   *boardExecution
	item        *boardIntentEvidence
	locked      bool
	answerTimes map[int]int64
}

func (s *Server) boardIntentUpdate(board *subleadBoard, commands string) (*boardIntentUpdate, string, error) {
	line, body, ok := strings.Cut(commands, "\n")
	fields := strings.Fields(line)
	if !ok || len(fields) != 3 || fields[0] != "intent" || strings.TrimSpace(body) == "" {
		return nil, "", errors.New("start commands with intent <request_id> <key> on its own line")
	}
	stores := s.sessions.boards
	if stores == nil {
		return nil, "", errWhiteboardOwner
	}
	stores.mu.Lock()
	p := stores.executions[board.boardKey]
	stores.mu.Unlock()
	if p == nil || p.id != fields[1] || p.items[fields[2]] == nil || !s.boardSidecarCaller(board.callerKey) {
		return nil, "", errors.New("no matching whiteboard intent")
	}
	return &boardIntentUpdate{execution: p, item: p.items[fields[2]]}, body, nil
}

// Called under the board slot lock, immediately before Apply. Holding the
// request lock through observation prevents a cancellation or settlement
// from dropping the reservation and starting another writer mid-commit.
func (u *boardIntentUpdate) admit(s *Server, board *subleadBoard) error {
	p := u.execution
	p.mu.Lock()
	if p.sealed || p.childKey != board.callerKey || !s.boardSidecarCaller(board.callerKey) {
		p.mu.Unlock()
		return errors.New("whiteboard request no longer active")
	}
	u.locked = true
	entry, found, _ := s.sessions.inspect(p.childKey)
	current, valid := s.boardSidecarFor(p.childKey, entry)
	if !found || !valid || current.boardKey != p.boardKey {
		return errors.New("whiteboard executor binding changed")
	}
	return nil
}

func (u *boardIntentUpdate) unlock() {
	if u.locked {
		u.locked = false
		u.execution.mu.Unlock()
	}
}

func (u *boardIntentUpdate) finish(out wswhiteboard.Outcome, committed bool, problems []string, err error) {
	if u.locked {
		defer u.unlock()
		if !u.execution.sealed {
			u.item.observe(out, committed, problems, err)
			if committed && u.item.changed {
				u.execution.warning.Commit()
			}
			if committed && u.answerTimes != nil {
				u.execution.inputs = nil
				u.execution.answerTimes = u.answerTimes
			}
		}
	}
}
