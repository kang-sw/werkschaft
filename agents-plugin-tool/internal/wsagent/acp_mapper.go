package wsagent

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// acp_mapper.go is the shared ACP line mapper. The wire facts it relies on:
//
//   - A turn is a session/prompt. A prompt sent while one runs steers it: the
//     agent answers the earlier one at once and the run belongs to the later
//     one, so the turn ends with the last outstanding prompt's response.
//   - Permission requests are agent requests whose JSON-RPC id is echoed raw
//     in the answer; the option is picked by kind, never by a fixed id.
//     Nothing withdraws a request on cancel, so the turn's end settles every
//     one still pending.

var _ auditSource = (*acpMapper)(nil)

// acpMapper maps an ACP agent's output lines. Its state is shared with the
// process's writers (Send registers its prompt before writing it), so it has
// a lock. Lock order: streamProcess.feedMu, then mu.
type acpMapper struct {
	mu sync.Mutex
	// d is the harness dialect; its hooks never lock or call back in.
	d acpDialect

	sessionID   string
	deadSession *acpDeadSessionError
	curMode     string
	version     string
	// options are the config options the session offers now, by id, with
	// the values each takes.
	options map[string][]string
	// models are the ACP variant ids; model is the current config value.
	models []string
	model  string
	// reported is the model last published as Event.ReportedModel, so an
	// unchanged report is not re-sent. It is display metadata only: token
	// attribution reads model, and nothing here touches ObservedModel.
	reported string
	// initDemoted and sessionDemoted are the items the initialize answer
	// and the session's own reports show a mismatched shape for.
	initDemoted    []CapabilityItem
	sessionDemoted []CapabilityItem

	// reattachedPromptAfter marks the earlier daemon's open worker prompt.
	reattachedPromptAfter *uint64

	// outstanding tracks this daemon's prompt IDs. inTurn spans first
	// content through the prompt response or the unsolicited wakeup timer.
	outstanding   map[string]bool
	recoveryText  map[string]string
	recoveryOrder []string
	steerText     map[string]string
	steerOrder    []string
	// compactionSteers are the open compaction steers (empty steerText, so no
	// SteerAnswer/UserTaken): each gets exactly one compactSteerReply.
	compactionSteers        map[string]bool
	recoveredSteers         []string
	inTurn                  bool
	unsolicitedTurn         bool
	untrackedTurn           bool
	untrackedWasUnsolicited bool
	wakeStepHadText         bool
	wakeSawUsage            bool
	openCalls               map[string]bool
	pendingTools            map[string]bool
	openBg                  map[string]bool
	bgCalls                 map[string]bool
	// cutover marks a process started under the exec cutover: its
	// run_command calls are refused, so no background command is tracked
	// (openBg, bgCalls), and requested and ranUnrequested correlate the
	// permission requests and execution evidence of its commands by tool
	// call id (Event.UnrequestedCommand).
	cutover            bool
	warnNativeSubagent bool
	requested          map[string]bool
	ranUnrequested     map[string]bool
	warnedSubagent     map[string]bool
	modelFailure       string
	// content is set while mapping one session/update that carried model
	// content (text, thought, its holder pulse, or a plan).
	content    bool
	turnSeq    int
	group      int
	groupCalls bool
	reply      strings.Builder
	replyAt    int64
	batches    batchTracker

	wakeTimer      *time.Timer
	wakeGeneration uint64
	onWakeClose    func(uint64)

	// approvals are the pending permission requests by ApprovalRequest.ID,
	// approvalOf their ids by tool call.
	approvals  map[string]*acpApproval
	approvalOf map[string]string

	// lead marks the hosted lead's mapper: only it maps native subagents
	// (the dialect's subagent launch tool) to rows; a worker's emits none.
	// nativeLaunch holds the launch calls that have not reported a final
	// status yet, so a failed launch can end its row.
	lead            bool
	ephemeral       bool
	webResearchOnly bool
	nativeLaunch    map[string]bool

	// Rate-only events must not carry cached context as a fresh usage sample.
	rate acpOutputRateTracker
	// now is an optional local clock seam (epoch ms) for deterministic tests.
	now func() int64
}

