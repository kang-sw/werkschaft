package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	fallbackKey  string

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
	if m.fallbackKey != "" {
		line = []byte(pirpcRedact(string(line), m.fallbackKey))
	}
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
