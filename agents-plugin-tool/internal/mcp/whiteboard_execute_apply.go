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
	callerKey   string
	key         string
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
	return &boardIntentUpdate{execution: p, item: p.items[fields[2]], callerKey: board.callerKey, key: fields[2]}, body, nil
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
	if p.route != nil {
		// The marker and runner pin must still belong to this exact
		// reservation after waiting on the board slot. No disk fallback.
		if p.route.readOnly || s.routerBoard != p || !s.routerExploreActive() {
			p.mu.Unlock()
			return errors.New("whiteboard request is read-only or no longer active")
		}
		u.locked = true
		return nil
	}
	u.locked = true
	entry, found, _ := s.sessions.inspect(p.childKey)
	current, valid := s.boardSidecarFor(p.childKey, entry)
	if !found || !valid || current.boardKey != p.boardKey {
		// Keep u.locked and p.mu held on this failure, as before: the
		// handler always runs finish (and its deferred update.unlock),
		// so releasing here was unnecessary and would split the
		// failure observation from the lock that makes it atomic.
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

func (u *boardIntentUpdate) finish(out wswhiteboard.Outcome, committed bool, problems []string, err error) error {
	if !u.locked {
		// Apply failed before admission took the request lock (store or
		// record failure ahead of the board slot, or an admit rejection
		// before u.locked was set), so the outcome was never observed.
		// Charge the error to this key only while the same caller still
		// owns the unsealed execution; stale or successor attempts stay
		// uncharged. No other lock is held at this call site, so taking
		// p.mu here preserves the board-slot → request-lock order.
		if err == nil {
			return err
		}
		p := u.execution
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.sealed || p.childKey != u.callerKey || p.items[u.key] != u.item {
			return err
		}
		u.item.observe(out, committed, problems, err)
		return err
	}
	defer u.unlock()
	p := u.execution
	if p.sealed {
		return err
	}
	u.item.observe(out, committed, problems, err)
	if !committed {
		return err
	}
	if u.item.changed {
		p.warning.Commit()
	}
	if u.answerTimes != nil {
		p.inputs = nil
		p.answerTimes = u.answerTimes
	}
	// The board and child record are separate transactions. Preserve the
	// accepted IDs and project once even if the second write fails.
	var saveErr error
	if p.route == nil {
		saveErr = p.checkpoint(p.boardKey, p.childKey, p.id, p.interruptionLocked())
	} else if save := p.route.checkpoint; save != nil {
		// The intent UUID stays private. This closure and the report
		// both refer to the original inbox ID captured at admission.
		saveErr = save(p.interruptionLocked())
	}
	if saveErr != nil {
		const problem = "executor recovery checkpoint failed"
		u.item.Error = "board committed but " + problem
		return errors.Join(err, errors.New(problem))
	}
	return err
}