// newACPMapper returns a mapper for session sessionID under dialect d. Its
// tool batches are tagged with the dialect's label.
func newACPMapper(sessionID string, d acpDialect) *acpMapper {
	return &acpMapper{
		d:                d,
		sessionID:        sessionID,
		outstanding:      map[string]bool{},
		steerText:        map[string]string{},
		compactionSteers: map[string]bool{},
		openCalls:        map[string]bool{},
		pendingTools:     map[string]bool{},
		openBg:           map[string]bool{},
		bgCalls:          map[string]bool{},
		batches:          batchTracker{epoch: newBatchTracker(d.label()).epoch, callIDs: true},
		approvals:        map[string]*acpApproval{},
		approvalOf:       map[string]string{},
		requested:        map[string]bool{},
		ranUnrequested:   map[string]bool{},
		warnedSubagent:   map[string]bool{},
		nativeLaunch:     map[string]bool{},
	}
}

// acpCorrelationCap bounds the tool call ids a mapper correlates; past it
// both sets restart (ids are unique per call, so only a long process's
// oldest calls are forgotten).
const acpCorrelationCap = 4096

// newAudit returns the dialect's audit adapter (auditSource); a nil dialect
// or adapter keeps no capture.
func (m *acpMapper) newAudit(sessionID string) (string, auditAdapter) {
	if m.d == nil {
		return "", nil
	}
	return m.d.newAudit(sessionID)
}

func (m *acpMapper) setWakeClose(fn func(uint64)) {
	m.mu.Lock()
	m.onWakeClose = fn
	m.mu.Unlock()
}

func (m *acpMapper) stopWakeTimer() {
	m.mu.Lock()
	m.stopWakeTimerLocked()
	m.mu.Unlock()
}

func (m *acpMapper) stopWakeTimerLocked() {
	if m.wakeTimer != nil {
		m.wakeTimer.Stop()
		m.wakeTimer = nil
	}
}

func (m *acpMapper) armWakeTimerLocked(d time.Duration) {
	if m.onWakeClose == nil || !m.unsolicitedTurn {
		return
	}
	m.stopWakeTimerLocked()
	m.wakeGeneration++
	generation := m.wakeGeneration
	fn := m.onWakeClose
	m.wakeTimer = time.AfterFunc(d, func() { fn(generation) })
}

func (m *acpMapper) armWakeIfReadyLocked(replaying bool) {
	if replaying || !m.unsolicitedTurn || len(m.approvals) > 0 {
		return
	}
	if len(m.openCalls) > 0 && !(m.wakeStepHadText && len(m.openCalls) == len(m.openBg)) {
		return
	}
	// Read live: tests change a harness's quiet windows at run time.
	timing := m.d.timing()
	if m.wakeSawUsage {
		m.armWakeTimerLocked(timing.wakeUsageQuiet)
	} else {
		m.armWakeTimerLocked(timing.wakeIdleQuiet)
	}
}

// acpReplayObservation is the mapper's in-memory state at a holder replay's
// end: whether a prompt is still open and how many tools are pending.
type acpReplayObservation struct {
	promptOpen   bool
	pendingTools int
}

// replayState publishes the reconstructed prompt and tool state before the
// runner handles ReplayDone. An open burst without a known prompt can finish
// on the wakeup timer.
func (m *acpMapper) replayState(ev Event) []Event {
	if !ev.ReplayDone {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	promptOpen := m.reattachedPromptAfter != nil
	if m.inTurn && len(m.outstanding) == 0 && !promptOpen {
		m.unsolicitedTurn = true
		m.armWakeIfReadyLocked(false)
	}
	return []Event{{acpReplay: &acpReplayObservation{promptOpen: promptOpen, pendingTools: len(m.pendingTools)}}}
}

func (m *acpMapper) closeUnsolicited(now int64, generation uint64) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A replaced timer may already be waiting to acquire the feed lock.
	if m.wakeTimer == nil || generation != m.wakeGeneration {
		return nil
	}
	if !m.unsolicitedTurn || !m.inTurn || len(m.outstanding) > 0 || len(m.approvals) > 0 {
		return nil
	}
	if len(m.openCalls) > 0 && !(m.wakeStepHadText && len(m.openCalls) == len(m.openBg)) {
		return nil
	}
	return m.endTurn(acpMessage{}, now)
}

