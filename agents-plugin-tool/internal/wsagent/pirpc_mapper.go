package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

type pirpcEnvelope struct {
	Type string `json:"type"`
	// response fields
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	// message events
	Message               json.RawMessage `json:"message"`
	AssistantMessageEvent json.RawMessage `json:"assistantMessageEvent"`
	// tool events
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Result     json.RawMessage `json:"result"`
	IsError    bool            `json:"isError"`
	// ParentToolCallID names the tool call a nested (subagent) tool event
	// ran under; the audit adapter records it, the stream mapper ignores it.
	ParentToolCallID string `json:"parentToolCallId"`
	// agent_end / agent_settled
	Messages  []json.RawMessage `json:"messages"`
	WillRetry bool              `json:"willRetry"`
	Aborted   bool              `json:"aborted"`
	// SDK usage stamps applied before output buffering/replay. They keep
	// identity and original observation time stable across replay.
	WsHttpStatus            int    `json:"wsHttpStatus"`
	WsBaseUrl               string `json:"wsBaseUrl"`
	WsUsageID               string `json:"wsUsageID"`
	WsObservedAt            int64  `json:"wsObservedAt"`
	WsOpenRouterFingerprint string `json:"wsOpenRouterFingerprint"`
	Timestamp               int64  `json:"timestamp"`
	// compaction events
	Reason       string `json:"reason"`
	ErrorMessage string `json:"errorMessage"`
	// auto_retry events
	Attempt     int    `json:"attempt"`
	MaxAttempts int    `json:"maxAttempts"`
	DelayMs     int    `json:"delayMs"`
	FinalError  string `json:"finalError"`
	// extension_ui_request fields
	Method     string `json:"method"`
	NotifyType string `json:"notifyType"`
}

type pirpcResponseEnvelope struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
}

type pirpcStateData struct {
	SessionID     string           `json:"sessionId"`
	SessionFile   string           `json:"sessionFile"`
	IsStreaming   bool             `json:"isStreaming"`
	IsCompacting  bool             `json:"isCompacting"`
	Model         *piSelectedModel `json:"model"`
	ThinkingLevel string           `json:"thinkingLevel"`
}

type pirpcSessionStatsData struct {
	SessionID   string `json:"sessionId"`
	SessionFile string `json:"sessionFile"`
	Tokens      struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Total      int64 `json:"total"`
	} `json:"tokens"`
	Cost         float64 `json:"cost"`
	ContextUsage *struct {
		Tokens        *int64   `json:"tokens"`
		ContextWindow int64    `json:"contextWindow"`
		Percent       *float64 `json:"percent"`
	} `json:"contextUsage"`
}

type pirpcMessage struct {
	Role          string          `json:"role"`
	ResponseID    string          `json:"responseId"`
	Provider      string          `json:"provider"`
	Model         string          `json:"model"`
	Content       json.RawMessage `json:"content"`
	Timestamp     int64           `json:"timestamp"`
	StopReason    string          `json:"stopReason"`
	ErrorMessage  string          `json:"errorMessage"`
	ThinkingLevel string          `json:"thinkingLevel"`
	Usage         *pirpcUsage     `json:"usage"`
}

// A completed retry supersedes the failed attempt even when a later
// model step in the same agent turn is interrupted.
func (msg *pirpcMessage) successfulStep() bool {
	return msg.ErrorMessage == "" && (msg.StopReason == "stop" || msg.StopReason == "toolUse")
}

