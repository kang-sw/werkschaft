package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const (
	maxBoardIntents     = 32
	maxBoardIntentBytes = 24 << 10
	maxBoardExecutions  = 256
)

var boardIntentKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,48}$`)

// A reservation spans dispatch, any number of keyed updates and the
// terminal checkpoint. Only the request mutex is held through board I/O.
type boardExecution struct {
	id, boardKey string
	json         bool
	route        *boardRouteExecution
	// turn is created by the handler before any reservation publishes
	// p and is immutable afterwards, so a replacement successor can
	// interrupt this exact turn through the store lock alone.
	turn *wsagent.OwnedTurn
	// replaceExecutor and replaceDrain are the recovery-only
	// replacement request (replace_executor: true) and its single
	// drain budget; both are fixed before dispatch by the handler
	// goroutine that owns p.
	replaceExecutor bool
	replaceDrain    *boardReplaceDrain
	// dispatched reports that this turn was handed to the runner
	// (continue or spawn). A pending replacement that is still
	// awaiting takeover or its guard must not be interrupted.
	dispatched atomic.Bool
	// boards and root are retained for the detached board-index read at
	// settlement, including async completions after the dispatching
	// handler has returned.
	boards      *WhiteboardStores
	root        string
	mu          sync.Mutex
	childKey    string
	sealed      bool
	warning     *wsagent.BoardSidecarWarning
	inputs      *boardInputSnapshot
	answerTimes map[int]int64
	items       map[string]*boardIntentEvidence
	project     func(string, []wswhiteboard.Effect)
	checkpoint  func(board, child, request, report string) error
}

// ReserveWhiteboardSidecarChange excludes execution admission during a
// prompt change. Only the per-key reservation survives the return to the
// runner, so launch can read the board and render tools on this same store.
func (b *WhiteboardStores) ReserveWhiteboardSidecarChange(key string) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errWhiteboardDraining
	}
	if b.pendingReplacements[key] != nil || b.executions[key] != nil || b.modeChanges[key] || len(b.modeChanges) >= maxBoardExecutions {
		return nil, errors.New("whiteboard executor busy")
	}
	if b.modeChanges == nil {
		b.modeChanges = make(map[string]bool)
	}
	b.modeChanges[key] = true
	return sync.OnceFunc(func() {
		b.mu.Lock()
		delete(b.modeChanges, key)
		// A pending replacement owns the handoff: transfer the mode
		// slot to it under this same lock so no third request can
		// enter between the mode release and the takeover.
		if waiter := b.pendingReplacements[key]; waiter != nil && b.executions[key] == nil {
			delete(b.pendingReplacements, key)
			if b.executions == nil {
				b.executions = make(map[string]*boardExecution)
			}
			b.executions[key] = waiter.successor
			if b.executionReplies == nil {
				b.executionReplies = make(map[string]int)
			}
			b.executionReplies[wsmailbox.ReplyID(key)]++
			close(waiter.done)
		}
		b.mu.Unlock()
	}), nil
}

// ExecutionActiveForReplyID reports active board writers without opening a board.
func (b *WhiteboardStores) ExecutionActiveForReplyID(replyID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.executionReplies[replyID] > 0
}

// SetExecutionReleased installs the notification run after a reservation is removed.
// The callback may read the store again; it runs outside the store mutex.
func (b *WhiteboardStores) SetExecutionReleased(fn func(replyID string)) {
	b.mu.Lock()
	b.executionReleased = fn
	b.mu.Unlock()
}

func (b *WhiteboardStores) reserveExecution(p *boardExecution) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errWhiteboardDraining
	}
	if b.modeChanges[p.boardKey] || b.pendingReplacements[p.boardKey] != nil || b.executions[p.boardKey] != nil || len(b.executions)+len(b.pendingReplacements) >= maxBoardExecutions {
		return errors.New("whiteboard executor busy")
	}
	if b.executions == nil {
		b.executions = make(map[string]*boardExecution)
	}
	b.executions[p.boardKey] = p
	if b.executionReplies == nil {
		b.executionReplies = make(map[string]int)
	}
	b.executionReplies[wsmailbox.ReplyID(p.boardKey)]++
	return nil
}

// Sealing ends warning suppression before checkpoint or mail retries.
// Clearing the pointer also fences a late cancellation of an older call.
func (p *boardExecution) sealLocked() {
	if p.route != nil && !p.sealed {
		p.route.unbind()
	}
	p.sealed = true
	p.warning.Finish()
	p.warning, p.inputs, p.answerTimes = nil, nil, nil
}

func (b *WhiteboardStores) releaseExecution(p *boardExecution) {
	p.mu.Lock()
	p.sealLocked()
	p.mu.Unlock()
	replyID := wsmailbox.ReplyID(p.boardKey)
	b.mu.Lock()
	var released func(string)
	if b.executions[p.boardKey] == p {
		if waiter := b.pendingReplacements[p.boardKey]; waiter != nil {
			// Atomic takeover: the pending successor inherits this
			// slot and its reply count under the same lock, with no
			// gap for a third request and no released callback until
			// the successor's own final release.
			delete(b.pendingReplacements, p.boardKey)
			b.executions[p.boardKey] = waiter.successor
			close(waiter.done)
		} else {
			delete(b.executions, p.boardKey)
			if b.executionReplies[replyID] <= 1 {
				delete(b.executionReplies, replyID)
			} else {
				b.executionReplies[replyID]--
			}
			released = b.executionReleased
		}
	}
	b.mu.Unlock()
	if released != nil {
		released(replyID)
	}
}

// Check direct calls and the call envelope before re-marshalling can
// collapse duplicate intent names. Script objects already have unique keys.
func uniqueBoardIntents(params json.RawMessage, envelope bool) bool {
	var raw struct {
		Arguments struct {
			Intents   json.RawMessage `json:"intents"`
			Arguments struct {
				Intents json.RawMessage `json:"intents"`
			} `json:"arguments"`
		} `json:"arguments"`
	}
	if json.Unmarshal(params, &raw) != nil {
		return false
	}
	data := raw.Arguments.Intents
	if envelope {
		data = raw.Arguments.Arguments.Intents
	}
	_, ok := boardIntentObject(data)
	return ok
}

func parseBoardExecution(key string, args map[string]any) (*boardExecution, string, bool, error) {
	intents, ok := args["intents"].(map[string]any)
	if !ok || len(intents) == 0 || len(intents) > maxBoardIntents {
		return nil, "", false, errors.New("intents must be an object with 1 to 32 keys")
	}
	async, ok := args["async"].(bool)
	if _, given := args["async"]; given && !ok {
		return nil, "", false, errors.New("async must be a boolean")
	}
	replaceExecutor, ok := args["replace_executor"].(bool)
	if _, given := args["replace_executor"]; given && !ok {
		return nil, "", false, errors.New("replace_executor must be a boolean")
	}
	if f, given := args["format"]; given && f != "" && f != "text" && f != "json" {
		return nil, "", false, errors.New("format must be text or json")
	}
	bodies := make(map[string]string, len(intents))
	for k, raw := range intents {
		instruction, ok := raw.(string)
		if !boardIntentKey.MatchString(k) || !ok || strings.TrimSpace(instruction) == "" {
			return nil, "", false, errors.New("use [A-Za-z0-9_-]{1,48} intent keys and one nonblank English instruction per key")
		}
		bodies[k] = instruction
	}
	payload, err := json.Marshal(intents)
	if err != nil || len(payload) > maxBoardIntentBytes {
		return nil, "", false, errors.New("intents must fit in 24 KiB")
	}
	// Mint after validating the whole input so no instruction can predict a marker.
	p := &boardExecution{id: uuid.NewString(), boardKey: key, json: wantsJSON(args), replaceExecutor: replaceExecutor, items: make(map[string]*boardIntentEvidence, len(intents))}
	for k := range bodies {
		p.items[k] = new(boardIntentEvidence)
	}
	return p, boardIntentPrompt(p.id, bodies), async, nil
}

// Keep prose and instruction bodies literal; JSON framing would escape citations
// and delimiter-like text supplied by the caller.
func boardIntentPrompt(id string, bodies map[string]string) string {
	var b strings.Builder
	b.WriteString("request_id ")
	b.WriteString(id)
	for _, key := range slices.Sorted(maps.Keys(bodies)) {
		b.WriteString("\nbegin_intent ")
		b.WriteString(id)
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteByte('\n')
		b.WriteString(bodies[key])
		b.WriteString("\nend_intent ")
		b.WriteString(id)
		b.WriteByte(' ')
		b.WriteString(key)
	}
	return b.String()
}

func (s *Server) handleWhiteboardExecute(ctx context.Context, id json.RawMessage, args map[string]any) response {
	fail := func(err error) response { return toolErrorTextResponse(id, whiteboardExecuteTool+": "+err.Error()) }
	key, err := sessionStateKey(whiteboardExecuteTool, args)
	if err != nil {
		return fail(err)
	}
	entry, found := s.lookupSession(key)
	boards := s.sessions.boards
	if !found || boards == nil || !s.boardOwner || !s.boardExecuteAllowed(key, entry) || s.workerForwards() {
		return fail(errors.New("requires an opted-in hosted lead"))
	}
	p, prompt, async, err := parseBoardExecution(key, args)
	if err != nil {
		return fail(err)
	}
	wait, cancel := mergeDone(ctx, s.drainContext())
	defer cancel()
	rejected := func(err error) response {
		result := p.result("failed")
		result.Error = p.clean(err.Error())
		return toolErrorTextResponse(id, result.format(p.json))
	}
	rejectedRetryable := func(err error) response {
		result := p.result("failed")
		result.Error = p.clean(err.Error())
		result.Retryable = true
		return toolErrorTextResponse(id, result.format(p.json))
	}
	if err := wait.Err(); err != nil {
		if p.replaceExecutor {
			return rejectedRetryable(errBoardReplaceCancelled)
		}
		return fail(err)
	}
	// Workers run with the dashboard disabled. Retain the dispatching lead's
	// projection policy and ring owner through detached completion.
	p.project = s.recordWhiteboardEffects
	p.boards, p.root = boards, entry.root
	// The turn exists before any reservation publishes p; its pointer
	// on p is immutable afterwards so a replacement successor can
	// interrupt this exact turn. Settlement releases the reservation
	// (or transfers it atomically to a pending replacement).
	p.turn = wsagent.NewPersistentTurn(async, p.prepare, func() { boards.releaseExecution(p) })
	turn := p.turn
	if p.replaceExecutor {
		// One 15s drain budget from this initial reserve attempt
		// through the runner guard in dispatch; spawn and the
		// post-admission waiter keep the original wait context.
		drain := s.newBoardReplaceDrain(wait, boards, p)
		p.replaceDrain = drain
		defer drain.stop()
		if err := boards.reserveBoardReplacement(p, drain); err != nil {
			if isBoardReplaceDrainFailure(err) {
				return rejectedRetryable(err)
			}
			return rejected(err)
		}
		if drain.ctx.Err() != nil {
			boards.abandonBoardReplacement(p)
			return rejectedRetryable(boardReplaceDrainFailure(drain))
		}
	} else if err := boards.reserveExecution(p); err != nil {
		return rejected(err)
	}
	s.captureBoardInputs(p)
	// The request-bound snapshot is fixed at capture; later drains never
	// refill it. Dispatch order is request_id first, then the optional
	// user-inputs block (delimiters reuse the same server-generated request
	// UUID, so untrusted record text cannot forge a request_id by
	// prepending one), then the literal intent framing boardIntentPrompt
	// builds. With no attachment the prompt is exactly that framing.
	if block := boardUserInputsBlock(p.inputs, p.id); block != "" {
		head, tail, found := strings.Cut(prompt, "\n")
		if !found || head != "request_id "+p.id {
			boards.releaseExecution(p)
			return rejected(errors.New("internal dispatch framing mismatch"))
		}
		prompt = head + "\n" + block + "\n" + tail
	}
	release := func() { boards.releaseExecution(p) }
	caller := wsagent.LeadCaller(wsmailbox.ReplyID(key), entry.root, s.playbookHarness(), s.sessionConfigOptions(key))
	caller.VerifiedBackend = s.agentAdmissionBackend()
	caller.PolicyKey = key
	caller = s.withParentWorkflowMode(caller)
	if err := s.dispatchBoardExecution(wait, caller, p, prompt, turn); err != nil {
		// No child loop owns the reservation on failed admission.
		turn.Cancel()
		release()
		if p.replaceExecutor && isBoardReplaceDrainFailure(err) {
			return rejectedRetryable(err)
		}
		return rejected(err)
	}
	// After dispatch the runner releases the reservation at settlement.
	// Snapshot under the same lock as Apply, even if completion raced us.
	cancelled := func() response {
		turn.Cancel()
		result := p.prepare(wsagent.TurnResult{Status: wsagent.TurnInterrupted, Error: wait.Err().Error()})
		return toolErrorTextResponse(id, result.Message)
	}
	if wait.Err() != nil {
		return cancelled()
	}
	inFlight := func() response {
		return toolTextResponse(id, p.result("in_flight").format(p.json), nil)
	}
	if async {
		return inFlight()
	}
	timer := s.whiteboardExecuteTimer
	if timer == nil {
		timer = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		}
	}
	expired, stop := timer(time.Minute)
	defer stop()
	var result wsagent.TurnResult
	select {
	case result = <-turn.Done():
	case <-expired:
		if wait.Err() != nil {
			return cancelled()
		}
		if turn.Detach() {
			return inFlight()
		}
		result = <-turn.Done()
	case <-wait.Done():
		return cancelled()
	}
	if wait.Err() != nil {
		return cancelled()
	}
	return toolTextResponse(id, result.Message, nil)
}

func (s *Server) dispatchBoardExecution(ctx context.Context, caller wsagent.AgentCaller, p *boardExecution, prompt string, turn *wsagent.OwnedTurn) error {
	// Re-read the live opt-in under the reservation. A disable can land
	// between the initial tool access check and reserveExecution.
	lead, ok := s.boardSidecarLead(p.boardKey)
	if !ok {
		return errors.New("whiteboard executor is disabled")
	}
	if err := ctx.Err(); err != nil {
		if p.replaceExecutor {
			return errBoardReplaceCancelled
		}
		return err
	}
	writer, ok := s.agents.(interface {
		CheckpointBoardSidecar(board, child, request, report string) error
	})
	if !ok {
		return errors.New("whiteboard executor checkpoint unavailable")
	}
	p.checkpoint = writer.CheckpointBoardSidecar
	// Refresh trusted routing from the current hosted lead on every call,
	// including the first call after its own harness switch.
	caller.RootLeadHarness = lead.Backend
	turn.ConfigureBoardSidecar(p.id, p.json, func() string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.interruptionLocked()
	}, p.warning, s.resolveBoardExecutorRoute, func(old wsagent.Record) error {
		return s.recoverBoardExecutorKey(p.boardKey, lead.BoardSidecarKey, old)
	}, func(child string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, ok := s.boardSidecarLead(p.boardKey)
		if !ok || current.BoardSidecarKey != child || current.Backend != lead.Backend {
			return errors.New("whiteboard executor binding changed")
		}
		return nil
	})
	if child := lead.BoardSidecarKey; child != "" {
		if p.replaceExecutor {
			// Recovery only: drain the existing child through the
			// runner guard regardless of prompt digest. The old
			// child key is never published as this request's writer;
			// only Admit's CAS publishes the fresh child.
			drain := p.replaceDrain
			if drain == nil {
				drain = s.newBoardReplaceDrain(ctx, s.sessions.boards, p)
				p.replaceDrain = drain
				defer drain.stop()
			}
			if err := ctx.Err(); err != nil {
				return errBoardReplaceCancelled
			}
			if err := drain.ctx.Err(); err != nil {
				return boardReplaceDrainFailure(drain)
			}
			drainer, ok := s.agents.(interface {
				DrainBoardSidecarReplacement(ctx context.Context, force <-chan struct{}, caller wsagent.AgentCaller, childKey, prompt string, turn *wsagent.OwnedTurn) (func(), error)
			})
			if !ok {
				return errors.New("whiteboard executor continuation unavailable")
			}
			release, err := drainer.DrainBoardSidecarReplacement(drain.ctx, drain.force, caller, child, prompt, turn)
			if release != nil {
				// Held through spawn, binding CAS and retirement,
				// released even when the drain ctx expired.
				defer release()
			}
			drainDone := drain.ctx.Err()
			// The budget ends at the guard; spawn keeps ctx.
			drain.stop()
			if err != nil && !errors.Is(err, wsagent.ErrBoardSidecarUnavailable) {
				if drainDone != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return boardReplaceDrainFailure(drain)
				}
				return err
			}
		} else {
			p.mu.Lock()
			p.childKey = child
			p.mu.Unlock()
			// A digest mismatch (including a legacy empty digest) on an
			// available snapshot replaces the sidecar instead of continuing
			// it; an empty base or a match keeps ordinary continuation.
			if base := s.boardSidecarPromptBase; base != "" && lead.BoardSidecarPromptDigest != base.BoundTo(child) {
				reserver, ok := s.agents.(interface {
					ReserveBoardSidecarReplacement(wsagent.AgentCaller, string, string, *wsagent.OwnedTurn) (func(), error)
				})
				if !ok {
					return errors.New("whiteboard executor continuation unavailable")
				}
				release, err := reserver.ReserveBoardSidecarReplacement(caller, child, prompt, turn)
				if release != nil {
					// Held through spawn, binding CAS and retirement.
					defer release()
				}
				if err != nil && !errors.Is(err, wsagent.ErrBoardSidecarUnavailable) {
					return err
				}
			} else {
				runner, ok := s.agents.(interface {
					ContinueBoardSidecar(wsagent.AgentCaller, string, string, *wsagent.OwnedTurn) error
				})
				if !ok {
					return errors.New("whiteboard executor continuation unavailable")
				}
				p.dispatched.Store(true)
				err := runner.ContinueBoardSidecar(caller, child, prompt, turn)
				if !errors.Is(err, wsagent.ErrBoardSidecarUnavailable) {
					return err
				}
			}
		}
	}
	binder, ok := s.agents.(interface {
		BindBoardSidecarPrompt(boardKey, previousKey, childKey string, base wsagent.BoardSidecarPromptBase) error
	})
	if !ok {
		return errors.New("whiteboard executor binding unavailable")
	}
	var admitted string
	var retired bool
	render := func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
		pb, err := s.renderAgentPlaybookForExecutor(caller, ref, resolve)
		if err != nil {
			return wsagent.AgentPlaybook{}, err
		}
		pb.Admit = func(child string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			// The daemon key store commits the marker and policy parent with
			// the key claim before publication. Never synthesize them here or
			// promote an ordinary key.
			proof, result := s.sessions.boardSidecarProof(p.boardKey, child)
			if result != boardSidecarProofValid {
				return errors.New("invalid whiteboard executor identity")
			}
			current, ok := s.boardSidecarLead(p.boardKey)
			if !ok || current.BoardSidecarKey != lead.BoardSidecarKey {
				return errors.New("whiteboard executor binding changed")
			}
			p.mu.Lock()
			p.childKey = child
			p.mu.Unlock()
			if err := binder.BindBoardSidecarPrompt(p.boardKey, lead.BoardSidecarKey, child, s.boardSidecarPromptBase); err != nil {
				return err
			}
			admitted = child
			entry := sessionEntry{root: proof.root, scope: roleLead, parent: p.boardKey}
			// The sidecar proof carries only the root; the child's recorded
			// launch cwd (when minted with one) comes from its key record.
			// An unreadable record leaves cwd empty (fail-open), and the
			// root-checked binding below is unchanged.
			if recorded, ok := s.lookupSession(child); ok && recorded.root == proof.root {
				entry.cwd = recorded.cwd
			}
			if _, ok := s.boundBoardSidecar(child, entry); !ok {
				return errors.New("whiteboard executor binding not confirmed")
			}
			if p.replaceExecutor && lead.BoardSidecarKey != "" && !retired {
				// Explicit replacement retires inside Admit, after
				// the CAS: the runner releases its holds across this
				// callback and sends the fresh prompt before
				// AgentSpawnPlaybook returns, so the predecessor
				// must be retired before dispatch. The prompt-only
				// path keeps its post-spawn retirement below.
				retired = true
				if runner, ok := s.agents.(interface{ RetireBoardSidecar(string, string) }); ok {
					runner.RetireBoardSidecar(p.boardKey, lead.BoardSidecarKey)
				}
			}
			return nil
		}
		return pb, nil
	}
	if p.replaceExecutor {
		if err := ctx.Err(); err != nil {
			return errBoardReplaceCancelled
		}
		if p.replaceDrain != nil {
			// No child (or the guard already stopped it): the
			// budget never covers spawn.
			p.replaceDrain.stop()
		}
	}
	p.dispatched.Store(true)
	_, err := s.agents.AgentSpawnPlaybook(caller, wsagent.AgentPlaybookSpawnRequest{
		Playbook: whiteboardExecutorPlaybook, Prompt: prompt, Authority: "read-only", Label: whiteboardExecutorPlaybook, Owned: turn,
	}, render)
	if err != nil && admitted != "" {
		// A committed transfer revoked the predecessor. Clear only our
		// own failed admission, never reauthorize the old key; a rollback
		// failure must not bypass retiring that predecessor below.
		if rollback := binder.BindBoardSidecarPrompt(p.boardKey, admitted, "", s.boardSidecarPromptBase); rollback != nil {
			err = errors.Join(err, rollback)
		}
	}
	if err == nil && admitted == "" {
		return errors.New("whiteboard executor was not admitted")
	}
	if admitted != "" && lead.BoardSidecarKey != "" && !retired {
		// Only the successful CAS winner retires its predecessor.
		// Explicit replacement already retired inside Admit.
		if runner, ok := s.agents.(interface{ RetireBoardSidecar(string, string) }); ok {
			runner.RetireBoardSidecar(p.boardKey, lead.BoardSidecarKey)
		}
	}
	return err
}