func (m *acpMapper) session() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionID
}

// offers reports whether the session offers config option id now; before
// a session reported its options, it does.
func (m *acpMapper) offers(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.options[id]
	return m.options == nil || ok
}

// offersValue reports whether option id takes value now; before a session
// reported its options, it does.
func (m *acpMapper) offersValue(id, value string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.options == nil || slices.Contains(m.options[id], value)
}

func (m *acpMapper) modelName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.model
}

// defaultModelEffort selects an offered variant when the caller chose a
// base model from Choices without an explicit effort. Prefer the current
// variant, otherwise the harness's own offered order.
func (m *acpMapper) defaultModelEffort(base string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, model := range append(append([]string{m.model}, m.options["model"]...), m.models...) {
		if name, effort := m.d.baseModel(model); name == base && effort != "" {
			return effort
		}
	}
	return ""
}

func (m *acpMapper) hasModel(model string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.models, model)
}

func (m *acpMapper) mode() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.curMode
}

func (m *acpMapper) promptSent(id string) { m.promptSentText(id, "") }

func (m *acpMapper) promptSentText(id, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.promptSentTextLocked(id, text, false)
}

func (m *acpMapper) promptSentSteer(id, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.promptSentTextLocked(id, text, true)
}

func (m *acpMapper) promptSentTextLocked(id, text string, steer bool) {
	wasUnsolicited := m.unsolicitedTurn
	if m.unsolicitedTurn {
		m.rate.dropUntracked()
	}
	m.unsolicitedTurn = false
	m.wakeSawUsage = false
	m.stopWakeTimerLocked()
	if steer && len(m.outstanding) == 0 && m.reattachedPromptAfter == nil && m.inTurn {
		// Reattached lead or unsolicited turn already running when Steer was
		// sent: keep tracking that an untracked prompt is still active if this
		// steer is rejected.
		m.untrackedTurn = true
		if wasUnsolicited {
			m.untrackedWasUnsolicited = true
		}
	}
	// A second prompt while one is outstanding (or an explicit steer while a
	// reattached/untracked turn runs) is a steer even when the agent has not
	// emitted the first session update yet. The runner can submit mail as soon
	// as its turn starts, before that provider update arrives.
	if steer || len(m.outstanding) > 0 || m.reattachedPromptAfter != nil {
		m.steerText[id] = text
		m.steerOrder = append(m.steerOrder, id)
	} else {
		m.untrackedTurn = false
		m.untrackedWasUnsolicited = false
		m.recoveryText = nil
		m.recoveryOrder = nil
	}
	if text != "" {
		if m.recoveryText == nil {
			m.recoveryText = map[string]string{}
		}
		m.recoveryText[id] = text
		m.recoveryOrder = append(m.recoveryOrder, id)
	}
	m.outstanding[id] = true
	m.rate.promptSent(id)
}

// beginCompactionSteer atomically verifies that an ACP prompt is still open
// in the mapper (an outstanding daemon-sent prompt or an unsettled reattached
// worker prompt) before registering id in m.outstanding. If the prompt already
// settled (so TurnEnd is already queued ahead of a stale buffered ToolBoundary),
// it leaves mapper state untouched and returns active=false so no spurious
// session/prompt is written after turn settlement.
func (m *acpMapper) beginCompactionSteer(id string) (sid string, active bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.beginCompactionSteerLocked(id)
}

func (m *acpMapper) beginCompactionSteerLocked(id string) (sid string, active bool) {
	sid = m.sessionID
	if sid == "" || (len(m.outstanding) == 0 && m.reattachedPromptAfter == nil) {
		return sid, false
	}
	if len(m.outstanding) > 0 || m.reattachedPromptAfter != nil {
		m.steerText[id] = ""
		m.steerOrder = append(m.steerOrder, id)
		m.compactionSteers[id] = true
	}
	m.outstanding[id] = true
	m.rate.promptSent(id)
	return sid, true
}

