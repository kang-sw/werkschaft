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

const missingIntentBodyProblem = "start commands with intent <request_id> <key> on its own line"

func intentHeaderFields(commands string) []string {
	line, _, _ := strings.Cut(commands, "\n")
	return strings.Fields(line)
}

// boardIntentCandidate resolves a well-formed intent header to the live
// execution it unambiguously names for this authenticated caller, or nil
// when the request, key, caller or (for a routed execution) the direct
// router pin do not match. The caller charges a refusal through
// chargeRefusal, whose finish path re-checks sealed/caller/item under
// p.mu, so a successor or sealed execution can never be charged here.
func (s *Server) boardIntentCandidate(board *subleadBoard, requestID, key string) *boardIntentUpdate {
	if board == nil || s == nil || s.sessions == nil || !s.boardSidecarCaller(board.callerKey) {
		return nil
	}
	stores := s.sessions.boards
	if stores == nil {
		return nil
	}
	stores.mu.Lock()
	p := stores.executions[board.boardKey]
	stores.mu.Unlock()
	if p == nil || p.id != requestID {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sealed || p.childKey != board.callerKey {
		return nil
	}
	item := p.items[key]
	if item == nil {
		return nil
	}
	if p.route != nil && (p.route.readOnly || s.routerBoard != p || !s.routerExploreActive()) {
		return nil
	}
	return &boardIntentUpdate{execution: p, item: item, callerKey: board.callerKey, key: key}
}

type boardExecutorCall int

const (
	boardExecutorRead boardExecutorCall = iota
	boardExecutorUpdate
	boardExecutorUnattributedUpdate
)

// noteBoardExecutorCall charges one daemon-observed executor board-tool
// call to the live execution this authenticated executor owns, for the
// zero-commit settlement in prepare. It re-checks sealed and the caller
// under p.mu like boardIntentCandidate, so a stale or successor execution
// is never charged. Call it with no board slot or request lock held; it
// never reads the board.
func (s *Server) noteBoardExecutorCall(board *subleadBoard, call boardExecutorCall) {
	if board == nil || !board.sidecar || s == nil || s.sessions == nil || !s.boardSidecarCaller(board.callerKey) {
		return
	}
	stores := s.sessions.boards
	if stores == nil {
		return
	}
	stores.mu.Lock()
	p := stores.executions[board.boardKey]
	stores.mu.Unlock()
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sealed || p.childKey != board.callerKey {
		return
	}
	switch call {
	case boardExecutorRead:
		p.boardReadCalls++
	case boardExecutorUpdate:
		p.boardUpdateCalls++
	case boardExecutorUnattributedUpdate:
		p.boardUnattributedUpdates++
	}
}

func (s *Server) boardIntentCandidateForCommands(board *subleadBoard, commands string) *boardIntentUpdate {
	fields := intentHeaderFields(commands)
	if len(fields) != 3 || fields[0] != "intent" {
		return nil
	}
	return s.boardIntentCandidate(board, fields[1], fields[2])
}

// chargeRefusal records a recoverable early refusal (never a sticky
// storage error) on this key through the shared finish guard.
func (u *boardIntentUpdate) chargeRefusal(problems []string) {
	_ = u.finish(wswhiteboard.Outcome{}, false, problems, errWhiteboardRefused)
}

// boardIntentUpdate resolves the intent header. charged reports that the
// call reached an intent key, either as the returned update or as a
// refusal charged to that key; every other refusal is unattributed.
func (s *Server) boardIntentUpdate(board *subleadBoard, commands string) (update *boardIntentUpdate, body string, charged bool, err error) {
	line, body, hasBodyLine := strings.Cut(commands, "\n")
	fields := strings.Fields(line)
	wellFormedHeader := len(fields) == 3 && fields[0] == "intent"
	if wellFormedHeader && (!hasBodyLine || strings.TrimSpace(body) == "") {
		// The header unambiguously names a live intent for this caller,
		// so the refusal is charged to that key instead of settling as a
		// clean no-op. Malformed headers and unmatched requests/keys
		// charge nothing and keep the identical generic refusal text.
		if update := s.boardIntentCandidate(board, fields[1], fields[2]); update != nil {
			update.chargeRefusal([]string{missingIntentBodyProblem})
			charged = true
		}
		return nil, "", charged, errors.New(missingIntentBodyProblem)
	}
	if !wellFormedHeader {
		return nil, "", false, errors.New(missingIntentBodyProblem)
	}
	stores := s.sessions.boards
	if stores == nil {
		return nil, "", false, errWhiteboardOwner
	}
	stores.mu.Lock()
	p := stores.executions[board.boardKey]
	stores.mu.Unlock()
	if p == nil || p.id != fields[1] || p.items[fields[2]] == nil || !s.boardSidecarCaller(board.callerKey) {
		return nil, "", false, errors.New("no matching whiteboard intent")
	}
	return &boardIntentUpdate{execution: p, item: p.items[fields[2]], callerKey: board.callerKey, key: fields[2]}, body, true, nil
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
	// Before the checkpoint below, which must already carry them.
	p.addLeadNudgesLocked(out.LeadNudges)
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