type pirpcProviderResponseEvent struct {
	Event      string `json:"ws_pi_event"`
	Status     int    `json:"status"`
	RetryAfter string `json:"retry_after"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
}

type pirpcMapper struct {
	mu sync.Mutex

	sessionID     string
	piHome        string
	worker        bool
	announced     bool
	inTurn        bool
	turnSeq       int
	msgSeq        int
	hasSeeded     bool
	seededTurnSeq int
	seededMsgSeq  int
	statsSeq      int
	contextWindow int64
	model         string
	replyBuf      strings.Builder
	lineReplaying bool
	turnErr       string
	turnErrAt     int64
	turnErrInCut  bool
	turnAbort     string
	deltaReason   string
	abortIDs      map[string]struct{}
	reattachedCut piReattachedCut
	cutSettled    bool
	batches       batchTracker
	pendingTools  map[string]string
	finalStatsIDs map[string]struct{}
	persisted     map[string]bool
	now           func() int64

	// Degeneration detection belongs to the logical Pi agent run, not one
	// model step. The shared segment helper keeps text and thinking separate;
	// a latched trip suppresses all later failed output until settlement and
	// the next real agent_start resets it. degenerationTool is read by the
	// actor after disposal/settlement, so it is atomic outside m.mu.
	segments            degenerationSegments
	degeneration        *degenerationTrip
	degenerationSettled bool
	degenerationTool    atomic.Bool
	// sessionToken is the per-session MCP token the child was launched with
	// (spec.MCPSession.Token); the audit adapter masks it wherever a tool or
	// an error body echoes it. Set once before the first line is mapped.
	sessionToken string

	provider         string
	metadata         *piModelMetadata
	selection        atomic.Pointer[piModelSnapshot]
	managedSelection bool
	launchModel      string
	pendingModel     *piModelRequest
	legacySelection  bool
	mixedStats       bool

	// Live effort-selection identity for the selected model, guarded by
	// effortMu (the reader owns identity/live updates; process
	// goroutines read only the published atomic snapshot). The endpoint
	// is stored canonicalized or empty when unresolvable, so an
	// unresolved key simply never filters or normalizes.
	effort         atomic.Pointer[piEffortLiveState]
	effortMu       sync.Mutex
	effortProvider string
	effortModel    string
	effortEndpoint string
	effortRaw      []string
	effortRawKnown bool
	liveThinking   string

	// Terminal effort evidence for the current logical agent run,
	// guarded by m.mu like the other mapper diagnostics (see
	// pirpc_effort_evidence.go).
	effortFailure     *piEffortFailure
	effortTerminal    string
	effortSideEffects bool
}

var _ replayStateMapper = (*pirpcMapper)(nil)

func newPiRPCMapper(sessionID, piHome string, worker bool) *pirpcMapper {
	return &pirpcMapper{
		sessionID:     sessionID,
		piHome:        piHome,
		worker:        worker,
		batches:       newBatchTracker("pirpc-"),
		pendingTools:  map[string]string{},
		finalStatsIDs: map[string]struct{}{},
		persisted:     map[string]bool{},
	}
}

// seedPersistedReplies seeds durable reply identities and sequence watermarks
// once at holder reattach so wrapped-ring restarts never reuse an earlier
// synthetic pi-rpc/<session>/<turn>/<msg> Source or duplicate a stored reply.
func (m *pirpcMapper) seedPersistedReplies(records []wslive.RingRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.persisted == nil {
		m.persisted = map[string]bool{}
	}
	for _, entry := range records {
		if entry.Kind != wslive.RingReply || entry.Source == "" {
			continue
		}
		m.persisted[entry.Source] = true
		rest, ok := strings.CutPrefix(entry.Source, "pi-rpc/")
		if !ok {
			continue
		}
		i := strings.LastIndexByte(rest, '/')
		if i <= 0 {
			continue
		}
		msgSeq, err := strconv.Atoi(rest[i+1:])
		if err != nil {
			continue
		}
		head := rest[:i]
		j := strings.LastIndexByte(head, '/')
		if j < 0 {
			continue
		}
		turnSeq, err := strconv.Atoi(head[j+1:])
		if err != nil {
			continue
		}
		if turnSeq > m.seededTurnSeq {
			m.seededTurnSeq = turnSeq
		}
		if msgSeq > m.seededMsgSeq {
			m.seededMsgSeq = msgSeq
		}
		m.hasSeeded = true
	}
}

func (m *pirpcMapper) advancePastSeededLocked(bump bool) {
	if !m.hasSeeded {
		return
	}
	wantTurn := m.seededTurnSeq
	wantMsg := m.seededMsgSeq
	if bump {
		wantTurn++
		wantMsg++
	}
	if m.turnSeq < wantTurn {
		m.turnSeq = wantTurn
	}
	if m.msgSeq < wantMsg {
		m.msgSeq = wantMsg
	}
}

func (m *pirpcMapper) initEvents() []Event {
	if m.announced {
		return nil
	}
	m.announced = true
	unknown := -1
	return []Event{
		{Harness: &HarnessReport{Version: wspiruntime.PinnedVersion}},
		{BackgroundTasks: &unknown},
		{Live: &wslive.Event{
			Kind: wslive.KindCommands,
			Commands: []wslive.SlashCommand{
				{Name: "compact", Description: "Compact the conversation"},
			},
		}},
	}
}

func (m *pirpcMapper) replayState(ev Event) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ev.ReplayGap {
		m.advancePastSeededLocked(true)
		return nil
	}
	if !ev.ReplayDone {
		return nil
	}
	m.advancePastSeededLocked(ev.ReplayLost)
	return m.initEvents()
}

func (m *pirpcMapper) running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inTurn
}

func (m *pirpcMapper) clock() int64 {
	if m.now != nil {
		return m.now()
	}
	return time.Now().UnixMilli()
}

func (m *pirpcMapper) mapLine(line []byte, replies lineReplies) []Event {
	return m.mapLineSeq(line, replies, 0)
}

func (m *pirpcMapper) abortEvidence(seq uint64) piAbortEvidence {
	m.mu.Lock()
	defer m.mu.Unlock()
	return piAbortEvidence{
		observed: len(m.abortIDs) != 0,
		replay:   m.reattachedCut.request != nil && !m.cutSettled && seq > m.reattachedCut.afterSeq,
	}
}

func (m *pirpcMapper) mapLineSeq(line []byte, replies lineReplies, seq uint64) []Event {
	return m.mapPiLine(line, replies, seq, m.abortEvidence(seq))
}

func (m *pirpcMapper) mapPiLine(line []byte, replies lineReplies, seq uint64, evidence piAbortEvidence) []Event {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	var ev pirpcEnvelope
	if json.Unmarshal(line, &ev) != nil || ev.Type == "" {
		return nil
	}
	now := m.clock()
	_, replaying := replies.(silentReplies)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.lineReplaying = replaying

	switch ev.Type {
	case "response":
		return m.handleResponse(ev, replies)
	case "agent_start":
		m.inTurn = true
		m.turnSeq++
		m.replyBuf.Reset()
		m.clearDiagnostics()
		m.resetPiEffortEvidenceLocked()
		clear(m.abortIDs)
		m.resetDegenerationForAgentStartLocked()
		// A queued tool call belongs to an agent that already started.
		// Pi turn_start alone just starts its next model step.
		if seq == 0 || seq > m.reattachedCut.afterSeq {
			m.reattachedCut = piReattachedCut{}
		}
		clear(m.pendingTools)
		return []Event{{TurnStart: true, HarnessState: HarnessRunning}}
	case "turn_start":
		m.msgSeq++
		return nil
	case "message_start":
		return m.handleMessageStart(ev.Message)
	case "message_update":
		return m.handleMessageUpdate(ev.AssistantMessageEvent, evidence)
	case "message_end":
		return m.handleMessageEnd(ev, replaying, evidence)
	case "tool_execution_start":
		return m.handleToolStart(ev, now)
	case "tool_execution_end":
		return m.handleToolEnd(ev, now)
	case "tool_execution_update":
		// A partial tool result is tool side-effect activity for this
		// run even when no start was mapped; it vetoes effort evidence
		// just like tool execution itself. Its payload is not surfaced.
		m.notePiEffortSideEffectLocked()
		return nil
	case "turn_end":
		m.resetDegenerationSegmentsLocked()
		if batchEv := m.batches.finish(now, false); batchEv != nil {
			return []Event{*batchEv}
		}
		return nil
	case "agent_end":
		return m.handleAgentEnd(ev, evidence)
	case "agent_settled":
		return m.handleAgentSettled(ev, replies, now, evidence)
	case "compaction_start":
		// Compaction evidence never carries effort attribution; a new
		// compaction attempt supersedes any pending terminal candidate.
		m.clearPiEffortCandidateLocked()
		trigger := pirpcCompactionTrigger(ev.Reason)
		return []Event{{Live: &wslive.Event{
			Kind:    wslive.KindCompact,
			Phase:   wslive.CompactStart,
			Trigger: trigger,
		}}}
	case "compaction_end":
		return m.handleCompactionEnd(ev, replies, replaying)
	case "auto_retry_start":
		// A new SDK attempt supersedes the failed attempt's terminal
		// evidence; only its own message_end stamp may install a
		// candidate. The side-effect latch spans the retry.
		m.clearPiEffortCandidateLocked()
		if m.degeneration != nil {
			return nil
		}
		return []Event{{Retry: &wslive.Retry{
			Attempt:    ev.Attempt,
			MaxRetries: ev.MaxAttempts,
			Error:      ev.ErrorMessage,
		}}}
	case "auto_retry_end":
		if m.degeneration != nil {
			return nil
		}
		if ev.Success {
			m.clearDiagnostics()
			m.clearPiEffortCandidateLocked()
		}
		return []Event{{RetryEnd: true}}
	case "extension_ui_request":
		return m.handleExtensionUIRequest(ev, replies)
	}
	return nil
}

func (m *pirpcMapper) handleResponse(ev pirpcEnvelope, replies lineReplies) []Event {
	var out []Event
	kind := pirpcIDKind(ev.ID)
	// Deliver policy answers in stream order, after any native compact_end.
	// A synchronous control waiter could overtake those queued events.
	switch kind {
	case "getState":
		if ev.Command != "get_state" {
			replies.answer(ev.ID, controlAnswer{err: "unexpected Pi state response"})
			return nil
		}
	case "compactionPolicy", "policyState":
		return []Event{{piPolicyReply: &ev}}
	case "reattachState":
		out = append(out, Event{piPolicyReply: &ev})
	}
	var selectionErr error
	request := m.pendingModel
	if request != nil && ev.ID == request.requestID {
		if ev.Command != "set_model" || !ev.Success {
			selectionErr = errPiModelRejected
			ev.Success = false
		}
	} else {
		request = nil
	}
	if !ev.Success && kind == "abort" {
		// The next line can arrive before Interrupt wakes up.
		delete(m.abortIDs, ev.ID)
	}

	_, isFinalStats := m.finalStatsIDs[ev.ID]
	if isFinalStats {
		delete(m.finalStatsIDs, ev.ID)
	}
	if ev.Success {
		switch ev.Command {
		case "get_state":
			var st pirpcStateData
			if json.Unmarshal(ev.Data, &st) != nil {
				if m.launchModel != "" {
					selectionErr = errPiModelRejected
				}
				break
			}
			if st.Model != nil {
				changed, err := m.selectModel(*st.Model, nil)
				if err != nil {
					selectionErr = err
					break
				}
				if changed || m.launchModel != "" {
					out = append(out, Event{piSelectionChanged: true})
				}
			}
			if live := canonicalPiEffortLevel(st.ThinkingLevel); live != "" {
				m.notePiLiveThinking(live)
			}
			m.launchModel = ""
			if kind == "reattachState" && m.legacySelection {
				replies.send(map[string]any{"type": "get_available_models", "id": "wspi/models/reattach"})
			}
			m.inTurn = st.IsStreaming
			sid := strings.TrimSpace(st.SessionID)
			if sid == "" {
				sid = strings.TrimSpace(st.SessionFile)
			}
			if sid != "" && sid != m.sessionID {
				m.sessionID = sid
				out = append(out, Event{SessionID: sid})
			}
			out = append(out, m.initEvents()...)
		case "get_session_stats":
			statusEv := m.parseSessionStats(ev.Data, isFinalStats)
			if statusEv != nil {
				out = append(out, *statusEv)
			}
			if m.provider == "openrouter" && !strings.HasPrefix(ev.ID, "wspi/stats/auto-") {
				ev.Data = projectPiStats(ev.Data, statusEv)
			}
		case "new_session":
			var reset struct {
				Cancelled bool `json:"cancelled"`
			}
			if json.Unmarshal(ev.Data, &reset) == nil && !reset.Cancelled {
				m.mixedStats = false
			}
		case "get_available_models":
			models, providerDefault := parsePiRPCModelsEx(ev.Data)
			stampPiOpenRouterDefault(models, providerDefault)
			if len(models) > 0 {
				recordPiRPCChoices(m.piHome, models, nil)
				if m.legacySelection {
					for _, choice := range models {
						if choice.ID == "openrouter/"+m.model && choice.contextWindow > 0 && choice.contextWindow <= piMaxTokens {
							m.legacySelection = false
							endpoint, _ := piChoiceEffortEndpoint(choice)
							m.notePiEffortIdentity(m.provider, m.model, endpoint, choice.rawEfforts, choice.rawEffortsKnown)
							if m.commitModel(m.provider, m.model, nil, choice.contextWindow) {
								out = append(out, Event{piSelectionChanged: true})
							}
							break
						}
					}
				}
			}
		case "get_available_thinking_levels":
			if levels := parsePiRPCThinkingLevels(ev.Data); len(levels) > 0 {
				recordPiRPCChoices(m.piHome, nil, levels)
				m.notePiAvailableLevels(levels)
			}
		case "set_model":
			// A timed-out or superseded request must not overwrite a newer
			// selection. Replayed successful responses rebuild the old session.
			_, replay := replies.(silentReplies)
			if m.managedSelection && request == nil && !replay {
				break
			}
			var selected piSelectedModel
			if json.Unmarshal(ev.Data, &selected) != nil {
				selectionErr = errPiModelRejected
				break
			}
			changed, err := m.selectModel(selected, request)
			selectionErr = err
			if err == nil {
				m.mixedStats = true
				m.notePiLiveThinking(selected.WsThinkingLevel)
			}
			if changed {
				out = append(out, Event{piSelectionChanged: true})
			}
		case "set_thinking_level":
			// The host reports the SDK's clamped level; adopt it as live
			// (the caller's requested intent is tracked process-side).
			m.notePiLiveThinking(parsePiThinkingLevelResponse(ev.Data))
		case "compact":
			out = append(out, Event{compactCommandDone: true})
		}
	}

	if kind == "workerSteer" || (m.worker && ev.Command == "steer") {
		if ev.Success {
			out = append(out, Event{SteerAnswer: &SteerAnswer{}})
		} else {
			out = append(out, Event{SteerAnswer: &SteerAnswer{Refusal: ev.Error}})
		}
	}

	if selectionErr != nil && ev.Error != "" {
		selectionErr = fmt.Errorf("%w: %s", selectionErr, ev.Error)
	}
	replies.answer(ev.ID, controlAnswer{
		ok:     ev.Success && selectionErr == nil,
		errVal: selectionErr,
		err:    ev.Error,
		body:   ev.Data,
	})
	return out
}

func pirpcIDKind(id string) string {
	rest, ok := strings.CutPrefix(id, "wspi/")
	if !ok {
		return ""
	}
	kind, _, _ := strings.Cut(rest, "/")
	return kind
}

func (m *pirpcMapper) handleMessageStart(raw json.RawMessage) []Event {
	var msg pirpcMessage
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	switch msg.Role {
	case "user":
		if !m.worker {
			return nil
		}
		if text := extractPiRPCContentText(msg.Content); text != "" {
			return []Event{{UserTaken: text}}
		}
	case "assistant":
		m.resetDegenerationSegmentsLocked()
		m.replyBuf.Reset()
		m.msgSeq++
	}
	return nil
}

func (m *pirpcMapper) clearDiagnostics() {
	m.turnErr, m.turnAbort, m.deltaReason = "", "", ""
	m.turnErrAt, m.turnErrInCut = 0, false
}

// A delta can lack a timestamp. Its holder sequence must still place it
// after the restored request, before settlement or a newer agent_start.
func (m *pirpcMapper) pendingCutFailure(startedAt, supersededAt int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.turnErrInCut || m.cutSettled || m.reattachedCut.request == nil {
		return ""
	}
	if m.turnErrAt != 0 && (m.turnErrAt < startedAt || m.turnErrAt <= supersededAt) {
		return ""
	}
	return m.turnErr
}

// An attributed cancellation never replaces a provider failure, even if
// agent_end repeats a different last message or agent_settled flags abort.
func (m *pirpcMapper) noteDiagnostic(text string, at int64, evidence piAbortEvidence) {
	if text == "" {
		return
	}
	if piAbortAttribution(text, evidence.observed, evidence.replay) != "" {
		m.turnAbort = text
	} else if m.turnErr == "" {
		m.turnErr, m.turnErrAt, m.turnErrInCut = text, at, evidence.replay
	}
}

func (m *pirpcMapper) handleMessageUpdate(raw json.RawMessage, evidence piAbortEvidence) []Event {
	// A latched trip suppresses every later stream update, including error
	// diagnostics and thinking, before decoding its payload. The actor decides
	// disposal/retry from the one degeneration event and its tool latch.
	if m.degeneration != nil {
		return nil
	}
	var delta pirpcMessageUpdate
	if json.Unmarshal(raw, &delta) != nil {
		return nil
	}
	pending := len(m.pendingTools)
	text, trip := m.segments.feed(delta.Type, delta.Delta, delta.Content)
	if trip != nil {
		return m.tripDegenerationLocked(trip)
	}
	switch delta.Type {
	case "text_delta":
		if delta.Delta == "" {
			return nil
		}
		m.notePiEffortSideEffectLocked()
		m.replyBuf.WriteString(delta.Delta)
		return []Event{
			{
				Live:          &wslive.Event{Kind: wslive.KindReply, Text: m.replyBuf.String()},
				RetryEnd:      true,
				ModelActivity: &pending,
				ModelContent:  true,
			},
		}
	case "text_end":
		m.notePiEffortSideEffectLocked()
		if text != "" {
			m.replyBuf.WriteString(text)
		}
		return []Event{{ModelActivity: &pending, ModelContent: true}}
	case "thinking_delta":
		m.notePiEffortSideEffectLocked()
		return []Event{{ModelActivity: &pending, ModelContent: true}}
	case "thinking_end":
		m.notePiEffortSideEffectLocked()
		return []Event{{ModelActivity: &pending, ModelContent: true}}
	case "toolcall_start", "toolcall_delta", "toolcall_end":
		// The assistant emitted a tool call, so the run has side
		// effects and can never authorize effort fallback. The args
		// payload is not degeneration output (segments.feed ignores
		// these types) and is not surfaced as reply text.
		m.notePiEffortSideEffectLocked()
		return nil
	case "error":
		// Pi's reason can be just the stop category. Prefer the detailed
		// diagnostic from the delta or the subsequent assistant message.
		var msg pirpcMessage
		if json.Unmarshal(delta.Error, &msg) == nil && msg.ErrorMessage != "" {
			m.noteDiagnostic(msg.ErrorMessage, msg.Timestamp, evidence)
		} else if delta.Reason == "error" || delta.Reason == "aborted" && !evidence.observed {
			m.deltaReason = delta.Reason
		} else {
			m.noteDiagnostic(delta.Reason, 0, evidence)
		}
	}
	return nil
}

func (m *pirpcMapper) handleMessageEnd(env pirpcEnvelope, replaying bool, evidence piAbortEvidence) []Event {
	// Any message_end closes the active segment, even for a malformed or
	// non-assistant message, matching the independent audit adapter.
	m.resetDegenerationSegmentsLocked()
	tripped := m.degeneration != nil
	if tripped {
		// A degeneration trip vetoes effort evidence for this run.
		m.clearPiEffortCandidateLocked()
	}
	var msg pirpcMessage
	if tripped {
		var meta struct {
			Role       string      `json:"role"`
			ResponseID string      `json:"responseId"`
			Provider   string      `json:"provider"`
			Model      string      `json:"model"`
			Timestamp  int64       `json:"timestamp"`
			Usage      *pirpcUsage `json:"usage"`
		}
		if json.Unmarshal(env.Message, &meta) != nil || meta.Role != "assistant" {
			return nil
		}
		msg.Role, msg.ResponseID, msg.Provider, msg.Model, msg.Timestamp, msg.Usage = meta.Role, meta.ResponseID, meta.Provider, meta.Model, meta.Timestamp, meta.Usage
	} else if json.Unmarshal(env.Message, &msg) != nil || msg.Role != "assistant" {
		return nil
	}
	var out []Event
	var text string
	if !tripped {
		text = extractPiRPCContentText(msg.Content)
		if strings.TrimSpace(text) == "" {
			text = m.replyBuf.String()
		}
	}
	m.replyBuf.Reset()
	if !tripped && strings.TrimSpace(text) != "" {
		source := fmt.Sprintf("pi-rpc/%s/%d/%d", m.sessionID, m.turnSeq, m.msgSeq)
		if replaying || !m.persisted[source] {
			if !replaying {
				if m.persisted == nil {
					m.persisted = map[string]bool{}
				}
				m.persisted[source] = true
			}
			out = append(out,
				Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true, Source: source}},
				Event{RetryEnd: true},
			)
		}
	}
	if !tripped {
		// This message's own emitted text or content blocks count as
		// side effects before its terminal evidence is judged below.
		if strings.TrimSpace(text) != "" || piEffortMessageHasBlocks(msg.Content) {
			m.notePiEffortSideEffectLocked()
		}
		if msg.successfulStep() {
			m.clearDiagnostics()
		} else if msg.StopReason == "error" {
			// Newest terminal wins for attribution and auth recovery;
			// delta diagnostics keep first-error semantics (a
			// superseding agent_end terminal is the exception; see
			// handleAgentEnd).
			m.notePiTerminalDiagnosticLocked(msg.ErrorMessage, msg.Timestamp, evidence)
		} else {
			m.noteDiagnostic(msg.ErrorMessage, msg.Timestamp, evidence)
		}
		m.notePiEffortTerminalLocked(env, msg, replaying, evidence)
		if msg.StopReason == "error" && m.turnErr == "" && m.turnAbort == "" && m.deltaReason == "" {
			m.deltaReason = "assistant turn ended with error"
		}
	}
	if msg.Usage != nil {
		u := msg.Usage
		model := strings.TrimSpace(msg.Model)
		match := m.matchesUsage(msg.Provider, model)
		if model == "" {
			model = m.model
		} else if match && m.provider != "openrouter" {
			m.model = model
		}
		provider, deltaModel := piUsageIdentity(m.provider, m.model, msg.Provider, msg.Model)
		wireTime := msg.Timestamp
		if wireTime == 0 {
			wireTime = env.Timestamp
		}
		at := m.piUsageAt(wireTime, env.WsObservedAt, replaying)
		td, hasTD := normalizeTokenUsageDelta(u.tokenDelta(
			provider, deltaModel, piUsageEventMessage,
			piUsageStableEventID(piUsageEventMessage, provider, msg.ResponseID, env.WsUsageID), env.WsOpenRouterFingerprint, at))
		total := u.TotalTokens
		if total == 0 {
			total = u.Input + u.Output + u.CacheRead + u.CacheWrite
		}
		group := fmt.Sprintf("turn-%d-msg-%d", m.turnSeq, m.msgSeq)
		out = append(out, m.batches.setUsage(group, &wslive.TokenUsage{
			Input:      u.Input,
			Output:     u.Output,
			CacheRead:  u.CacheRead,
			CacheWrite: u.CacheWrite,
		})...)
		if match && (total > 0 || m.contextWindow > 0) {
			tokens := total
			ctxUsage := &wslive.UsageContext{
				Tokens: &tokens,
				Window: m.contextWindow,
			}
			if m.contextWindow > 0 {
				pct := float64(tokens) * 100 / float64(m.contextWindow)
				ctxUsage.Percent = &pct
			}
			if denom := u.Input + u.CacheRead + u.CacheWrite; denom > 0 && u.CacheRead > 0 {
				hit := float64(u.CacheRead) * 100 / float64(denom)
				ctxUsage.CacheHit = &hit
			}
			cost := m.messageUsageCost(u)
			ev := Event{Live: &wslive.Event{
				Kind:    wslive.KindStatus,
				Context: ctxUsage,
				Cost:    cost,
			}}
			if hasTD {
				ev.TokenUsages = []TokenUsageDelta{td}
			}
			out = append(out, ev)
		} else if hasTD {
			out = append(out, Event{TokenUsages: []TokenUsageDelta{td}})
		}
	}
	return out
}

func (m *pirpcMapper) handleToolStart(ev pirpcEnvelope, now int64) []Event {
	// Any start proves side effects for this logical agent run, including a
	// late start after the trip (before teardown) and an invalid start with no
	// call id. The latch clears only at the next real agent_start.
	m.degenerationTool.Store(true)
	m.notePiEffortSideEffectLocked()
	m.resetDegenerationSegmentsLocked()
	if ev.ToolCallID == "" {
		return nil
	}
	m.pendingTools[ev.ToolCallID] = ev.ToolName
	group := fmt.Sprintf("turn-%d-msg-%d", m.turnSeq, m.msgSeq)
	return m.batches.addCall(group, ev.ToolCallID, pirpcDisplayToolName(ev.ToolName), argsPreview(ev.Args), len(ev.Args), now)
}

func (m *pirpcMapper) handleToolEnd(ev pirpcEnvelope, now int64) []Event {
	m.notePiEffortSideEffectLocked()
	if ev.ToolCallID == "" {
		return nil
	}
	name := ev.ToolName
	if name == "" {
		name = m.pendingTools[ev.ToolCallID]
	}
	delete(m.pendingTools, ev.ToolCallID)
	out := m.batches.endCall(ev.ToolCallID, ev.IsError, len(ev.Result), now)
	if !ev.IsError {
		if wsTool := pirpcResultTool(name); wsTool != "" {
			if text := extractPiRPCToolResultText(ev.Result); text != "" {
				out = append(out, resultEvents(wsTool, text)...)
			}
		}
	}
	return out
}

func (m *pirpcMapper) handleAgentEnd(ev pirpcEnvelope, evidence piAbortEvidence) []Event {
	// A different last terminal here supersedes the stamped message_end;
	// the repeat of that same terminal keeps its candidate.
	last, superseded, found := m.notePiEffortAgentEndLocked(ev)
	if m.degeneration != nil {
		return nil
	}
	if superseded {
		// The superseding terminal is the newest terminal: preserve
		// its diagnostic for auth/abort classification even when the
		// stamped attempt already recorded turnErr (for example a
		// newer 401 after a stamped 400), using the same newest-wins
		// terminal rules as message_end. Evidence was already dropped
		// by notePiEffortAgentEndLocked and can never be recreated here.
		if last.successfulStep() {
			m.clearDiagnostics()
			return nil
		}
		m.notePiTerminalDiagnosticLocked(last.ErrorMessage, last.Timestamp, evidence)
		return nil
	}
	if m.turnErr != "" || !found {
		return nil
	}
	m.noteDiagnostic(last.ErrorMessage, last.Timestamp, evidence)
	return nil
}

func (m *pirpcMapper) handleAgentSettled(ev pirpcEnvelope, replies lineReplies, now int64, evidence piAbortEvidence) []Event {
	tripped := m.degeneration != nil
	if tripped {
		// True settlement ends the latched run as a failure, never as a normal
		// abort (which could acknowledge a compaction cut). The trip stays
		// latched until the next real agent_start resets it.
		m.degenerationSettled = true
		m.turnErr = degenerationAbortedError
		m.turnAbort = ""
		m.deltaReason = ""
	} else {
		if m.turnErr == "" && m.turnAbort == "" {
			m.turnErr = m.deltaReason
		}
		if m.turnErr == "" && m.turnAbort != "" && piAbortAttribution(m.turnAbort, evidence.observed, evidence.replay) == "" {
			// A failed dispatch was withdrawn before settlement.
			m.turnErr = m.turnAbort
		}
	}
	aborted := !tripped && m.turnErr == "" && (ev.Aborted || m.turnAbort != "")
	var out []Event
	if batchEv := m.batches.finish(now, aborted || tripped); batchEv != nil {
		out = append(out, *batchEv)
	}
	clear(m.pendingTools)
	m.inTurn = false
	m.replyBuf.Reset()

	turnEnd := Event{
		TurnEnd:      true,
		TurnError:    m.turnErr,
		HarnessState: HarnessIdle,
		RetryEnd:     true,
	}
	if aborted {
		turnEnd.TurnReason = wslive.TurnAborted
	}
	// The candidate survives settlement only when nothing vetoed it on
	// the way: no degeneration trip, no abort (the envelope flag or
	// abort evidence veto even when a recorded turn error made the
	// computed aborted flag false), no replay evidence, and no emitted
	// output/thinking/tool activity at any point in the run.
	if m.effortFailure != nil && !tripped && !aborted && !ev.Aborted && !evidence.observed && m.turnAbort == "" && !evidence.replay && !m.effortSideEffects && !m.degenerationTool.Load() {
		turnEnd.piEffortFailure = m.effortFailure
	}
	turnEnd.piSideEffects = m.effortSideEffects || tripped || m.degenerationTool.Load()
	if evidence.replay {
		m.cutSettled = true
	}
	clear(m.abortIDs)
	m.clearDiagnostics()
	m.resetPiEffortEvidenceLocked()
	out = append(out, turnEnd)

	if !tripped {
		m.requestStats(replies, true)
	}
	return out
}

func (m *pirpcMapper) handleCompactionEnd(ev pirpcEnvelope, replies lineReplies, replaying bool) []Event {
	// Compaction outcomes never carry effort attribution.
	m.clearPiEffortCandidateLocked()
	trigger := pirpcCompactionTrigger(ev.Reason)
	phase := wslive.CompactEnd
	var text string
	if ev.Aborted || strings.TrimSpace(ev.ErrorMessage) != "" {
		phase = wslive.CompactFailed
		text = strings.TrimSpace(ev.ErrorMessage)
	}
	if m.degeneration != nil {
		// Keep the compaction boundary visible without carrying failed output.
		text = ""
	}
	out := Event{Live: &wslive.Event{
		Kind:    wslive.KindCompact,
		Phase:   phase,
		Trigger: trigger,
		Text:    text,
	}}
	var result struct {
		Usage      *pirpcUsage `json:"usage"`
		Timestamp  int64       `json:"timestamp"`
		ResponseID string      `json:"responseId"`
		Provider   string      `json:"provider"`
		Model      string      `json:"model"`
	}
	if len(ev.Result) > 0 && json.Unmarshal(ev.Result, &result) == nil && result.Usage != nil {
		provider, model := piUsageIdentity(m.provider, m.model, result.Provider, result.Model)
		wireTime := result.Timestamp
		if wireTime <= 0 {
			wireTime = ev.Timestamp
		}
		at := m.piUsageAt(wireTime, ev.WsObservedAt, replaying)
		td, ok := normalizeTokenUsageDelta(result.Usage.tokenDelta(
			provider, model, piUsageEventCompaction,
			piUsageStableEventID(piUsageEventCompaction, provider, result.ResponseID, ev.WsUsageID), ev.WsOpenRouterFingerprint, at))
		if ok {
			out.TokenUsages = []TokenUsageDelta{td}
		}
	}
	m.requestStats(replies, false)
	return []Event{out}
}

func (m *pirpcMapper) requestStats(replies lineReplies, final bool) {
	m.statsSeq++
	id := "wspi/stats/auto-" + strconv.Itoa(m.statsSeq)
	if final {
		if m.finalStatsIDs == nil {
			m.finalStatsIDs = map[string]struct{}{}
		}
		m.finalStatsIDs[id] = struct{}{}
	}
	replies.send(map[string]any{
		"id":   id,
		"type": "get_session_stats",
	})
}

func (m *pirpcMapper) parseSessionStats(raw json.RawMessage, final bool) *Event {
	var stats pirpcSessionStatsData
	if json.Unmarshal(raw, &stats) != nil {
		return nil
	}
	var ctxUsage *wslive.UsageContext
	if stats.ContextUsage != nil {
		window := stats.ContextUsage.ContextWindow
		if m.provider == "openrouter" {
			window = m.contextWindow
			stats.ContextUsage.Percent = nil
			if tokens := stats.ContextUsage.Tokens; tokens != nil && window > 0 {
				pct := float64(*tokens) * 100 / float64(window)
				stats.ContextUsage.Percent = &pct
			}
		} else if window > 0 {
			m.contextWindow = window
		} else {
			window = m.contextWindow
		}
		ctxUsage = &wslive.UsageContext{
			Tokens:  stats.ContextUsage.Tokens,
			Window:  window,
			Percent: stats.ContextUsage.Percent,
		}
	} else if stats.Tokens.Total > 0 || m.contextWindow > 0 {
		tokens := stats.Tokens.Total
		ctxUsage = &wslive.UsageContext{
			Tokens: &tokens,
			Window: m.contextWindow,
		}
		if m.contextWindow > 0 {
			pct := float64(tokens) * 100 / float64(m.contextWindow)
			ctxUsage.Percent = &pct
		}
	}
	if ctxUsage != nil {
		if denom := stats.Tokens.Input + stats.Tokens.CacheRead + stats.Tokens.CacheWrite; denom > 0 && stats.Tokens.CacheRead > 0 {
			hit := float64(stats.Tokens.CacheRead) * 100 / float64(denom)
			ctxUsage.CacheHit = &hit
		}
	}
	// Pi sums the entire session, including provider totals and calls to
	// previous models. Do not reprice that history at the current rate.
	tokens := stats.Tokens
	trusted := !m.legacySelection && (stats.ContextUsage == nil || stats.ContextUsage.ContextWindow == m.contextWindow)
	var cost *wslive.UsageCost
	if m.metadata == nil || trusted && stats.Cost > 0 || !m.mixedStats {
		cost = m.usageCost(tokens.Input, tokens.Output, tokens.CacheRead, tokens.CacheWrite, stats.Cost, trusted)
	}
	if ctxUsage == nil && cost == nil {
		return nil
	}
	return &Event{
		Live: &wslive.Event{
			Kind:    wslive.KindStatus,
			Context: ctxUsage,
			Cost:    cost,
		},
		FinalUsage: final,
	}
}

func (m *pirpcMapper) handleExtensionUIRequest(ev pirpcEnvelope, replies lineReplies) []Event {
	if m.degeneration != nil {
		// Suppress post-latch notices/retries that could echo failed output;
		// still cancel a prompt so the aborted turn does not wait on it.
		switch ev.Method {
		case "select", "confirm", "input", "editor":
			if ev.ID != "" {
				replies.send(map[string]any{
					"type":      "extension_ui_response",
					"id":        ev.ID,
					"cancelled": true,
				})
			}
		}
		return nil
	}
	switch ev.Method {
	case "notify":
		var msg string
		if json.Unmarshal(ev.Message, &msg) != nil {
			msg = strings.TrimSpace(string(ev.Message))
		}
		if msg == "" {
			return nil
		}
		var pr pirpcProviderResponseEvent
		if json.Unmarshal([]byte(msg), &pr) == nil && pr.Event == "provider_response" {
			return mapPiRPCProviderResponse(pr)
		}
		return []Event{{Notice: msg}}
	case "select", "confirm", "input", "editor":
		if ev.ID != "" {
			replies.send(map[string]any{
				"type":      "extension_ui_response",
				"id":        ev.ID,
				"cancelled": true,
			})
		}
		return nil
	}
	return nil
}

// Only 429/529 provider_response notices surface as events. Every other
// status (400/401/403/5xx) is dropped here: its authoritative attribution
// is the message_end wsHttpStatus stamp, never this extension notice.
func mapPiRPCProviderResponse(pr pirpcProviderResponseEvent) []Event {
	if pr.Status != 429 && pr.Status != 529 {
		return nil
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("provider HTTP %d", pr.Status))
	if pr.Provider != "" {
		parts = append(parts, "provider="+pr.Provider)
	}
	if pr.Model != "" {
		parts = append(parts, "model="+pr.Model)
	}
	if pr.RetryAfter != "" {
		parts = append(parts, "retry_after="+pr.RetryAfter)
	}
	summary := "pi-rpc rate/overload warning: " + strings.Join(parts, " ")
	out := []Event{{Notice: summary}}
	if pr.Status == 429 || pr.Status == 529 {
		out = append(out, Event{
			Retry: &wslive.Retry{
				Attempt: 1,
				Status:  pr.Status,
				Error:   summary,
			},
		})
	}
	return out
}

func pirpcCompactionTrigger(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "manual":
		return wslive.TriggerManual
	case "threshold", "overflow", "auto":
		return wslive.TriggerAuto
	default:
		return ""
	}
}

func pirpcDisplayToolName(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, has := strings.Cut(rest, "__"); has && server != "" && tool != "" {
			return server + "/" + tool
		}
	}
	return name
}

func pirpcResultTool(name string) string {
	return resultTool(name, func(server, tool string) string {
		sanitized, _ := ApplyToolNameScheme(ToolNameSchemeSanitize, tool)
		return "mcp__" + server + "__" + sanitized
	})
}

func extractPiRPCContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "")
}

func extractPiRPCToolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil && len(obj.Content) > 0 {
		return extractPiRPCContentText(obj.Content)
	}
	return ""
}

// parsePiRPCModelsEx parses a get_available_models payload into
// choices carrying their raw SDK thinking levels (wsThinkingLevels, kept
// immutable in rawEfforts with Efforts as its initial projection), their
// own projected endpoint (baseUrl), and the dedicated OpenRouter
// provider default (wsOpenRouterBaseUrl) from the same payload. The
// public Efforts projection is re-derived later by refreshModelEfforts;
// this parser never applies learned constraints, so recorded inventory
// stays raw.
func parsePiRPCModelsEx(raw json.RawMessage) ([]ModelChoice, string) {
	var wrapper struct {
		Models []struct {
			ID               string          `json:"id"`
			Provider         string          `json:"provider"`
			Name             string          `json:"name"`
			Metadata         json.RawMessage `json:"wsMetadata"`
			Reasoning        *bool           `json:"reasoning"`
			ContextWindow    int64           `json:"contextWindow"`
			WsThinkingLevels *[]string       `json:"wsThinkingLevels"`
			// ThinkingLevelMap is captured only for presence: the host
			// inventory spreads the SDK model object, so the key is
			// present exactly when the model carries a map.
			ThinkingLevelMap json.RawMessage `json:"thinkingLevelMap"`
			BaseUrl          string          `json:"baseUrl"`
		} `json:"models"`
		WsOpenRouterBaseUrl string `json:"wsOpenRouterBaseUrl"`
	}
	if json.Unmarshal(raw, &wrapper) != nil {
		return nil, ""
	}
	out := make([]ModelChoice, 0, len(wrapper.Models))
	seen := map[string]int{}
	for _, m := range wrapper.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" || len(m.Metadata) > 0 {
			continue
		}
		fullID := id
		if slug := openRouterModelID(m.Provider, id); slug != "" {
			fullID = "openrouter/" + slug
		} else if provider := strings.TrimSpace(m.Provider); provider != "" && !strings.HasPrefix(id, provider+"/") {
			fullID = provider + "/" + id
		}
		choice := ModelChoice{
			ID:             fullID,
			DisplayName:    strings.TrimSpace(m.Name),
			contextWindow:  m.ContextWindow,
			effortEndpoint: strings.TrimSpace(m.BaseUrl),
		}
		if m.WsThinkingLevels != nil {
			choice.rawEfforts = canonicalPiEfforts(*m.WsThinkingLevels)
			choice.rawEffortsKnown = true
			choice.Efforts = clonePiEffortSlice(choice.rawEfforts)
		}
		if m.Reasoning != nil {
			v := *m.Reasoning
			choice.Thinking = &v
		}
		if raw := bytes.TrimSpace(m.ThinkingLevelMap); len(raw) > 0 && string(raw) != "null" && raw[0] == '{' {
			choice.effortThinkingLevelMapPresent = true
		}
		if idx, dup := seen[fullID]; dup {
			if piChoiceDuplicateConflict(out[idx], choice) {
				out[idx].effortDuplicateConflict = true
			}
			continue
		}
		seen[fullID] = len(out)
		out = append(out, choice)
	}
	return out, strings.TrimSpace(wrapper.WsOpenRouterBaseUrl)
}

func parsePiRPCModels(raw json.RawMessage) []ModelChoice {
	models, _ := parsePiRPCModelsEx(raw)
	return models
}

func parsePiRPCThinkingLevels(raw json.RawMessage) []string {
	var wrapper struct {
		Levels []string `json:"levels"`
	}
	var levels []string
	if json.Unmarshal(raw, &wrapper) == nil && len(wrapper.Levels) > 0 {
		levels = wrapper.Levels
	} else {
		_ = json.Unmarshal(raw, &levels)
	}
	out := make([]string, 0, len(levels))
	for _, l := range levels {
		l = strings.TrimSpace(l)
		if l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}