// compactionSteerReplied appends the one compactSteerReply a tracked
// compaction steer gets (refusal empty when accepted) and stops tracking it,
// so a late duplicate response cannot answer it again. Other ids pass through.
func (m *acpMapper) compactionSteerReplied(out []Event, id, refusal string) []Event {
	if !m.compactionSteers[id] {
		return out
	}
	delete(m.compactionSteers, id)
	return append(out, Event{compactSteerReply: &compactSteerReply{id: id, refusal: refusal}})
}

// unansweredCompactionSteers refuses every compaction steer still tracked
// when its turn or session ends before the harness answered it.
func (m *acpMapper) unansweredCompactionSteers(out []Event, reason string) []Event {
	for _, id := range slices.Sorted(maps.Keys(m.compactionSteers)) {
		out = append(out, Event{compactSteerReply: &compactSteerReply{id: id, refusal: reason}})
	}
	clear(m.compactionSteers)
	return out
}

func (m *acpMapper) restoreUnsolicitedLocked(replaying bool) {
	if len(m.outstanding) == 0 && m.reattachedPromptAfter == nil && m.untrackedTurn && m.untrackedWasUnsolicited {
		m.untrackedTurn = false
		m.untrackedWasUnsolicited = false
		m.unsolicitedTurn = true
		m.armWakeIfReadyLocked(replaying)
	}
}

func (m *acpMapper) promptDropped(id string) {
	m.mu.Lock()
	delete(m.recoveryText, id)
	m.recoveryOrder = slices.DeleteFunc(m.recoveryOrder, func(recID string) bool { return recID == id })
	if m.deadSession != nil {
		delete(m.deadSession.inputs, id)
	}
	delete(m.outstanding, id)
	delete(m.steerText, id)
	delete(m.compactionSteers, id)
	m.steerOrder = slices.DeleteFunc(m.steerOrder, func(steerID string) bool { return steerID == id })
	m.rate.promptDropped(id)
	m.restoreUnsolicitedLocked(false)
	m.mu.Unlock()
}

// answerFor is the raw request id and option id that answer approval id. A
// decision selects only a once option: an always option would persist a
// one-request decision into later requests or a reused ephemeral session.
// Without the requested once option, AnswerApproval returns errNoApprovalAnswer
// and leaves the request pending.
func (m *acpMapper) answerFor(id string, allow bool) (json.RawMessage, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.approvals[id]
	if a == nil {
		return nil, "", fmt.Errorf("%s has no pending permission request %q", m.d.label(), id)
	}
	kinds := []string{"reject_once"}
	if allow {
		kinds = []string{"allow_once"}
	}
	for _, kind := range kinds {
		for _, o := range a.options {
			if o.Kind == kind {
				return a.raw, o.OptionID, nil
			}
		}
	}
	return nil, "", fmt.Errorf("%s's permission request %q offers no %s option", m.d.label(), id, kinds[0])
}

// pendingApprovalRaw returns the raw request id of a still-pending
// permission request, under the mapper lock. It backs the silent
// router's cancelled-outcome fallback; ordinary answers keep using
// answerFor and its once-only selection.
func (m *acpMapper) pendingApprovalRaw(id string) (json.RawMessage, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.approvals[id]
	if a == nil {
		return nil, false
	}
	return a.raw, true
}

func (m *acpMapper) mapLine(line []byte, replies lineReplies) []Event {
	return m.mapLineSeq(line, replies, 0)
}

// mapLineSeq maps one line with its holder sequence number (seqLineMapper):
// a prompt response from before a reattached prompt cannot end it.
func (m *acpMapper) mapLineSeq(line []byte, replies lineReplies, seq uint64) []Event {
	var msg acpMessage
	if json.Unmarshal(line, &msg) != nil {
		return nil
	}
	now := time.Now().UnixMilli()
	if m.now != nil {
		now = m.now()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
	switch {
	case msg.Method != "" && hasID:
		return m.request(msg, replies, now)
	case msg.Method == "session/update":
		oldFailure := m.modelFailure
		m.content = false
		out := m.update(msg.Params, replies, now)
		if _, replaying := replies.(silentReplies); !replaying {
			n := len(m.pendingTools)
			out = append(out, Event{ModelActivity: &n, ModelContent: m.content})
			if oldFailure != m.modelFailure {
				if oldFailure != "" && m.modelFailure == "" {
					out = append(out, Event{Notice: m.d.label() + " recovered after in-band model failure: " + oldFailure})
				}
				failure := m.modelFailure
				out = append(out, Event{ModelFailureUpdate: &failure})
			}
		}
		return out
	case msg.Method == "" && hasID:
		return m.response(msg, replies, now, seq)
	}
	return nil
}

// request maps an agent request: a permission request waits for the
// user; any other gets an error answer, so the agent never waits on it.
func (m *acpMapper) request(msg acpMessage, replies lineReplies, now int64) []Event {
	if msg.Method != "session/request_permission" {
		replies.send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "method not found: " + msg.Method}})
		return []Event{{Notice: m.d.label() + " asked for " + msg.Method + ", which ws does not serve"}}
	}
	var p struct {
		ToolCall struct {
			ToolCallID string          `json:"toolCallId"`
			Name       string          `json:"name"`
			Kind       string          `json:"kind"`
			Title      string          `json:"title"`
			Args       json.RawMessage `json:"args"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []acpOption `json:"options"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	raw := compactRaw(msg.ID)
	id := p.ToolCall.ToolCallID
	if id == "" {
		id = "rpc:" + string(raw)
	}
	_, replaying := replies.(silentReplies)
	if m.webResearchOnly {
		allowed := acpWebResearchPermissionAllowed(p.ToolCall.Name, p.ToolCall.Kind, p.ToolCall.Title)
		kinds, decision := []string{"reject_once"}, "auto-denied"
		if allowed {
			kinds, decision = []string{"allow_once", "allow_always"}, "auto-approved"
		}
		outcome := map[string]any{"outcome": "cancelled"}
		selected := false
		for _, kind := range kinds {
			for _, option := range p.Options {
				if option.Kind == kind {
					outcome = map[string]any{"outcome": "selected", "optionId": option.OptionID}
					selected = true
					break
				}
			}
			if selected {
				break
			}
		}
		replies.send(map[string]any{"jsonrpc": "2.0", "id": raw, "result": map[string]any{"outcome": outcome}})
		return []Event{{Notice: m.d.label() + " web research " + decision + " permission request for " + cmp.Or(p.ToolCall.Name, p.ToolCall.Title)}}
	}
	if m.ephemeral {
		// Ephemeral sessions have no interactive approver: deny immediately so
		// ACP permission requests never stall until caller Timeout.
		outcome := map[string]any{"outcome": "cancelled"}
		for _, kind := range []string{"reject_once"} {
			found := false
			for _, o := range p.Options {
				if o.Kind == kind {
					outcome = map[string]any{"outcome": "selected", "optionId": o.OptionID}
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		replies.send(map[string]any{
			"jsonrpc": "2.0",
			"id":      raw,
			"result":  map[string]any{"outcome": outcome},
		})
		return []Event{{Notice: m.d.label() + " ephemeral session auto-denied permission request for " + cmp.Or(p.ToolCall.Name, p.ToolCall.Title)}}
	}
	m.rate.breakRun(replaying)
	out := m.startTurn(nil, replaying)
	m.wakeSawUsage = false
	m.stopWakeTimerLocked()
	m.approvals[id] = &acpApproval{raw: raw, toolCallID: p.ToolCall.ToolCallID, options: p.Options}
	if p.ToolCall.ToolCallID != "" {
		m.approvalOf[p.ToolCall.ToolCallID] = id
		if len(m.requested) >= acpCorrelationCap {
			clear(m.requested)
			clear(m.ranUnrequested)
		}
		m.requested[p.ToolCall.ToolCallID] = true
	}
	input := p.ToolCall.Args
	if len(input) == 0 {
		input = p.ToolCall.RawInput
	}
	tool := p.ToolCall.Name
	if tool == "" {
		tool = p.ToolCall.Title
	}
	return append(out, Event{Approval: &ApprovalRequest{ID: id, Tool: tool, Kind: p.ToolCall.Kind, Input: input, Description: p.ToolCall.Title, ToolUseID: p.ToolCall.ToolCallID, StartedAt: now}})
}

// ACP read/search kinds also describe local file tools. Only exact native web
// names qualify; a nameless fetch needs a concrete HTTP URL as its title.
func acpWebResearchPermissionAllowed(name, kind, title string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(title))
	}
	switch name {
	case "search_web", "web_search", "websearch", "read_url_content", "web_fetch", "webfetch", "fetch_url", "fetch", "view_web_document":
		return true
	}
	return strings.TrimSpace(kind) == "fetch" && (strings.HasPrefix(name, "https://") || strings.HasPrefix(name, "http://"))
}

// response maps the answer to a request ws wrote: a prompt's ends the turn
// unless a later prompt took the run over; any other answers its waiter
// and reports what the handshake learned.
func (m *acpMapper) response(msg acpMessage, replies lineReplies, now int64, seq uint64) []Event {
	var id string
	if json.Unmarshal(msg.ID, &id) != nil {
		return nil
	}
	kind, ok := acpIDKind(id)
	if !ok {
		return nil
	}
	if msg.Error != nil && acpDeadSessionRPC(msg.Error.Code, msg.Error.Message) && kind != acpKindClose && (m.sessionID != "" || kind == acpKindResume) {
		// Invalidate before answering a control waiter or emitting any events:
		// concurrent sends must never pick this binding up again. Fatal makes
		// streamProcess kill even a wrapper that survives its inner session.
		m.sessionID = ""
		_, replayed := replies.(silentReplies)
		// A lead has no persisted prompt boundary. A response beyond the replay
		// cursor still proves it accepted a prompt; the runner also checks that
		// replay did not already complete that logical turn before recovering.
		promptOpen := kind == acpKindPrompt && (m.outstanding[id] || m.inTurn || !replayed || (m.reattachedPromptAfter != nil && seq > *m.reattachedPromptAfter))
		failure := &acpDeadSessionError{message: m.d.label() + ": " + msg.Error.Message, promptOpen: promptOpen, replayed: replayed, mapper: m, inputs: m.recoveryText, inputOrder: m.recoveryOrder, recovered: m.recoveredSteers}
		m.deadSession = failure
		if kind != acpKindPrompt {
			replies.answer(id, controlAnswer{err: failure.Error(), errVal: failure})
		}
		clear(m.outstanding)
		out := m.endTurn(msg, now)
		if _, replaying := replies.(silentReplies); !replaying {
			out[len(out)-1] = Event{Fatal: failure}
		}
		return out
	}
	if kind == acpKindPrompt {
		_, replaying := replies.(silentReplies)
		ours := m.outstanding[id]
		selfSteerText, isSelfSteer := m.steerText[id]
		delete(m.outstanding, id)
		reattached := m.reattachedPromptAfter != nil && seq > *m.reattachedPromptAfter
		if msg.Error != nil {
			delete(m.steerText, id)
			m.steerOrder = slices.DeleteFunc(m.steerOrder, func(steerID string) bool { return steerID == id })
			delete(m.recoveryText, id)
			m.recoveryOrder = slices.DeleteFunc(m.recoveryOrder, func(recID string) bool { return recID == id })
			if ours {
				m.rate.promptDropped(id)
			} else {
				_, _ = m.rate.complete(id, msg, replaying)
			}
			var out []Event
			if isSelfSteer {
				if selfSteerText != "" {
					out = append(out, Event{SteerAnswer: &SteerAnswer{Refusal: msg.Error.Message, Text: selfSteerText}})
				}
				out = m.compactionSteerReplied(out, id, cmp.Or(msg.Error.Message, "refused"))
				// Keep the running turn open when another prompt is still
				// active; only end the turn if no prompt remains. If the
				// underlying turn was an unsolicited wakeup turn, restore its
				// quiet-close timer so the turn cannot strand open.
				if len(m.outstanding) > 0 || m.reattachedPromptAfter != nil || m.untrackedTurn {
					m.restoreUnsolicitedLocked(replaying)
					return out
				}
				return append(out, m.endTurn(msg, now)...)
			}
			// On reattach, an in-flight steer from the previous daemon sits in
			// recoveredSteers rather than steerText/outstanding. An error
			// response arriving while that turn is active refuses the earliest
			// recovered steer without prematurely ending the underlying prompt
			// or letting the later end_turn falsely acknowledge it.
			if !ours && len(m.recoveredSteers) > 0 && (m.reattachedPromptAfter == nil || reattached) {
				text := m.recoveredSteers[0]
				m.recoveredSteers = m.recoveredSteers[1:]
				if text != "" {
					out = append(out, Event{SteerAnswer: &SteerAnswer{Refusal: msg.Error.Message, Text: text}})
				}
				return out
			}
			// An error on a non-steer prompt does not confirm any queued steer;
			// leave pending steers in steerText/steerOrder for their own
			// responses to settle.
			if len(m.outstanding) > 0 || (!ours && !reattached && !m.inTurn) {
				return nil
			}
			if reattached {
				m.reattachedPromptAfter = nil
			}
			return m.endTurn(msg, now)
		}
		var steerEvents []Event
		tookSteer := false
		if isSelfSteer {
			// Reverse-order response: the steer's own success response arrived
			// before the superseded prompt's response (or after it errored).
			delete(m.steerText, id)
			m.steerOrder = slices.DeleteFunc(m.steerOrder, func(steerID string) bool { return steerID == id })
			tookSteer = true
			m.untrackedTurn = false
			m.untrackedWasUnsolicited = false
			if selfSteerText != "" {
				steerEvents = append(steerEvents, Event{SteerAnswer: &SteerAnswer{Text: selfSteerText}}, Event{UserTaken: selfSteerText})
			}
			steerEvents = m.compactionSteerReplied(steerEvents, id, "")
		} else {
			for i, steerID := range m.steerOrder {
				if m.outstanding[steerID] {
					text := m.steerText[steerID]
					delete(m.steerText, steerID)
					m.steerOrder = slices.Delete(m.steerOrder, i, i+1)
					tookSteer = true
					if !ours {
						m.untrackedTurn = false
						m.untrackedWasUnsolicited = false
					}
					// Finalize the superseded prompt's accumulated reply before
					// the takeover steer's own reply chunks begin, so the two
					// replies do not concatenate into a single entry.
					steerEvents = m.flushReply(steerEvents)
					if text != "" {
						steerEvents = append(steerEvents, Event{SteerAnswer: &SteerAnswer{Text: text}}, Event{UserTaken: text})
					}
					steerEvents = m.compactionSteerReplied(steerEvents, steerID, "")
					break
				}
			}
		}
		// Responses from before the open prompt cannot acknowledge its steers.
		recoveredSteer := !tookSteer && len(m.recoveredSteers) > 0 && (m.reattachedPromptAfter == nil || reattached)
		if recoveredSteer {
			text := m.recoveredSteers[0]
			m.recoveredSteers = m.recoveredSteers[1:]
			// Finalize the superseded prompt's accumulated reply before the
			// recovered steer's own reply chunks begin, so the two replies do
			// not concatenate into a single entry.
			steerEvents = append(m.flushReply(nil), steerEvents...)
			steerEvents = append(steerEvents, Event{SteerAnswer: &SteerAnswer{Text: text}}, Event{UserTaken: text})
		}
		var rateEv *Event
		if rate, ok := m.rate.complete(id, msg, replaying); ok {
			rateCopy := rate
			rateEv = &Event{Live: &wslive.Event{
				Kind:       wslive.KindStatus,
				OutputTps:  &rateCopy,
				OutputRate: &wslive.OutputRate{OutputTps: rateCopy, At: now},
			}}
		}
		td, split, hasUsage := acpPromptTokenUsage(msg.Result, m.model, time.UnixMilli(now))
		if len(m.outstanding) > 0 || recoveredSteer || (!ours && !reattached && !m.inTurn) {
			if hasUsage {
				if rateEv != nil {
					rateEv.TokenUsages = []TokenUsageDelta{td}
					return append(steerEvents, *rateEv)
				}
				if len(steerEvents) > 0 {
					steerEvents[0].TokenUsages = append(steerEvents[0].TokenUsages, td)
					return steerEvents
				}
				return []Event{{TokenUsages: []TokenUsageDelta{td}}}
			}
			if rateEv != nil {
				return append(steerEvents, *rateEv)
			}
			return steerEvents
		}
		if reattached {
			m.reattachedPromptAfter = nil
		}
		out := m.endTurn(msg, now)
		if m.ephemeral {
			// endTurn always ends with TurnEnd, including on cancellation.
			// An explicit 0/0 split survives even when no delta is billable.
			out[len(out)-1].acpOutput = split
		}
		if rateEv != nil {
			// Emit KindStatus before TurnEnd so the runner updates telemetry
			// while the turn is active. Mark this exact pair so file-only
			// recovery persists both in TurnEnd's single snapshot.
			if n := len(out); n > 0 && out[n-1].TurnEnd {
				turnEnd := out[n-1]
				rateEv.LiveCoalescesTurnEnd = true
				out = append(out[:n-1], *rateEv, turnEnd)
			} else {
				out = append(out, *rateEv)
			}
		}
		if hasUsage {
			if rateEv != nil {
				for i := len(out) - 1; i >= 0; i-- {
					if out[i].Live != nil && out[i].Live.Kind == wslive.KindStatus {
						out[i].TokenUsages = append(out[i].TokenUsages, td)
						break
					}
				}
			} else if len(out) > 0 {
				out[len(out)-1].TokenUsages = append(out[len(out)-1].TokenUsages, td)
			} else if len(steerEvents) > 0 {
				steerEvents[0].TokenUsages = append(steerEvents[0].TokenUsages, td)
			} else {
				out = append(out, Event{TokenUsages: []TokenUsageDelta{td}})
			}
		}
		return append(steerEvents, out...)
	}
	a := controlAnswer{ok: msg.Error == nil, body: msg.Result}
	if msg.Error != nil {
		a.err = msg.Error.Message
	}
	replies.answer(id, a)
	if msg.Error != nil {
		return nil
	}
	switch kind {
	case acpKindInit:
		return m.initialized(msg.Result)
	case acpKindNew, acpKindResume:
		return m.opened(msg.Result)
	case acpKindConfig:
		m.configOptions(msg.Result)
		return m.reportModel()
	}
	return nil
}

// reportModel publishes the session's ACP-reported current model when it
// changed to a non-empty id. The event feeds the live host state's display
// model (wslive.Host.ReportedModel) only; it is never an observed model and
// never re-attributes usage.
func (m *acpMapper) reportModel() []Event {
	model := strings.TrimSpace(m.model)
	if model == "" || model == m.reported {
		return nil
	}
	m.reported = model
	return []Event{{ReportedModel: model}}
}

type acpOutputBreakdown struct {
	thought, visible int64
}

func acpPromptTokenUsage(result json.RawMessage, model string, at time.Time) (TokenUsageDelta, *acpOutputBreakdown, bool) {
	if len(result) == 0 {
		return TokenUsageDelta{}, nil, false
	}
	var r struct {
		Usage *struct {
			InputTokens       int64           `json:"inputTokens"`
			OutputTokens      *int64          `json:"outputTokens"`
			ThoughtTokens     json.RawMessage `json:"thoughtTokens"`
			CachedReadTokens  int64           `json:"cachedReadTokens"`
			CachedWriteTokens int64           `json:"cachedWriteTokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(result, &r) != nil || r.Usage == nil {
		return TokenUsageDelta{}, nil, false
	}
	var output int64
	var split *acpOutputBreakdown
	if r.Usage.OutputTokens != nil {
		output = *r.Usage.OutputTokens
		// A malformed optional count must not discard valid aggregate usage.
		if thought, ok := parseNonNegJSONInt(r.Usage.ThoughtTokens); ok && thought >= 0 && thought <= output {
			split = &acpOutputBreakdown{thought: thought, visible: output - thought}
		}
	}
	delta, ok := normalizeTokenUsageDelta(TokenUsageDelta{
		At:         at,
		Model:      model,
		Input:      r.Usage.InputTokens,
		Output:     output,
		CacheRead:  r.Usage.CachedReadTokens,
		CacheWrite: r.Usage.CachedWriteTokens,
	})
	return delta, split, ok
}
